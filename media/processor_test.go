package media_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/deepteams/webp"
	"github.com/thiagoB-Labs/labs-kit/media"
)

func makeTestImage(w, h int) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x * 255) / max(w, 1)),
				G: uint8((y * 255) / max(h, 1)),
				B: uint8(((x + y) * 127) / max(w+h, 1)),
				A: 255,
			})
		}
	}
	return img
}

func makeMarkerImage(w, h int) image.Image {
	// Top-left quadrant red, top-right green, bottom-left blue, bottom-right white.
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var c color.NRGBA
			switch {
			case x < w/2 && y < h/2:
				c = color.NRGBA{R: 255, G: 0, B: 0, A: 255}
			case x >= w/2 && y < h/2:
				c = color.NRGBA{R: 0, G: 255, B: 0, A: 255}
			case x < w/2 && y >= h/2:
				c = color.NRGBA{R: 0, G: 0, B: 255, A: 255}
			default:
				c = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func encodeJPEG(t *testing.T, img image.Image, q int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: q}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func encodeWebP(t *testing.T, img image.Image, q float32) []byte {
	t.Helper()
	var buf bytes.Buffer
	opts := webp.DefaultOptions()
	opts.Quality = q
	if err := webp.Encode(&buf, img, opts); err != nil {
		t.Fatalf("webp.Encode: %v", err)
	}
	return buf.Bytes()
}

// injectJPEGExifOrientation inserts an APP1 Exif segment with Orientation tag right after SOI (FF D8).
func injectJPEGExifOrientation(t *testing.T, jpg []byte, orientation uint16, bigEndian bool) []byte {
	t.Helper()
	if len(jpg) < 2 || jpg[0] != 0xFF || jpg[1] != 0xD8 {
		t.Fatal("not a valid JPEG")
	}
	var order binary.ByteOrder = binary.LittleEndian
	endianTag := []byte{'I', 'I'}
	if bigEndian {
		order = binary.BigEndian
		endianTag = []byte{'M', 'M'}
	}

	// Build minimal TIFF header + IFD0 with 1 entry (0x0112 SHORT count=1 value=orientation)
	tiff := make([]byte, 26)
	copy(tiff[0:2], endianTag)
	order.PutUint16(tiff[2:4], 42) // TIFF magic
	order.PutUint32(tiff[4:8], 8)  // offset to IFD0
	order.PutUint16(tiff[8:10], 1) // 1 entry
	order.PutUint16(tiff[10:12], 0x0112)
	order.PutUint16(tiff[12:14], 3) // SHORT
	order.PutUint32(tiff[14:18], 1) // count 1
	order.PutUint16(tiff[18:20], orientation)
	order.PutUint32(tiff[22:26], 0) // next IFD = 0

	payload := append([]byte("Exif\x00\x00"), tiff...)
	segLen := uint16(len(payload) + 2)
	app1 := make([]byte, 4+len(payload))
	app1[0] = 0xFF
	app1[1] = 0xE1
	binary.BigEndian.PutUint16(app1[2:4], segLen)
	copy(app1[4:], payload)

	out := make([]byte, 0, len(jpg)+len(app1))
	out = append(out, jpg[:2]...)
	out = append(out, app1...)
	out = append(out, jpg[2:]...)
	return out
}

func TestProcessRejectsInvalidInputs(t *testing.T) {
	ctx := context.Background()

	t.Run("empty", func(t *testing.T) {
		_, err := media.Process(ctx, nil, media.ProfilePhoto)
		if !errors.Is(err, media.ErrEmpty) {
			t.Fatalf("expected ErrEmpty, got %v", err)
		}
	})

	t.Run("too_large_raw", func(t *testing.T) {
		oversize := make([]byte, media.ProfilePhoto.MaxRawBytes+1)
		copy(oversize, []byte{0xFF, 0xD8, 0xFF})
		_, err := media.Process(ctx, oversize, media.ProfilePhoto)
		if !errors.Is(err, media.ErrTooLarge) {
			t.Fatalf("expected ErrTooLarge, got %v", err)
		}
	})

	t.Run("svg_disguised", func(t *testing.T) {
		svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
		_, err := media.Process(ctx, svg, media.ProfilePhoto)
		if !errors.Is(err, media.ErrInvalidType) {
			t.Fatalf("expected ErrInvalidType for SVG, got %v", err)
		}
	})

	t.Run("html_disguised", func(t *testing.T) {
		html := []byte(`<!DOCTYPE html><html><body>hi</body></html>`)
		_, err := media.Process(ctx, html, media.ProfilePhoto)
		if !errors.Is(err, media.ErrInvalidType) {
			t.Fatalf("expected ErrInvalidType for HTML, got %v", err)
		}
	})

	t.Run("gif_rejected", func(t *testing.T) {
		var buf bytes.Buffer
		_ = gif.Encode(&buf, makeTestImage(10, 10), nil)
		_, err := media.Process(ctx, buf.Bytes(), media.ProfilePhoto)
		if !errors.Is(err, media.ErrInvalidType) {
			t.Fatalf("expected ErrInvalidType for GIF, got %v", err)
		}
	})

	t.Run("excessive_dimensions_bomb_guard", func(t *testing.T) {
		// Minimal valid PNG header with 9000x9000 IHDR (fails DecodeConfig before Decode)
		var buf bytes.Buffer
		_ = png.Encode(&buf, makeTestImage(4, 4))
		raw := buf.Bytes()
		// PNG IHDR starts at byte 8 (len 4, "IHDR" 4, width 4 at 16..20, height 4 at 20..24, CRC at 29..33)
		binary.BigEndian.PutUint32(raw[16:20], 9000)
		binary.BigEndian.PutUint32(raw[20:24], 9000)
		binary.BigEndian.PutUint32(raw[29:33], crc32.ChecksumIEEE(raw[12:29]))
		_, err := media.Process(ctx, raw, media.ProfilePhoto)
		if !errors.Is(err, media.ErrInvalidDimensions) {
			t.Fatalf("expected ErrInvalidDimensions, got %v", err)
		}
	})
}

func TestProcessValidFormatsAndProfiles(t *testing.T) {
	ctx := context.Background()

	t.Run("jpeg_resize_without_enlargement_false_downscales", func(t *testing.T) {
		raw := encodeJPEG(t, makeTestImage(1600, 1200), 90)
		res, err := media.Process(ctx, raw, media.ProfilePhoto)
		if err != nil {
			t.Fatalf("Process failed: %v", err)
		}
		if res.MimeType != "image/webp" {
			t.Fatalf("expected image/webp, got %s", res.MimeType)
		}
		if res.Width != 1080 || res.Height != 810 {
			t.Fatalf("expected 1080x810, got %dx%d", res.Width, res.Height)
		}
		if res.SizeBytes == 0 || res.SizeBytes != len(res.Data) || res.SizeBytes > media.ProfilePhoto.MaxBytes {
			t.Fatalf("unexpected sizeBytes: %d (max %d)", res.SizeBytes, media.ProfilePhoto.MaxBytes)
		}
		if len(res.SHA256) != 64 || strings.ToLower(res.SHA256) != res.SHA256 {
			t.Fatalf("invalid sha256: %q", res.SHA256)
		}
		if !bytes.HasPrefix(res.Data, []byte("RIFF")) || !bytes.Equal(res.Data[8:12], []byte("WEBP")) {
			t.Fatalf("output is not RIFF/WEBP")
		}
	})

	t.Run("png_smaller_than_max_dim_not_enlarged", func(t *testing.T) {
		raw := encodePNG(t, makeTestImage(400, 300))
		res, err := media.Process(ctx, raw, media.ProfilePhoto)
		if err != nil {
			t.Fatalf("Process failed: %v", err)
		}
		if res.Width != 400 || res.Height != 300 {
			t.Fatalf("expected 400x300 (no enlargement), got %dx%d", res.Width, res.Height)
		}
	})

	t.Run("webp_input_label_profile", func(t *testing.T) {
		raw := encodeWebP(t, makeTestImage(1800, 900), 85)
		res, err := media.Process(ctx, raw, media.ProfileLabel)
		if err != nil {
			t.Fatalf("Process failed: %v", err)
		}
		if res.Width != 1440 || res.Height != 720 {
			t.Fatalf("expected 1440x720, got %dx%d", res.Width, res.Height)
		}
		if res.SizeBytes > media.ProfileLabel.MaxBytes {
			t.Fatalf("exceeded label maxBytes: %d", res.SizeBytes)
		}
	})
}

func TestProcessEXIFOrientationAndMetadataStrip(t *testing.T) {
	ctx := context.Background()
	// 80x40 marker image with Orientation=6 (rotate 90 CW) -> output should be 40x80
	base := encodeJPEG(t, makeMarkerImage(80, 40), 95)

	for _, tc := range []struct {
		name        string
		orientation uint16
		bigEndian   bool
		wantW       int
		wantH       int
	}{
		{"rot90_cw_le", 6, false, 40, 80},
		{"rot90_ccw_be", 8, true, 40, 80},
		{"rot180_le", 3, false, 80, 40},
		{"flip_h_le", 2, false, 80, 40},
		{"transpose_le", 5, false, 40, 80},
		{"transverse_be", 7, true, 40, 80},
		{"flip_v_le", 4, false, 80, 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jpg := injectJPEGExifOrientation(t, base, tc.orientation, tc.bigEndian)
			res, err := media.Process(ctx, jpg, media.ProfilePhoto)
			if err != nil {
				t.Fatalf("Process failed: %v", err)
			}
			if res.Width != tc.wantW || res.Height != tc.wantH {
				t.Fatalf("expected %dx%d, got %dx%d", tc.wantW, tc.wantH, res.Width, res.Height)
			}
			// Ensure EXIF chunk was stripped in WebP output
			if bytes.Contains(res.Data, []byte("Exif")) || bytes.Contains(res.Data, []byte("EXIF")) {
				t.Fatalf("expected EXIF metadata to be stripped")
			}
		})
	}
}

func TestProfileByName(t *testing.T) {
	for _, name := range []string{"photo", "foto", "meal", "label", "doc"} {
		if _, ok := media.ProfileByName(name); !ok {
			t.Fatalf("expected profile %q to exist", name)
		}
	}
	if _, ok := media.ProfileByName("unknown"); ok {
		t.Fatal("expected unknown profile to return false")
	}
}

func TestProcessorContextCancelAndZeroConcurrency(t *testing.T) {
	p := media.NewProcessor(0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	raw := encodeJPEG(t, makeTestImage(40, 40), 80)
	if _, err := p.Process(ctx, raw, media.Profile{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}
