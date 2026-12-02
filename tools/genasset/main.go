// Command genasset converts a video into the compact terminal animation
// embedded by the server.
//
// Typical use:
//
//	go run ./tools/genasset -video rickroll.mp4
//
// It requires ffmpeg for -video mode. -in can be used to consume an existing
// raw rgb24 frame stream (e.g. one produced by ffmpeg -f rawvideo).
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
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
		reader io.Reader
		wait   func() error
	)
	if *src != "" {
		cmd := exec.Command("ffmpeg",
			"-nostdin", "-hide_banner", "-loglevel", "error",
			"-i", *src,
			"-vf", fmt.Sprintf("fps=%d/%d,scale=%d:%d:flags=lanczos", *fpsNum, *fpsDen, *width, *height),
			"-pix_fmt", "rgb24", "-f", "rawvideo", "pipe:1",
		)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			fatalf("ffmpeg stdout: %v", err)
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			fatalf("start ffmpeg: %v", err)
		}
		reader = stdout
		wait = func() error {
			err := cmd.Wait()
			if err != nil && stderr.Len() > 0 {
				return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
			}
			return err
		}
	} else if *in == "-" {
		reader = os.Stdin
		wait = func() error { return nil }
	} else {
		f, err := os.Open(*in)
		if err != nil {
			fatalf("open input: %v", err)
		}
		defer f.Close()
		reader = f
		wait = func() error { return nil }
	}

	q := newQuantizer()
	frameSize := *width * *height * 3
	raw := make([]byte, frameSize)
	indices := make([]byte, *width**height)
	var frames bytes.Buffer
	frames.Grow(*width * *height * 2700)
	count := 0

	br := bufio.NewReaderSize(reader, 1<<20)
	for {
		n, err := io.ReadFull(br, raw)
		if errors.Is(err, io.EOF) && n == 0 {
			break
		}
		if errors.Is(err, io.ErrUnexpectedEOF) || (err == nil && n != frameSize) {
			fatalf("truncated frame %d: got %d of %d bytes", count, n, frameSize)
		}
		if err != nil {
			fatalf("read frame %d: %v", count, err)
		}
		for i := range indices {
			indices[i] = q.index(raw[i*3], raw[i*3+1], raw[i*3+2])
		}
		if _, err := frames.Write(indices); err != nil {
			fatalf("buffer frames: %v", err)
		}
		count++
		if count%500 == 0 {
			fmt.Fprintf(os.Stderr, "  processed %d frames\n", count)
		}
	}
	if err := wait(); err != nil {
		fatalf("ffmpeg: %v", err)
	}
	if count == 0 {
		fatalf("no frames decoded")
	}

	duration := time.Duration(float64(time.Second) * float64(count**fpsDen) / float64(*fpsNum))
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
	if err := video.EncodeHeader(zw, *width, *height, *fpsNum, *fpsDen, count, duration); err != nil {
		fatalf("write header: %v", err)
	}
	if _, err := io.Copy(zw, &frames); err != nil {
		fatalf("write frames: %v", err)
	}
	if err := zw.Close(); err != nil {
		fatalf("finish gzip: %v", err)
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
	fmt.Printf("  frames:   %d (%dx%d)\n", count, *width, *height)
	fmt.Printf("  timing:   %.3f fps, %s\n", float64(*fpsNum)/float64(*fpsDen), duration.Round(time.Millisecond))
	fmt.Printf("  rgb size: %.1f MiB\n", float64(count*frameSize)/(1<<20))
	if st != nil {
		fmt.Printf("  asset:    %.2f MiB (gzip)\n", float64(st.Size())/(1<<20))
	}
}

// quantizer maps RGB pixels to the 240 stable xterm palette entries 16..255.
// A 6-bit-per-channel lookup table makes conversion fast enough for full
// videos while avoiding a 24-bit cache.
type quantizer struct {
	lut []uint8
}

func newQuantizer() *quantizer {
	type color struct {
		r, g, b int
	}
	levels := [...]int{0, 95, 135, 175, 215, 255}
	var pal []color
	for r := 0; r < 6; r++ {
		for g := 0; g < 6; g++ {
			for b := 0; b < 6; b++ {
				pal = append(pal, color{levels[r], levels[g], levels[b]})
			}
		}
	}
	for i := 0; i < 24; i++ {
		v := 8 + 10*i
		pal = append(pal, color{v, v, v})
	}

	q := &quantizer{lut: make([]uint8, 64*64*64)}
	var wg sync.WaitGroup
	workers := runtime.GOMAXPROCS(0)
	if workers > 8 {
		workers = 8
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(start int) {
			defer wg.Done()
			for idx := start; idx < len(q.lut); idx += workers {
				r := idx >> 12 & 63
				g := idx >> 6 & 63
				b := idx & 63
				rr, gg, bb := r*4+2, g*4+2, b*4+2
				best, bestDist := 0, int(^uint(0)>>1)
				for i, c := range pal {
					dr, dg, db := rr-c.r, gg-c.g, bb-c.b
					// Human eyes are most sensitive to green, then red.
					d := 2*dr*dr + 4*dg*dg + 3*db*db
					if d < bestDist {
						bestDist, best = d, i
					}
				}
				q.lut[idx] = uint8(16 + best)
			}
		}(w)
	}
	wg.Wait()
	return q
}

func (q *quantizer) index(r, g, b uint8) uint8 {
	return q.lut[int(r>>2)<<12|int(g>>2)<<6|int(b>>2)]
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "genasset: "+format+"\n", args...)
	os.Exit(1)
}
