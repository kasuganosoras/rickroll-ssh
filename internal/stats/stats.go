// Package stats persists successful Rickroll visitor connections as JSON Lines.
package stats

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Visit is one successful, authenticated connection that triggered at least
// one Rickroll playback. Duration covers the whole SSH connection, not only
// the video.
type Visit struct {
	IP         string    `json:"ip"`
	User       string    `json:"user,omitempty"`
	Started    time.Time `json:"started"`
	Ended      time.Time `json:"ended"`
	DurationMS int64     `json:"duration_ms"`
	Playbacks  int       `json:"playbacks"`
}

// Store appends visits to a JSONL file. A Store with an empty path is disabled.
type Store struct {
	path string
	mu   sync.Mutex
}

// New creates a store and makes sure its parent directory exists.
func New(path string) (*Store, error) {
	if path == "" {
		return &Store{}, nil
	}
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create stats directory: %w", err)
		}
	}
	return &Store{path: path}, nil
}

// Enabled reports whether records will be written.
func (s *Store) Enabled() bool {
	return s != nil && s.path != ""
}

// Record appends one visit. The parent directory and file are created on
// demand; one writer at a time keeps JSONL lines intact under concurrency.
func (s *Store) Record(v Visit) error {
	if !s.Enabled() {
		return nil
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open stats file: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("write stats file: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("sync stats file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close stats file: %w", err)
	}
	return nil
}

// Read loads all readable records. A missing file is an empty history.
// Malformed lines are skipped so a partially written record cannot break the
// viewer.
func Read(path string) ([]Visit, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	var visits []Visit
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var v Visit
		if err := json.Unmarshal(line, &v); err != nil {
			continue
		}
		if v.IP == "" || v.Playbacks <= 0 {
			continue
		}
		visits = append(visits, v)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return visits, nil
}

// Duration returns the stored connection duration.
func (v Visit) Duration() time.Duration {
	return time.Duration(v.DurationMS) * time.Millisecond
}
