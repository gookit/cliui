//go:build !linux && !darwin && !windows

package termwait

import "time"

// Wait cannot ask this platform whether input is ready: it reports ready, so
// callers fall back to a plain blocking read.
func Wait(int, time.Duration) bool { return true }
