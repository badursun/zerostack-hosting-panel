package i18n

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// A locale file with the same key twice still parses: the last one silently wins, and a merge
// can leave such a pair behind. Every locale file must have each key once.
func TestLocaleFilesHaveNoDuplicateKeys(t *testing.T) {
	root := filepath.Join("..", "..")
	var files []string
	for _, pattern := range []string{"web/src/locales/*.json", "internal/i18n/catalogs/*.json", "site/locales/*.json"} {
		m, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	if len(files) < 4 {
		t.Fatalf("locale files not found: %v", files)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if dups, err := duplicateKeys(b); err != nil {
			t.Errorf("%s: %v", f, err)
		} else if len(dups) > 0 {
			t.Errorf("%s: keys given more than once: %v", f, dups)
		}
	}
}

func TestDuplicateKeysFindsThem(t *testing.T) {
	dups, err := duplicateKeys([]byte(`{"a": "x", "b": {"one": "1", "one": "2"}, "a": "y"}`))
	if err != nil || fmt.Sprint(dups) != "[b.one a]" {
		t.Fatalf("%v %v", dups, err)
	}
}

// duplicateKeys walks a JSON document and returns the paths of keys repeated in one object.
func duplicateKeys(b []byte) ([]string, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	var dups []string
	var walk func(prefix string) error
	walk = func(prefix string) error {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		delim, ok := tok.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				kt, err := d.Token()
				if err != nil {
					return err
				}
				k := kt.(string)
				path := k
				if prefix != "" {
					path = prefix + "." + k
				}
				if seen[k] {
					dups = append(dups, path)
				}
				seen[k] = true
				if err := walk(path); err != nil {
					return err
				}
			}
		case '[':
			for i := 0; d.More(); i++ {
				if err := walk(fmt.Sprintf("%s[%d]", prefix, i)); err != nil {
					return err
				}
			}
		}
		_, err = d.Token() // the closing delimiter
		return err
	}
	if err := walk(""); err != nil && err != io.EOF {
		return nil, err
	}
	return dups, nil
}
