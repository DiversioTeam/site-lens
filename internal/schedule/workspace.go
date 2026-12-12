package schedule

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const maxStateBytes = 1 << 20
const maxNotices = 64

type bundle struct {
	Slot   int64  `json:"slot"`
	RunID  int64  `json:"run_id"`
	Digest string `json:"sha256"`
}

type state struct {
	Version  int      `json:"version"`
	PlanHash string   `json:"plan_sha256"`
	Last     int64    `json:"last_slot"`
	Status   string   `json:"status"`
	Reports  []bundle `json:"reports"`
	Notices  []Notice `json:"notices"`
	Checksum string   `json:"checksum,omitempty"`
}

func (s state) digest() string {
	s.Checksum = ""
	raw, _ := json.Marshal(s)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

type workspace struct {
	path string
	root *os.Root
	lock *os.File
}

func (w *workspace) close() {
	if w.lock != nil {
		w.lock.Close()
	}
	if w.root != nil {
		w.root.Close()
	}
}

func openWorkspace(path string, dry bool) (*workspace, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if dry {
			return nil, nil
		}
		if err := os.MkdirAll(path, 0700); err != nil {
			return nil, err
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("schedule workspace must be a private directory, not a symlink")
	}
	w := &workspace{path: path}
	w.root, err = os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	w.lock, err = w.root.Open(".")
	if err == nil {
		err = lockDirectory(w.lock)
	}
	if err != nil {
		w.close()
		return nil, err
	}
	return w, nil
}

func (w *workspace) load(hash string, retain int) (state, error) {
	fresh := state{Version: 1, PlanHash: hash, Last: -1}
	if w == nil {
		return fresh, nil
	}
	info, err := w.root.Lstat("state.json")
	if errors.Is(err, os.ErrNotExist) {
		// Never adopt a directory containing untracked data.
		if _, err := w.lock.ReadDir(1); !errors.Is(err, io.EOF) {
			return state{}, errors.New("unrecognized nonempty schedule directory")
		}
		return fresh, nil
	}
	invalid := errors.New("invalid schedule state or changed plan/database; choose a fresh schedule ID or directory")
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > maxStateBytes {
		return state{}, invalid
	}
	f, err := w.root.Open("state.json")
	if err != nil {
		return state{}, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxStateBytes+1))
	if err != nil || len(raw) > maxStateBytes {
		return state{}, invalid
	}
	var s state
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&s) != nil || dec.Decode(new(any)) != io.EOF || s.Version != 1 || s.PlanHash != hash || s.Last < 0 || len(s.Reports) > retain || len(s.Notices) == 0 || len(s.Notices) > maxNotices || s.Checksum != s.digest() {
		return state{}, invalid
	}
	var prev int64 = -1
	for _, r := range s.Reports {
		if r.Slot <= prev || r.Slot > s.Last || r.RunID < 1 || len(r.Digest) != 64 {
			return state{}, invalid
		}
		prev = r.Slot
	}
	return s, nil
}

// Write and sync the claim before calling the executor. An interrupted
// process leaves a consumed slot, never an automatic duplicate crawl.
func (w *workspace) save(s *state, n Notice) error {
	s.Status = n.Status
	s.Notices = append(s.Notices, n)
	if len(s.Notices) > maxNotices {
		s.Notices = s.Notices[len(s.Notices)-maxNotices:]
	}
	s.Checksum = s.digest()
	name := ".state-" + rand.Text()
	f, err := w.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer w.root.Remove(name)
	err = json.NewEncoder(f).Encode(s)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = w.root.Rename(name, "state.json"); err != nil {
		return err
	}
	return w.lock.Sync()
}

// Retention is restricted to fixed, generated paths, never input paths.
// An extra file, a symlink or an edit preserves the entire old bundle.
var packageFiles = []string{"report.json", "summary.md", "stakeholder.html", "technical.html", "manifest.json"}

func bundleName(slot int64) string { return fmt.Sprintf("slot-%012d", slot) }

func (w *workspace) createBundle(slot int64) (string, error) {
	name := bundleName(slot)
	if err := w.root.Mkdir(name, 0700); err != nil {
		return "", err
	}
	return filepath.Join(w.path, name), nil
}

func (w *workspace) bundleDigest(slot int64) (string, error) {
	name := bundleName(slot)
	info, err := w.root.Lstat(name)
	if err != nil || !info.IsDir() {
		return "", errors.New("missing or replaced schedule report")
	}
	dir, err := w.root.OpenRoot(name)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	d, err := dir.Open(".")
	if err != nil {
		return "", err
	}
	entries, err := d.ReadDir(len(packageFiles) + 1)
	d.Close()
	if err != nil || len(entries) != len(packageFiles) {
		return "", errors.New("unexpected contents in schedule report")
	}
	h := sha256.New()
	for _, path := range packageFiles {
		fi, err := dir.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() {
			return "", errors.New("unexpected file in schedule report")
		}
		f, err := dir.Open(path)
		if err != nil {
			return "", err
		}
		part := sha256.New()
		_, err = io.Copy(part, f)
		f.Close()
		if err != nil {
			return "", err
		}
		h.Write(part.Sum(nil))
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (w *workspace) prune(old bundle) bool {
	hash, err := w.bundleDigest(old.Slot)
	if err != nil || hash != old.Digest {
		return false
	}
	name := bundleName(old.Slot)
	dir, err := w.root.OpenRoot(name)
	if err != nil {
		return false
	}
	defer dir.Close()
	for _, path := range packageFiles {
		if err := dir.Remove(path); err != nil {
			return false
		}
	}
	return w.root.Remove(name) == nil
}
