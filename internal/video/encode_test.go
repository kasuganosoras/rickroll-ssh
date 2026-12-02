package video_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/akkariin/rickroll/internal/video"
)

func rgbFrames(raw *bytes.Buffer, count, pixels int, r, g, b byte) {
	for i := 0; i < count*pixels; i++ {
		raw.Write([]byte{r, g, b})
	}
}

func TestEncodeRGB24(t *testing.T) {
	const width, height = 3, 2
	pixels := width * height

	var raw bytes.Buffer
	rgbFrames(&raw, 1, pixels, 255, 0, 0) // red
	rgbFrames(&raw, 1, pixels, 0, 255, 0) // green
	rgbFrames(&raw, 1, pixels, 0, 0, 255) // blue
	rgbFrames(&raw, 1, pixels, 255, 255, 255)

	rawSize := raw.Len()
	var out bytes.Buffer
	stats, err := video.EncodeRGB24(&out, &raw, video.EncodeOptions{
		Width: width, Height: height, FPSNum: 25, FPSDen: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.FrameCount != 4 || stats.Duration != 320*time.Millisecond {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if stats.RGBBytes != int64(rawSize) {
		t.Fatalf("rgb bytes = %d, want %d", stats.RGBBytes, rawSize)
	}
	if stats.FPS() != 12.5 {
		t.Fatalf("fps = %v", stats.FPS())
	}

	v, err := video.Parse(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if v.Width != width || v.Height != height || v.FrameCount != 4 {
		t.Fatalf("unexpected video: %+v", v)
	}
	if v.FPSNum != 25 || v.FPSDen != 2 || v.Duration != 320*time.Millisecond {
		t.Fatalf("unexpected timing: %d/%d %v", v.FPSNum, v.FPSDen, v.Duration)
	}

	// Palette order is 16 + r*36 + g*6 + b over the 6x6x6 colour cube.
	want := []byte{196, 46, 21, 231}
	for i, idx := range want {
		if got := v.Frame(i)[0]; got != idx {
			t.Errorf("frame %d palette index = %d, want %d", i, got, idx)
		}
	}
	for _, px := range v.Frames {
		if px < 16 {
			t.Fatalf("palette index %d is outside the stable 16..255 range", px)
		}
	}
}

func TestEncodeRGB24RejectsBadInput(t *testing.T) {
	var empty bytes.Buffer
	if _, err := video.EncodeRGB24(&empty, bytes.NewReader(nil), video.EncodeOptions{
		Width: 2, Height: 2, FPSNum: 25, FPSDen: 2,
	}); err == nil {
		t.Fatal("empty input was accepted")
	}

	frame := bytes.Repeat([]byte{1, 2, 3}, 4) // one 2x2 frame
	if _, err := video.EncodeRGB24(&empty, bytes.NewReader(frame[:len(frame)-1]), video.EncodeOptions{
		Width: 2, Height: 2, FPSNum: 25, FPSDen: 2,
	}); err == nil {
		t.Fatal("truncated frame was accepted")
	}

	good := bytes.NewReader(frame)
	if _, err := video.EncodeRGB24(&empty, good, video.EncodeOptions{
		Width: 0, Height: 2, FPSNum: 25, FPSDen: 2,
	}); err == nil {
		t.Fatal("zero width was accepted")
	}
	if _, err := video.EncodeRGB24(&empty, good, video.EncodeOptions{
		Width: 2, Height: 2, FPSNum: 0, FPSDen: 2,
	}); err == nil {
		t.Fatal("zero fps numerator was accepted")
	}
}

func TestEncodeRGB24Progress(t *testing.T) {
	const width, height = 1, 2
	var raw bytes.Buffer
	rgbFrames(&raw, 250, width*height, 0, 0, 0)

	var calls []int
	var out bytes.Buffer
	if _, err := video.EncodeRGB24(&out, &raw, video.EncodeOptions{
		Width: width, Height: height, FPSNum: 25, FPSDen: 2,
		OnProgress: func(frames int) { calls = append(calls, frames) },
	}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0] != 100 || calls[1] != 200 {
		t.Fatalf("progress calls = %v, want [100 200]", calls)
	}
}
