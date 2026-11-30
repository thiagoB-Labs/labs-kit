package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"

	"github.com/deepteams/webp"
	"golang.org/x/image/draw"
)

var (
	ErrEmpty             = errors.New("media: empty input")
	ErrTooLarge          = errors.New("media: payload exceeds size limit")
	ErrInvalidType       = errors.New("media: unsupported or invalid image type")
	ErrInvalidDimensions = errors.New("media: image dimensions out of bounds")
)

// Result holds the processed WebP bytes and metadata.
type Result struct {
	Data      []byte
	MimeType  string
	SHA256    string
	Width     int
	Height    int
	SizeBytes int
}

// Processor validates, normalizes, resizes, and encodes images to WebP.
type Processor struct {
	sem chan struct{}
}

// NewProcessor creates a Processor with bounded concurrency (defaults to 2).
func NewProcessor(maxConcurrent int) *Processor {
	if maxConcurrent <= 0 {
		maxConcurrent = 2
	}
	return &Processor{
		sem: make(chan struct{}, maxConcurrent),
	}
}

var defaultProcessor = NewProcessor(2)

// Process runs the default Processor on raw image bytes.
func Process(ctx context.Context, raw []byte, profile Profile) (Result, error) {
	return defaultProcessor.Process(ctx, raw, profile)
}

// DetectMime validates the first 12 magic bytes for JPEG, PNG, or WebP.
func DetectMime(raw []byte) (string, error) {
	if len(raw) == 0 {
		return "", ErrEmpty
	}
	if len(raw) >= 3 && raw[0] == 0xFF && raw[1] == 0xD8 && raw[2] == 0xFF {
		return "image/jpeg", nil
	}
	if len(raw) >= 8 && bytes.Equal(raw[:8], []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}) {
		return "image/png", nil
	}
	if len(raw) >= 12 && bytes.Equal(raw[:4], []byte("RIFF")) && bytes.Equal(raw[8:12], []byte("WEBP")) {
		return "image/webp", nil
	}
	return "", ErrInvalidType
}

// Process validates, decodes, orients, resizes, and encodes raw into WebP.
func (p *Processor) Process(ctx context.Context, raw []byte, profile Profile) (Result, error) {
	if profile.MaxRawBytes <= 0 {
		profile.MaxRawBytes = DefaultMaxRawBytes
	}
	if profile.MaxDimension <= 0 {
		profile.MaxDimension = DefaultMaxDimension
	}
	if profile.MaxPixels <= 0 {
		profile.MaxPixels = DefaultMaxPixels
	}
	if profile.MaxDim <= 0 {
		profile.MaxDim = ProfilePhoto.MaxDim
	}
	if profile.MaxBytes <= 0 {
		profile.MaxBytes = ProfilePhoto.MaxBytes
	}
	if profile.TargetBytes <= 0 {
		profile.TargetBytes = profile.MaxBytes
	}
	if profile.InitialQuality <= 0 {
		profile.InitialQuality = 75
	}
	if profile.FallbackQuality <= 0 {
		profile.FallbackQuality = 68
	}

	if len(raw) == 0 {
		return Result{}, ErrEmpty
	}
	if len(raw) > profile.MaxRawBytes {
		return Result{}, fmt.Errorf("%w: input %d > %d", ErrTooLarge, len(raw), profile.MaxRawBytes)
	}

	mime, err := DetectMime(raw)
	if err != nil {
		return Result{}, err
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidType, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 ||
		cfg.Width > profile.MaxDimension || cfg.Height > profile.MaxDimension ||
		int64(cfg.Width)*int64(cfg.Height) > profile.MaxPixels {
		return Result{}, fmt.Errorf("%w: %dx%d", ErrInvalidDimensions, cfg.Width, cfg.Height)
	}

	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	select {
	case p.sem <- struct{}{}:
		defer func() { <-p.sem }()
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}

	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidType, err)
	}

	orientation := readEXIFOrientation(raw, mime)
	oriented := applyOrientation(img, orientation)

	type step struct {
		maxDim  int
		quality float32
		check   string
	}
	steps := []step{
		{maxDim: profile.MaxDim, quality: profile.InitialQuality, check: "target"},
		{maxDim: profile.MaxDim, quality: profile.FallbackQuality, check: "max"},
		{maxDim: int(math.Round(float64(profile.MaxDim) * 0.80)), quality: 55, check: "max"},
		{maxDim: int(math.Round(float64(profile.MaxDim) * 0.65)), quality: 45, check: "max"},
	}

	var encoded []byte
	var outW, outH int
	for _, s := range steps {
		resized := resizeFitInside(oriented, s.maxDim)
		b := resized.Bounds()
		outW, outH = b.Dx(), b.Dy()
		encoded, err = encodeWebPLossy(resized, s.quality)
		if err != nil {
			return Result{}, err
		}
		limit := profile.MaxBytes
		if s.check == "target" {
			limit = profile.TargetBytes
		}
		if len(encoded) <= limit {
			return buildResult(encoded, outW, outH), nil
		}
	}

	if len(encoded) <= profile.MaxBytes {
		return buildResult(encoded, outW, outH), nil
	}
	return Result{}, fmt.Errorf("%w: output %d > %d", ErrTooLarge, len(encoded), profile.MaxBytes)
}

func buildResult(data []byte, w, h int) Result {
	sum := sha256.Sum256(data)
	return Result{
		Data:      data,
		MimeType:  "image/webp",
		SHA256:    hex.EncodeToString(sum[:]),
		Width:     w,
		Height:    h,
		SizeBytes: len(data),
	}
}

func resizeFitInside(src image.Image, maxDim int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if maxDim <= 0 || (w <= maxDim && h <= maxDim) {
		return src
	}
	var newW, newH int
	if w >= h {
		newW = maxDim
		newH = max(1, int(math.Round(float64(h)*float64(maxDim)/float64(w))))
	} else {
		newH = maxDim
		newW = max(1, int(math.Round(float64(w)*float64(maxDim)/float64(h))))
	}
	dst := image.NewNRGBA(image.Rect(0, 0, newW, newH))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	return dst
}

func encodeWebPLossy(img image.Image, quality float32) ([]byte, error) {
	opts := webp.DefaultOptions()
	opts.Lossless = false
	opts.Quality = quality
	var buf bytes.Buffer
	if err := webp.Encode(&buf, img, opts); err != nil {
		return nil, fmt.Errorf("media: webp encode: %w", err)
	}
	return buf.Bytes(), nil
}
