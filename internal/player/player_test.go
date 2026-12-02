package player

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/akkariin/rickroll/internal/video"
)

func tierBySize(t *testing.T, lib *Library, w, h int) *video.Video {
	t.Helper()
	for _, tier := range lib.Tiers {
		if tier.Video.Width == w && tier.Video.Height == h {
			return tier.Video
		}
	}
	t.Fatalf("tier %dx%d not found", w, h)
	return nil
}

func TestEmbeddedAnimation(t *testing.T) {
	lib, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"60x34", "78x44", "100x56", "120x68", "160x90"}
	if len(lib.Tiers) != len(want) {
		t.Fatalf("tiers = %d, want %d", len(lib.Tiers), len(want))
	}
	for i, tier := range lib.Tiers {
		if tier.Name != want[i] {
			t.Fatalf("tier %d = %s, want %s", i, tier.Name, want[i])
		}
		if tier.Video.FrameCount != 2663 {
			t.Fatalf("%s frame count = %d", tier.Name, tier.Video.FrameCount)
		}
		if got := tier.Video.FrameDuration(); got != 80*time.Millisecond {
			t.Fatalf("%s frame duration = %v", tier.Name, got)
		}
	}
	if base := lib.Base(); base.Width != 60 || base.Height != 34 {
		t.Fatalf("base = %dx%d", base.Width, base.Height)
	}

	p, err := New(1)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Duration(); got != 213040*time.Millisecond {
		t.Fatalf("duration = %v", got)
	}
	if info := p.Info(); !strings.Contains(info, "5 tiers") || !strings.Contains(info, "160x90") || !strings.Contains(info, "71 lyric cues") {
		t.Fatalf("info = %q", info)
	}
}

func TestFit(t *testing.T) {
	lib, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		cols, rows int
		want       string
	}{
		{80, 24, "78x44"},
		{60, 20, "60x34"},
		{80, 21, "60x34"},
		{78, 22, "78x44"},
		{100, 27, "78x44"},
		{100, 30, "100x56"},
		{120, 34, "120x68"},
		{120, 40, "120x68"},
		{140, 50, "120x68"},
		{160, 45, "160x90"},
		{160, 50, "160x90"},
		{200, 60, "160x90"},
		{50, 20, "60x34"}, // smallest tier is scaled down by the renderer
		{0, 0, "78x44"},   // defaults to 80x24
	}
	for _, tc := range cases {
		got := lib.Fit(tc.cols, tc.rows)
		if got.Name != tc.want {
			t.Errorf("Fit(%d,%d) = %s, want %s", tc.cols, tc.rows, got.Name, tc.want)
		}
	}
}

func TestLayout(t *testing.T) {
	cases := []struct {
		nw, nh     int
		w, h       int
		left, top  int
		cols, rows int
	}{
		{78, 44, 80, 24, 1, 1, 78, 22},
		{78, 44, 120, 40, 21, 9, 78, 22},
		{60, 34, 60, 20, 0, 1, 60, 17},
		{60, 34, 80, 24, 10, 3, 60, 17},
		{78, 44, 60, 20, 0, 1, 60, 17},
		{78, 44, 40, 12, 0, 0, 40, 11},
		{160, 90, 160, 50, 0, 2, 160, 45},
		{160, 90, 200, 60, 20, 7, 160, 45},
	}
	for _, tc := range cases {
		got := layoutFor(tc.nw, tc.nh, tc.w, tc.h)
		want := Layout{Left: tc.left, Top: tc.top, Cols: tc.cols, Rows: tc.rows}
		if got != want {
			t.Errorf("layoutFor(%d,%d,%d,%d) = %+v, want %+v", tc.nw, tc.nh, tc.w, tc.h, got, want)
		}
	}
}

func TestComposeFor(t *testing.T) {
	reserved := composeFor(78, 44, 80, 24)
	if want := (Layout{Left: 1, Top: 0, Cols: 78, Rows: 22}); reserved.Art != want {
		t.Fatalf("reserved art = %+v, want %+v", reserved.Art, want)
	}
	if !reserved.Reserve || reserved.LyricTop != 23 {
		t.Fatalf("reserved = %+v", reserved)
	}

	overlay := composeFor(160, 90, 160, 45)
	if want := (Layout{Left: 0, Top: 0, Cols: 160, Rows: 45}); overlay.Art != want {
		t.Fatalf("overlay art = %+v, want %+v", overlay.Art, want)
	}
	if overlay.Reserve || overlay.LyricTop != 44 {
		t.Fatalf("overlay = %+v", overlay)
	}

	short := composeFor(78, 44, 80, 23)
	if short.Reserve || short.LyricTop != 22 || short.Art.Top != 0 {
		t.Fatalf("short = %+v", short)
	}

	small := composeFor(60, 34, 80, 24)
	if want := (Layout{Left: 10, Top: 2, Cols: 60, Rows: 17}); small.Art != want {
		t.Fatalf("small art = %+v, want %+v", small.Art, want)
	}
	if !small.Reserve || small.LyricTop != 23 {
		t.Fatalf("small = %+v", small)
	}
}

func TestAppendLyrics(t *testing.T) {
	out := appendLyrics(nil, 80, 23, "Never gonna give you up", "Never gonna let you down")
	s := string(out)
	if !strings.Contains(s, "Never gonna give you up") || !strings.Contains(s, "Never gonna let you down") {
		t.Fatalf("lyrics missing: %q", s)
	}
	if !strings.Contains(s, "\x1b[23;1H") || !strings.Contains(s, "\x1b[24;1H") {
		t.Fatalf("band rows missing: %q", s)
	}
	if !strings.Contains(s, "\x1b[1;38;5;231;48;5;16m") {
		t.Fatalf("current style missing")
	}
	if !strings.Contains(s, "\x1b[0;38;5;245;48;5;16m") {
		t.Fatalf("next-line non-bold style missing")
	}
	if !strings.HasSuffix(s, "\x1b[0m") {
		t.Fatalf("missing reset")
	}

	empty := appendLyrics(nil, 80, 23, "", "")
	if strings.Contains(string(empty), "Never") {
		t.Fatal("unexpected text")
	}
}

func TestRender(t *testing.T) {
	lib, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	v := tierBySize(t, lib, 78, 44)
	lay := Layout{Left: 1, Top: 1, Cols: 78, Rows: 22}
	out := Render(v, 300, lay)
	s := string(out)
	if !strings.HasPrefix(s, "\x1b[2;2H") {
		t.Fatalf("unexpected prefix %q", s[:min(20, len(s))])
	}
	if !strings.Contains(s, "\x1b[38;5;") || !strings.Contains(s, ";48;5;") {
		t.Fatal("missing colour escape")
	}
	if !strings.HasSuffix(s, "\x1b[0m") {
		t.Fatal("missing reset")
	}
	if got, want := strings.Count(s, "▀"), 78*22; got != want {
		t.Fatalf("half blocks = %d, want %d", got, want)
	}
	if got := strings.Count(s, "\x1b[23;2H"); got != 1 {
		t.Fatalf("last row cursor count = %d", got)
	}

	small := Render(v, 300, Layout{Cols: 40, Rows: 11})
	if got, want := bytes.Count(small, []byte("▀")), 40*11; got != want {
		t.Fatalf("small half blocks = %d, want %d", got, want)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
