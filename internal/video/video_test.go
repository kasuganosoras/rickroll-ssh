package video_test

import (
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
	"time"

	"github.com/akkariin/rickroll/internal/video"
)

func makeFile(t *testing.T, w, h, count int) []byte {
	t.Helper()
	var b bytes.Buffer
	dur := time.Duration(float64(time.Second) * float64(count*2) / 25)
	if err := video.EncodeHeader(&b, w, h, 25, 2, count, dur); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < w*h*count; i++ {
		b.WriteByte(byte(16 + i%240))
	}
	return b.Bytes()
}

func TestParseRoundTrip(t *testing.T) {
	data := makeFile(t, 3, 2, 4)
	v, err := video.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if v.Width != 3 || v.Height != 2 || v.FrameCount != 4 {
		t.Fatalf("unexpected metadata: %+v", v)
	}
	if v.FPSNum != 25 || v.FPSDen != 2 {
		t.Fatalf("unexpected fps: %d/%d", v.FPSNum, v.FPSDen)
	}
	if got := v.FrameDuration(); got != 80*time.Millisecond {
		t.Fatalf("frame duration = %v", got)
	}
	if got := v.Duration; got != 320*time.Millisecond {
		t.Fatalf("duration = %v", got)
	}
	if got := len(v.Frame(3)); got != 6 {
		t.Fatalf("frame size = %d", got)
	}
	if v.Frame(0)[0] != 16 {
		t.Fatalf("first palette index = %d", v.Frame(0)[0])
	}
}

func TestParseRejectsCorruptData(t *testing.T) {
	good := makeFile(t, 2, 2, 2)
	tests := map[string][]byte{
		"short":       good[:10],
		"bad magic":   append([]byte("NOPE"), good[4:]...),
		"bad version": append(append([]byte{}, good[:4]...), append([]byte{9}, good[5:]...)...),
		"truncated":   good[:len(good)-1],
		"extra frame": append(append([]byte{}, good...), 0),
		"zero frames": nil,
	}
	for name, data := range tests {
		if _, err := video.Parse(data); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestLoadCompressed(t *testing.T) {
	raw := makeFile(t, 4, 3, 3)
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	v, err := video.LoadCompressed(gz.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if v.Width != 4 || v.FrameCount != 3 {
		t.Fatalf("unexpected video: %+v", v)
	}
	if _, err := video.LoadCompressed([]byte(strings.Repeat("not gzip", 4))); err == nil {
		t.Fatal("expected gzip error")
	}
}
