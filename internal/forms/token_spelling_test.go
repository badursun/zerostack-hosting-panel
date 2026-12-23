package forms

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A used token stays used however its signature is written: line breaks inside it and the
// unused bits of its last character do not make it new.
func TestUsedTokenIsRefusedInEverySpelling(t *testing.T) {
	f := newFx(t)
	tok := f.token(testSite)
	f.advance(3 * time.Second)
	post := func(token, addr, text string) int {
		rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", text, "_zs_token", token),
			func(r *http.Request) { r.RemoteAddr = addr + ":1" })
		return rec.Code
	}
	if code := post(tok, "203.0.113.1", "first use"); code != http.StatusOK {
		t.Fatalf("first use: %d", code)
	}
	parts := strings.Split(tok, ".")
	sig := parts[4]
	var variants []string
	for i := 1; i <= 5; i++ {
		variants = append(variants, strings.Join(parts[:4], ".")+"."+sig[:i]+"\n"+sig[i:])
	}
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	last := strings.IndexByte(alphabet, sig[len(sig)-1])
	raw, _ := base64.RawURLEncoding.DecodeString(sig)
	for d := 1; d < 4; d++ {
		alt := sig[:len(sig)-1] + string(alphabet[(last&^3)|((last&3)+d)%4])
		if dec, err := base64.RawURLEncoding.DecodeString(alt); err == nil && string(dec) == string(raw) {
			variants = append(variants, strings.Join(parts[:4], ".")+"."+alt)
		}
	}
	if len(variants) < 6 {
		t.Fatalf("only %d spellings built", len(variants))
	}
	for i, v := range append([]string{tok}, variants...) {
		if code := post(v, fmt.Sprintf("203.0.113.%d", 10+i), fmt.Sprintf("replayed %d", i)); code == http.StatusOK {
			t.Fatalf("spelling %d of a used token was accepted again", i)
		}
	}
	real := 0
	for _, m := range f.messages() {
		if m.State == StateWaiting && m.Reason == "" {
			real++
		}
	}
	if real != 1 {
		t.Fatalf("%d messages stored as real from one token", real)
	}
}
