package imageconv

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"strconv"
	"strings"

	"github.com/gen2brain/webp"

	"github.com/badursun/zerostack-hosting-panel/internal/workerproc"
)

// SkipNoChange: the image is already within the size asked for and no other format was asked.
const SkipNoChange = "no_change"

// MinSide and MaxResizeSide bound the longest side Resize accepts.
const (
	MinSide       = 64
	MaxResizeSide = 8192
)

// ResizeOptions says what Resize makes.
type ResizeOptions struct {
	MaxSide int  // longest side at most this many pixels; 0 keeps the size
	WebP    bool // write WebP (JPEG lossy, PNG lossless) instead of the source format
}

// Resize makes an image at most o.MaxSide pixels on its longest side, turned upright, as WebP
// or in its own format. It runs in the image worker like Convert, with the same limits and the
// same refusals (animation, wide-gamut colour, too large). format is "webp", "jpeg" or "png".
// A result that would not be smaller is refused with SkipNoGain.
func Resize(ctx context.Context, data []byte, o ResizeOptions) (out []byte, format, skip string) {
	if len(data) > MaxBytes {
		return nil, "", SkipTooLarge
	}
	if o.MaxSide != 0 && (o.MaxSide < MinSide || o.MaxSide > MaxResizeSide) {
		return nil, "", SkipUnreadable
	}
	reply, err := workerproc.Run(ctx, workerproc.Request{
		Mode: "image", Arg: resizeArg(o), Timeout: imageWorkerTimeout,
		InputLimit: MaxBytes, OutputLimit: MaxBytes + 64, MemoryBytes: imageWorkerMemory,
	}, data)
	if err != nil {
		return nil, "", workerErrorSkip(err)
	}
	return decodeResizeReply(reply)
}

func resizeArg(o ResizeOptions) string {
	w := 0
	if o.WebP {
		w = 1
	}
	return fmt.Sprintf("resize:%d:%d", o.MaxSide, w)
}

func parseResizeArg(arg string) (ResizeOptions, bool) {
	rest, ok := strings.CutPrefix(arg, "resize:")
	if !ok {
		return ResizeOptions{}, false
	}
	side, webpFlag, _ := strings.Cut(rest, ":")
	n, err := strconv.Atoi(side)
	if err != nil || n < 0 || n > MaxResizeSide {
		return ResizeOptions{}, false
	}
	return ResizeOptions{MaxSide: n, WebP: webpFlag == "1"}, true
}

func encodeResizeReply(out []byte, format, skip string) []byte {
	if skip != "" {
		return append([]byte{'S'}, skip...)
	}
	return append([]byte{'R', format[0]}, out...)
}

func decodeResizeReply(reply []byte) (out []byte, format, skip string) {
	if len(reply) >= 1 && reply[0] == 'S' {
		return nil, "", string(reply[1:])
	}
	if len(reply) < 3 || reply[0] != 'R' {
		return nil, "", SkipUnreadable
	}
	switch reply[1] {
	case 'w':
		format = "webp"
	case 'j':
		format = "jpeg"
	case 'p':
		format = "png"
	default:
		return nil, "", SkipUnreadable
	}
	return reply[2:], format, ""
}

// resizeLocal does the work inside the worker child.
func resizeLocal(data []byte, o ResizeOptions) (out []byte, format, skip string) {
	defer func() {
		if recover() != nil {
			out, format, skip = nil, "", SkipUnreadable
		}
	}()
	cfg, src, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || src != "jpeg" && src != "png" {
		return nil, "", SkipFormat
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxSide || cfg.Height > maxSide || !pixelBudgetAllows(cfg.Width, cfg.Height, src, data) {
		return nil, "", SkipTooLarge
	}
	var m meta
	if src == "jpeg" {
		m = jpegMeta(data)
	} else {
		m = pngMeta(data)
	}
	switch {
	case m.animated:
		return nil, "", SkipAnimated
	case m.profile != nil && !isSRGB(m.profile):
		return nil, "", SkipColors
	}
	uw, uh := cfg.Width, cfg.Height
	if m.orientation >= 5 && m.orientation <= 8 {
		uw, uh = uh, uw
	}
	tw, th := fitSide(uw, uh, o.MaxSide)
	if tw == uw && th == uh {
		if !o.WebP {
			return nil, "", SkipNoChange
		}
		out, skip := convertLocal(data) // the same WebP the panel's image action makes
		return out, "webp", skip
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", SkipUnreadable
	}
	if _, cmyk := img.(*image.CMYK); cmyk {
		return nil, "", SkipColors
	}
	small := downscale(img, m.orientation, tw, th)
	img = nil
	var buf bytes.Buffer
	switch {
	case o.WebP && src == "jpeg":
		format = "webp"
		err = encodeWebP(&buf, ycbcrAFromImage(small, 1), webp.Options{Quality: jpegQuality, Method: 4}, false)
	case o.WebP:
		format = "webp"
		err = encodeWebP(&buf, small, webp.Options{Lossless: true, Exact: true, Method: 4}, false)
	case src == "jpeg":
		format = "jpeg"
		err = jpeg.Encode(&buf, small, &jpeg.Options{Quality: jpegQuality})
	default:
		format = "png"
		err = (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&buf, small)
	}
	if err != nil {
		return nil, "", SkipUnreadable
	}
	if buf.Len() >= len(data) {
		return nil, "", SkipNoGain
	}
	return buf.Bytes(), format, ""
}

// fitSide returns w×h scaled so that the longest side is at most side (0: unchanged).
func fitSide(w, h, side int) (int, int) {
	if side <= 0 || max(w, h) <= side {
		return w, h
	}
	if w >= h {
		return side, max(1, (h*side+w/2)/w)
	}
	return max(1, (w*side+h/2)/h), side
}

// downscale makes a tw×th copy of src turned upright, each target pixel the average of the
// source pixels under it (alpha-weighted), reading the source once without a full-size copy.
func downscale(src image.Image, orientation, tw, th int) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	uw, uh := w, h
	if orientation >= 5 && orientation <= 8 {
		uw, uh = h, w
	}
	at := sourceFor(src).at
	out := image.NewNRGBA(image.Rect(0, 0, tw, th))
	for ty := range th {
		y0, y1 := ty*uh/th, (ty+1)*uh/th
		y1 = max(y1, y0+1)
		for tx := range tw {
			x0, x1 := tx*uw/tw, (tx+1)*uw/tw
			x1 = max(x1, x0+1)
			var r, g, bl, a, n uint64
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					sx, sy := unrotate(x, y, w, h, orientation)
					pr, pg, pb, pa := at(sx, sy)
					r += uint64(pr) * uint64(pa)
					g += uint64(pg) * uint64(pa)
					bl += uint64(pb) * uint64(pa)
					a += uint64(pa)
					n++
				}
			}
			i := out.PixOffset(tx, ty)
			if a > 0 {
				out.Pix[i], out.Pix[i+1], out.Pix[i+2] = uint8((r+a/2)/a), uint8((g+a/2)/a), uint8((bl+a/2)/a)
			}
			out.Pix[i+3] = uint8((a + n/2) / n)
		}
	}
	return out
}
