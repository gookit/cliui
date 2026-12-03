// Package readline provides a minimal raw-terminal event backend for interact/ui.
package readline

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/gookit/cliui/interact/backend"
	"github.com/gookit/cliui/interact/backend/plain"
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

	return &Session{
		inFile: file,
		in:     bufio.NewReader(file),
		out:    out,
		state:  state,
	}, nil
}

// Session is a raw-terminal session.
type Session struct {
	inFile    *os.File
	in        *bufio.Reader
	out       io.Writer
	state     *term.State
	rendered  int
	cursorRow int // screen row relative to the start of the rendered block
	hidden    bool
	lastW     int
	lastH     int

	// async read worker. One worker owns s.in, so a cancelled ReadEvent never
	// starts a second reader on the same terminal.
	workerOnce sync.Once
	results    chan readResult
}

// readResult is one normalized event (or error) from the read worker.
type readResult struct {
	ev  backend.Event
	err error
}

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
// Reading is done by a single background worker, so ctx cancellation returns
// promptly and does not leave a second reader competing for the terminal.
func (s *Session) ReadEvent(ctx context.Context) (backend.Event, error) {
	s.startWorker()

	select {
	case r := <-s.results:
		return r.ev, r.err
	case <-ctx.Done():
		return backend.Event{}, ctx.Err()
	}
}

// startWorker starts the single reader goroutine for this session.
func (s *Session) startWorker() {
	s.workerOnce.Do(func() {
		s.results = make(chan readResult, 1)
		go func() {
			for {
				ev, err := s.readEvent()
				s.results <- readResult{ev: ev, err: err}
			}
		}()
	})
}

// readEvent reads and normalizes one terminal event synchronously.
func (s *Session) readEvent() (backend.Event, error) {
	if ev, ok := s.detectResizeFromSize(); ok {
		return ev, nil
	}

	b, err := s.in.ReadByte()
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
	case 13:
		return backend.Event{Type: backend.EventKey, Key: backend.KeyEnter}, nil
	case 21:
		return backend.Event{Type: backend.EventKey, Key: backend.KeyCtrlU}, nil
	case 23:
		return backend.Event{Type: backend.EventKey, Key: backend.KeyCtrlW}, nil
	case 27:
		return s.readEscapeEvent()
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

		if err := s.in.UnreadByte(); err != nil {
			return backend.Event{}, err
		}

		r, _, err := s.in.ReadRune()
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

func (s *Session) readEscapeEvent() (backend.Event, error) {
	if s.in.Buffered() == 0 {
		return backend.Event{Type: backend.EventInterrupt, Key: backend.KeyEsc}, nil
	}

	prefix, err := s.in.ReadByte()
	if err != nil {
		return backend.Event{Type: backend.EventInterrupt, Key: backend.KeyEsc}, nil
	}

	switch prefix {
	case '[':
		return s.readCSIEvent()
	case 'O':
		return s.readSS3Event()
	default:
		return backend.Event{Type: backend.EventInterrupt, Key: backend.KeyEsc}, nil
	}
}

func (s *Session) readCSIEvent() (backend.Event, error) {
	if s.in.Buffered() == 0 {
		return backend.Event{Type: backend.EventInterrupt, Key: backend.KeyEsc}, nil
	}

	b, err := s.in.ReadByte()
	if err != nil {
		return backend.Event{Type: backend.EventInterrupt, Key: backend.KeyEsc}, nil
	}

	switch b {
	case 'A':
		return backend.Event{Type: backend.EventKey, Key: backend.KeyUp}, nil
	case 'B':
		return backend.Event{Type: backend.EventKey, Key: backend.KeyDown}, nil
	case 'C':
		return backend.Event{Type: backend.EventKey, Key: backend.KeyRight}, nil
	case 'D':
		return backend.Event{Type: backend.EventKey, Key: backend.KeyLeft}, nil
	case 'H':
		return backend.Event{Type: backend.EventKey, Key: backend.KeyHome}, nil
	case 'F':
		return backend.Event{Type: backend.EventKey, Key: backend.KeyEnd}, nil
	case 'Z':
		return backend.Event{Type: backend.EventKey, Key: backend.KeyShiftTab}, nil
	}

	seq := []byte{b}
	for s.in.Buffered() > 0 {
		next, err := s.in.ReadByte()
		if err != nil {
			return backend.Event{Type: backend.EventInterrupt, Key: backend.KeyEsc}, nil
		}
		seq = append(seq, next)
		if next == '~' {
			break
		}
	}

	switch string(seq) {
	case "1~", "7~":
		return backend.Event{Type: backend.EventKey, Key: backend.KeyHome}, nil
	case "4~", "8~":
		return backend.Event{Type: backend.EventKey, Key: backend.KeyEnd}, nil
	case "5~":
		return backend.Event{Type: backend.EventKey, Key: backend.KeyPageUp}, nil
	case "6~":
		return backend.Event{Type: backend.EventKey, Key: backend.KeyPageDown}, nil
	case "3~":
		return backend.Event{Type: backend.EventKey, Key: backend.KeyDelete}, nil
	default:
		return backend.Event{Type: backend.EventInterrupt, Key: backend.KeyEsc}, nil
	}
}

func (s *Session) readSS3Event() (backend.Event, error) {
	if s.in.Buffered() == 0 {
		return backend.Event{Type: backend.EventInterrupt, Key: backend.KeyEsc}, nil
	}

	b, err := s.in.ReadByte()
	if err != nil {
		return backend.Event{Type: backend.EventInterrupt, Key: backend.KeyEsc}, nil
	}

	switch b {
	case 'H':
		return backend.Event{Type: backend.EventKey, Key: backend.KeyHome}, nil
	case 'F':
		return backend.Event{Type: backend.EventKey, Key: backend.KeyEnd}, nil
	default:
		return backend.Event{Type: backend.EventInterrupt, Key: backend.KeyEsc}, nil
	}
}

// Size returns the current terminal size.
func (s *Session) Size() (width, height int) {
	if s.inFile == nil {
		return 0, 0
	}

	w, h, err := term.GetSize(int(s.inFile.Fd()))
	if err != nil {
		return 0, 0
	}
	return w, h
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
