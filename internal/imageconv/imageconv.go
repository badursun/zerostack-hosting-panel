// Package imageconv makes WebP images from JPEG and PNG. It only takes what it can convert without a
// visible change and says why it left the rest alone.
package imageconv

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"

	"github.com/gen2brain/webp"
)

// Why an image was left as it is.
const (
	SkipFormat     = "format"        // neither JPEG nor PNG, whatever its name says
	SkipAnimated   = "animated"      // APNG
	SkipTooLarge   = "too_large"     // would need too much memory
	SkipColors     = "color_profile" // a wide-gamut profile or CMYK: the colours would change
	SkipNoGain     = "not_smaller"
	SkipUnreadable = "unreadable"
)

const (
	// MaxBytes and MaxPixels bound one conversion. The encoder can need about 100 bytes per
	// pixel in the worst case (a 16-bit PNG), so 3 million pixels leaves room for the process
	// within a 512 MiB memory limit.
	MaxBytes  = 32 << 20
	MaxPixels = 3_000_000
	// jpegQuality is visually the same as a JPEG of the web's usual quality.
	jpegQuality = 82
	// minGain is the least saving worth another file, in percent.
	minGain = 10
	maxSide = 16383 // of the format
)

// Convert returns data as WebP: JPEG with a quality one does not see, PNG without any loss. skip is
// the reason when there is no result.
func Convert(data []byte) (out []byte, skip string) {
	// The encoder is translated WebAssembly, which panics where C would crash.
	defer func() {
		if recover() != nil {
			out, skip = nil, SkipUnreadable
		}
	}()
	if len(data) > MaxBytes {
		return nil, SkipTooLarge
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "jpeg" && format != "png" {
		return nil, SkipFormat
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxSide || cfg.Height > maxSide || cfg.Width*cfg.Height > MaxPixels {
		return nil, SkipTooLarge
	}
	var m meta
	if format == "jpeg" {
		m = jpegMeta(data)
	} else {
		m = pngMeta(data)
	}
	switch {
	case m.animated:
		return nil, SkipAnimated
	case m.profile != nil && !isSRGB(m.profile):
		return nil, SkipColors
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, SkipUnreadable
	}
	if _, cmyk := img.(*image.CMYK); cmyk {
		return nil, SkipColors
	}
	opt := webp.Options{Quality: jpegQuality, Method: 4}
	if format == "png" {
		opt = webp.Options{Lossless: true, Exact: true, Method: 4}
	}
	var buf bytes.Buffer
	if err := webp.Encode(&buf, upright(img, m.orientation), opt); err != nil {
		return nil, SkipUnreadable
	}
	if buf.Len() > len(data)*(100-minGain)/100 {
		return nil, SkipNoGain
	}
	return buf.Bytes(), ""
}

type meta struct {
	orientation int    // EXIF, 1 to 8; 0 when unknown
	profile     []byte // ICC, or its name in a PNG
	animated    bool
}

// isSRGB recognizes the usual sRGB profiles by their description, which is ASCII or UTF-16.
func isSRGB(profile []byte) bool {
	plain := bytes.ReplaceAll(profile, []byte{0}, nil)
	return bytes.Contains(plain, []byte("sRGB")) || bytes.Contains(plain, []byte("IEC61966-2.1")) || bytes.Contains(plain, []byte("IEC 61966-2-1"))
}

func jpegMeta(b []byte) (m meta) {
	for i := 2; i+4 <= len(b) && b[i] == 0xff; {
		marker := b[i+1]
		if marker == 0xda || marker == 0xd9 { // image data
			return m
		}
		if marker == 0xff { // filler
			i++
			continue
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			return m
		}
		seg := b[i+4 : i+2+n]
		switch {
		case marker == 0xe1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")):
			m.orientation = exifOrientation(seg[6:])
		case marker == 0xe2 && bytes.HasPrefix(seg, []byte("ICC_PROFILE\x00")) && len(seg) > 14:
			m.profile = append(m.profile, seg[14:]...)
		}
		i += 2 + n
	}
	return m
}

func exifOrientation(b []byte) int {
	if len(b) < 8 {
		return 0
	}
	var o binary.ByteOrder
	switch string(b[:2]) {
	case "II":
		o = binary.LittleEndian
	case "MM":
		o = binary.BigEndian
	default:
		return 0
	}
	at := uint64(o.Uint32(b[4:]))
	if at+2 > uint64(len(b)) {
		return 0
	}
	for i := range uint64(o.Uint16(b[at:])) {
		e := at + 2 + i*12
		if e+12 > uint64(len(b)) {
			return 0
		}
		if o.Uint16(b[e:]) == 0x0112 {
			if v := int(o.Uint16(b[e+8:])); v >= 1 && v <= 8 {
				return v
			}
			return 0
		}
	}
	return 0
}

func pngMeta(b []byte) (m meta) {
	for i := 8; i+12 <= len(b); {
		n := int(binary.BigEndian.Uint32(b[i:]))
		if n < 0 || i+12+n > len(b) {
			return m
		}
		data := b[i+8 : i+8+n]
		switch string(b[i+4 : i+8]) {
		case "acTL":
			m.animated = true
		case "iCCP":
			name, _, _ := bytes.Cut(data, []byte{0}) // the profile itself is compressed
			m.profile = append([]byte{' '}, name...)
		case "eXIf":
			m.orientation = exifOrientation(data)
		case "IDAT":
			return m
		}
		i += 12 + n
	}
	return m
}

// upright turns the image as its EXIF orientation says, since WebP is written without EXIF.
func upright(src image.Image, orientation int) image.Image {
	if orientation < 2 || orientation > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	in := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(in, in.Bounds(), src, b.Min, draw.Src)
	ow, oh := w, h
	if orientation >= 5 {
		ow, oh = h, w
	}
	out := image.NewNRGBA(image.Rect(0, 0, ow, oh))
	for y := range h {
		for x := range w {
			var dx, dy int
			switch orientation {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			copy(out.Pix[out.PixOffset(dx, dy):][:4], in.Pix[in.PixOffset(x, y):][:4])
		}
	}
	return out
}
