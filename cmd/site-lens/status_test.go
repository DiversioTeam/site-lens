package main

import (
	"strings"
	"testing"
)

func TestInvalidStatus(t *testing.T) {
	for _, status := range []string{"brokn", "999", "099", "600", "2xy"} {
		err := run([]string{"--db", t.TempDir() + "/test.db", "query", "--run", "1", "--status", status})
		if err == nil || !strings.Contains(err.Error(), "--status") {
			t.Error(status, err)
		}
	}
}
