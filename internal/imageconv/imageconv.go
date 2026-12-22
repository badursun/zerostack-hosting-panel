// Package imageconv makes WebP images from JPEG and PNG. It only takes what it can convert without a
// visible change and says why it left the rest alone.
package imageconv

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gen2brain/webp"

	"github.com/badursun/zerostack-hosting-panel/internal/workerproc"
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
	// MaxBytes and MaxPixels reject only extreme inputs. A typical 24–48 MP photo fits; the
	// decoded working set has a smaller budget below.
	MaxBytes  = 64 << 20
	MaxPixels = 100_000_000
	// maxDecodedBytes bounds the decoded image and working planes. JPEG stays YUV and needs
	// about 3 bytes per pixel with its alpha plane; PNG needs 4, or 8 for a 16-bit source.
	maxDecodedBytes = 192 << 20
	// maxLosslessPixels keeps the lossless PNG encoder inside the same process budget. Larger
	// PNG photos are converted with loss at a high quality and reported as such.
	maxLosslessPixels = 4_000_000
	// jpegQuality is visually the same as a JPEG of the web's usual quality.
	jpegQuality = 82
	// pngLossyQuality is used only for PNG images too large for the lossless encoder.
	pngLossyQuality = 90
	// minGain is the least saving worth another file, in percent.
	minGain = 10
	maxSide = 16383 // of the format

	imageWorkerMemory  = 768 << 20
	imageWorkerTimeout = 120 * time.Second
)

func init() {
	workerproc.Main("image", MaxBytes, imageWorkerMemory, func(_ string, data []byte) ([]byte, error) {
		out, skip, lossy := convertLocal(data)
		return encodeWorkerReply(out, skip, lossy), nil
	})
}

// Convert returns data as WebP: JPEG with a quality one does not see; PNG lossless while its
// encoder fits the memory budget, and lossy for very large images. A 16-bit source is reduced to
// 8 bits first. skip is the reason when there is no result.
func Convert(data []byte) (out []byte, skip string) {
	out, skip, _ = ConvertContext(context.Background(), data)
	return out, skip
}

// ConvertContext is Convert with cancellation. lossy is true when a large PNG was converted at a
// loss because the lossless encoder would not fit the process memory budget.
func ConvertContext(ctx context.Context, data []byte) (out []byte, skip string, lossy bool) {
	if len(data) > MaxBytes {
		return nil, SkipTooLarge, false
	}
	reply, err := workerproc.Run(ctx, workerproc.Request{
		Mode: "image", Timeout: imageWorkerTimeout,
		InputLimit: MaxBytes, OutputLimit: MaxBytes + 64, MemoryBytes: imageWorkerMemory,
	}, data)
	if err != nil {
		if errors.Is(err, workerproc.ErrTimeout) || errors.Is(err, workerproc.ErrOutputTooLarge) ||
			strings.Contains(err.Error(), "out of memory") || strings.Contains(err.Error(), "cannot allocate memory") {
			return nil, SkipTooLarge, false
		}
		return nil, SkipUnreadable, false
	}
	out, skip, lossy = decodeWorkerReply(reply)
	if skip == "" && len(out) == 0 {
		return nil, SkipUnreadable, false
	}
	return out, skip, lossy
}

func encodeWorkerReply(out []byte, skip string, lossy bool) []byte {
	if skip != "" {
		return append([]byte{'S'}, skip...)
	}
	reply := make([]byte, 1+len(out))
	if lossy {
		reply[0] = 'L'
	} else {
		reply[0] = 'O'
	}
	copy(reply[1:], out)
	return reply
}

func decodeWorkerReply(reply []byte) (out []byte, skip string, lossy bool) {
	if len(reply) == 0 {
		return nil, SkipUnreadable, false
	}
	switch reply[0] {
	case 'O', 'L':
		return reply[1:], "", reply[0] == 'L'
	case 'S':
		return nil, string(reply[1:]), false
	default:
		return nil, SkipUnreadable, false
	}
}

// convertLocal does the work inside the worker child.
func convertLocal(data []byte) (out []byte, skip string, lossy bool) {
	// The encoder is translated WebAssembly, which panics where C would crash.
	defer func() {
		if recover() != nil {
			out, skip, lossy = nil, SkipUnreadable, false
		}
	}()
	if len(data) > MaxBytes {
		return nil, SkipTooLarge, false
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "jpeg" && format != "png" {
		return nil, SkipFormat, false
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxSide || cfg.Height > maxSide {
		return nil, SkipTooLarge, false
	}
	pixels := int64(cfg.Width) * int64(cfg.Height)
	if !pixelBudgetAllows(cfg.Width, cfg.Height, format, data) {
		return nil, SkipTooLarge, false
	}
	var m meta
	if format == "jpeg" {
		m = jpegMeta(data)
	} else {
		m = pngMeta(data)
	}
	switch {
	case m.animated:
		return nil, SkipAnimated, false
	case m.profile != nil && !isSRGB(m.profile):
		return nil, SkipColors, false
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, SkipUnreadable, false
	}
	if _, cmyk := img.(*image.CMYK); cmyk {
		return nil, SkipColors, false
	}
	var buf bytes.Buffer
	if format == "png" && pixels <= maxLosslessPixels {
		// Small PNGs stay lossless.
		if err := encodeWebP(&buf, upright(img, m.orientation), webp.Options{Lossless: true, Exact: true, Method: 4}, false); err != nil {
			return nil, SkipUnreadable, false
		}
		if buf.Len() > len(data)*(100-minGain)/100 {
			return nil, SkipNoGain, false
		}
		return buf.Bytes(), "", false
	}
	var encoded *image.NYCbCrA
	shareSource := false
	if format == "jpeg" {
		if encoded = reusableYCbCr420(img, m.orientation); encoded != nil {
			shareSource = true
		}
	}
	if encoded == nil {
		encoded = ycbcrAFromImage(img, m.orientation)
	}
	if encoded == nil {
		return nil, SkipUnreadable, false
	}
	img = nil
	if !shareSource {
		runtime.GC()
	}
	quality := jpegQuality
	if format == "png" {
		quality = pngLossyQuality
	}
	if err := encodeWebP(&buf, encoded, webp.Options{Quality: quality, Method: 4}, true); err != nil {
		return nil, SkipUnreadable, false
	}
	if buf.Len() > len(data)*(100-minGain)/100 {
		return nil, SkipNoGain, false
	}
	return buf.Bytes(), "", format == "png"
}

// encodeWebP runs the encoder; for large images it asks the Go collector to keep less garbage
// while the WebAssembly memory grows.
func encodeWebP(buf *bytes.Buffer, img image.Image, opt webp.Options, lowerGC bool) error {
	if lowerGC {
		prev := debug.SetGCPercent(20)
		defer debug.SetGCPercent(prev)
	}
	return webp.Encode(buf, img, opt)
}

// pixelBudgetAllows rejects only extreme dimensions or decoded working sets.
func pixelBudgetAllows(width, height int, format string, data []byte) bool {
	if width <= 0 || height <= 0 {
		return false
	}
	pixels := int64(width) * int64(height)
	return pixels <= MaxPixels && pixels*decodedBytesPerPixel(format, data) <= maxDecodedBytes
}

// decodedBytesPerPixel estimates the memory a decoded source needs together with the planes
// used for encoding. JPEG stays YUV (plus the alpha plane); PNG is RGBA or RGBA64.
func decodedBytesPerPixel(format string, data []byte) int64 {
	if format == "jpeg" {
		return 3
	}
	if is16BitPNG(data) {
		return 8
	}
	return 4
}

// is16BitPNG reads the IHDR bit depth from the PNG header.
func is16BitPNG(data []byte) bool {
	if len(data) < 26 || !bytes.Equal(data[:8], []byte("\x89PNG\r\n\x1a\n")) || string(data[12:16]) != "IHDR" {
		return false
	}
	return data[24] == 16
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
