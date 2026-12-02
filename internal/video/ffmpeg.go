package video

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

// Decoder streams raw rgb24 frames produced by ffmpeg. It satisfies io.Reader;
// call Wait after the stream is exhausted to learn whether ffmpeg succeeded.
type Decoder struct {
	stdout io.ReadCloser
	cmd    *exec.Cmd
	stderr bytes.Buffer

	waitOnce sync.Once
	waitErr  error
}

// StartFFmpeg starts ffmpeg and decodes path into width x height rgb24 frames at
// fpsNum/fpsDen frames per second.
func StartFFmpeg(ctx context.Context, path string, width, height, fpsNum, fpsDen int) (*Decoder, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("empty video path")
	}
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("invalid dimensions %dx%d", width, height)
	}
	if fpsNum <= 0 || fpsDen <= 0 {
		return nil, fmt.Errorf("invalid frame rate %d/%d", fpsNum, fpsDen)
	}
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-nostdin", "-hide_banner", "-loglevel", "error",
		"-i", path,
		"-vf", fmt.Sprintf("fps=%d/%d,scale=%d:%d:flags=lanczos", fpsNum, fpsDen, width, height),
		"-pix_fmt", "rgb24", "-f", "rawvideo", "pipe:1",
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("ffmpeg stdout: %w", err)
	}
	d := &Decoder{stdout: stdout, cmd: cmd}
	cmd.Stderr = &d.stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ffmpeg (is ffmpeg installed and on PATH?): %w", err)
	}
	return d, nil
}

// Read returns decoded rgb24 bytes.
func (d *Decoder) Read(p []byte) (int, error) {
	return d.stdout.Read(p)
}

// Wait waits for ffmpeg to exit. It is safe to call more than once.
func (d *Decoder) Wait() error {
	d.waitOnce.Do(func() {
		err := d.cmd.Wait()
		if err != nil {
			if msg := strings.TrimSpace(d.stderr.String()); msg != "" {
				d.waitErr = fmt.Errorf("%w: %s", err, msg)
				return
			}
		}
		d.waitErr = err
	})
	return d.waitErr
}

// Close stops the decoder and reaps the ffmpeg process.
func (d *Decoder) Close() error {
	if d.stdout != nil {
		_ = d.stdout.Close()
	}
	return d.Wait()
}

// ProbeVideoSize reports the display size of the first video stream, applying
// the sample aspect ratio when one is present. It needs ffprobe (normally
// installed next to ffmpeg).
func ProbeVideoSize(ctx context.Context, path string) (int, int, error) {
	if strings.TrimSpace(path) == "" {
		return 0, 0, errors.New("empty video path")
	}
	cmd := exec.CommandContext(ctx, "ffprobe",
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=width,height,sample_aspect_ratio",
		"-of", "csv=p=0:s=x",
		path,
	)
	out, err := cmd.Output()
	if err != nil {
		return 0, 0, fmt.Errorf("ffprobe: %w", err)
	}
	fields := strings.Split(strings.TrimSpace(string(out)), "x")
	if len(fields) < 2 {
		return 0, 0, fmt.Errorf("unexpected ffprobe output %q", strings.TrimSpace(string(out)))
	}
	width, err := strconv.Atoi(fields[0])
	if err != nil {
		return 0, 0, fmt.Errorf("unexpected ffprobe width %q", fields[0])
	}
	height, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0, fmt.Errorf("unexpected ffprobe height %q", fields[1])
	}
	if width <= 0 || height <= 0 {
		return 0, 0, fmt.Errorf("invalid video size %dx%d", width, height)
	}
	// Non-square pixels (e.g. DVD 4:3 material) change the display aspect.
	if len(fields) >= 3 {
		if parts := strings.Split(fields[2], ":"); len(parts) == 2 {
			num, errNum := strconv.Atoi(parts[0])
			den, errDen := strconv.Atoi(parts[1])
			if errNum == nil && errDen == nil && num > 0 && den > 0 {
				width = int(math.Round(float64(width) * float64(num) / float64(den)))
			}
		}
	}
	return width, height, nil
}
