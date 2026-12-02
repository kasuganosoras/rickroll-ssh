package player

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The timestamped lyrics match the source video. This copy is embedded as a
// fallback; playback.lyrics_file can point at an external LRC file that is
// loaded at startup.
//
//go:embed lyrics.lrc
var embeddedLyrics string

// MaxLyricsSize guards against accidentally pointing lyrics_file at a huge
// non-LRC file.
const MaxLyricsSize = 4 << 20

var lrcLine = regexp.MustCompile(`^\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\](.*)$`)

// LyricLine is a single timestamped entry. An empty Text is a clear marker.
type LyricLine struct {
	At   time.Duration
	Text string
}

// Lyrics is a sorted LRC timeline.
type Lyrics struct {
	Lines []LyricLine
}

// LoadLyrics parses the embedded LRC file.
func LoadLyrics() (*Lyrics, error) {
	return ParseLyrics(strings.NewReader(embeddedLyrics))
}

// LoadLyricsFile parses an external LRC file.
func LoadLyricsFile(path string) (*Lyrics, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("read lyrics %q: %w", path, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("read lyrics %q: is a directory", path)
	}
	if info.Size() > MaxLyricsSize {
		return nil, fmt.Errorf("lyrics %q is too large: %d bytes (max %d)", path, info.Size(), MaxLyricsSize)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read lyrics %q: %w", path, err)
	}
	defer f.Close()
	l, err := ParseLyrics(f)
	if err != nil {
		return nil, fmt.Errorf("parse lyrics %q: %w", path, err)
	}
	return l, nil
}

// ParseLyrics parses LRC timestamps such as "[00:19.73]We're no strangers".
// Unrecognised metadata lines are ignored.
func ParseLyrics(r io.Reader) (*Lyrics, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	l := &Lyrics{}
	for lineNo, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" {
			continue
		}
		m := lrcLine.FindStringSubmatch(line)
		if m == nil {
			continue // [ar:...], [ti:...] and other metadata
		}
		at, err := parseLRCTime(m[1], m[2], m[3])
		if err != nil {
			return nil, fmt.Errorf("lyrics line %d: %w", lineNo+1, err)
		}
		l.Lines = append(l.Lines, LyricLine{At: at, Text: strings.TrimSpace(m[4])})
	}
	if len(l.Lines) == 0 {
		return nil, errors.New("lyrics contain no timestamped lines")
	}
	sort.SliceStable(l.Lines, func(i, j int) bool { return l.Lines[i].At < l.Lines[j].At })
	return l, nil
}

func parseLRCTime(mm, ss, fraction string) (time.Duration, error) {
	minutes, err := strconv.Atoi(mm)
	if err != nil {
		return 0, fmt.Errorf("invalid minutes %q", mm)
	}
	seconds, err := strconv.Atoi(ss)
	if err != nil || seconds >= 60 {
		return 0, fmt.Errorf("invalid seconds %q", ss)
	}
	var millis int
	if fraction != "" {
		switch len(fraction) {
		case 1:
			fraction += "00"
		case 2:
			fraction += "0"
		case 3:
			// already milliseconds
		default:
			fraction = fraction[:3]
		}
		millis, err = strconv.Atoi(fraction)
		if err != nil {
			return 0, fmt.Errorf("invalid fraction %q", fraction)
		}
	}
	return time.Duration(minutes)*time.Minute +
		time.Duration(seconds)*time.Second +
		time.Duration(millis)*time.Millisecond, nil
}

// At returns the current line and the next sung line at playback time t. Both
// are empty during instrumental gaps and before the first lyric.
func (l *Lyrics) At(t time.Duration) (current, next string) {
	if l == nil || len(l.Lines) == 0 {
		return "", ""
	}
	i := sort.Search(len(l.Lines), func(i int) bool { return l.Lines[i].At > t }) - 1
	if i < 0 || l.Lines[i].Text == "" {
		return "", ""
	}
	for j := i + 1; j < len(l.Lines); j++ {
		if l.Lines[j].Text != "" {
			return l.Lines[i].Text, l.Lines[j].Text
		}
	}
	return l.Lines[i].Text, ""
}

// EmbeddedLyrics returns the raw LRC text. It is useful for tests and for
// showing the lyrics file in documentation.
func EmbeddedLyrics() string { return embeddedLyrics }
