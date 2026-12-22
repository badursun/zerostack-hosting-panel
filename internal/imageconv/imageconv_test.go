package imageconv

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/gen2brain/webp"
	exact "golang.org/x/image/webp"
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

func TestPixelLimitLeavesRoomForTheEncoderAndTheProcess(t *testing.T) {
	// The largest input the converter accepts must fit in a 512 MiB process; 100 bytes a pixel
	// is the worst measured peak for a 16-bit PNG, with the rest left for the process itself.
	const (
		budget             = 512 << 20
		worstBytesPerPixel = 100
	)
	if used := int64(MaxPixels) * worstBytesPerPixel; used > 384<<20 {
		t.Fatalf("largest accepted image may use %d MiB, too close to a 512 MiB limit", used>>20)
	}
}

func TestRealisticOverLimitImageIsSkipped(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, photo(32, 32)); err != nil {
		t.Fatal(err)
	}
	// A header for 2000×2000 pixels is over the accepted pixel count even though the image data
	// is not there; the limit must be checked before decoding or encoding.
	huge := append([]byte{}, b.Bytes()...)
	binary.BigEndian.PutUint32(huge[16:], 2000)
	binary.BigEndian.PutUint32(huge[20:], 2000)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	if out, skip := Convert(huge); skip != SkipTooLarge || out != nil {
		t.Fatalf("over-limit PNG: skip %q, %d bytes", skip, len(out))
	}
}
