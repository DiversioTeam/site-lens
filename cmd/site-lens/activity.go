package main

import (
	"context"
	"io"
	"log"
	"os"
	"sync"

	"github.com/DiversioTeam/site-lens/internal/crawl"
)

// statusLine keeps one line at the bottom of a terminal up to date. A log
// gets plain lines. Everything printed during a crawl must call clear first,
// so that no message starts behind an unfinished line.
type statusLine struct {
	mu       sync.Mutex
	out      io.Writer
	terminal bool
	shown    bool
	stopped  bool
}

var status = &statusLine{stopped: true}

func (s *statusLine) show(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.stopped:
	case s.terminal:
		// Cut a long line at the edge. A wrapped line could not be erased.
		io.WriteString(s.out, "\r\033[2K\033[?7l"+line+"\033[?7h")
		s.shown = true
	default:
		io.WriteString(s.out, line+"\n")
	}
}

func (s *statusLine) erase() {
	if s.shown {
		io.WriteString(s.out, "\r\033[2K")
		s.shown = false
	}
}

func (s *statusLine) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.erase()
}

// stop leaves the terminal to the summary. Later updates are dropped.
func (s *statusLine) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.erase()
	s.stopped = true
}

// Write lets the logger print above the line.
func (s *statusLine) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.erase()
	return s.out.Write(p)
}

func watchCrawl(ctx context.Context) (context.Context, func()) {
	info, err := os.Stderr.Stat()
	line := &statusLine{out: os.Stderr, terminal: err == nil && info.Mode()&os.ModeCharDevice != 0}
	status = line
	before := log.Writer()
	if line.terminal {
		log.SetOutput(line)
	}
	ctx, stop := crawl.WithActivityOutput(ctx, line.show, line.terminal)
	return ctx, func() {
		stop()
		line.stop()
		log.SetOutput(before)
	}
}
