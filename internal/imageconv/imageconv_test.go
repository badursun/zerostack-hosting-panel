package imageconv

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"testing"

	"github.com/gen2brain/webp"
	exact "golang.org/x/image/webp"

	"github.com/badursun/zerostack-hosting-panel/internal/workerproc"
)

// photo has a red top left corner, so that its orientation can be seen.
func photo(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.NRGBA{uint8(40 + x*60/w), uint8(60 + y*80/h), uint8(120 + (x*7+y*13)%40), 255}
			if x < w/4 && y < h/4 {
				c = color.NRGBA{230, 20, 20, 255}
			}
			m.SetNRGBA(x, y, c)
		}
	}
	return m
}

func jpegOf(t *testing.T, m image.Image, segments ...[]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 92}); err != nil {
		t.Fatal(err)
	}
	out := append([]byte{}, b.Bytes()[:2]...)
	for _, s := range segments {
		out = append(out, s...)
	}
	return append(out, b.Bytes()[2:]...)
}

func segment(marker byte, body []byte) []byte {
	return append(binary.BigEndian.AppendUint16([]byte{0xff, marker}, uint16(len(body)+2)), body...)
}

func exif(orientation byte) []byte {
	return segment(0xe1, []byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00"+string(rune(orientation))+"\x00\x00\x00\x00\x00\x00"))
}

func red(c color.Color) bool {
	r, g, _, _ := c.RGBA()
	return r > 0xb000 && g < 0x5000
}

func TestJPEG(t *testing.T) {
	src := jpegOf(t, photo(400, 200))
	out, skip := Convert(src)
	if skip != "" || len(out) >= len(src) {
		t.Fatalf("%q, %d → %d", skip, len(src), len(out))
	}
	m, err := webp.Decode(bytes.NewReader(out))
	if err != nil || m.Bounds().Dx() != 400 || m.Bounds().Dy() != 200 || !red(m.At(10, 10)) || red(m.At(390, 190)) {
		t.Fatalf("%v %v", m.Bounds(), err)
	}
}

func TestOrientationIsApplied(t *testing.T) {
	// Where the red corner goes, for a 400×200 picture.
	for o, at := range map[byte][4]int{1: {400, 200, 10, 10}, 3: {400, 200, 390, 190}, 6: {200, 400, 190, 10}, 8: {200, 400, 10, 390}, 5: {200, 400, 10, 10}} {
		out, skip := Convert(jpegOf(t, photo(400, 200), exif(o)))
		if skip != "" {
			t.Fatalf("%d: %s", o, skip)
		}
		m, err := webp.Decode(bytes.NewReader(out))
		if err != nil || m.Bounds().Dx() != at[0] || m.Bounds().Dy() != at[1] || !red(m.At(at[2], at[3])) {
			t.Errorf("orientation %d: %v %v", o, m.Bounds(), err)
		}
	}
}

func TestPNGKeepsEveryPixel(t *testing.T) {
	src := photo(200, 100)
	for x := range 200 {
		src.SetNRGBA(x, 50, color.NRGBA{uint8(x), 10, 20, uint8(x)}) // half transparent
	}
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.NoCompression}).Encode(&b, src); err != nil {
		t.Fatal(err)
	}
	out, skip := Convert(b.Bytes())
	if skip != "" {
		t.Fatal(skip)
	}
	m, err := exact.Decode(bytes.NewReader(out)) // the encoder's own decoder goes through YCbCr
	if err != nil {
		t.Fatal(err)
	}
	for y := range 100 {
		for x := range 200 {
			if got := color.NRGBAModel.Convert(m.At(x, y)); got != src.NRGBAAt(x, y) {
				t.Fatalf("%d,%d: %v, want %v", x, y, got, src.NRGBAAt(x, y))
			}
		}
	}
}

func chunk(name string, body []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	b = append(append(b, name...), body...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
}

func TestLeftAlone(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, photo(64, 64)); err != nil {
		t.Fatal(err)
	}
	afterHeader := 8 + 12 + 13
	insert := func(c []byte) []byte {
		return append(append(append([]byte{}, b.Bytes()[:afterHeader]...), c...), b.Bytes()[afterHeader:]...)
	}
	icc := func(name string) []byte { return segment(0xe2, []byte("ICC_PROFILE\x00\x01\x01"+name)) }
	small, skip := Convert(jpegOf(t, photo(300, 300), icc("s\x00R\x00G\x00B\x00 IEC")))
	if skip != "" || len(small) == 0 {
		t.Fatalf("sRGB profile: %q", skip)
	}
	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"text":          {[]byte("<svg></svg>"), SkipFormat},
		"cut off":       {jpegOf(t, photo(300, 300))[:2000], SkipUnreadable},
		"wide gamut":    {jpegOf(t, photo(300, 300), icc("Display P3")), SkipColors},
		"png profile":   {insert(chunk("iCCP", []byte("Adobe RGB\x00\x00x"))), SkipColors},
		"animated png":  {insert(chunk("acTL", make([]byte, 8))), SkipAnimated},
		"already small": {small, SkipFormat},
	} {
		if out, skip := Convert(c.data); skip != c.want || out != nil {
			t.Errorf("%s: %q, want %q", name, skip, c.want)
		}
	}
	huge := append([]byte{}, b.Bytes()...)
	binary.BigEndian.PutUint32(huge[16:], 60000)
	binary.BigEndian.PutUint32(huge[20:], 60000)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	if _, skip := Convert(huge); skip != SkipTooLarge {
		t.Errorf("huge: %q", skip)
	}
}

func pngHeaderWithDepth(depth byte) []byte {
	b := make([]byte, 26)
	copy(b, []byte("\x89PNG\r\n\x1a\n"))
	copy(b[12:16], "IHDR")
	b[24] = depth
	return b
}

func TestPixelBudgetAcceptsTypicalPhotosAndRejectsExtremes(t *testing.T) {
	png8, png16 := pngHeaderWithDepth(8), pngHeaderWithDepth(16)
	for _, tc := range []struct {
		name        string
		w, h        int
		format      string
		data        []byte
		wantAllowed bool
	}{
		{"24 MP JPEG", 6000, 4000, "jpeg", nil, true},
		{"32 MP JPEG", 8000, 4000, "jpeg", nil, true},
		{"48 MP JPEG", 8000, 6000, "jpeg", nil, false},
		{"100 MP JPEG", 10000, 10000, "jpeg", nil, false},
		{"24 MP 8-bit PNG", 6000, 4000, "png", png8, true},
		{"48 MP 8-bit PNG", 8000, 6000, "png", png8, false},
		{"12 MP 16-bit PNG", 4000, 3000, "png", png16, true},
		{"20 MP 16-bit PNG", 5000, 4000, "png", png16, false},
		{"over 100 MP", 10001, 10000, "jpeg", nil, false},
	} {
		if got := pixelBudgetAllows(tc.w, tc.h, tc.format, tc.data); got != tc.wantAllowed {
			t.Errorf("%s: allowed = %v, want %v", tc.name, got, tc.wantAllowed)
		}
	}
}

func TestModerateImageIsNotRejectedAsTooLarge(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, photo(32, 32)); err != nil {
		t.Fatal(err)
	}
	// A 4 MP header without image data is a decoding failure, not a size rejection.
	incomplete := append([]byte{}, b.Bytes()...)
	binary.BigEndian.PutUint32(incomplete[16:], 2000)
	binary.BigEndian.PutUint32(incomplete[20:], 2000)
	binary.BigEndian.PutUint32(incomplete[29:], crc32.ChecksumIEEE(incomplete[12:29]))
	if out, skip := Convert(incomplete); skip != SkipUnreadable || out != nil {
		t.Fatalf("4 MP truncated PNG: skip %q, %d bytes", skip, len(out))
	}
	// A PNG just over the lossless pixel budget is reported as such before decoding.
	overlossless := append([]byte{}, b.Bytes()...)
	binary.BigEndian.PutUint32(overlossless[16:], 2001)
	binary.BigEndian.PutUint32(overlossless[20:], 2000)
	binary.BigEndian.PutUint32(overlossless[29:], crc32.ChecksumIEEE(overlossless[12:29]))
	if out, skip := Convert(overlossless); skip != SkipTooLargeLossless || out != nil {
		t.Fatalf("over-lossless PNG: skip %q, %d bytes", skip, len(out))
	}
	// An extreme header is rejected before decoding.
	huge := append([]byte{}, b.Bytes()...)
	binary.BigEndian.PutUint32(huge[16:], 20000)
	binary.BigEndian.PutUint32(huge[20:], 20000)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	if out, skip := Convert(huge); skip != SkipTooLarge || out != nil {
		t.Fatalf("extreme PNG: skip %q, %d bytes", skip, len(out))
	}
}

func TestYCbCrPathAppliesOrientationAndAlpha(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 40, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 40; x++ {
			c := color.NRGBA{40, 60, 160, 128}
			if x < 10 && y < 5 {
				c = color.NRGBA{240, 20, 20, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	ycc := ycbcrAFromImage(img, 6)
	if ycc == nil || ycc.Rect.Dx() != 20 || ycc.Rect.Dy() != 40 {
		t.Fatalf("bounds: %+v", ycc)
	}
	var out bytes.Buffer
	if err := webp.Encode(&out, ycc, webp.Options{Quality: 82, Method: 4}); err != nil {
		t.Fatal(err)
	}
	m, err := webp.Decode(&out)
	if err != nil || m.Bounds().Dx() != 20 || m.Bounds().Dy() != 40 || !red(m.At(17, 2)) {
		t.Fatalf("decoded: %v %v red=%v", m, err, err == nil && red(m.At(17, 2)))
	}
	a := ycc.A[ycc.AOffset(17, 2)]
	if a < 250 {
		t.Fatalf("opaque pixel alpha %d", a)
	}
}

func TestWorkerReplyRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		out  []byte
		skip string
	}{
		{[]byte("webp-output"), ""},
		{nil, SkipTooLarge},
		{nil, SkipTooLargeLossless},
	} {
		out, skip := decodeWorkerReply(encodeWorkerReply(tc.out, tc.skip))
		if string(out) != string(tc.out) || skip != tc.skip {
			t.Fatalf("reply: %q %q, want %q %q", out, skip, tc.out, tc.skip)
		}
	}
}

func TestYCbCrRangeIsLimitedForWebP(t *testing.T) {
	white := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := range white.Pix {
		white.Pix[i] = 0xff
	}
	got := ycbcrAFromImage(white, 1)
	if y := got.Y[got.YOffset(0, 0)]; y != 235 {
		t.Fatalf("white Y = %d, want 235", y)
	}
	if cb, cr := got.Cb[got.COffset(0, 0)], got.Cr[got.COffset(0, 0)]; cb != 128 || cr != 128 {
		t.Fatalf("white chroma = %d,%d, want 128,128", cb, cr)
	}
	black := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	got = ycbcrAFromImage(black, 1)
	if y := got.Y[got.YOffset(0, 0)]; y != 16 {
		t.Fatalf("black Y = %d, want 16", y)
	}
	ycc := image.NewYCbCr(image.Rect(0, 0, 4, 4), image.YCbCrSubsampleRatio420)
	for i := range ycc.Y {
		ycc.Y[i] = 255
	}
	for i := range ycc.Cb {
		ycc.Cb[i], ycc.Cr[i] = 128, 128
	}
	direct := reusableYCbCr420(ycc, 1)
	if direct == nil || direct.Y[0] != 235 || direct.Cb[0] != 128 {
		t.Fatalf("limited direct YUV: %+v", direct)
	}
}

// limitedToRGB decodes a WebP bitstream's limited-range YUV planes without going through the
// encoder library's own helpers. x/image/webp returns those planes directly.
func limitedToRGB(t *testing.T, m image.Image, x, y int) (int, int, int) {
	t.Helper()
	var ycc color.YCbCr
	switch im := m.(type) {
	case *image.YCbCr:
		ycc = im.YCbCrAt(x, y)
	case *image.NYCbCrA:
		ycc = im.YCbCrAt(x, y)
	default:
		r, g, b, _ := m.At(x, y).RGBA()
		return int(r >> 8), int(g >> 8), int(b >> 8)
	}
	clamp := func(v float64) int {
		if v < 0 {
			return 0
		}
		if v > 255 {
			return 255
		}
		return int(math.Round(v))
	}
	luma := (float64(ycc.Y) - 16) * 255 / 219
	cb, cr := float64(ycc.Cb)-128, float64(ycc.Cr)-128
	return clamp(luma + 1.596*cr), clamp(luma - 0.391762*cb - 0.812968*cr), clamp(luma + 2.017232*cb)
}

func TestConvertedJPEGColorsStayClose(t *testing.T) {
	patches := []color.NRGBA{
		{255, 255, 255, 255},
		{0, 0, 0, 255},
		{128, 128, 128, 255},
		{220, 30, 30, 255},
	}
	img := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for i, c := range patches {
		x0, y0 := (i%2)*128, (i/2)*128
		for y := y0; y < y0+128; y++ {
			for x := x0; x < x0+128; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	out, skip := Convert(b.Bytes())
	if skip != "" {
		t.Fatalf("convert: %q", skip)
	}
	m, err := exact.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("independent decode: %v", err)
	}
	for i, want := range patches {
		x, y := (i%2)*128+64, (i/2)*128+64
		r, g, bl := limitedToRGB(t, m, x, y)
		got := [3]int{r, g, bl}
		w := [3]int{int(want.R), int(want.G), int(want.B)}
		for c := range 3 {
			if d := got[c] - w[c]; d > 10 || d < -10 {
				t.Errorf("patch %d channel %d: got %d, want %d (all %v vs %v)", i, c, got[c], w[c], got, w)
			}
		}
	}
}

func TestConvertedYCbCrPatchesStayClose(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	patches := []color.NRGBA{{255, 255, 255, 255}, {0, 0, 0, 255}, {128, 128, 128, 255}, {220, 30, 30, 255}}
	for i, c := range patches {
		x0, y0 := (i%2)*32, (i/2)*32
		for y := y0; y < y0+32; y++ {
			for x := x0; x < x0+32; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
	}
	ycc := ycbcrAFromImage(img, 1)
	var b bytes.Buffer
	if err := webp.Encode(&b, ycc, webp.Options{Quality: 82, Method: 4}); err != nil {
		t.Fatal(err)
	}
	m, err := exact.Decode(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range patches {
		x, y := (i%2)*32+16, (i/2)*32+16
		r, g, bl := limitedToRGB(t, m, x, y)
		got := [3]int{r, g, bl}
		w := [3]int{int(want.R), int(want.G), int(want.B)}
		for c := range 3 {
			if d := got[c] - w[c]; d > 12 || d < -12 {
				t.Errorf("patch %d channel %d: got %d, want %d (all %v vs %v)", i, c, got[c], w[c], got, w)
			}
		}
	}
}

func TestWorkerErrorSkipMapping(t *testing.T) {
	if got := workerErrorSkip(fmt.Errorf("wrapper: %w", &workerproc.WorkerExitError{Code: -1})); got != SkipTooLarge {
		t.Fatalf("signal kill = %q, want %q", got, SkipTooLarge)
	}
	if got := workerErrorSkip(workerproc.ErrTimeout); got != SkipTooLarge {
		t.Fatalf("timeout = %q, want %q", got, SkipTooLarge)
	}
	if got := workerErrorSkip(&workerproc.WorkerExitError{Code: 3, Stderr: "worker: panic: boom"}); got != SkipUnreadable {
		t.Fatalf("panic = %q, want %q", got, SkipUnreadable)
	}
}
