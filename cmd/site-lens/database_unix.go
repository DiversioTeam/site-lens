//go:build unix

package main

import (
	"fmt"
	"os"
	"syscall"
)

// The database can change size and modification time as reports are saved.
func databaseIdentity(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	stat := st.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino), nil
}
