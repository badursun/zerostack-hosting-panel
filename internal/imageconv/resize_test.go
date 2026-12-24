package imageconv

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/gen2brain/webp"
)

func TestResizeLongestSide(t *testing.T) {
	ctx := context.Background()
	src := jpegOf(t, photo(1600, 900))
	cases := []struct {
		o      ResizeOptions
		format string
	}{
		{ResizeOptions{MaxSide: 400, WebP: true}, "webp"},
		{ResizeOptions{MaxSide: 400}, "jpeg"},
	}
	for _, c := range cases {
		res := Resize(ctx, src, c.o)
		out, format, skip := res.Data, res.Format, res.Skip
		if skip != "" || format != c.format || len(out) >= len(src) || res.Width != 400 || res.Height != 225 {
			t.Fatalf("%+v: %q %q %d → %d, %d×%d", c.o, skip, format, len(src), len(out), res.Width, res.Height)
		}
		m, _, err := image.Decode(bytes.NewReader(out))
		if format == "webp" {
			m, err = webp.Decode(bytes.NewReader(out))
		}
		if err != nil || m.Bounds().Dx() != 400 || m.Bounds().Dy() != 225 {
			t.Fatalf("%+v: %v %v", c.o, m.Bounds(), err)
		}
		if !red(m.At(10, 10)) || red(m.At(390, 215)) {
			t.Fatalf("%+v: picture not kept", c.o)
		}
	}
}

func TestResizeTurnsUprightAndKeepsSmallImages(t *testing.T) {
	ctx := context.Background()
	// EXIF 6: stored landscape, shown portrait; the result is portrait and upright.
	src := jpegOf(t, photo(800, 400), exif(6))
	res := Resize(ctx, src, ResizeOptions{MaxSide: 200})
	out, format, skip := res.Data, res.Format, res.Skip
	if skip != "" || format != "jpeg" || res.Width != 100 || res.Height != 200 {
		t.Fatalf("%q %q %d×%d", skip, format, res.Width, res.Height)
	}
	m, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil || m.Bounds().Dx() != 100 || m.Bounds().Dy() != 200 {
		t.Fatalf("%v %v", m.Bounds(), err)
	}
	// The red corner was top left in storage; turned 90° clockwise it is top right.
	if !red(m.At(95, 5)) || red(m.At(5, 195)) {
		t.Fatal("not turned upright")
	}
	// Already small enough: nothing to do unless WebP is asked for.
	small := jpegOf(t, photo(300, 200))
	if r := Resize(ctx, small, ResizeOptions{MaxSide: 400}); r.Skip != SkipNoChange || r.Width != 300 || r.Height != 200 {
		t.Fatalf("small image: %+v", r)
	}
	if r := Resize(ctx, small, ResizeOptions{MaxSide: 400, WebP: true}); r.Skip != "" || r.Format != "webp" || r.Width != 300 {
		t.Fatalf("small image to WebP: %q %q", r.Skip, r.Format)
	}
	if r := Resize(ctx, small, ResizeOptions{MaxSide: 10}); r.Skip == "" {
		t.Fatal("a side below the minimum was accepted")
	}
}

func TestResizePNGKeepsTransparency(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 600, 600))
	for y := range 600 {
		for x := range 600 {
			if x < 300 {
				m.SetNRGBA(x, y, color.NRGBA{0, 0, 200, 255})
			}
		}
	}
	var b bytes.Buffer
	png.Encode(&b, m)
	res := Resize(context.Background(), b.Bytes(), ResizeOptions{MaxSide: 100})
	out, format, skip := res.Data, res.Format, res.Skip
	if skip != "" || format != "png" {
		t.Fatalf("%q %q", skip, format)
	}
	r, err := png.Decode(bytes.NewReader(out))
	if err != nil || r.Bounds().Dx() != 100 {
		t.Fatalf("%v %v", r.Bounds(), err)
	}
	if _, _, _, a := r.At(90, 50).RGBA(); a != 0 {
		t.Fatalf("transparent half has alpha %d", a)
	}
	if c := color.NRGBAModel.Convert(r.At(10, 50)).(color.NRGBA); c.B < 190 || c.A != 255 {
		t.Fatalf("opaque half: %v", c)
	}
}

func TestFitSide(t *testing.T) {
	for _, c := range [][5]int{{4000, 3000, 1600, 1600, 1200}, {3000, 4000, 1600, 1200, 1600}, {800, 600, 1600, 800, 600}, {5000, 10, 100, 100, 1}} {
		if w, h := fitSide(c[0], c[1], c[2]); w != c[3] || h != c[4] {
			t.Errorf("fitSide(%d,%d,%d) = %d,%d", c[0], c[1], c[2], w, h)
		}
	}
}
