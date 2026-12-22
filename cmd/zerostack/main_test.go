package main

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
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
		{[]string{"restore"}, 2, "--snapshot"},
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

func TestHealthcheck(t *testing.T) {
	var gotPath, gotHost string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotHost = r.URL.Path, r.Host
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	t.Setenv("ZEROSTACK_PANEL_HOST", "panel.example.com")
	t.Setenv("ZEROSTACK_CONTROL_ADDR", fmt.Sprintf("0.0.0.0:%d", port))
	var out, errOut bytes.Buffer
	if code := run([]string{"healthcheck", "control"}, &out, &errOut); code != 0 {
		t.Fatalf("control healthcheck: %d %q", code, errOut.String())
	}
	if gotPath != "/api/health" || gotHost != "panel.example.com" {
		t.Fatalf("control probe sent path=%q host=%q", gotPath, gotHost)
	}
	t.Setenv("ZEROSTACK_PANEL_HOST", "")
	if code := run([]string{"healthcheck", "control"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "ZEROSTACK_PANEL_HOST") {
		t.Fatalf("missing panel host: %d %q", code, errOut.String())
	}

	t.Setenv("ZEROSTACK_ORIGIN_ADMIN_ADDR", srv.Listener.Addr().String())
	errOut.Reset()
	if code := run([]string{"healthcheck", "origin"}, &out, &errOut); code != 0 {
		t.Fatalf("origin healthcheck: %d %q", code, errOut.String())
	}
	if gotPath != "/healthz" {
		t.Fatalf("origin probe sent path=%q", gotPath)
	}

	if code := run([]string{"healthcheck"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "usage") {
		t.Fatalf("missing mode: %d %q", code, errOut.String())
	}
	if code := run([]string{"healthcheck", "bogus"}, &out, &errOut); code != 2 {
		t.Fatalf("bad mode: %d", code)
	}
	t.Setenv("ZEROSTACK_ORIGIN_ADMIN_ADDR", "not-an-address")
	if code := run([]string{"healthcheck", "origin"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "invalid") {
		t.Fatalf("invalid address: %d %q", code, errOut.String())
	}
}

func TestHealthcheckFailsOnUnhealthyStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	t.Setenv("ZEROSTACK_PANEL_HOST", "panel.example.com")
	t.Setenv("ZEROSTACK_CONTROL_ADDR", srv.Listener.Addr().String())
	var out, errOut bytes.Buffer
	if code := run([]string{"healthcheck", "control"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "503") {
		t.Fatalf("unhealthy status: %d %q", code, errOut.String())
	}
}
