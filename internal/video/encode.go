package video

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"
	"time"
)

// progressEvery controls how often EncodeOptions.OnProgress fires.
const progressEvery = 100

// EncodeOptions configures EncodeRGB24.
type EncodeOptions struct {
	Width  int
	Height int
	FPSNum int
	FPSDen int
	// OnProgress, when set, is called every progressEvery frames with the
	// number of frames encoded so far.
	OnProgress func(frames int)
}

// EncodeStats describes an animation written by EncodeRGB24.
type EncodeStats struct {
	Width      int
	Height     int
	FPSNum     int
	FPSDen     int
	FrameCount int
	Duration   time.Duration
	// RGBBytes is the size of the raw rgb24 frames that were consumed.
	RGBBytes int64
}

// FPS returns the frame rate as a floating point number.
func (s EncodeStats) FPS() float64 {
	if s.FPSDen <= 0 {
		return 0
	}
	return float64(s.FPSNum) / float64(s.FPSDen)
}

// EncodeRGB24 reads raw rgb24 frames (Width*Height*3 bytes each) from src and
// writes a complete uncompressed frame file — header followed by one palette
// index per pixel — to dst. Callers usually wrap dst in a gzip writer to
// produce a .rkf.gz asset.
func EncodeRGB24(dst io.Writer, src io.Reader, opts EncodeOptions) (EncodeStats, error) {
	stats := EncodeStats{
		Width:  opts.Width,
		Height: opts.Height,
		FPSNum: opts.FPSNum,
		FPSDen: opts.FPSDen,
	}
	if opts.Width <= 0 || opts.Height <= 0 || opts.Width > 512 || opts.Height > 512 {
		return stats, fmt.Errorf("invalid dimensions %dx%d", opts.Width, opts.Height)
	}
	if opts.FPSNum <= 0 || opts.FPSDen <= 0 || opts.FPSNum > 0xffff || opts.FPSDen > 0xffff {
		return stats, fmt.Errorf("invalid frame rate %d/%d", opts.FPSNum, opts.FPSDen)
	}
	if src == nil {
		return stats, errors.New("no input frames")
	}

	q := newQuantizer()
	frameSize := opts.Width * opts.Height * 3
	raw := make([]byte, frameSize)
	indices := make([]byte, opts.Width*opts.Height)
	var frames bytes.Buffer
	frames.Grow(opts.Width * opts.Height * 2700)

	br := bufio.NewReaderSize(src, 1<<20)
	count := 0
	for {
		n, err := io.ReadFull(br, raw)
		if errors.Is(err, io.EOF) && n == 0 {
			break
		}
		if errors.Is(err, io.ErrUnexpectedEOF) || (err == nil && n != frameSize) {
			return stats, fmt.Errorf("truncated frame %d: got %d of %d bytes", count, n, frameSize)
		}
		if err != nil {
			return stats, fmt.Errorf("read frame %d: %w", count, err)
		}
		for i := range indices {
			indices[i] = q.index(raw[i*3], raw[i*3+1], raw[i*3+2])
		}
		if _, err := frames.Write(indices); err != nil {
			return stats, fmt.Errorf("buffer frames: %w", err)
		}
		count++
		if opts.OnProgress != nil && count%progressEvery == 0 {
			opts.OnProgress(count)
		}
	}
	if count == 0 {
		return stats, errors.New("no frames decoded")
	}

	duration := time.Duration(float64(time.Second) * float64(count*opts.FPSDen) / float64(opts.FPSNum))
	if err := EncodeHeader(dst, opts.Width, opts.Height, opts.FPSNum, opts.FPSDen, count, duration); err != nil {
		return stats, fmt.Errorf("write header: %w", err)
	}
	if _, err := io.Copy(dst, &frames); err != nil {
		return stats, fmt.Errorf("write frames: %w", err)
	}

	stats.FrameCount = count
	stats.Duration = duration
	stats.RGBBytes = int64(count) * int64(frameSize)
	return stats, nil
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
