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

// Resized is what Resize made: the image and its size, or why there is none. Width and Height
// are those of the result, or of the image as it is (turned upright) when it was left alone for
// being small enough or for a result that would not be smaller; 0 when unknown.
type Resized struct {
	Data          []byte
	Format        string // "webp", "jpeg" or "png"
	Width, Height int
	Skip          string
}

// Resize makes an image at most o.MaxSide pixels on its longest side, turned upright, as WebP
// or in its own format. It runs in the image worker like Convert, with the same limits and the
// same refusals (animation, wide-gamut colour, too large). A result that would not be smaller is
// refused with SkipNoGain.
func Resize(ctx context.Context, data []byte, o ResizeOptions) Resized {
	if len(data) > MaxBytes {
		return Resized{Skip: SkipTooLarge}
	}
	if o.MaxSide != 0 && (o.MaxSide < MinSide || o.MaxSide > MaxResizeSide) {
		return Resized{Skip: SkipUnreadable}
	}
	reply, err := workerproc.Run(ctx, workerproc.Request{
		Mode: "image", Arg: resizeArg(o), Timeout: imageWorkerTimeout,
		InputLimit: MaxBytes, OutputLimit: MaxBytes + 64, MemoryBytes: imageWorkerMemory,
	}, data)
	if err != nil {
		return Resized{Skip: workerErrorSkip(err)}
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

// The worker's reply: 'R' (result) or 'S' (skip), width and height as two big-endian uint16,
// the format's first letter (or 0), then the image or the skip reason.
func encodeResizeReply(r Resized) []byte {
	kind, body := byte('R'), r.Data
	if r.Skip != "" {
		kind, body = 'S', []byte(r.Skip)
	}
	f := byte(0)
	if r.Format != "" {
		f = r.Format[0]
	}
	out := []byte{kind, byte(r.Width >> 8), byte(r.Width), byte(r.Height >> 8), byte(r.Height), f}
	return append(out, body...)
}

func decodeResizeReply(reply []byte) Resized {
	if len(reply) < 6 || reply[0] != 'R' && reply[0] != 'S' {
		return Resized{Skip: SkipUnreadable}
	}
	r := Resized{Width: int(reply[1])<<8 | int(reply[2]), Height: int(reply[3])<<8 | int(reply[4])}
	if reply[0] == 'S' {
		r.Skip = string(reply[6:])
		return r
	}
	switch reply[5] {
	case 'w':
		r.Format = "webp"
	case 'j':
		r.Format = "jpeg"
	case 'p':
		r.Format = "png"
	default:
		return Resized{Skip: SkipUnreadable}
	}
	if len(reply) == 6 {
		return Resized{Skip: SkipUnreadable}
	}
	r.Data = reply[6:]
	return r
}

// resizeLocal does the work inside the worker child.
func resizeLocal(data []byte, o ResizeOptions) (res Resized) {
	defer func() {
		if recover() != nil {
			res = Resized{Skip: SkipUnreadable}
		}
	}()
	cfg, src, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || src != "jpeg" && src != "png" {
		return Resized{Skip: SkipFormat}
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxSide || cfg.Height > maxSide || !pixelBudgetAllows(cfg.Width, cfg.Height, src, data) {
		return Resized{Skip: SkipTooLarge}
	}
	var m meta
	if src == "jpeg" {
		m = jpegMeta(data)
	} else {
		m = pngMeta(data)
	}
	switch {
	case m.animated:
		return Resized{Skip: SkipAnimated}
	case m.profile != nil && !isSRGB(m.profile):
		return Resized{Skip: SkipColors}
	}
	uw, uh := cfg.Width, cfg.Height
	if m.orientation >= 5 && m.orientation <= 8 {
		uw, uh = uh, uw
	}
	tw, th := fitSide(uw, uh, o.MaxSide)
	if tw == uw && th == uh {
		if !o.WebP {
			return Resized{Width: uw, Height: uh, Skip: SkipNoChange}
		}
		out, skip := convertLocal(data) // the same WebP the panel's image action makes
		if skip != "" {
			return Resized{Width: uw, Height: uh, Skip: skip}
		}
		return Resized{Data: out, Format: "webp", Width: uw, Height: uh}
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Resized{Skip: SkipUnreadable}
	}
	if _, cmyk := img.(*image.CMYK); cmyk {
		return Resized{Skip: SkipColors}
	}
	small := downscale(img, m.orientation, tw, th)
	img = nil
	var buf bytes.Buffer
	var format string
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
		return Resized{Skip: SkipUnreadable}
	}
	if buf.Len() >= len(data) {
		return Resized{Width: uw, Height: uh, Skip: SkipNoGain}
	}
	return Resized{Data: buf.Bytes(), Format: format, Width: tw, Height: th}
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
