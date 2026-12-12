//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package schedule

import (
	"errors"
	"os"
	"syscall"
)

// The open directory descriptor owns the lock. The OS releases it on close
// or process exit, including an ungraceful exit. No stale PID files to reap.
func lockDirectory(f *os.File) error {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return ErrLocked
		}
		return err
	}
	return nil
}
