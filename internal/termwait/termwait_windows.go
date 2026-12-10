//go:build windows

package termwait

import (
	"encoding/binary"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// procPeekConsoleInput looks at the console input queue without taking events
// off it (golang.org/x/sys/windows has no wrapper for it, nor for the event count).
var (
	kernel32                     = windows.NewLazySystemDLL("kernel32.dll")
	procPeekConsoleInput         = kernel32.NewProc("PeekConsoleInputW")
	procGetNumberOfConsoleEvents = kernel32.NewProc("GetNumberOfConsoleInputEvents")
	procPeekNamedPipe            = kernel32.NewProc("PeekNamedPipe")
)

const (
	// keyEventType is INPUT_RECORD.EventType of a KEY_EVENT_RECORD.
	keyEventType = 0x0001
	// inputRecordSize is sizeof(INPUT_RECORD): a WORD event type, padding and a
	// 16-byte union.
	inputRecordSize = 20
	// peekRecords is how many queued events one look checks.
	peekRecords = 64
	// pollStep is how long the wait sleeps between looks while the queue holds
	// only events that never become a byte (the handle stays signalled).
	pollStep = 2 * time.Millisecond
)

// Wait reports whether the console input has a byte ready within timeout,
// without reading it. The console input handle is signalled while any event is
// queued, including focus, mouse, buffer-size events and the key-up of a key
// already read; none of those becomes a byte, and a Read after such a signal
// would block forever. So only a key-down that is not a bare modifier counts.
// A handle that is not a console is checked as a pipe (redirected stdin): its
// unread bytes are polled, because an anonymous pipe is not a waitable object
// and a wait on it would never report input. A handle that is neither (a file)
// reports ready at once, so the caller's Read behaves as a plain blocking read.
func Wait(fd int, timeout time.Duration) bool {
	handle := windows.Handle(fd)
	deadline := time.Now().Add(timeout)
	for {
		ready, ok := consoleKeyQueued(handle)
		if !ok {
			return pipeWait(handle, deadline)
		}
		if ready {
			return true
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return false
		}
		var queued uint32
		if r, _, _ := procGetNumberOfConsoleEvents.Call(uintptr(handle), uintptr(unsafe.Pointer(&queued))); r != 0 && queued > 0 {
			// Only non-byte events are queued: the handle stays signalled, so
			// sleep instead of waiting on it.
			time.Sleep(min(pollStep, remaining))
			continue
		}
		event, err := windows.WaitForSingleObject(handle, uint32(remaining.Milliseconds()))
		if err != nil || event != windows.WAIT_OBJECT_0 {
			return false
		}
	}
}

// consoleKeyQueued reports whether the console input queue holds a key-down
// that becomes input; ok is false when the queue cannot be inspected.
func consoleKeyQueued(handle windows.Handle) (ready, ok bool) {
	var records [peekRecords * inputRecordSize]byte
	var read uint32
	r, _, _ := procPeekConsoleInput.Call(uintptr(handle), uintptr(unsafe.Pointer(&records[0])),
		peekRecords, uintptr(unsafe.Pointer(&read)))
	if r == 0 {
		return false, false
	}
	for i := 0; i < int(read); i++ {
		if keyDownIsInput(records[i*inputRecordSize : (i+1)*inputRecordSize]) {
			return true, true
		}
	}
	return false, true
}

// keyDownIsInput reports whether one INPUT_RECORD is a key-down that the
// console turns into input: a KEY_EVENT with bKeyDown set whose key is not a
// bare modifier (Shift, Ctrl, Alt, Caps Lock, Win). The KEY_EVENT_RECORD starts
// at offset 4: bKeyDown (BOOL), wRepeatCount, wVirtualKeyCode, ...
func keyDownIsInput(record []byte) bool {
	if binary.LittleEndian.Uint16(record[0:2]) != keyEventType {
		return false
	}
	if binary.LittleEndian.Uint32(record[4:8]) == 0 {
		return false
	}
	switch binary.LittleEndian.Uint16(record[10:12]) {
	case 0x10, 0x11, 0x12, 0x14, 0x5b, 0x5c, 0xa0, 0xa1, 0xa2, 0xa3, 0xa4, 0xa5:
		return false
	}
	return true
}

// pipeWait polls a pipe until it holds an unread byte or deadline passes. A
// handle PeekNamedPipe cannot inspect (a file, the NUL device) is reported
// ready: reading it never waits for a person, and a closed pipe is ready too,
// so the caller's Read returns its EOF instead of the wait spinning forever.
func pipeWait(handle windows.Handle, deadline time.Time) bool {
	for {
		var avail uint32
		r, _, _ := procPeekNamedPipe.Call(uintptr(handle), 0, 0, 0, uintptr(unsafe.Pointer(&avail)), 0)
		if r == 0 || avail > 0 {
			return true
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return false
		}
		time.Sleep(min(pollStep, remaining))
	}
}
