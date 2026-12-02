package stats

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecordAndRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "visits.jsonl")
	store, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	if !store.Enabled() {
		t.Fatal("store should be enabled")
	}
	start := time.Date(2026, 12, 2, 19, 0, 0, 0, time.UTC)
	visits := []Visit{
		{IP: "203.0.113.7", User: "root", Started: start, Ended: start.Add(90 * time.Second), DurationMS: 90000, Playbacks: 2},
		{IP: "203.0.113.8", User: "root", Started: start.Add(time.Minute), Ended: start.Add(3 * time.Minute), DurationMS: 120000, Playbacks: 1},
	}
	for _, v := range visits {
		if err := store.Record(v); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("visits = %d", len(got))
	}
	if got[0].IP != visits[0].IP || got[0].Duration() != 90*time.Second || got[0].Playbacks != 2 {
		t.Fatalf("first visit = %+v", got[0])
	}

	// A missing file is an empty history, not an error.
	missing, err := Read(filepath.Join(t.TempDir(), "missing.jsonl"))
	if err != nil || len(missing) != 0 {
		t.Fatalf("missing read = %v, %v", missing, err)
	}
}

func TestReadSkipsMalformedAndIncomplete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "visits.jsonl")
	body := `not json
{"ip":"1.2.3.4","playbacks":0,"duration_ms":10}
{"ip":"5.6.7.8","playbacks":1,"duration_ms":20,"started":"2026-12-02T19:00:00Z","ended":"2026-12-02T19:00:20Z"}
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].IP != "5.6.7.8" {
		t.Fatalf("got %+v", got)
	}
}

func TestDisabledStore(t *testing.T) {
	store, err := New("")
	if err != nil {
		t.Fatal(err)
	}
	if store.Enabled() {
		t.Fatal("empty path should disable stats")
	}
	if err := store.Record(Visit{IP: "1.2.3.4", Playbacks: 1}); err != nil {
		t.Fatal(err)
	}
}
