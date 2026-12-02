// Command genasset converts a video into the compact terminal animation
// embedded by the server.
//
// Typical use:
//
//	go run ./tools/genasset -video rickroll.mp4
//
// It requires ffmpeg for -video mode. -in can be used to consume an existing
// raw rgb24 frame stream (e.g. one produced by ffmpeg -f rawvideo).
//
// The user-facing equivalent is `rickroll convert`.
package main

import (
	"compress/gzip"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/akkariin/rickroll/internal/video"
)

func main() {
	var (
		in     = flag.String("in", "", "input raw rgb24 file")
		src    = flag.String("video", "", "input video file (requires ffmpeg)")
		out    = flag.String("out", "internal/player/assets/rickroll.rkf.gz", "output asset")
		width  = flag.Int("width", 78, "output pixel width")
		height = flag.Int("height", 44, "output pixel height")
		fpsNum = flag.Int("fps-num", 25, "frame-rate numerator")
		fpsDen = flag.Int("fps-den", 2, "frame-rate denominator")
	)
	flag.Parse()

	if (*in == "") == (*src == "") {
		fatalf("exactly one of -in or -video is required")
	}
	if *width <= 0 || *height <= 0 || *width > 512 || *height > 512 {
		fatalf("invalid dimensions %dx%d", *width, *height)
	}
	if *fpsNum <= 0 || *fpsDen <= 0 {
		fatalf("invalid frame rate %d/%d", *fpsNum, *fpsDen)
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		fatalf("create output directory: %v", err)
	}

	var (
		reader  io.Reader
		decoder *video.Decoder
	)
	switch {
	case *src != "":
		d, err := video.StartFFmpeg(context.Background(), *src, *width, *height, *fpsNum, *fpsDen)
		if err != nil {
			fatalf("%v", err)
		}
		decoder = d
		reader = d
	case *in == "-":
		reader = os.Stdin
	default:
		f, err := os.Open(*in)
		if err != nil {
			fatalf("open input: %v", err)
		}
		defer f.Close()
		reader = f
	}

	tmp, err := os.CreateTemp(filepath.Dir(*out), ".rickroll-*.tmp")
	if err != nil {
		fatalf("create output: %v", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	zw, err := gzip.NewWriterLevel(tmp, gzip.BestCompression)
	if err != nil {
		fatalf("gzip: %v", err)
	}
	stats, encErr := video.EncodeRGB24(zw, reader, video.EncodeOptions{
		Width:  *width,
		Height: *height,
		FPSNum: *fpsNum,
		FPSDen: *fpsDen,
		OnProgress: func(frames int) {
			if frames%500 == 0 {
				fmt.Fprintf(os.Stderr, "  processed %d frames\n", frames)
			}
		},
	})
	if encErr != nil {
		fatalf("%v", encErr)
	}
	if err := zw.Close(); err != nil {
		fatalf("finish gzip: %v", err)
	}
	if decoder != nil {
		if err := decoder.Wait(); err != nil {
			fatalf("ffmpeg: %v", err)
		}
	}
	if err := tmp.Chmod(0o644); err != nil {
		fatalf("chmod output: %v", err)
	}
	if err := tmp.Sync(); err != nil {
		fatalf("sync output: %v", err)
	}
	if err := tmp.Close(); err != nil {
		fatalf("close output: %v", err)
	}
	if err := os.Rename(tmpName, *out); err != nil {
		fatalf("install output: %v", err)
	}

	st, _ := os.Stat(*out)
	fmt.Printf("wrote %s\n", *out)
	fmt.Printf("  frames:   %d (%dx%d)\n", stats.FrameCount, stats.Width, stats.Height)
	fmt.Printf("  timing:   %.3f fps, %s\n", stats.FPS(), stats.Duration.Round(time.Millisecond))
	fmt.Printf("  rgb size: %.1f MiB\n", float64(stats.RGBBytes)/(1<<20))
	if st != nil {
		fmt.Printf("  asset:    %.2f MiB (gzip)\n", float64(st.Size())/(1<<20))
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "genasset: "+format+"\n", args...)
	os.Exit(1)
}
