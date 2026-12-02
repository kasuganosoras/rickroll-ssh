package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akkariin/rickroll/internal/video"
)

func TestFPSFraction(t *testing.T) {
	cases := []struct {
		fps float64
		num int
		den int
	}{
		{12.5, 25, 2},
		{25, 25, 1},
		{29.97, 2997, 100},
		{1, 1, 1},
	}
	for _, tc := range cases {
		num, den, err := fpsFraction(tc.fps)
		if err != nil {
			t.Fatalf("fpsFraction(%v): %v", tc.fps, err)
		}
		if num != tc.num || den != tc.den {
			t.Errorf("fpsFraction(%v) = %d/%d, want %d/%d", tc.fps, num, den, tc.num, tc.den)
		}
	}
	for _, bad := range []float64{0, -1, 101} {
		if _, _, err := fpsFraction(bad); err == nil {
			t.Errorf("fpsFraction(%v) did not fail", bad)
		}
	}
}

func TestReorderConvertArgs(t *testing.T) {
	cases := []struct {
		in   []string
		want []string
	}{
		{
			[]string{"input.mp4", "-width", "120", "-preview"},
			[]string{"-width", "120", "-preview", "--", "input.mp4"},
		},
		{
			[]string{"-out", "-", "input.mp4"},
			[]string{"-out", "-", "--", "input.mp4"},
		},
		{
			[]string{"input.mp4", "-fps=15", "-quiet"},
			[]string{"-fps=15", "-quiet", "--", "input.mp4"},
		},
		{
			[]string{"-width", "60", "input.mp4", "-out", "out.rkf.gz"},
			[]string{"-width", "60", "-out", "out.rkf.gz", "--", "input.mp4"},
		},
		{
			[]string{"input.mp4"},
			[]string{"--", "input.mp4"},
		},
		{
			[]string{"--", "-weird.mp4"},
			[]string{"--", "-weird.mp4"},
		},
	}
	for _, tc := range cases {
		got := reorderConvertArgs(tc.in)
		if len(got) != len(tc.want) {
			t.Fatalf("reorderConvertArgs(%q) = %q, want %q", tc.in, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("reorderConvertArgs(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}
	}
}

func TestResolveSize(t *testing.T) {
	cases := []struct {
		name                  string
		width, height         int
		srcW, srcH            int
		wantWidth, wantHeight int
	}{
		{"default 16:9", 0, 0, 1920, 1080, 100, 56},
		{"unknown source", 0, 0, 0, 0, 100, 56},
		{"width only", 120, 0, 1920, 1080, 120, 68},
		{"height only", 0, 34, 1920, 1080, 60, 34},
		{"portrait", 0, 0, 1080, 1920, 100, 178},
		{"odd height rounded up", 78, 43, 0, 0, 78, 44},
		{"explicit pair kept", 120, 68, 1920, 1080, 120, 68},
		{"clamped", 900, 900, 0, 0, 512, 512},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, h := resolveSize(tc.width, tc.height, tc.srcW, tc.srcH)
			if w != tc.wantWidth || h != tc.wantHeight {
				t.Fatalf("resolveSize = %dx%d, want %dx%d", w, h, tc.wantWidth, tc.wantHeight)
			}
		})
	}
}

func TestDefaultOutputPath(t *testing.T) {
	cases := map[string]string{
		"input.mp4":                    "input.rkf.gz",
		filepath.Join("a", "clip.mov"): filepath.Join("a", "clip.rkf.gz"),
		"noext":                        "noext.rkf.gz",
		"-":                            "rickroll.rkf.gz",
	}
	for in, want := range cases {
		if got := defaultOutputPath(in); got != want {
			t.Errorf("defaultOutputPath(%q) = %q, want %q", in, got, want)
		}
	}
}

// rawFrames builds count solid rgb24 frames at the given size.
func rawFrames(count, width, height int, r, g, b byte) []byte {
	buf := make([]byte, 0, count*width*height*3)
	for i := 0; i < count*width*height; i++ {
		buf = append(buf, r, g, b)
	}
	return buf
}

func TestConvertRawStreamToFile(t *testing.T) {
	out := filepath.Join(t.TempDir(), "art.rkf.gz")
	raw := rawFrames(3, 4, 2, 255, 0, 0)

	var stdout, stderr bytes.Buffer
	opts := convertOptions{
		Input:  "-",
		Out:    out,
		Width:  4,
		Height: 2,
		FPS:    12.5,
		Quiet:  true,
		Stdin:  bytes.NewReader(raw),
		Stdout: &stdout,
		Stderr: &stderr,
	}
	if err := opts.run(context.Background()); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	v, err := video.LoadCompressed(data)
	if err != nil {
		t.Fatal(err)
	}
	if v.Width != 4 || v.Height != 2 || v.FrameCount != 3 {
		t.Fatalf("unexpected video: %+v", v)
	}
	if v.FPSNum != 25 || v.FPSDen != 2 {
		t.Fatalf("unexpected fps: %d/%d", v.FPSNum, v.FPSDen)
	}
	if !strings.Contains(stdout.String(), "wrote") {
		t.Fatalf("summary missing from stdout: %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr with -quiet: %q", stderr.String())
	}
}

func TestConvertToStdoutKeepsStreamClean(t *testing.T) {
	raw := rawFrames(2, 2, 2, 0, 0, 255)

	var stdout, stderr bytes.Buffer
	opts := convertOptions{
		Input:  "-",
		Out:    "-",
		Width:  2,
		Height: 2,
		FPS:    25,
		Quiet:  true,
		Stdin:  bytes.NewReader(raw),
		Stdout: &stdout,
		Stderr: &stderr,
	}
	if err := opts.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	v, err := video.LoadCompressed(stdout.Bytes())
	if err != nil {
		t.Fatalf("stdout is not a clean gzip asset: %v", err)
	}
	if v.Width != 2 || v.FrameCount != 2 {
		t.Fatalf("unexpected video: %+v", v)
	}
	if !strings.Contains(stderr.String(), "stdout") {
		t.Fatalf("summary should go to stderr when streaming: %q", stderr.String())
	}
}

func TestConvertRejectsTruncatedInput(t *testing.T) {
	out := filepath.Join(t.TempDir(), "art.rkf.gz")
	raw := rawFrames(2, 2, 2, 1, 2, 3)

	var stdout, stderr bytes.Buffer
	opts := convertOptions{
		Input:  "-",
		Out:    out,
		Width:  2,
		Height: 2,
		FPS:    12.5,
		Quiet:  true,
		Stdin:  bytes.NewReader(raw[:len(raw)-1]),
		Stdout: &stdout,
		Stderr: &stderr,
	}
	err := opts.run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Fatalf("error = %v, want a truncated frame error", err)
	}
	if _, statErr := os.Stat(out); !os.IsNotExist(statErr) {
		t.Fatalf("output should not exist after a failed conversion: %v", statErr)
	}
}

func TestConvertRequiresDimensionsForStdin(t *testing.T) {
	opts := convertOptions{
		Input:  "-",
		Out:    "-",
		FPS:    12.5,
		Quiet:  true,
		Stdin:  bytes.NewReader(nil),
		Stdout: &bytes.Buffer{},
		Stderr: &bytes.Buffer{},
	}
	if err := opts.run(context.Background()); err == nil {
		t.Fatal("raw stdin without dimensions was accepted")
	}
}

func TestConvertRejectsOversizedDimensions(t *testing.T) {
	opts := convertOptions{
		Input:  "-",
		Out:    "-",
		Width:  600,
		Height: 2,
		FPS:    12.5,
		Quiet:  true,
		Stdin:  bytes.NewReader(nil),
		Stdout: &bytes.Buffer{},
		Stderr: &bytes.Buffer{},
	}
	err := opts.run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "out of range") {
		t.Fatalf("error = %v, want a dimension range error", err)
	}
}
