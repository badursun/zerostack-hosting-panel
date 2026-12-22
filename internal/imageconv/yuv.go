package imageconv

import (
	"image"
	"image/color"
)

// Go's YCbCr planes are full range, while WebP's YUV input is limited range (Y 16..235,
// Cb/Cr 16..240) centred at 128. Scale values before handing them to the encoder.
func limitedY(v byte) byte { return byte(16 + (int(v)*219+127)/255) }

func limitedC(v byte) byte {
	d := int(v) - 128
	n := d * 224
	if n >= 0 {
		return byte(128 + (n+127)/255)
	}
	return byte(128 - (-n+127)/255)
}

// WebP lossy encoding works directly on YUV420. Building those planes ourselves keeps a large
// photo from having several full-size RGBA copies in memory at once.

type pixelSource struct {
	opaque bool
	at     func(x, y int) (r, g, b, a uint8)
}

func sourceFor(img image.Image) pixelSource {
	b := img.Bounds()
	x0, y0 := b.Min.X, b.Min.Y
	opaque := isOpaque(img)
	switch m := img.(type) {
	case *image.YCbCr:
		return pixelSource{true, func(x, y int) (uint8, uint8, uint8, uint8) {
			c := m.YCbCrAt(x0+x, y0+y)
			r, g, bl := color.YCbCrToRGB(c.Y, c.Cb, c.Cr)
			return r, g, bl, 255
		}}
	case *image.RGBA:
		return pixelSource{opaque, func(x, y int) (uint8, uint8, uint8, uint8) {
			i := m.PixOffset(x0+x, y0+y)
			p := m.Pix[i : i+4 : i+4]
			if opaque || p[3] == 255 {
				return p[0], p[1], p[2], 255
			}
			c := color.NRGBAModel.Convert(color.RGBA{R: p[0], G: p[1], B: p[2], A: p[3]}).(color.NRGBA)
			return c.R, c.G, c.B, c.A
		}}
	case *image.NRGBA:
		return pixelSource{opaque, func(x, y int) (uint8, uint8, uint8, uint8) {
			i := m.PixOffset(x0+x, y0+y)
			p := m.Pix[i : i+4 : i+4]
			return p[0], p[1], p[2], p[3]
		}}
	case *image.RGBA64:
		return pixelSource{opaque, func(x, y int) (uint8, uint8, uint8, uint8) {
			c := m.RGBA64At(x0+x, y0+y)
			if opaque || c.A == 65535 {
				return uint8(c.R >> 8), uint8(c.G >> 8), uint8(c.B >> 8), 255
			}
			n := color.NRGBAModel.Convert(c).(color.NRGBA)
			return n.R, n.G, n.B, n.A
		}}
	case *image.NRGBA64:
		return pixelSource{opaque, func(x, y int) (uint8, uint8, uint8, uint8) {
			c := m.NRGBA64At(x0+x, y0+y)
			return uint8(c.R >> 8), uint8(c.G >> 8), uint8(c.B >> 8), uint8(c.A >> 8)
		}}
	case *image.Gray:
		return pixelSource{true, func(x, y int) (uint8, uint8, uint8, uint8) {
			v := m.GrayAt(x0+x, y0+y).Y
			return v, v, v, 255
		}}
	case *image.Gray16:
		return pixelSource{true, func(x, y int) (uint8, uint8, uint8, uint8) {
			v := uint8(m.Gray16At(x0+x, y0+y).Y >> 8)
			return v, v, v, 255
		}}
	case *image.NYCbCrA:
		return pixelSource{opaque, func(x, y int) (uint8, uint8, uint8, uint8) {
			c := m.NYCbCrAAt(x0+x, y0+y)
			r, g, bl := color.YCbCrToRGB(c.Y, c.Cb, c.Cr)
			return r, g, bl, c.A
		}}
	case *image.Paletted:
		return pixelSource{opaque, func(x, y int) (uint8, uint8, uint8, uint8) {
			c := color.NRGBAModel.Convert(m.At(x0+x, y0+y)).(color.NRGBA)
			return c.R, c.G, c.B, c.A
		}}
	default:
		return pixelSource{opaque, func(x, y int) (uint8, uint8, uint8, uint8) {
			c := color.NRGBAModel.Convert(img.At(x0+x, y0+y)).(color.NRGBA)
			return c.R, c.G, c.B, c.A
		}}
	}
}

func isOpaque(img image.Image) bool {
	if o, ok := img.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}
	return false
}

// unrotate maps a pixel of the turned image back to the source.
func unrotate(x, y, w, h, orientation int) (int, int) {
	switch orientation {
	case 2:
		return w - 1 - x, y
	case 3:
		return w - 1 - x, h - 1 - y
	case 4:
		return x, h - 1 - y
	case 5:
		return y, x
	case 6:
		return y, h - 1 - x
	case 7:
		return w - 1 - y, h - 1 - x
	case 8:
		return w - 1 - y, x
	}
	return x, y
}

// ycbcrAFromImage converts an image to 8-bit YUV420 with alpha, applying the EXIF orientation.
// Chroma is averaged over each 2x2 block. A 16-bit source is reduced to 8 bits here.
func ycbcrAFromImage(img image.Image, orientation int) *image.NYCbCrA {
	b := img.Bounds()
	if b.Empty() {
		return nil
	}
	w, h := b.Dx(), b.Dy()
	ow, oh := w, h
	rotate := orientation >= 2 && orientation <= 8
	if rotate && orientation >= 5 {
		ow, oh = h, w
	}
	ycc := image.NewYCbCr(image.Rect(0, 0, ow, oh), image.YCbCrSubsampleRatio420)
	a := make([]byte, len(ycc.Y))
	if ycc.YStride*oh > len(a) {
		a = make([]byte, ycc.YStride*oh)
	}
	src := sourceFor(img)
	if src.opaque {
		for i := range a {
			a[i] = 0xff
		}
	}
	for dy := 0; dy < oh; dy += 2 {
		for dx := 0; dx < ow; dx += 2 {
			sumCb, sumCr, n := 0, 0, 0
			for oy := 0; oy < 2 && dy+oy < oh; oy++ {
				for ox := 0; ox < 2 && dx+ox < ow; ox++ {
					x, y := dx+ox, dy+oy
					sx, sy := x, y
					if rotate {
						sx, sy = unrotate(x, y, w, h, orientation)
					}
					r, g, bl, al := src.at(sx, sy)
					yy, cb, cr := color.RGBToYCbCr(r, g, bl)
					ycc.Y[ycc.YOffset(x, y)] = limitedY(yy)
					if !src.opaque {
						a[y*ycc.YStride+x] = al
					}
					sumCb += int(cb)
					sumCr += int(cr)
					n++
				}
			}
			ycc.Cb[ycc.COffset(dx, dy)] = limitedC(uint8((sumCb + n/2) / n))
			ycc.Cr[ycc.COffset(dx, dy)] = limitedC(uint8((sumCr + n/2) / n))
		}
	}
	return &image.NYCbCrA{YCbCr: *ycc, A: a, AStride: ycc.YStride}
}

// reusableYCbCr420 copies and scales a decoded JPEG's YUV420 planes into the limited range WebP
// expects. The original decoded planes can then be collected before encoding.
func reusableYCbCr420(img image.Image, orientation int) *image.NYCbCrA {
	if orientation >= 2 && orientation <= 8 {
		return nil
	}
	y, ok := img.(*image.YCbCr)
	if !ok || y.SubsampleRatio != image.YCbCrSubsampleRatio420 || y.Rect.Empty() {
		return nil
	}
	r := y.Rect
	w, h := r.Dx(), r.Dy()
	if y.YStride <= 0 || h <= 0 {
		return nil
	}
	scaled := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	for py := 0; py < h; py++ {
		sy := r.Min.Y + py
		for px := 0; px < w; px++ {
			scaled.Y[py*scaled.YStride+px] = limitedY(y.Y[y.YOffset(r.Min.X+px, sy)])
		}
	}
	cw, ch := (w+1)/2, (h+1)/2
	for cy := 0; cy < ch; cy++ {
		sy := r.Min.Y + cy*2
		for cx := 0; cx < cw; cx++ {
			sx := r.Min.X + cx*2
			scaled.Cb[cy*scaled.CStride+cx] = limitedC(y.Cb[y.COffset(sx, sy)])
			scaled.Cr[cy*scaled.CStride+cx] = limitedC(y.Cr[y.COffset(sx, sy)])
		}
	}
	a := make([]byte, scaled.YStride*h)
	for i := range a {
		a[i] = 0xff
	}
	return &image.NYCbCrA{YCbCr: *scaled, A: a, AStride: scaled.YStride}
}
