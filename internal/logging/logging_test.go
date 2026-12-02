package logging

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRotatesOnSchedule(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rickroll.log")
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	w, err := newRotatingWriter(path, time.Hour, 5, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	if _, err := w.Write([]byte("first\n")); err != nil {
		t.Fatal(err)
	}
	now = now.Add(61 * time.Minute)
	if _, err := w.Write([]byte("second\n")); err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("got %d files, want 2: %v", len(entries), entries)
	}
	assertFile(t, path, "second")
	assertNotContains(t, path, "first")

	var rotated string
	for _, entry := range entries {
		if entry.Name() != "rickroll.log" {
			rotated = filepath.Join(dir, entry.Name())
		}
	}
	if rotated == "" {
		t.Fatal("no rotated file found")
	}
	assertFile(t, rotated, "first")
}

func TestRotationKeepsNewestFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	w, err := newRotatingWriter(path, time.Minute, 2, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	for i := 0; i < 5; i++ {
		if _, err := w.Write([]byte{byte('a' + i)}); err != nil {
			t.Fatal(err)
		}
		now = now.Add(2 * time.Minute)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Current file plus two retained rotations.
	if len(entries) != 3 {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("got %d files, want 3: %v", len(entries), names)
	}
}

func TestNoRotationWhenDisabled(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	w, err := newRotatingWriter(path, 0, 0, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	if _, err := w.Write([]byte("a")); err != nil {
		t.Fatal(err)
	}
	now = now.Add(30 * 24 * time.Hour)
	if _, err := w.Write([]byte("b")); err != nil {
		t.Fatal(err)
	}
	assertFile(t, path, "ab")
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("got %d files, want 1", len(entries))
	}
}

func TestNewWritesToFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "app.log")
	logger, closer, err := New(Options{Path: path, Level: slog.LevelInfo})
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("hello", "answer", 42)
	if closer != nil {
		if err := closer.Close(); err != nil {
			t.Fatal(err)
		}
	}
	assertFile(t, path, "hello", "answer=42")
}

func TestNewRequiresAnOutput(t *testing.T) {
	if _, _, err := New(Options{}); err == nil {
		t.Fatal("expected an error when stderr and file are both disabled")
	}
}

func assertFile(t *testing.T, path string, wants ...string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Fatalf("%s does not contain %q: %q", path, want, text)
		}
	}
}

func assertNotContains(t *testing.T, path, unwanted string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), unwanted) {
		t.Fatalf("%s unexpectedly contains %q: %q", path, unwanted, data)
	}
}

var _ io.Closer = (*rotatingWriter)(nil)
