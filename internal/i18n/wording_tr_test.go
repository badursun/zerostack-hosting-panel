package i18n

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"
)

// The Turkish texts of the panel, the mails, the README, the guides and the project page use the
// same word for the same thing. A word on the left was translated literally or is a second name
// for something that already has one; the right side is the word to use. An entry matches the
// start of a word, so it also finds the forms with endings.
var turkishWords = []struct{ not, use string }{
	{"yayımla", "yayınla"},
	{"dağıt", "yayınla / yayın (GitHub's own name \"deploy key\" stays)"},
	{"sürümü geri al", "önceki sürüme dön (\"geri al\" is only undo in the editor)"},
	{"geri getir", "geri yükle"},
	{"denetle", "kontrol et (\"denetim kaydı\", the audit log, stays)"},
	{"ikili", "program dosyası"},
	{"betik", "JavaScript, JavaScript dosyası"},
	{"betiğ", "JavaScript, JavaScript dosyası"},
	{"kurucu", "kurulum aracı"},
	{"kurulum betiğ", "kurulum aracı"},
	{"sağlama kod", "SHA-256 özeti, integrity özeti"},
	{"sağlama toplam", "SHA-256 özeti, integrity özeti"},
	{"kenar sertifika", "Cloudflare SSL sertifikası"},
	{"kenar çubu", "yan menü"},
	{"tam (katı)", "Full (strict)"},
	{"under attack", "\"Sitem atak altında\" modu"},
	{"çalışma zaman", "çalışma ortamı"},
	{"sırlar", "gizli bilgiler"},
	{"sırrı", "gizli bilgi, anahtar"},
	{"jeton", "token"},
	{"atomik", "tek adımda"},
	{"uygulama içi güncelleme", "panelden güncelleme"},
	{"kiralık", "izole (sunucu)"},
}

// Code, link targets and addresses are names, not wording. The sign of a quoted line is neither.
var notWording = regexp.MustCompile("(?ms)^> ?|```.*?```|`[^`]*`|\\]\\([^)]*\\)|https?://\\S+|<[^>]*>")

func TestTurkishTextsUseTheSameWords(t *testing.T) {
	root := filepath.Join("..", "..")
	texts := map[string]string{}
	for _, name := range []string{"web/src/locales/tr.json", "internal/i18n/catalogs/tr.json", "site/locales/tr.json"} {
		var values any
		if err := json.Unmarshal(readText(t, filepath.Join(root, filepath.FromSlash(name))), &values); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		texts[name] = strings.Join(jsonValues(values, nil), "\n")
	}
	// "What's new" after an update: one file per release, each with its Turkish list.
	news, err := filepath.Glob(filepath.Join(root, "web", "src", "whatsnew", "*.json"))
	if err != nil || len(news) == 0 {
		t.Fatalf("no \"What's new\" texts found: %v", err)
	}
	for _, name := range news {
		var entry struct{ TR []string }
		if err := json.Unmarshal(readText(t, name), &entry); err != nil || len(entry.TR) == 0 {
			t.Fatalf("%s: no Turkish list (%v)", name, err)
		}
		texts[name] = strings.Join(entry.TR, "\n")
	}
	files := []string{filepath.Join(root, "README.tr.md"), filepath.Join(root, "deploy", "TROUBLESHOOTING.tr.md")}
	guides, err := filepath.Glob(filepath.Join(root, "deploy", "guides", "*.tr.md"))
	if err != nil || len(guides) == 0 {
		t.Fatalf("no Turkish guides found: %v", err)
	}
	files = append(files, guides...)
	help, err := filepath.Glob(filepath.Join(root, "help", "tr", "*.md"))
	if err != nil || len(help) == 0 {
		t.Fatalf("no Turkish help found: %v", err)
	}
	files = append(files, help...)
	mails := 0
	err = filepath.WalkDir(filepath.Join("mail", "tr"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files, mails = append(files, path), mails+1
		}
		return err
	})
	if err != nil || mails == 0 {
		t.Fatalf("no Turkish mails found: %v", err)
	}
	for _, file := range files {
		texts[file] = string(readText(t, file))
	}
	for name, text := range texts {
		for _, found := range wrongWords(text) {
			t.Errorf("%s: %s", name, found)
		}
	}
}

func TestWrongWordsAreFound(t *testing.T) {
	for text, want := range map[string]int{
		"Yeni içerik yayımlayın.":                     1,
		"Yeni içerik yayınlayın.":                     0,
		"İkili dosya ve SIRLAR":                       2,
		"> Bir kenar\n> sertifikası":                  1,
		"`dağıt` ve [rehber](dağıt.md) ve deploy key": 0,
		"Düzenleyicide geri al, birikili":             0,
	} {
		if got := wrongWords(text); len(got) != want {
			t.Errorf("%q: found %q, want %d", text, got, want)
		}
	}
}

// wrongWords returns each word of the list that text uses, with a piece of the text around it.
func wrongWords(text string) []string {
	text = notWording.ReplaceAllString(text, " ")
	text = strings.ToLowerSpecial(unicode.TurkishCase, strings.Join(strings.Fields(text), " "))
	var found []string
	for _, word := range turkishWords {
		for from := 0; ; {
			i := strings.Index(text[from:], word.not)
			if i < 0 {
				break
			}
			at := from + i
			from = at + len(word.not)
			if before := []rune(text[:at]); len(before) > 0 && unicode.IsLetter(before[len(before)-1]) {
				continue // inside another word
			}
			around := []rune(text[at:])
			if len(around) > 60 {
				around = around[:60]
			}
			found = append(found, "\""+string(around)+"…\": use "+word.use)
		}
	}
	return found
}

func jsonValues(v any, out []string) []string {
	switch v := v.(type) {
	case string:
		out = append(out, v)
	case []any:
		for _, x := range v {
			out = jsonValues(x, out)
		}
	case map[string]any:
		for _, x := range v {
			out = jsonValues(x, out)
		}
	}
	return out
}

func readText(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
