//go:build linux || darwin

package termwait

import (
	"time"

	"golang.org/x/sys/unix"
)

// Wait reports whether fd has a byte (or EOF/hangup) ready within timeout,
// without reading it (poll(2)). An interrupted poll is retried; any other
// failure reports ready so that the following Read surfaces the real error.
func Wait(fd int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		ms := int(time.Until(deadline) / time.Millisecond)
		if ms < 0 {
			ms = 0
		}
		n, err := unix.Poll(fds, ms)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return true
		}
		return n > 0
	}
}
