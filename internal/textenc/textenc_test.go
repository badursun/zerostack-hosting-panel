package textenc

import (
	"bytes"
	"errors"
	"testing"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/transform"
)

func encode(t *testing.T, label, text string) []byte {
	t.Helper()
	e, _ := charset.Lookup(label)
	if e == nil {
		t.Fatalf("no encoding for %q", label)
	}
	b, _, err := transform.Bytes(e.NewEncoder(), []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestInspectFamilies(t *testing.T) {
	cases := []struct {
		name, path, label, body, want, declared string
	}{
		{"windows-1254 meta", "index.html", "windows-1254", `<html><head><meta charset="windows-1254"></head><body>Merhaba dünya! İİşşÜüÖöÇçĞğ</body></html>`, "windows-1254", "windows-1254"},
		{"windows-1252 http-equiv", "index.html", "windows-1252", `<html><head><meta http-equiv="Content-Type" content="text/html; charset=ISO-8859-1"></head><body>Café déjà vu — €</body></html>`, "windows-1252", "windows-1252"},
		{"iso-8859-7", "index.html", "iso-8859-7", `<html><head><meta charset="iso-8859-7"></head><body>Καλημέρα κόσμε</body></html>`, "iso-8859-7", "iso-8859-7"},
		{"shift_jis", "index.html", "shift_jis", `<html><head><meta charset="Shift_JIS"></head><body>こんにちは世界</body></html>`, "shift_jis", "shift_jis"},
		{"gbk", "index.html", "gbk", `<html><head><meta charset="gbk"></head><body>你好，世界</body></html>`, "gbk", "gbk"},
		{"euc-kr", "index.html", "euc-kr", `<html><head><meta charset="euc-kr"></head><body>안녕하세요 세계</body></html>`, "euc-kr", "euc-kr"},
		{"koi8-r", "index.html", "koi8-r", `<html><head><meta charset="koi8-r"></head><body>Привет, мир</body></html>`, "koi8-r", "koi8-r"},
		{"css @charset", "site.css", "windows-1254", `@charset "windows-1254"; body { content: "ğüşıöç"; }`, "windows-1254", "windows-1254"},
		{"xml declaration", "sitemap.xml", "shift_jis", `<?xml version="1.0" encoding="Shift_JIS"?><urlset><loc>日本</loc></urlset>`, "shift_jis", "shift_jis"},
		{"svg declaration", "logo.svg", "windows-1254", `<?xml version="1.0" encoding="windows-1254"?><svg><text>ğüş</text></svg>`, "windows-1254", "windows-1254"},
		{"utf-8 BOM", "index.html", "", "", "utf-8", ""},
		{"utf-16le BOM", "index.html", "", "", "utf-16le", ""},
		{"utf-16be BOM", "index.html", "", "", "utf-16be", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var data []byte
			switch c.name {
			case "utf-8 BOM":
				data = append([]byte{0xEF, 0xBB, 0xBF}, []byte(`<html><body>hello ğ</body></html>`)...)
			case "utf-16le BOM":
				data = append([]byte{0xFF, 0xFE}, encode(t, "utf-16le", `<html><body>hello ğ</body></html>`)...)
			case "utf-16be BOM":
				data = append([]byte{0xFE, 0xFF}, encode(t, "utf-16be", `<html><body>hello ğ</body></html>`)...)
			default:
				data = encode(t, c.label, c.body)
			}
			info := InspectBytes(c.path, data)
			if info.Charset != c.want {
				t.Fatalf("charset = %q, want %q (declared %q)", info.Charset, c.want, info.Declared)
			}
			if info.Declared != c.declared {
				t.Fatalf("declared = %q, want %q", info.Declared, c.declared)
			}
			// Bytes are never changed.
			info2, err := Inspect(c.path, bytes.NewReader(data))
			if err != nil || info2 != info {
				t.Fatalf("stream inspect: %+v %v", info2, err)
			}
		})
	}
}

func TestInspectOrderAndMissingStatement(t *testing.T) {
	// A valid UTF-8 file wins over what its meta says.
	utf8 := []byte(`<html><head><meta charset="windows-1254"></head><body>ğüş</body></html>`)
	if got := InspectBytes("index.html", utf8); got.Charset != "utf-8" || !got.ValidUTF8 {
		t.Fatalf("valid UTF-8: %+v", got)
	}
	// Non-UTF-8 bytes without a statement get no charset (never guessed).
	noMeta := encode(t, "windows-1254", `<html><head><title>eski</title></head><body>ğüş</body></html>`)
	if got := InspectBytes("index.html", noMeta); got.Charset != "" || got.Declared != "" || got.ValidUTF8 {
		t.Fatalf("without statement: %+v", got)
	}
	// CSS/JS without a declaration get no charset when not UTF-8.
	if got := InspectBytes("site.css", encode(t, "windows-1254", `body { content: "ğüş"; }`)); got.Charset != "" {
		t.Fatalf("css without @charset: %+v", got)
	}
	if got := InspectBytes("app.js", encode(t, "windows-1254", `var s = "ğüş";`)); got.Charset != "" {
		t.Fatalf("js: %+v", got)
	}
	// Unknown labels are ignored.
	unknown := encode(t, "windows-1254", `<html><head><meta charset="x-unknown"></head><body>ğüş</body></html>`)
	if got := InspectBytes("index.html", unknown); got.Charset != "" {
		t.Fatalf("unknown label: %+v", got)
	}
	// Wrong statement: says UTF-8, is not.
	wrong := encode(t, "windows-1254", `<html><head><meta charset="utf-8"></head><body>ğüş</body></html>`)
	got := InspectBytes("index.html", wrong)
	if got.Charset != "utf-8" || got.Declared != "utf-8" || got.ValidUTF8 {
		t.Fatalf("wrong meta: %+v", got)
	}
}

func TestEncodeDecodeEditorRules(t *testing.T) {
	text := "Merhaba dünya, ğüşiöç ĞÜŞİÖÇ"
	for _, label := range []string{"windows-1254", "utf-8"} {
		b, err := Encode(label, text)
		if err != nil {
			t.Fatal(label, err)
		}
		back, err := Decode(label, b)
		if err != nil || back != text {
			t.Fatalf("%s round trip: %q %v", label, back, err)
		}
	}
	// A letter that does not exist in the encoding is refused, not replaced or entitized.
	_, err := Encode("windows-1254", "中文")
	var ur *UnrepresentableError
	if !errors.As(err, &ur) || ur.Charset != "windows-1254" || ur.Rune != '中' {
		t.Fatalf("unrepresentable: %v", err)
	}
	// UTF-16: BOM handled and preserved by the caller.
	b16 := encode(t, "utf-16le", text)
	withBOM := append([]byte{0xFF, 0xFE}, b16...)
	if !HasBOM("utf-16le", withBOM) {
		t.Fatal("BOM not seen")
	}
	dec, err := Decode("utf-16le", withBOM)
	if err != nil || dec != text {
		t.Fatalf("utf-16 decode: %q %v", dec, err)
	}
	enc, err := Encode("utf-16le", dec)
	if err != nil || !bytes.Equal(PrependBOM("utf-16le", enc), withBOM) {
		t.Fatalf("utf-16 encode round trip: %v", err)
	}
	if _, err := Decode("utf-8", []byte{0xff, 0xfe}); err == nil {
		t.Fatal("invalid UTF-8 accepted")
	}
	if _, err := Decode("x-unknown", []byte("a")); !errors.Is(err, ErrUnsupportedCharset) {
		t.Fatalf("unknown charset: %v", err)
	}
	if CharsetFromType("text/html") != "" || CharsetFromType("text/html; charset=ISO-8859-9") != "windows-1254" {
		t.Fatal("charset from content type")
	}
}
