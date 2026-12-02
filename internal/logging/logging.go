// Package logging builds the server logger and rotates its log file on a
// configurable schedule.
package logging

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Options configures the logger. Path empty disables file logging; Rotate zero
// keeps a single file forever.
type Options struct {
	Path   string
	Rotate time.Duration
	Keep   int
	Stderr bool
	Level  slog.Level
}

// New returns a text logger that writes to the configured outputs. The closer
// is nil when file logging is disabled.
func New(opts Options) (*slog.Logger, io.Closer, error) {
	writers := make([]io.Writer, 0, 2)
	if opts.Stderr {
		writers = append(writers, os.Stderr)
	}
	var closer io.Closer
	if strings.TrimSpace(opts.Path) != "" {
		rw, err := newRotatingWriter(opts.Path, opts.Rotate, opts.Keep, time.Now)
		if err != nil {
			return nil, nil, err
		}
		writers = append(writers, rw)
		closer = rw
	}
	if len(writers) == 0 {
		return nil, nil, errors.New("no log output configured")
	}
	handler := slog.NewTextHandler(io.MultiWriter(writers...), &slog.HandlerOptions{Level: opts.Level})
	return slog.New(handler), closer, nil
}

// rotatingWriter appends to a file and renames it once per rotation interval.
// Every call into it is serialized, so the slog handler and direct writes can
// share it safely.
type rotatingWriter struct {
	mu     sync.Mutex
	path   string
	dir    string
	base   string
	stem   string
	ext    string
	rotate time.Duration
	keep   int
	now    func() time.Time
	file   *os.File
	next   time.Time
}

func newRotatingWriter(path string, rotate time.Duration, keep int, now func() time.Time) (*rotatingWriter, error) {
	if now == nil {
		now = time.Now
	}
	path = filepath.Clean(path)
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create log directory %q: %w", dir, err)
	}
	w := &rotatingWriter{
		path:   path,
		dir:    dir,
		base:   base,
		stem:   stem,
		ext:    ext,
		rotate: rotate,
		keep:   keep,
		now:    now,
	}
	if err := w.openLocked(now()); err != nil {
		return nil, err
	}
	w.pruneLocked()
	return w, nil
}

func (w *rotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		if err := w.openLocked(w.now()); err != nil {
			return 0, err
		}
	}
	if w.rotate > 0 && !w.now().Before(w.next) {
		if err := w.rotateLocked(w.now()); err != nil && w.file == nil {
			return 0, err
		}
	}
	return w.file.Write(p)
}

func (w *rotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

func (w *rotatingWriter) openLocked(now time.Time) error {
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open log file %q: %w", w.path, err)
	}
	w.file = f
	if w.rotate > 0 {
		w.next = now.Add(w.rotate)
	}
	return nil
}

func (w *rotatingWriter) rotateLocked(now time.Time) error {
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	dest := w.uniqueRotatedName(now)
	if err := os.Rename(w.path, dest); err != nil {
		// Keep logging to the original file and try again next interval.
		if reopenErr := w.openLocked(now); reopenErr != nil {
			return fmt.Errorf("rotate %q: %w (reopen: %v)", w.path, err, reopenErr)
		}
		return fmt.Errorf("rotate %q: %w", w.path, err)
	}
	if err := w.openLocked(now); err != nil {
		return err
	}
	w.pruneLocked()
	return nil
}

func (w *rotatingWriter) uniqueRotatedName(now time.Time) string {
	stamp := now.Format("20060102-150405")
	for i := 0; ; i++ {
		name := fmt.Sprintf("%s-%s%s", w.stem, stamp, w.ext)
		if i > 0 {
			name = fmt.Sprintf("%s-%s-%d%s", w.stem, stamp, i, w.ext)
		}
		path := filepath.Join(w.dir, name)
		if _, err := os.Stat(path); err != nil {
			return path
		}
	}
}

// pruneLocked removes the oldest rotated files beyond keep. Rotated names use a
// fixed-width timestamp, so lexical order is chronological.
func (w *rotatingWriter) pruneLocked() {
	if w.keep <= 0 {
		return
	}
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return
	}
	prefix := w.stem + "-"
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == w.base || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, w.ext) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for len(names) > w.keep {
		_ = os.Remove(filepath.Join(w.dir, names[0]))
		names = names[1:]
	}
}
