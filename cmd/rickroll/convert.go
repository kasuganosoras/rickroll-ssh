package main

import (
	"compress/gzip"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/akkariin/rickroll/internal/player"
	"github.com/akkariin/rickroll/internal/video"
)

const convertHelp = `Usage: rickroll convert [flags] <video>

Convert a video into the character-art animation asset used by the server
(.rkf.gz): every frame stores one xterm-256 palette index per pixel and is
rendered with "▀" half blocks. Requires ffmpeg; reading the source dimensions
also needs ffprobe, which normally ships with ffmpeg.

Flags:
  -out <file>     output path, "-" for stdout (default <input>.rkf.gz)
  -width <cols>   character width, 0 = auto (default 100)
  -height <px>    pixel height, two pixels per row; odd values round up
                  (default: derived from the video)
  -fps <rate>     output frame rate (default 12.5)
  -quiet          suppress progress output
  -preview        print the first frame in the terminal after converting

Examples:
  rickroll convert input.mp4
  rickroll convert input.mp4 -out demo.rkf.gz -width 120 -preview
  rickroll convert input.mp4 -out internal/player/assets/rickroll-100x56.rkf.gz
`

// convertOptions holds one conversion run. The input/output streams and the
// probe function are fields so tests can drive the pipeline without a
// terminal, ffmpeg, or ffprobe.
type convertOptions struct {
	Input   string
	Out     string
	Width   int
	Height  int
	FPS     float64
	Quiet   bool
	Preview bool

	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	Probe  func(ctx context.Context, path string) (int, int, error)
}

func runConvert(args []string) error {
	fs := flag.NewFlagSet("convert", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { fmt.Fprint(os.Stderr, convertHelp) }

	var opts convertOptions
	fs.StringVar(&opts.Out, "out", "", "output file (- for stdout)")
	fs.IntVar(&opts.Width, "width", 0, "output width in character cells (0 = auto)")
	fs.IntVar(&opts.Height, "height", 0, "output pixel height, 2 per row (0 = from video)")
	fs.Float64Var(&opts.FPS, "fps", 12.5, "output frame rate")
	fs.BoolVar(&opts.Quiet, "quiet", false, "suppress progress output")
	fs.BoolVar(&opts.Preview, "preview", false, "print the first frame after converting")

	if err := fs.Parse(reorderConvertArgs(args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("an input video is required, e.g. rickroll convert input.mp4")
	}
	opts.Input = fs.Arg(0)
	return opts.run(context.Background())
}

// reorderConvertArgs moves positional arguments behind the flags. Go's flag
// package stops at the first non-flag word, so without this
// `rickroll convert input.mp4 -width 120` would treat the flags as extra
// positional arguments. Both orders are accepted instead.
func reorderConvertArgs(args []string) []string {
	boolean := map[string]bool{
		"-quiet": true, "-preview": true, "-h": true, "-help": true, "--help": true,
	}
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if len(arg) > 1 && arg[0] == '-' {
			flags = append(flags, arg)
			if strings.Contains(arg, "=") {
				continue
			}
			if boolean[arg] {
				continue
			}
			// Value-taking flag: its value may itself start with '-'
			// (for example -out -).
			if i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		positional = append(positional, arg)
	}
	// The explicit terminator lets a filename that starts with '-' survive
	// flag parsing.
	return append(append(flags, "--"), positional...)
}

// run performs the conversion. It never touches global stdin/stdout directly
// beyond the defaults, which keeps it testable.
func (o convertOptions) run(ctx context.Context) error {
	if o.Stdout == nil {
		o.Stdout = os.Stdout
	}
	if o.Stderr == nil {
		o.Stderr = os.Stderr
	}
	if o.Stdin == nil {
		o.Stdin = os.Stdin
	}
	if strings.TrimSpace(o.Input) == "" {
		return errors.New("missing input video path")
	}
	if o.FPS == 0 {
		o.FPS = 12.5
	}
	fpsNum, fpsDen, err := fpsFraction(o.FPS)
	if err != nil {
		return err
	}

	// Raw stdin has no metadata, so both dimensions must be explicit.
	if o.Input == "-" && (o.Width <= 0 || o.Height <= 0) {
		return errors.New("raw rgb24 input on stdin requires -width and -height")
	}
	if o.Width < 0 || o.Height < 0 || o.Width > 512 || o.Height > 512 {
		return fmt.Errorf("size %dx%d out of range: width and height must be between 1 and 512 (0 = auto)", o.Width, o.Height)
	}

	srcW, srcH := 0, 0
	if o.Input != "-" && (o.Width <= 0 || o.Height <= 0) {
		srcW, srcH = o.sourceSize(ctx)
		if srcW <= 0 && !o.Quiet {
			fmt.Fprintln(o.Stderr, "hint: cannot read the video dimensions (ffprobe unavailable?); assuming 16:9.")
		}
	}
	width, height := resolveSize(o.Width, o.Height, srcW, srcH)

	outPath := o.Out
	if outPath == "" {
		outPath = defaultOutputPath(o.Input)
	}
	if o.Preview && outPath == "-" {
		return errors.New("-preview cannot be combined with -out -")
	}

	var (
		src     io.Reader
		decoder *video.Decoder
	)
	if o.Input == "-" {
		src = o.Stdin
	} else {
		decoder, err = video.StartFFmpeg(ctx, o.Input, width, height, fpsNum, fpsDen)
		if err != nil {
			return err
		}
		defer decoder.Close()
		src = decoder
	}

	start := time.Now()
	progressed := false
	onProgress := func(frames int) {
		if o.Quiet {
			return
		}
		progressed = true
		fmt.Fprintf(o.Stderr, "\r  processed %d frames (%.0fs)", frames, time.Since(start).Seconds())
	}

	stats, assetSize, err := o.writeOutput(src, outPath, video.EncodeOptions{
		Width:      width,
		Height:     height,
		FPSNum:     fpsNum,
		FPSDen:     fpsDen,
		OnProgress: onProgress,
	})
	if progressed {
		fmt.Fprintln(o.Stderr)
	}
	if err != nil {
		// Prefer ffmpeg's own message (bad path, unsupported codec, ...) over
		// the generic "no frames decoded" that follows an early EOF.
		if decoder != nil {
			if ferr := decoder.Wait(); ferr != nil {
				return fmt.Errorf("%w (ffmpeg: %v)", err, ferr)
			}
		}
		return err
	}

	// ffmpeg can still fail after the frame stream ends (bad container, codec
	// error late in the file); surface that instead of claiming success.
	if decoder != nil {
		if err := decoder.Wait(); err != nil {
			return fmt.Errorf("ffmpeg: %w", err)
		}
	}

	name := outPath
	if name == "-" {
		name = "stdout"
	}
	// Keep stdout clean when the asset itself is streamed there.
	summary := o.Stdout
	if outPath == "-" {
		summary = o.Stderr
	}
	fmt.Fprintf(summary, "wrote %s\n", name)
	fmt.Fprintf(summary, "  frames:   %d (%dx%d)\n", stats.FrameCount, stats.Width, stats.Height)
	fmt.Fprintf(summary, "  timing:   %.3f fps, %s\n", stats.FPS(), stats.Duration.Round(time.Millisecond))
	fmt.Fprintf(summary, "  rgb size: %.1f MiB\n", float64(stats.RGBBytes)/(1<<20))
	if assetSize > 0 {
		fmt.Fprintf(summary, "  asset:    %.2f MiB (gzip)\n", float64(assetSize)/(1<<20))
	}
	if !o.Preview && !o.Quiet {
		fmt.Fprintln(summary, "hint: pass -preview to print the first frame in the terminal.")
	}

	if o.Preview {
		return previewArt(o.Stdout, outPath)
	}
	return nil
}

func (o convertOptions) sourceSize(ctx context.Context) (int, int) {
	probe := o.Probe
	if probe == nil {
		probe = video.ProbeVideoSize
	}
	w, h, err := probe(ctx, o.Input)
	if err != nil || w <= 0 || h <= 0 {
		return 0, 0
	}
	return w, h
}

// writeOutput encodes src into outPath (or stdout) and returns the encoded
// statistics plus the size of the resulting gzip asset.
func (o convertOptions) writeOutput(src io.Reader, outPath string, opts video.EncodeOptions) (video.EncodeStats, int64, error) {
	if outPath == "-" {
		zw, err := gzip.NewWriterLevel(o.Stdout, gzip.BestCompression)
		if err != nil {
			return video.EncodeStats{}, 0, fmt.Errorf("gzip: %w", err)
		}
		stats, err := video.EncodeRGB24(zw, src, opts)
		if err != nil {
			_ = zw.Close()
			return stats, 0, err
		}
		if err := zw.Close(); err != nil {
			return stats, 0, fmt.Errorf("finish gzip: %w", err)
		}
		return stats, 0, nil
	}

	dir := filepath.Dir(outPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return video.EncodeStats{}, 0, fmt.Errorf("create output directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".rickroll-*.tmp")
	if err != nil {
		return video.EncodeStats{}, 0, fmt.Errorf("create output file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	zw, err := gzip.NewWriterLevel(tmp, gzip.BestCompression)
	if err != nil {
		_ = tmp.Close()
		return video.EncodeStats{}, 0, fmt.Errorf("gzip: %w", err)
	}
	stats, encErr := video.EncodeRGB24(zw, src, opts)
	if encErr != nil {
		_ = zw.Close()
		_ = tmp.Close()
		return stats, 0, encErr
	}
	if err := zw.Close(); err != nil {
		_ = tmp.Close()
		return stats, 0, fmt.Errorf("finish gzip: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return stats, 0, fmt.Errorf("set output permissions: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return stats, 0, fmt.Errorf("flush output file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return stats, 0, fmt.Errorf("close output file: %w", err)
	}
	if err := os.Rename(tmpName, outPath); err != nil {
		return stats, 0, fmt.Errorf("write %s: %w", outPath, err)
	}
	st, err := os.Stat(outPath)
	if err != nil {
		return stats, 0, nil
	}
	return stats, st.Size(), nil
}

// defaultOutputPath turns input.mp4 into input.rkf.gz in the same directory.
func defaultOutputPath(input string) string {
	if input == "-" {
		return "rickroll.rkf.gz"
	}
	base := strings.TrimSuffix(filepath.Base(input), filepath.Ext(input))
	if base == "" || base == "." {
		base = "rickroll"
	}
	return filepath.Join(filepath.Dir(input), base+".rkf.gz")
}

// resolveSize fills in a missing dimension from the source aspect ratio. Both
// dimensions are clamped to the frame format's limits and the pixel height is
// rounded up to an even number so half-block rendering stays aligned.
func resolveSize(width, height, srcW, srcH int) (int, int) {
	if srcW <= 0 || srcH <= 0 {
		srcW, srcH = 16, 9
	}
	if width <= 0 && height <= 0 {
		width = 100
	}
	if width <= 0 {
		width = int(math.Round(float64(height) * float64(srcW) / float64(srcH)))
	}
	if height <= 0 {
		height = int(math.Round(float64(width) * float64(srcH) / float64(srcW)))
	}
	if width < 1 {
		width = 1
	}
	if height < 2 {
		height = 2
	}
	if width > 512 {
		width = 512
	}
	if height > 511 {
		height = 512
	}
	if height%2 != 0 {
		height++
	}
	return width, height
}

// fpsFraction converts a decimal frame rate to the exact rational form stored
// in the frame header (12.5 becomes 25/2).
func fpsFraction(fps float64) (int, int, error) {
	if math.IsNaN(fps) || math.IsInf(fps, 0) || fps < 0.1 || fps > 100 {
		return 0, 0, fmt.Errorf("invalid frame rate %.3f: must be between 0.1 and 100", fps)
	}
	const scale = 1000
	num := int(math.Round(fps * scale))
	den := scale
	g := gcd(num, den)
	return num / g, den / g, nil
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	if a < 0 {
		return -a
	}
	return a
}

// previewArt paints the first frame of the generated asset on the terminal.
func previewArt(w io.Writer, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read generated asset: %w", err)
	}
	v, err := video.LoadCompressed(data)
	if err != nil {
		return fmt.Errorf("decode generated asset: %w", err)
	}
	lay := player.Layout{Cols: v.Width, Rows: v.Height / 2}
	if lay.Cols <= 0 || lay.Rows <= 0 {
		return errors.New("generated asset has invalid dimensions")
	}
	fmt.Fprintln(w)
	if _, err := w.Write(player.Render(v, 0, lay)); err != nil {
		return err
	}
	fmt.Fprintln(w)
	return nil
}
