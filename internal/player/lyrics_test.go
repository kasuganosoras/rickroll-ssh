package player

import (
	"strings"
	"testing"
	"time"
)

func TestEmbeddedLyrics(t *testing.T) {
	l, err := LoadLyrics()
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Lines) != 71 {
		t.Fatalf("lines = %d, want 71", len(l.Lines))
	}
	first := l.Lines[0]
	if first.At != 19730*time.Millisecond || first.Text != "We're no strangers to love" {
		t.Fatalf("first = %+v", first)
	}
	last := l.Lines[len(l.Lines)-1]
	if last.At != 213360*time.Millisecond || last.Text != "" {
		t.Fatalf("last = %+v", last)
	}
}

func TestLyricsAt(t *testing.T) {
	l, err := LoadLyrics()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		at            time.Duration
		current, next string
	}{
		{0, "", ""},
		{19729 * time.Millisecond, "", ""},
		{19730 * time.Millisecond, "We're no strangers to love", "You know the rules and so do I"},
		{25 * time.Second, "You know the rules and so do I", "A full commitment's what I'm thinkin' of"},
		{35900 * time.Millisecond, "", ""},
		{43 * time.Second, "Gotta make you understand", "Never gonna give you up"},
		{44080 * time.Millisecond, "Never gonna give you up", "Never gonna let you down"},
		{209250 * time.Millisecond, "Never gonna tell a lie and hurt you", ""},
		{213360 * time.Millisecond, "", ""},
	}
	for _, tc := range cases {
		current, next := l.At(tc.at)
		if current != tc.current || next != tc.next {
			t.Errorf("At(%v) = (%q,%q), want (%q,%q)", tc.at, current, next, tc.current, tc.next)
		}
	}
}

func TestParseLyricsErrorsAndMetadata(t *testing.T) {
	l, err := ParseLyrics(strings.NewReader("[ar:Rick Astley]\n[00:01.5]Hello\n[00:02]World\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Lines) != 2 {
		t.Fatalf("lines = %d", len(l.Lines))
	}
	if l.Lines[0].At != 1500*time.Millisecond || l.Lines[1].At != 2*time.Second {
		t.Fatalf("unexpected times: %+v", l.Lines)
	}
	if _, err := ParseLyrics(strings.NewReader("[00:99.00]bad")); err == nil {
		t.Fatal("expected invalid timestamp error")
	}
	if _, err := ParseLyrics(strings.NewReader("no timestamps")); err == nil {
		t.Fatal("expected empty lyrics error")
	}
}

func TestFitText(t *testing.T) {
	if got := fitText("hello", 10); got != "hello" {
		t.Fatalf("fitText short = %q", got)
	}
	if got := fitText("hello world", 6); got != "hello…" {
		t.Fatalf("fitText long = %q", got)
	}
	if got := fitText("hello", 1); got != "…" {
		t.Fatalf("fitText one = %q", got)
	}
	if got := fitText("hello", 0); got != "" {
		t.Fatalf("fitText zero = %q", got)
	}
}
