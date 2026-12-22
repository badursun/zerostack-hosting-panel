package formhelper

import (
	"bytes"
	"testing"
)

func TestScript(t *testing.T) {
	js, err := Script()
	if err != nil {
		t.Fatal(err)
	}
	// Every page with a form loads it, also over a slow line.
	if len(js) > 7<<10 || len(js) < 2<<10 {
		t.Errorf("%d bytes", len(js))
	}
	for _, part := range []string{"/_zerostack/form/token", "_zs_trap", "zerostack:sent", "Teşekkürler", "was not sent", "gönderilmedi"} {
		if !bytes.Contains(js, []byte(part)) {
			t.Errorf("%q is missing", part)
		}
	}
	for _, part := range []string{"eval(", "Function(", "innerHTML"} {
		if bytes.Contains(js, []byte(part)) {
			t.Errorf("%q does not work with a strict policy", part)
		}
	}
}
