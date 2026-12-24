package config

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testKey = "ZGV2LW9ubHktbm90LWEtc2VjcmV0LTMyLWJ5dGVzISE="

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestMain(m *testing.M) {
	// Config tests must not depend on DNS; the zone lookup is tested in internal/previewhost.
	previewZoneFinder = func(context.Context, string) (string, error) { return "", errors.New("no zone in tests") }
	os.Exit(m.Run())
}

func TestLoadReportsEveryMissingRequiredValue(t *testing.T) {
	_, err := Load(ModeControl, env(nil), "")
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"ZEROSTACK_DATA_DIR", "ZEROSTACK_PANEL_HOST", "ZEROSTACK_SECRET_KEY"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s: %v", want, err)
		}
	}
}

func TestOriginDoesNotNeedControlValues(t *testing.T) {
	cfg, err := Load(ModeOrigin, env(map[string]string{"ZEROSTACK_DATA_DIR": "/data"}), "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OriginAddr != "127.0.0.1:8081" || cfg.Location == nil {
		t.Fatalf("defaults not applied: %+v", cfg)
	}
}

func TestSecretFromFileAndRedaction(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key")
	if err := os.WriteFile(keyFile, []byte("canary-secret-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(ModeControl, env(map[string]string{
		"ZEROSTACK_DATA_DIR": "/data", "ZEROSTACK_PANEL_HOST": "panel.example.com",
		"ZEROSTACK_SECRET_KEY_FILE": keyFile,
	}), "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SecretKey.Reveal() != "canary-secret-value" {
		t.Fatalf("secret not read from file")
	}
	var buf bytes.Buffer
	cfg.Print(&buf)
	if strings.Contains(buf.String(), "canary") {
		t.Fatalf("secret leaked in Print output:\n%s", buf.String())
	}
	if s := strings.Join([]string{cfg.SecretKey.String(), cfg.SecretKey.GoString()}, ""); strings.Contains(s, "canary") {
		t.Fatal("secret leaked through String/GoString")
	}
}

func TestSecretAndFileBothSetIsAnError(t *testing.T) {
	_, err := Load(ModeControl, env(map[string]string{
		"ZEROSTACK_DATA_DIR": "/d", "ZEROSTACK_PANEL_HOST": "p.example.com",
		"ZEROSTACK_SECRET_KEY": "x", "ZEROSTACK_SECRET_KEY_FILE": "/nope",
	}), "")
	if err == nil || !strings.Contains(err.Error(), "both set") {
		t.Fatalf("want both-set error, got %v", err)
	}
}

func TestEnvFileAndEnvironmentPrecedence(t *testing.T) {
	file := filepath.Join(t.TempDir(), "zerostack.env")
	content := "# comment\nZEROSTACK_DATA_DIR=/from-file\nZEROSTACK_LOG_FORMAT=\"text\"\n"
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(ModeOrigin, env(map[string]string{"ZEROSTACK_DATA_DIR": "/from-env"}), file)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DataDir != "/from-env" || cfg.LogFormat != "text" {
		t.Fatalf("precedence wrong: %+v", cfg)
	}
}

func TestValidation(t *testing.T) {
	_, err := Load(ModeOrigin, env(map[string]string{
		"ZEROSTACK_DATA_DIR": "/d", "ZEROSTACK_BUSINESS_TZ": "Mars/Olympus",
		"ZEROSTACK_LOG_FORMAT": "xml", "ZEROSTACK_LOG_LEVEL": "loud", "ZEROSTACK_PANEL_HOST": "https://x",
		"ZEROSTACK_DNS_SERVER": "127.0.0.1",
	}), "")
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{"BUSINESS_TZ", "LOG_FORMAT", "LOG_LEVEL", "PANEL_HOST", "DNS_SERVER"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %s in %v", want, err)
		}
	}
}

func TestFieldsDescribeEveryVariable(t *testing.T) {
	for _, f := range Fields() {
		if f.Help == "" {
			t.Errorf("%s has no help text", f.Env)
		}
	}
}

func TestMailTimeValidationAndDefault(t *testing.T) {
	base := map[string]string{
		"ZEROSTACK_DATA_DIR": "/d", "ZEROSTACK_PANEL_HOST": "p.example.com",
		"ZEROSTACK_SECRET_KEY": "ZGV2LW9ubHktbm90LWEtc2VjcmV0LTMyLWJ5dGVzISE=",
	}
	cfg, err := Load(ModeControl, env(base), "")
	if err != nil {
		t.Fatal(err)
	}
	if h, m := cfg.MailTimeOfDay(); h != 9 || m != 0 {
		t.Fatalf("default mail time %02d:%02d", h, m)
	}
	bad := map[string]string{"ZEROSTACK_DATA_DIR": "/d", "ZEROSTACK_PANEL_HOST": "p.example.com",
		"ZEROSTACK_SECRET_KEY": "ZGV2LW9ubHktbm90LWEtc2VjcmV0LTMyLWJ5dGVzISE=", "ZEROSTACK_MAIL_TIME": "25:00"}
	if _, err := Load(ModeControl, env(bad), ""); err == nil || !strings.Contains(err.Error(), "ZEROSTACK_MAIL_TIME") {
		t.Fatalf("invalid mail time accepted: %v", err)
	}
	good := map[string]string{"ZEROSTACK_DATA_DIR": "/d", "ZEROSTACK_PANEL_HOST": "p.example.com",
		"ZEROSTACK_SECRET_KEY": "ZGV2LW9ubHktbm90LWEtc2VjcmV0LTMyLWJ5dGVzISE=", "ZEROSTACK_MAIL_TIME": "07:45"}
	cfg, err = Load(ModeControl, env(good), "")
	if err != nil {
		t.Fatal(err)
	}
	if h, m := cfg.MailTimeOfDay(); h != 7 || m != 45 {
		t.Fatalf("mail time %02d:%02d", h, m)
	}
}

func TestAuditRetentionEnvOverrideAndValidation(t *testing.T) {
	base := map[string]string{
		"ZEROSTACK_DATA_DIR": "/d", "ZEROSTACK_PANEL_HOST": "p.example.com",
		"ZEROSTACK_SECRET_KEY": "ZGV2LW9ubHktbm90LWEtc2VjcmV0LTMyLWJ5dGVzISE=",
	}
	cfg, err := Load(ModeControl, env(base), "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AuditRetention != 0 {
		t.Fatalf("unset audit retention should be zero (panel setting applies), got %v", cfg.AuditRetention)
	}
	withEnv := map[string]string{}
	for k, v := range base {
		withEnv[k] = v
	}
	withEnv["ZEROSTACK_AUDIT_RETENTION"] = "720h"
	cfg, err = Load(ModeControl, env(withEnv), "")
	if err != nil || cfg.AuditRetention != 720*time.Hour {
		t.Fatalf("env override: %v %v", cfg.AuditRetention, err)
	}
	bad := map[string]string{}
	for k, v := range base {
		bad[k] = v
	}
	bad["ZEROSTACK_AUDIT_RETENTION"] = "-1h"
	if _, err := Load(ModeControl, env(bad), ""); err == nil || !strings.Contains(err.Error(), "ZEROSTACK_AUDIT_RETENTION") {
		t.Fatalf("negative retention accepted: %v", err)
	}
}

func TestPreviewHostDefaultsFromDNSZone(t *testing.T) {
	orig := previewZoneFinder
	defer func() { previewZoneFinder = orig }()
	zones := map[string]string{
		"panel.example.com.tr": "example.com.tr",
		"panel.example.com":    "example.com",
		"example.com":          "example.com",
		"a.b.example.com":      "example.com",
	}
	previewZoneFinder = func(_ context.Context, host string) (string, error) {
		if zone, ok := zones[host]; ok {
			return zone, nil
		}
		return "", errors.New("no zone")
	}
	for _, tc := range []struct{ panel, want string }{
		{"panel.example.com.tr", "panel-preview.example.com.tr"},
		{"panel.example.com", "panel-preview.example.com"},
		{"example.com", "p.example.com"},
		{"a.b.example.com", "p.a.b.example.com"},
		{"panel.unknown.invalid", "p.panel.unknown.invalid"},
	} {
		cfg, err := Load(ModeControl, env(map[string]string{"ZEROSTACK_DATA_DIR": "/d", "ZEROSTACK_PANEL_HOST": tc.panel, "ZEROSTACK_SECRET_KEY": testKey}), "")
		if err != nil {
			t.Fatalf("%s: %v", tc.panel, err)
		}
		if cfg.PreviewHost != tc.want || cfg.PreviewURL != "https://"+tc.want {
			t.Errorf("panel %s: preview=%q url=%q want %q", tc.panel, cfg.PreviewHost, cfg.PreviewURL, tc.want)
		}
	}
	// An explicit host is never rewritten by the zone rule.
	cfg, err := Load(ModeControl, env(map[string]string{
		"ZEROSTACK_DATA_DIR": "/d", "ZEROSTACK_PANEL_HOST": "panel.example.com.tr",
		"ZEROSTACK_SECRET_KEY": testKey, "ZEROSTACK_PREVIEW_HOST": "preview.custom.example.com",
	}), "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PreviewHost != "preview.custom.example.com" {
		t.Errorf("explicit preview changed: %q", cfg.PreviewHost)
	}
}

func TestOriginDoesNotResolveDefaultPreviewHost(t *testing.T) {
	calls := 0
	orig := previewZoneFinder
	previewZoneFinder = func(context.Context, string) (string, error) {
		calls++
		return "example.com", nil
	}
	defer func() { previewZoneFinder = orig }()
	cfg, err := Load(ModeOrigin, env(map[string]string{
		"ZEROSTACK_DATA_DIR": "/d", "ZEROSTACK_PANEL_HOST": "panel.example.com",
	}), "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PreviewHost != "" || calls != 0 {
		t.Fatalf("origin resolved preview host %q after %d DNS lookups; it uses the published manifest", cfg.PreviewHost, calls)
	}
}

func TestTestHoldsNeedDevelopmentMode(t *testing.T) {
	base := map[string]string{"ZEROSTACK_DATA_DIR": "/d", "ZEROSTACK_PANEL_HOST": "localhost", "ZEROSTACK_SECRET_KEY": testKey,
		"ZEROSTACK_TEST_HOLDS": "true"}
	if _, err := Load(ModeControl, env(base), ""); err == nil || !strings.Contains(err.Error(), "ZEROSTACK_TEST_HOLDS") {
		t.Fatalf("test holds without development mode: %v", err)
	}
	base["ZEROSTACK_DEV"] = "true"
	cfg, err := Load(ModeControl, env(base), "")
	if err != nil || !cfg.TestHolds {
		t.Fatalf("test holds in development mode: %+v %v", cfg, err)
	}
}

func TestAgentShapesNeedDevelopmentMode(t *testing.T) {
	base := map[string]string{"ZEROSTACK_DATA_DIR": "/d", "ZEROSTACK_PANEL_HOST": "localhost", "ZEROSTACK_SECRET_KEY": testKey,
		"ZEROSTACK_AGENT_SHAPES": "/tmp/shapes"}
	if _, err := Load(ModeControl, env(base), ""); err == nil || !strings.Contains(err.Error(), "ZEROSTACK_AGENT_SHAPES") {
		t.Fatalf("shape recording without development mode: %v", err)
	}
	base["ZEROSTACK_DEV"] = "true"
	cfg, err := Load(ModeControl, env(base), "")
	if err != nil || cfg.AgentShapes != "/tmp/shapes" {
		t.Fatalf("shape recording in development mode: %+v %v", cfg, err)
	}
}
