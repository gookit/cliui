//go:build windows

package termwait

import (
	"encoding/binary"
	"os"
	"testing"
	"time"

	"github.com/gookit/goutil/x/assert"
)

// keyRecord builds one INPUT_RECORD of a key event (see keyDownIsInput).
func keyRecord(eventType uint16, down bool, vk uint16) []byte {
	record := make([]byte, inputRecordSize)
	binary.LittleEndian.PutUint16(record[0:2], eventType)
	if down {
		binary.LittleEndian.PutUint32(record[4:8], 1)
	}
	binary.LittleEndian.PutUint16(record[10:12], vk)
	return record
}

// Only a key-down that becomes input counts as ready; key-up, bare modifiers
// and non-key events leave the handle signalled but must not unblock a Read.
func TestKeyDownIsInput(t *testing.T) {
	t.Run("key-down of a character", func(t *testing.T) {
		assert.True(t, keyDownIsInput(keyRecord(keyEventType, true, 0x41)))
	})
	t.Run("key-up of enter", func(t *testing.T) {
		assert.False(t, keyDownIsInput(keyRecord(keyEventType, false, 0x0d)))
	})
	t.Run("bare modifier", func(t *testing.T) {
		assert.False(t, keyDownIsInput(keyRecord(keyEventType, true, 0x10)))
	})
	t.Run("focus event", func(t *testing.T) {
		assert.False(t, keyDownIsInput(keyRecord(0x0010, true, 0x41)))
	})
}

// TestWaitOnPipe pins the redirected-stdin case: an anonymous pipe is no
// console and no waitable object, so Wait must poll it rather than hang.
func TestWaitOnPipe(t *testing.T) {
	t.Run("empty pipe times out", func(t *testing.T) {
		r, w, err := os.Pipe()
		assert.Require(t, assert.NoErr(t, err))
		defer r.Close()
		defer w.Close()
		start := time.Now()
		assert.False(t, Wait(int(r.Fd()), 60*time.Millisecond))
		assert.True(t, time.Since(start) < 2*time.Second, "Wait must return at its timeout")
	})
	t.Run("written byte is ready", func(t *testing.T) {
		r, w, err := os.Pipe()
		assert.Require(t, assert.NoErr(t, err))
		defer r.Close()
		defer w.Close()
		_, err = w.Write([]byte("x"))
		assert.Require(t, assert.NoErr(t, err))
		assert.True(t, Wait(int(r.Fd()), time.Second))
	})
	t.Run("closed writer is ready", func(t *testing.T) {
		r, w, err := os.Pipe()
		assert.Require(t, assert.NoErr(t, err))
		defer r.Close()
		assert.NoErr(t, w.Close())
		assert.True(t, Wait(int(r.Fd()), time.Second), "EOF must reach the caller's Read")
	})
}
