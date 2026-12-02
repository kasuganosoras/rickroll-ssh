// Package video implements the compact, embedded frame format used by the
// terminal player.
//
// A file starts with a 24-byte header followed by width*height bytes per
// frame. Each byte is an index into the xterm 256-colour palette. Frames are
// stored as raw palette indices so the animation is cheap to decode and play.
package video

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

const (
	// Magic identifies a rickroll frame file.
	Magic = "RKRL"
	// Version is the current frame-file version.
	Version = 1
	// HeaderSize is the exact number of bytes preceding the frame data.
	HeaderSize = 24
	// MaxDecodedSize protects the server from a malformed embedded asset.
	MaxDecodedSize = 128 << 20
)

// Video is a decoded terminal animation.
type Video struct {
	Width      int
	Height     int
	FPSNum     int
	FPSDen     int
	FrameCount int
	Duration   time.Duration
	Frames     []byte
}

// FrameDuration returns the presentation time of one frame.
func (v *Video) FrameDuration() time.Duration {
	if v.FPSNum <= 0 || v.FPSDen <= 0 {
		return 0
	}
	return time.Duration(float64(time.Second) * float64(v.FPSDen) / float64(v.FPSNum))
}

// Frame returns the palette indices for frame i. The returned slice aliases
// the video data and must not be modified.
func (v *Video) Frame(i int) []byte {
	sz := v.Width * v.Height
	return v.Frames[i*sz : (i+1)*sz]
}

// Parse decodes an uncompressed frame file.
func Parse(data []byte) (*Video, error) {
	if len(data) < HeaderSize {
		return nil, fmt.Errorf("frame data too short: %d bytes", len(data))
	}
	if string(data[:4]) != Magic {
		return nil, fmt.Errorf("bad frame magic %q", data[:4])
	}
	if data[4] != Version {
		return nil, fmt.Errorf("unsupported frame version %d", data[4])
	}

	w := int(binary.BigEndian.Uint16(data[8:10]))
	h := int(binary.BigEndian.Uint16(data[10:12]))
	fpsNum := int(binary.BigEndian.Uint16(data[12:14]))
	fpsDen := int(binary.BigEndian.Uint16(data[14:16]))
	count := int(binary.BigEndian.Uint32(data[16:20]))
	durationMS := int(binary.BigEndian.Uint32(data[20:24]))

	if w <= 0 || h <= 0 || w > 512 || h > 512 {
		return nil, fmt.Errorf("invalid frame dimensions %dx%d", w, h)
	}
	if fpsNum <= 0 || fpsDen <= 0 {
		return nil, fmt.Errorf("invalid frame rate %d/%d", fpsNum, fpsDen)
	}
	if count <= 0 {
		return nil, errors.New("frame file contains no frames")
	}
	frameSize := w * h
	if frameSize <= 0 || count > MaxDecodedSize/frameSize {
		return nil, errors.New("frame file is too large")
	}

	want := HeaderSize + frameSize*count
	if len(data) != want {
		return nil, fmt.Errorf("frame file size is %d, want %d", len(data), want)
	}

	duration := time.Duration(durationMS) * time.Millisecond
	if duration <= 0 {
		duration = time.Duration(float64(time.Second) * float64(count*fpsDen) / float64(fpsNum))
	}

	return &Video{
		Width:      w,
		Height:     h,
		FPSNum:     fpsNum,
		FPSDen:     fpsDen,
		FrameCount: count,
		Duration:   duration,
		Frames:     data[HeaderSize:],
	}, nil
}

// LoadCompressed decodes a gzip-compressed frame file.
func LoadCompressed(compressed []byte) (*Video, error) {
	zr, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("open embedded frame data: %w", err)
	}
	defer zr.Close()

	data, err := io.ReadAll(io.LimitReader(zr, MaxDecodedSize+1))
	if err != nil {
		return nil, fmt.Errorf("decompress frame data: %w", err)
	}
	if len(data) > MaxDecodedSize {
		return nil, errors.New("decompressed frame data is too large")
	}
	return Parse(data)
}

// EncodeHeader writes a frame-file header to dst.
func EncodeHeader(dst io.Writer, width, height, fpsNum, fpsDen, frameCount int, duration time.Duration) error {
	if width < 0 || width > 0xffff || height < 0 || height > 0xffff ||
		fpsNum < 0 || fpsNum > 0xffff || fpsDen < 0 || fpsDen > 0xffff ||
		frameCount < 0 {
		return errors.New("frame metadata out of range")
	}
	var hdr [HeaderSize]byte
	copy(hdr[0:4], Magic)
	hdr[4] = Version
	binary.BigEndian.PutUint16(hdr[8:10], uint16(width))
	binary.BigEndian.PutUint16(hdr[10:12], uint16(height))
	binary.BigEndian.PutUint16(hdr[12:14], uint16(fpsNum))
	binary.BigEndian.PutUint16(hdr[14:16], uint16(fpsDen))
	binary.BigEndian.PutUint32(hdr[16:20], uint32(frameCount))
	binary.BigEndian.PutUint32(hdr[20:24], uint32(duration/time.Millisecond))
	_, err := dst.Write(hdr[:])
	return err
}
