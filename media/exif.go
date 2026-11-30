package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/draw"
)

// readEXIFOrientation extracts the TIFF Orientation tag (0x0112) from JPEG APP1,
// PNG eXIf chunks, or WebP EXIF chunks. Returns 1 when absent or unreadable.
func readEXIFOrientation(raw []byte, mime string) int {
	switch mime {
	case "image/jpeg":
		return readJPEGEXIFOrientation(raw)
	case "image/png":
		return readPNGEXIFOrientation(raw)
	case "image/webp":
		return readWebPEXIFOrientation(raw)
	default:
		return 1
	}
}

func readJPEGEXIFOrientation(raw []byte) int {
	if len(raw) < 4 || raw[0] != 0xFF || raw[1] != 0xD8 {
		return 1
	}
	pos := 2
	for pos+4 <= len(raw) {
		if raw[pos] != 0xFF {
			break
		}
		marker := raw[pos+1]
		if marker == 0xDA || marker == 0xD9 { // SOS or EOI
			break
		}
		if marker == 0x00 || marker == 0xFF || (marker >= 0xD0 && marker <= 0xD7) {
			pos += 2
			continue
		}
		segLen := int(binary.BigEndian.Uint16(raw[pos+2 : pos+4]))
		if segLen < 2 || pos+2+segLen > len(raw) {
			break
		}
		if marker == 0xE1 {
			seg := raw[pos+4 : pos+2+segLen]
			if bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
				if o := parseTIFFOrientation(seg[6:]); o >= 1 && o <= 8 {
					return o
				}
			}
		}
		pos += 2 + segLen
	}
	return 1
}

func readPNGEXIFOrientation(raw []byte) int {
	if len(raw) < 8 {
		return 1
	}
	pos := 8
	for pos+12 <= len(raw) {
		chunkLen := int(binary.BigEndian.Uint32(raw[pos : pos+4]))
		chunkType := string(raw[pos+4 : pos+8])
		if chunkLen < 0 || pos+12+chunkLen > len(raw) {
			break
		}
		if chunkType == "eXIf" {
			if o := parseTIFFOrientation(raw[pos+8 : pos+8+chunkLen]); o >= 1 && o <= 8 {
				return o
			}
		}
		if chunkType == "IEND" {
			break
		}
		pos += 12 + chunkLen
	}
	return 1
}

func readWebPEXIFOrientation(raw []byte) int {
	if len(raw) < 12 {
		return 1
	}
	pos := 12
	for pos+8 <= len(raw) {
		chunkID := string(raw[pos : pos+4])
		chunkSize := int(binary.LittleEndian.Uint32(raw[pos+4 : pos+8]))
		if chunkSize < 0 || pos+8+chunkSize > len(raw) {
			break
		}
		if chunkID == "EXIF" {
			data := raw[pos+8 : pos+8+chunkSize]
			data = bytes.TrimPrefix(data, []byte("Exif\x00\x00"))
			if o := parseTIFFOrientation(data); o >= 1 && o <= 8 {
				return o
			}
		}
		padded := chunkSize + (chunkSize & 1)
		pos += 8 + padded
	}
	return 1
}

func parseTIFFOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(tiff[0:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	if order.Uint16(tiff[2:4]) != 42 {
		return 1
	}
	ifdOffset := int(order.Uint32(tiff[4:8]))
	if ifdOffset < 8 || ifdOffset+2 > len(tiff) {
		return 1
	}
	entries := int(order.Uint16(tiff[ifdOffset : ifdOffset+2]))
	for i := 0; i < entries; i++ {
		off := ifdOffset + 2 + i*12
		if off+12 > len(tiff) {
			break
		}
		tag := order.Uint16(tiff[off : off+2])
		if tag == 0x0112 {
			val := int(order.Uint16(tiff[off+8 : off+10]))
			if val >= 1 && val <= 8 {
				return val
			}
			return 1
		}
	}
	return 1
}

func applyOrientation(src image.Image, orientation int) image.Image {
	if orientation <= 1 || orientation > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	nrgba := toNRGBA(src)

	switch orientation {
	case 2: // flip horizontal
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.SetNRGBA(w-1-x, y, nrgba.NRGBAAt(x, y))
			}
		}
		return dst
	case 3: // rotate 180
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.SetNRGBA(w-1-x, h-1-y, nrgba.NRGBAAt(x, y))
			}
		}
		return dst
	case 4: // flip vertical
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.SetNRGBA(x, h-1-y, nrgba.NRGBAAt(x, y))
			}
		}
		return dst
	case 5: // transpose
		dst := image.NewNRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.SetNRGBA(y, x, nrgba.NRGBAAt(x, y))
			}
		}
		return dst
	case 6: // rotate 90 CW
		dst := image.NewNRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.SetNRGBA(h-1-y, x, nrgba.NRGBAAt(x, y))
			}
		}
		return dst
	case 7: // transverse
		dst := image.NewNRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.SetNRGBA(h-1-y, w-1-x, nrgba.NRGBAAt(x, y))
			}
		}
		return dst
	case 8: // rotate 270 CW (90 CCW)
		dst := image.NewNRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.SetNRGBA(y, w-1-x, nrgba.NRGBAAt(x, y))
			}
		}
		return dst
	default:
		return src
	}
}

func toNRGBA(src image.Image) *image.NRGBA {
	if n, ok := src.(*image.NRGBA); ok && n.Bounds().Min == (image.Point{}) {
		return n
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}
