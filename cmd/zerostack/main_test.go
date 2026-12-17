package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestCommands(t *testing.T) {
	cases := []struct {
		args     []string
		code     int
		contains string
	}{
		{[]string{"version"}, 0, "zerostack dev"},
		{[]string{"help"}, 0, "Usage:"},
		{nil, 2, "Usage:"},
		{[]string{"restore"}, exitNotImplemented, "not implemented"},
		{[]string{"admin"}, 2, "reset-password"},
		{[]string{"admin", "gen-key"}, 0, "="},
		{[]string{"bogus"}, 2, "unknown command"},
	}
	for _, c := range cases {
		var out, errOut bytes.Buffer
		code := run(c.args, &out, &errOut)
		if code != c.code || !strings.Contains(out.String()+errOut.String(), c.contains) {
			t.Errorf("%v: code %d output %q", c.args, code, out.String()+errOut.String())
		}
	}
}

func TestControlConfigErrorsAndRedactedPrint(t *testing.T) {
	t.Setenv("ZEROSTACK_DATA_DIR", "")
	var out, errOut bytes.Buffer
	if code := run([]string{"control"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "ZEROSTACK_PANEL_HOST") {
		t.Fatalf("want config error listing missing keys, got %d %q", code, errOut.String())
	}

	t.Setenv("ZEROSTACK_DATA_DIR", t.TempDir())
	t.Setenv("ZEROSTACK_PANEL_HOST", "panel.example.com")
	t.Setenv("ZEROSTACK_SECRET_KEY", "Y2FuYXJ5LXByaW50LXNlY3JldC0zMi1ieXRlcy1sb25n")
	out.Reset()
	if code := run([]string{"control", "--print-config"}, &out, &errOut); code != 0 {
		t.Fatalf("print-config failed: %s", errOut.String())
	}
	if strings.Contains(out.String(), "Y2FuYXJ5") || !strings.Contains(out.String(), "ZEROSTACK_SECRET_KEY=[redacted]") {
		t.Fatalf("print-config output wrong:\n%s", out.String())
	}
}
