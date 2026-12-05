// Package state persists the Tailgate daemon document as a single JSON file.
// Writes are atomic so a crash never leaves a half-written state.json.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/343max/tailgate/internal/model"
)

// Store owns one state directory. It keeps no in-memory copy; every operation
// reads from disk, so several processes can share a directory safely enough
// for the daemon's single-writer workload.
type Store struct {
	dir  string
	path string
	mu   sync.Mutex
}

// DefaultDir returns the application-support directory of the macOS app.
func DefaultDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("state: locate home directory: %w", err)
	}
	return filepath.Join(home, "Library", "Application Support", "de.343max.tailgate"), nil
}

// Open prepares dir (creating it with mode 0700) and returns a store for
// state.json inside it.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("state: create directory %s: %w", dir, err)
	}
	return &Store{dir: dir, path: filepath.Join(dir, "state.json")}, nil
}

// OpenDefault opens the default application-support directory.
func OpenDefault() (*Store, error) {
	dir, err := DefaultDir()
	if err != nil {
		return nil, err
	}
	return Open(dir)
}

// Path returns the full path of state.json.
func (s *Store) Path() string { return s.path }

// Load reads the document. A missing file is an empty state. A corrupt or
// invalid file is moved aside to state.json.corrupt-<unixnano> and a fresh
// state is returned together with a warning for the daemon to surface.
func (s *Store) Load() (*model.State, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked()
}

func (s *Store) loadLocked() (*model.State, []string, error) {
	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return model.NewState(), nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("state: read %s: %w", s.path, err)
	}

	var st model.State
	if err := json.Unmarshal(data, &st); err != nil {
		return s.quarantineLocked(fmt.Sprintf("state file is not valid JSON: %v", err))
	}
	if err := st.Validate(); err != nil {
		return s.quarantineLocked(fmt.Sprintf("state file failed validation: %v", err))
	}
	return &st, nil, nil
}

// quarantineLocked moves the bad file aside and returns a fresh state. It
// deliberately returns no error for the corruption itself; failing to move the
// file aside is an error because a later Save would otherwise destroy it.
func (s *Store) quarantineLocked(reason string) (*model.State, []string, error) {
	dest := fmt.Sprintf("%s.corrupt-%d", s.path, time.Now().UnixNano())
	if err := os.Rename(s.path, dest); err != nil {
		return nil, nil, fmt.Errorf("state: %s; moving it aside failed: %w", reason, err)
	}
	warning := fmt.Sprintf("state: %s; moved aside to %s; starting with fresh state", reason, dest)
	return model.NewState(), []string{warning}, nil
}

// Save validates st and atomically replaces state.json. An invalid document
// is rejected without touching the file on disk.
func (s *Store) Save(st *model.State) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked(st)
}

func (s *Store) saveLocked(st *model.State) error {
	if err := st.Validate(); err != nil {
		return fmt.Errorf("state: refusing to save invalid state: %w", err)
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("state: create directory %s: %w", s.dir, err)
	}

	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("state: encode: %w", err)
	}
	data = append(data, '\n')

	// Write next to the target so the final rename stays on one filesystem.
	tmp := filepath.Join(s.dir, fmt.Sprintf("state.json.tmp-%d", os.Getpid()))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("state: create temp file: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			os.Remove(tmp)
		}
	}()

	// An existing temp file keeps its old permissions under O_TRUNC, so set
	// them explicitly.
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return fmt.Errorf("state: chmod temp file: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return fmt.Errorf("state: write temp file: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("state: sync temp file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("state: close temp file: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("state: replace %s: %w", s.path, err)
	}
	committed = true
	return nil
}

// Mutate applies fn to the loaded state and saves the result. A corrupt file
// is quarantined and fn sees a fresh state; corruption does not fail Mutate.
func (s *Store) Mutate(fn func(*model.State) error) (*model.State, error) {
	if fn == nil {
		return nil, errors.New("state: nil mutate function")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	st, _, err := s.loadLocked()
	if err != nil {
		return nil, err
	}
	if err := fn(st); err != nil {
		return nil, err
	}
	if err := s.saveLocked(st); err != nil {
		return nil, err
	}
	return st, nil
}
