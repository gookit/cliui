//go:build linux || darwin

package readline

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gookit/cliui/interact/backend"
	"github.com/gookit/goutil/x/assert"
)

func newPipeSession(t *testing.T) (*Session, *os.File, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	assert.Require(t, assert.NoErr(t, err))
	t.Cleanup(func() { r.Close(); w.Close() })
	return &Session{in: r, inFile: r}, r, w
}

// A key typed after a component returns belongs to the program: the session
// must neither read ahead nor leave a reader behind.
func TestSession_SyncReadLeavesRestOfStream(t *testing.T) {
	t.Run("two sessions on one stream lose nothing", func(t *testing.T) {
		is := assert.New(t)
		first, r, w := newPipeSession(t)

		_, err := w.WriteString("a")
		is.NoErr(err)
		ev, err := first.ReadEvent(context.Background())
		is.NoErr(err)
		is.Eq("a", ev.Text)

		_, err = w.WriteString("bcd\r")
		is.NoErr(err)
		second := &Session{in: r, inFile: r}
		var got string
		for i := 0; i < 3; i++ {
			ev, err := second.ReadEvent(context.Background())
			is.NoErr(err)
			got += ev.Text
		}
		is.Eq("bcd", got)
	})

	t.Run("pasted bytes after the answer stay in the stream", func(t *testing.T) {
		is := assert.New(t)
		s, r, w := newPipeSession(t)

		_, err := w.WriteString("\r" + "pasted line\n")
		is.NoErr(err)
		ev, err := s.ReadEvent(context.Background())
		is.NoErr(err)
		is.Eq(backend.KeyEnter, ev.Key)

		rest := make([]byte, len("pasted line\n"))
		_, err = io.ReadFull(r, rest)
		is.NoErr(err)
		is.Eq("pasted line\n", string(rest))
	})

	t.Run("multi-byte rune takes only its own bytes", func(t *testing.T) {
		is := assert.New(t)
		s, r, w := newPipeSession(t)

		_, err := w.WriteString("你x")
		is.NoErr(err)
		ev, err := s.ReadEvent(context.Background())
		is.NoErr(err)
		is.Eq("你", ev.Text)

		rest := make([]byte, 1)
		_, err = io.ReadFull(r, rest)
		is.NoErr(err)
		is.Eq("x", string(rest))
	})
}

func TestSession_ReadEventEscapeAcrossReads(t *testing.T) {
	t.Run("sequence bytes arriving separately decode as an arrow", func(t *testing.T) {
		is := assert.New(t)
		s, _, w := newPipeSession(t)

		go func() {
			for _, b := range []string{"\x1b", "[", "A"} {
				_, _ = w.WriteString(b)
				time.Sleep(10 * time.Millisecond)
			}
		}()
		ev, err := s.ReadEvent(context.Background())
		is.NoErr(err)
		is.Eq(backend.EventKey, ev.Type)
		is.Eq(backend.KeyUp, ev.Key)
	})

	t.Run("lone esc", func(t *testing.T) {
		is := assert.New(t)
		s, _, w := newPipeSession(t)

		_, err := w.WriteString("\x1b")
		is.NoErr(err)
		ev, err := s.ReadEvent(context.Background())
		is.NoErr(err)
		is.Eq(backend.EventInterrupt, ev.Type)
		is.Eq(backend.KeyEsc, ev.Key)
	})

	t.Run("unknown sequence is not esc", func(t *testing.T) {
		is := assert.New(t)
		s, r, w := newPipeSession(t)

		_, err := w.WriteString("\x1b[99q" + "z")
		is.NoErr(err)
		ev, err := s.ReadEvent(context.Background())
		is.NoErr(err)
		is.Eq(backend.EventKey, ev.Type)
		is.Eq(backend.KeyUnknown, ev.Key)

		rest := make([]byte, 1)
		_, err = io.ReadFull(r, rest)
		is.NoErr(err)
		is.Eq("z", string(rest))
	})
}

func TestSession_ReadEventCancelLeavesNoReader(t *testing.T) {
	is := assert.New(t)
	s, r, w := newPipeSession(t)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, err := s.ReadEvent(ctx)
	is.True(errors.Is(err, context.Canceled))
	is.True(time.Since(start) < 500*time.Millisecond)

	// no read is pending: a byte written now is left for the stream owner
	_, err = w.WriteString("k")
	is.NoErr(err)
	time.Sleep(100 * time.Millisecond)
	buf := make([]byte, 1)
	n, err := r.Read(buf)
	is.NoErr(err)
	is.Eq(1, n)
	is.Eq("k", string(buf))
}

func TestSession_InjectedWait(t *testing.T) {
	is := assert.New(t)
	calls := 0
	s := &Session{in: strings.NewReader("\x1b"), wait: func(time.Duration) bool {
		calls++
		return calls == 1 // ready for ESC, nothing after it
	}}
	ev, err := s.ReadEvent(context.Background())
	is.NoErr(err)
	is.Eq(backend.KeyEsc, ev.Key)
}
