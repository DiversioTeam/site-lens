//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd && !dragonfly

package schedule

import (
	"errors"
	"os"
)

func lockDirectory(_ *os.File) error {
	return errors.New("exclusive local schedule locking unavailable on this platform")
}
