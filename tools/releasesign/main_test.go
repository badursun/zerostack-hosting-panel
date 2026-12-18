package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/update"
)

func TestKeygenSignVerify(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key")
	var out bytes.Buffer
	if err := run([]string{"keygen", "-out", keyFile}, "", &out); err != nil {
		t.Fatal(err)
	}
	secret, err := os.ReadFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(keyFile); st.Mode().Perm() != 0o600 || strings.Contains(out.String(), strings.TrimSpace(string(secret))) {
		t.Fatalf("private key exposed: %v\n%s", st.Mode(), out.String())
	}
	if err := run([]string{"keygen", "-out", keyFile}, "", &out); err == nil {
		t.Fatal("an existing key was overwritten")
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	keys, err := update.ParseKeys(lines[len(lines)-1])
	if err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(dir, "release.json")
	raw, _ := json.Marshal(update.Release{Format: update.Format, Version: "v0.1.0", MinUpdatableFrom: "v0.1.0", SchemaVersion: 13, PublishedAt: time.Now(),
		Assets: map[string]update.Asset{"linux/amd64": {URL: "https://example.com/z", SHA256: strings.Repeat("a", 64), Size: 1}}})
	os.WriteFile(file, raw, 0o644)
	if err := run([]string{"sign", file}, string(secret), &out); err != nil {
		t.Fatal(err)
	}
	if err := verify(file, keys, &out); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"sign", file}, "not a key canary", &out); err == nil || strings.Contains(err.Error(), "canary") {
		t.Fatalf("bad key: %v", err)
	}
	// What could not be installed is not signed either.
	os.WriteFile(file, []byte(`{"format":1,"version":"latest"}`), 0o644)
	if err := run([]string{"sign", file}, string(secret), &out); err == nil {
		t.Fatal("signed an unusable release")
	}
}
