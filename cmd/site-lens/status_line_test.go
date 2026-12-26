package main

import (
	"bytes"
	"log"
	"testing"
)

func TestStatusLine(t *testing.T) {
	var out bytes.Buffer
	s := &statusLine{out: &out, terminal: true}
	s.show("1 of 9 read")
	s.show("2 of 9 read")
	log.New(s, "", 0).Print("A warning")
	s.clear()
	s.show("3 of 9 read")
	s.stop()
	s.show("never")
	const wipe = "\r\033[2K"
	line := func(text string) string { return wipe + "\033[?7l" + text + "\033[?7h" }
	if want := line("1 of 9 read") + line("2 of 9 read") + wipe + "A warning\n" + line("3 of 9 read") + wipe; out.String() != want {
		t.Errorf("%q", out.String())
	}
	out.Reset()
	s = &statusLine{out: &out}
	s.show("1 of 9 read")
	s.clear()
	s.stop()
	if out.String() != "1 of 9 read\n" {
		t.Errorf("%q", out.String())
	}
}
