// Package readline provides a minimal raw-terminal event backend for interact/ui.
package readline

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gookit/cliui/interact/backend"
	"github.com/gookit/cliui/interact/backend/plain"
	"github.com/gookit/cliui/internal/termwait"
	"github.com/gookit/color"
	"github.com/gookit/goutil/strutil"
	"golang.org/x/term"
)

// Backend creates raw-terminal sessions backed by golang.org/x/term.
type Backend struct {
	// Fallback is used when input is not a real terminal stream.
	Fallback backend.Backend
	// StrictTTY disables fallback and returns a TTY-related error instead.
	StrictTTY bool
}

// New creates a readline backend.
func New() *Backend {
	return &Backend{Fallback: plain.New()}
}

// NewStrict creates a readline backend that fails when a TTY is unavailable.
func NewStrict() *Backend {
	return &Backend{StrictTTY: true}
}

// NewSession creates a new raw-terminal session.
func (b *Backend) NewSession(in io.Reader, out io.Writer) (backend.Session, error) {
	file, ok := in.(*os.File)
	if !ok {
		if !b.StrictTTY && b.Fallback != nil {
			return b.Fallback.NewSession(in, out)
		}
		return nil, fmt.Errorf("%w: readline backend requires *os.File input", backend.ErrFileRequired)
	}

	if !term.IsTerminal(int(file.Fd())) {
		if !b.StrictTTY && b.Fallback != nil {
			return b.Fallback.NewSession(in, out)
		}
		return nil, fmt.Errorf("%w: readline backend requires a terminal input", backend.ErrTTYRequired)
	}

	state, err := term.MakeRaw(int(file.Fd()))
	if err != nil {
		return nil, err
	}

	sess := &Session{
		inFile: file,
		in:     file,
		out:    out,
		state:  state,
	}
	if of, ok := out.(*os.File); ok && term.IsTerminal(int(of.Fd())) {
		sess.outFile = of
	}
	return sess, nil
}

// Session is a raw-terminal session.
type Session struct {
	inFile *os.File
	// outFile is the output terminal, when out is one. Size reads it first:
	// Windows reports the console size only through an output handle, so the
	// input handle alone gives no width and wrapped lines were not counted.
	outFile   *os.File
	in        io.Reader // the terminal itself: never wrapped in a buffer
	out       io.Writer
	state     *term.State
	rendered  int
	cursorRow int // screen row relative to the start of the rendered block
	hidden    bool
	lastW     int
	lastH     int

	// wait reports input readiness; nil means ask the terminal (tests inject it).
	wait func(timeout time.Duration) bool
}

const (
	// waitSlice bounds how long one readiness wait blocks, so ctx cancellation
	// and resizes are noticed between waits.
	waitSlice = 50 * time.Millisecond
	// escWait is how long a byte after ESC is awaited before it is a lone Esc.
	escWait = 50 * time.Millisecond
	// maxSeqLen caps the parameter bytes read for one CSI sequence.
	maxSeqLen = 32
)

// Render redraws the current interaction block.
func (s *Session) Render(view backend.View) error {
	if len(view.Lines) == 0 {
		return nil
	}

	var err error
	write := func(text string) {
		if err == nil {
			_, err = io.WriteString(s.out, text)
		}
	}

	if view.HideCursor != s.hidden {
		if view.HideCursor {
			write("\x1B[?25l")
		} else {
			write("\x1B[?25h")
		}
		s.hidden = view.HideCursor
	}

	if s.rendered > 0 {
		write("\r")
		if s.cursorRow > 0 {
			write(fmt.Sprintf("\x1B[%dA", s.cursorRow))
		}
	}

	currentRows := viewRows(view)
	renderedLines := len(view.Lines)
	if s.rendered > renderedLines {
		renderedLines = s.rendered
	}

	for i := 0; i < renderedLines; i++ {
		write("\x1B[2K")
		if i < len(view.Lines) {
			write(color.Render(view.Lines[i]))
		}
		if i < renderedLines-1 {
			write("\r\n")
		}
	}

	// Clearing rows left by a shorter view also advances the cursor. Rewind
	// from the last row actually written, not just the new view's last row.
	writtenRows := currentRows + renderedLines - len(view.Lines)
	cursorRow := writtenRows - 1
	if view.CursorRow >= 0 && view.CursorRow < len(view.Lines) {
		cursorRow = cursorScreenRow(view)
		moveUp := writtenRows - 1 - cursorRow
		if moveUp > 0 {
			write(fmt.Sprintf("\x1B[%dA", moveUp))
		}
		write("\r")
		if view.CursorColumn > 0 {
			write(fmt.Sprintf("\x1B[%dC", view.CursorColumn))
		}
	}

	s.rendered = currentRows
	s.cursorRow = cursorRow
	return err
}

func viewRows(view backend.View) int {
	if view.Width <= 0 {
		return len(view.Lines)
	}

	rows := 0
	for _, line := range view.Lines {
		width := strutil.TextWidth(color.ClearTag(line))
		rows += 1 + (width-1)/view.Width
	}
	return rows
}

func cursorScreenRow(view backend.View) int {
	if view.Width <= 0 {
		return view.CursorRow
	}

	row := 0
	for _, line := range view.Lines[:view.CursorRow] {
		width := strutil.TextWidth(color.ClearTag(line))
		row += 1 + (width-1)/view.Width
	}
	return row + view.CursorColumn/view.Width
}

// ReadEvent reads and normalizes one terminal event.
//
// Reads are synchronous and unbuffered on purpose: it consumes exactly the
// bytes of one event, and never starts a background reader or reads ahead.
// A key typed after the component returns belongs to the program (its own
// input loop), not to cliui; a worker goroutine or bufio prefetch would
// swallow it. To keep ctx cancellation working without a blocked Read, it
// waits for input readiness in short slices and only calls Read when a byte is
// ready.
func (s *Session) ReadEvent(ctx context.Context) (backend.Event, error) {
	for {
		if err := ctx.Err(); err != nil {
			return backend.Event{}, err
		}
		if ev, ok := s.detectResizeFromSize(); ok {
			return ev, nil
		}
		if s.waitInput(waitSlice) {
			break
		}
	}
	return s.readEvent()
}

// waitInput reports whether a byte can be read within timeout.
func (s *Session) waitInput(timeout time.Duration) bool {
	switch {
	case s.wait != nil:
		return s.wait(timeout)
	case s.inFile != nil:
		return termwait.Wait(int(s.inFile.Fd()), timeout)
	default:
		return true
	}
}

// readByte reads exactly one byte, unbuffered.
func (s *Session) readByte() (byte, error) {
	var buf [1]byte
	for {
		n, err := s.in.Read(buf[:])
		if n == 1 {
			return buf[0], nil
		}
		if err != nil {
			return 0, err
		}
	}
}

// readFollowByte reads the next byte of an escape sequence, waiting up to
// escWait for it; ok is false when none arrives (or the stream ended).
func (s *Session) readFollowByte() (b byte, ok bool) {
	if !s.waitInput(escWait) {
		return 0, false
	}
	b, err := s.readByte()
	return b, err == nil
}

// readEvent reads and normalizes one terminal event; the first byte is ready.
func (s *Session) readEvent() (backend.Event, error) {
	b, err := s.readByte()
	if err != nil {
		return backend.Event{}, err
	}

	switch b {
	case 9:
		return backend.Event{Type: backend.EventKey, Key: backend.KeyTab}, nil
	case 1:
		return backend.Event{Type: backend.EventKey, Key: backend.KeyCtrlA}, nil
	case 3:
		return backend.Event{Type: backend.EventInterrupt, Key: backend.KeyCtrlC}, nil
	case 4:
		// Ctrl-D: end of input / EOF
		return backend.Event{Type: backend.EventInterrupt}, nil
	case 5:
		return backend.Event{Type: backend.EventKey, Key: backend.KeyCtrlE}, nil
	case 11:
		return backend.Event{Type: backend.EventKey, Key: backend.KeyCtrlK}, nil
	case 10, 13:
		return backend.Event{Type: backend.EventKey, Key: backend.KeyEnter}, nil
	case 21:
		return backend.Event{Type: backend.EventKey, Key: backend.KeyCtrlU}, nil
	case 23:
		return backend.Event{Type: backend.EventKey, Key: backend.KeyCtrlW}, nil
	case 27:
		return s.readEscapeEvent(), nil
	case 32:
		return backend.Event{Type: backend.EventKey, Key: backend.KeySpace}, nil
	case 127, 8:
		return backend.Event{Type: backend.EventKey, Key: backend.KeyBackspace}, nil
	default:
		if b < 32 {
			// other control bytes (Ctrl-B, Ctrl-F, ...) must not be turned
			// into literal text; emit an empty event for the caller to ignore.
			return backend.Event{Type: backend.EventKey}, nil
		}

		r, err := s.readRune(b)
		if err != nil {
			return backend.Event{}, err
		}

		text := strings.TrimSpace(string(r))
		key := backend.KeyUnknown
		switch strings.ToLower(text) {
		case "y":
			key = backend.KeyY
		case "n":
			key = backend.KeyN
		}

		return backend.Event{Type: backend.EventKey, Key: key, Text: text}, nil
	}
}

// readRune completes a UTF-8 rune whose first byte is already read, taking
// exactly its remaining bytes.
func (s *Session) readRune(first byte) (rune, error) {
	size := 1
	switch {
	case first&0xE0 == 0xC0:
		size = 2
	case first&0xF0 == 0xE0:
		size = 3
	case first&0xF8 == 0xF0:
		size = 4
	}

	buf := make([]byte, size)
	buf[0] = first
	for i := 1; i < size; i++ {
		b, err := s.readByte()
		if err != nil {
			return utf8.RuneError, nil
		}
		buf[i] = b
	}

	r, _ := utf8.DecodeRune(buf)
	return r, nil
}

func (s *Session) detectResizeFromSize() (backend.Event, bool) {
	width, height := s.Size()
	return s.detectResize(width, height)
}

func (s *Session) detectResize(width, height int) (backend.Event, bool) {
	if width <= 0 || height <= 0 {
		return backend.Event{}, false
	}
	if s.lastW == 0 || s.lastH == 0 {
		s.lastW = width
		s.lastH = height
		return backend.Event{}, false
	}
	if width == s.lastW && height == s.lastH {
		return backend.Event{}, false
	}

	s.lastW = width
	s.lastH = height
	return backend.Event{Type: backend.EventResize, Width: width, Height: height}, true
}

var escKey = backend.Event{Type: backend.EventInterrupt, Key: backend.KeyEsc}

// ignoredKey is an event callers skip (an unknown or incomplete sequence).
var ignoredKey = backend.Event{Type: backend.EventKey}

// readEscapeEvent decodes what follows an ESC byte. A lone Esc is told apart
// from a sequence by waiting escWait for the next byte, so sequence bytes that
// arrive in separate reads (ConPTY, ssh) are not taken for Esc.
func (s *Session) readEscapeEvent() backend.Event {
	prefix, ok := s.readFollowByte()
	if !ok {
		return escKey
	}

	switch prefix {
	case '[':
		return s.readCSIEvent()
	case 'O':
		return s.readSS3Event()
	default:
		// Alt+key or an unknown escape: never an Esc.
		return ignoredKey
	}
}

var csiKeys = map[byte]backend.Key{
	'A': backend.KeyUp, 'B': backend.KeyDown, 'C': backend.KeyRight, 'D': backend.KeyLeft,
	'H': backend.KeyHome, 'F': backend.KeyEnd, 'Z': backend.KeyShiftTab,
}

var csiTildeKeys = map[string]backend.Key{
	"1": backend.KeyHome, "7": backend.KeyHome,
	"4": backend.KeyEnd, "8": backend.KeyEnd,
	"5": backend.KeyPageUp, "6": backend.KeyPageDown, "3": backend.KeyDelete,
}

// readCSIEvent reads the rest of a CSI sequence up to its final byte (0x40-0x7E).
func (s *Session) readCSIEvent() backend.Event {
	var params []byte
	for len(params) < maxSeqLen {
		b, ok := s.readFollowByte()
		if !ok {
			return ignoredKey
		}
		if b < 0x40 || b > 0x7E {
			params = append(params, b)
			continue
		}

		p := string(params)
		if b == '~' {
			if key, ok := csiTildeKeys[p]; ok {
				return backend.Event{Type: backend.EventKey, Key: key}
			}
			return ignoredKey
		}
		// plain or modified ("1;5A") cursor keys
		if p == "" || strings.HasPrefix(p, "1;") {
			if key, ok := csiKeys[b]; ok {
				return backend.Event{Type: backend.EventKey, Key: key}
			}
		}
		return ignoredKey
	}
	return ignoredKey
}

func (s *Session) readSS3Event() backend.Event {
	b, ok := s.readFollowByte()
	if !ok {
		return ignoredKey
	}

	if key, ok := csiKeys[b]; ok && b != 'Z' {
		return backend.Event{Type: backend.EventKey, Key: key}
	}
	return ignoredKey
}

// Size returns the current terminal size.
func (s *Session) Size() (width, height int) {
	for _, f := range []*os.File{s.outFile, s.inFile} {
		if f == nil {
			continue
		}
		if w, h, err := term.GetSize(int(f.Fd())); err == nil && w > 0 && h > 0 {
			return w, h
		}
	}
	return 0, 0
}

// Close restores terminal state and ends the rendered block.
func (s *Session) Close() error {
	if s.rendered > 0 {
		fmt.Fprint(s.out, "\r")
		if remaining := s.rendered - 1 - s.cursorRow; remaining > 0 {
			fmt.Fprintf(s.out, "\x1B[%dB", remaining)
		}
		fmt.Fprintln(s.out)
	}
	if s.hidden {
		fmt.Fprint(s.out, "\x1B[?25h")
		s.hidden = false
	}

	if s.state != nil {
		return term.Restore(int(s.inFile.Fd()), s.state)
	}
	return nil
}
