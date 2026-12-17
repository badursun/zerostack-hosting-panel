package logging

import (
	"bytes"
	"strings"
	"testing"
)

func TestSensitiveKeysAreRedacted(t *testing.T) {
	var buf bytes.Buffer
	log := New(&buf, "json", "debug")
	log.Info("x", "smtp_password", "canary1", "ResendAPIKey", "canary2", "site", "example.com")
	out := buf.String()
	if strings.Contains(out, "canary") {
		t.Fatalf("secret leaked: %s", out)
	}
	if !strings.Contains(out, "example.com") {
		t.Fatalf("normal value missing: %s", out)
	}
}
