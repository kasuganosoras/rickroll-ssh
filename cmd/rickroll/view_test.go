package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/akkariin/rickroll/internal/stats"
)

func TestPrintVisitsShowsAccounts(t *testing.T) {
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	visits := []stats.Visit{
		{IP: "10.0.0.1", User: "alice", Started: base, Ended: base.Add(2 * time.Second), Playbacks: 1},
		{IP: "10.0.0.2", User: "deploy", Started: base.Add(time.Second), Ended: base.Add(4 * time.Second), Playbacks: 3},
	}

	var out bytes.Buffer
	printVisits(&out, "visitors.jsonl", visits, 0)
	text := out.String()

	for _, want := range []string{
		"Unique accounts: 2",
		"alice",
		"deploy",
		"By IP",
		"Total playbacks: 4",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output is missing %q:\n%s", want, text)
		}
	}
}
