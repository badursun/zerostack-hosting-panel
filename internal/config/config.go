// Package config loads ZeroStack's configuration from the environment and an optional env file.
//
// Every field is described by struct tags so the same definition drives loading, validation,
// redacted printing and (later) the generated configuration reference:
//
//	env:"NAME"           variable name
//	default:"value"      default when unset
//	required:"a,b"       modes in which the value is required
//	secret:"true"        value is a Secret; NAME_FILE may point to a file holding it
//	help:"text"          one-line description
package config

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/previewhost"
)

// Mode is the subcommand the configuration is validated for.
type Mode string

const (
	ModeControl Mode = "control"
	ModeOrigin  Mode = "origin"
	ModeAdmin   Mode = "admin"
)

// Secret holds a sensitive value. It never prints or logs its content.
type Secret struct{ value string }

func NewSecret(v string) Secret               { return Secret{value: v} }
func (s Secret) Reveal() string               { return s.value }
func (s Secret) IsSet() bool                  { return s.value != "" }
func (s Secret) String() string               { return redacted(s.IsSet()) }
func (s Secret) GoString() string             { return redacted(s.IsSet()) }
func (s Secret) MarshalText() ([]byte, error) { return []byte(redacted(s.IsSet())), nil }

func redacted(set bool) string {
	if set {
		return "[redacted]"
	}
	return ""
}

// Config is the complete runtime configuration.
type Config struct {
	DataDir                string        `env:"ZEROSTACK_DATA_DIR" required:"control,origin,admin" help:"Directory holding the database, content store and releases."`
	PanelHost              string        `env:"ZEROSTACK_PANEL_HOST" required:"control" help:"The only host name that serves the admin panel, e.g. panel.example.com."`
	ControlAddr            string        `env:"ZEROSTACK_CONTROL_ADDR" default:"127.0.0.1:8080" help:"Listen address of the control process (private network only)."`
	OriginAddr             string        `env:"ZEROSTACK_ORIGIN_ADDR" default:"127.0.0.1:8081" help:"Listen address of the static origin (private network only)."`
	FormsAddr              string        `env:"ZEROSTACK_FORMS_ADDR" default:"127.0.0.1:8082" help:"Listen address of the public contact forms listener (private network only; the proxy sends /_zerostack/* here)."`
	OriginAdminAddr        string        `env:"ZEROSTACK_ORIGIN_ADMIN_ADDR" default:"127.0.0.1:8091" help:"Origin health/metrics listener (keep it private)."`
	OriginAdminURL         string        `env:"ZEROSTACK_ORIGIN_ADMIN_URL" help:"Base URL of origin's internal health/metrics listener as reachable from control (e.g. http://zerostack-origin:8091). Empty: http://<ZEROSTACK_ORIGIN_ADMIN_ADDR>."`
	OriginReload           time.Duration `env:"ZEROSTACK_ORIGIN_RELOAD" default:"1s" help:"How often origin checks the publication manifest for changes."`
	OriginAccessLogSample  float64       `env:"ZEROSTACK_ORIGIN_ACCESS_LOG_SAMPLE" default:"0" help:"Fraction of origin requests to log (0 = none, 1 = all). No query strings or cookies are logged."`
	SecretKey              Secret        `env:"ZEROSTACK_SECRET_KEY" secret:"true" required:"control" help:"32-byte base64 key encrypting stored secrets and the database backup. Keep an offline copy."`
	TrustedProxies         string        `env:"ZEROSTACK_TRUSTED_PROXIES" default:"127.0.0.1/32,::1/128" help:"Comma-separated CIDRs, addresses or host names (for example the Docker container/service name) of reverse proxies whose X-Forwarded-* headers are trusted; host names are resolved periodically."`
	SessionIdle            time.Duration `env:"ZEROSTACK_SESSION_IDLE" default:"2h" help:"Panel session idle timeout."`
	SessionMax             time.Duration `env:"ZEROSTACK_SESSION_MAX" default:"12h" help:"Panel session absolute lifetime."`
	HSTS                   bool          `env:"ZEROSTACK_HSTS" default:"true" help:"Send Strict-Transport-Security on panel responses."`
	DevMode                bool          `env:"ZEROSTACK_DEV" default:"false" help:"Development only: accept http:// origins for a localhost panel host. Refused for any other host."`
	TestHolds              bool          `env:"ZEROSTACK_TEST_HOLDS" default:"false" help:"Browser tests only: a request may pause a new site's publish for at most 10 seconds. Needs ZEROSTACK_DEV=true; refused otherwise."`
	AgentShapes            string        `env:"ZEROSTACK_AGENT_SHAPES" help:"Development only: a folder where Test connection of an AI provider writes the shape of the vendor's answers (field names and types, no values). Needs ZEROSTACK_DEV=true; refused otherwise."`
	AuditRetention         time.Duration `env:"ZEROSTACK_AUDIT_RETENTION" help:"Audit log retention override (e.g. 720h); when set it takes precedence over the panel setting (30/90/180/365 days, default 365)."`
	MaxUpload              int64         `env:"ZEROSTACK_MAX_UPLOAD" default:"536870912" help:"Largest accepted upload in bytes (ZIP or files), default 512 MiB."`
	AllowExternalRedirects bool          `env:"ZEROSTACK_ALLOW_EXTERNAL_REDIRECTS" default:"false" help:"Allow site redirects to absolute https:// URLs on other hosts."`
	PreviewHost            string        `env:"ZEROSTACK_PREVIEW_HOST" help:"Host that previews sites before their DNS points here (control default: one level below the panel host's DNS zone: <label>-preview.<zone> or p.<zone>; origin uses the published manifest; \"off\" disables). Needs a DNS record. A name under another registered domain keeps previewed sites' cookies away from the panel."`
	PreviewURL             string        `env:"ZEROSTACK_PREVIEW_URL" help:"Base URL of the preview host as browsers reach it (default https://<preview host>)."`
	Proxy                  string        `env:"ZEROSTACK_PROXY" default:"none" help:"Reverse proxy integration: caddy, traefik or none (routes managed by hand)."`
	OriginUpstream         string        `env:"ZEROSTACK_ORIGIN_UPSTREAM" default:"http://127.0.0.1:8081" help:"Origin address as the reverse proxy reaches it, e.g. http://zerostack-origin:8081."`
	FormsUpstream          string        `env:"ZEROSTACK_FORMS_UPSTREAM" help:"Forms listener address as the reverse proxy reaches it, e.g. http://zerostack-control:8082. Empty: derived from ZEROSTACK_ORIGIN_UPSTREAM (origin -> control, port 8082); off removes the /_zerostack/ path route."`
	CaddyAdmin             string        `env:"ZEROSTACK_CADDY_ADMIN" help:"Caddy Admin API URL on the dedicated internal admin network, e.g. http://caddy-admin:2019."`
	CaddyServer            string        `env:"ZEROSTACK_CADDY_SERVER" default:"srv0" help:"Name of the Caddy HTTP server (the one listening on :443) that gets ZeroStack's routes."`
	TraefikDir             string        `env:"ZEROSTACK_TRAEFIK_DIR" help:"Directory watched by Traefik's file provider (shared with ZeroStack)."`
	TraefikEntryPoints     string        `env:"ZEROSTACK_TRAEFIK_ENTRYPOINTS" default:"websecure" help:"Comma-separated Traefik entry points for site routers."`
	TraefikCertResolver    string        `env:"ZEROSTACK_TRAEFIK_CERT_RESOLVER" help:"Traefik ACME certificate resolver; leave empty when certificates come from elsewhere."`
	TraefikAPI             string        `env:"ZEROSTACK_TRAEFIK_API" help:"Optional Traefik API URL used to confirm routers were loaded."`
	PublicIPs              string        `env:"ZEROSTACK_PUBLIC_IPS" help:"Comma-separated public IPs the sites' DNS should point to (used to report DNS state)."`
	ProbeAddr              string        `env:"ZEROSTACK_PROBE_ADDR" help:"host:port of the proxy's HTTPS listener as reachable from control, used to check TLS and routing (e.g. caddy:443)."`
	ProbeCAFile            string        `env:"ZEROSTACK_PROBE_CA_FILE" help:"Extra PEM root certificates trusted when checking TLS (for internal CAs)."`
	DNSServer              string        `env:"ZEROSTACK_DNS_SERVER" help:"DNS server (host:port) used when checking site domains; empty uses the system resolver."`
	BusinessTZ             string        `env:"ZEROSTACK_BUSINESS_TZ" default:"Europe/Istanbul" help:"Time zone for expiry dates, reminders and schedules."`
	MailTime               string        `env:"ZEROSTACK_MAIL_TIME" default:"09:00" help:"Local time (business time zone) of the daily renewal reminder run, HH:MM."`
	S3Endpoint             string        `env:"ZEROSTACK_S3_ENDPOINT" help:"S3-compatible storage for backups, e.g. https://<account>.r2.cloudflarestorage.com. Empty: backups are off."`
	S3Region               string        `env:"ZEROSTACK_S3_REGION" default:"auto" help:"Storage region (\"auto\" for Cloudflare R2)."`
	S3Bucket               string        `env:"ZEROSTACK_S3_BUCKET" help:"Private bucket for backups."`
	S3Prefix               string        `env:"ZEROSTACK_S3_PREFIX" default:"zerostack" help:"Folder inside the bucket. One installation per folder."`
	S3AccessKey            string        `env:"ZEROSTACK_S3_ACCESS_KEY" help:"Access key ID, limited to this bucket."`
	S3SecretKey            Secret        `env:"ZEROSTACK_S3_SECRET_KEY" secret:"true" help:"Secret access key."`
	BackupTime             string        `env:"ZEROSTACK_BACKUP_TIME" default:"03:00" help:"Time of the daily backup (HH:MM, business time zone)."`
	UpdateMode             string        `env:"ZEROSTACK_UPDATE_MODE" default:"in-app" help:"How updates are applied: in-app (default), image (notify only) or off (no update requests)."`
	UpdateURL              string        `env:"ZEROSTACK_UPDATE_URL" help:"Base URL whose channel-stable and channel-prerelease folders serve release.json and release.json.sig (HTTPS; plain GET, no identifiers). Empty: the project's GitHub releases download URL."`
	LogFormat              string        `env:"ZEROSTACK_LOG_FORMAT" default:"json" help:"Log format: json or text."`
	LogLevel               string        `env:"ZEROSTACK_LOG_LEVEL" default:"info" help:"Log level: debug, info, warn or error."`
	ShutdownIn             time.Duration `env:"ZEROSTACK_SHUTDOWN_TIMEOUT" default:"20s" help:"Graceful shutdown timeout."`

	Location *time.Location `env:"-"`
}

// Field describes one configuration variable (used for docs and printing).
type Field struct {
	Env, Default, Help string
	Required           []Mode
	Secret             bool
}

// Fields lists the configuration variables in declaration order.
func Fields() []Field {
	t := reflect.TypeFor[Config]()
	var out []Field
	for i := range t.NumField() {
		f := t.Field(i)
		env := f.Tag.Get("env")
		if env == "" || env == "-" {
			continue
		}
		var req []Mode
		if r := f.Tag.Get("required"); r != "" {
			for m := range strings.SplitSeq(r, ",") {
				req = append(req, Mode(strings.TrimSpace(m)))
			}
		}
		out = append(out, Field{Env: env, Default: f.Tag.Get("default"), Help: f.Tag.Get("help"), Required: req, Secret: f.Tag.Get("secret") == "true"})
	}
	return out
}

// Load reads configuration for mode. lookup is normally os.LookupEnv; values from envFile
// (KEY=value lines) are used only for variables not set in the environment.
// All problems are returned together.
func Load(mode Mode, lookup func(string) (string, bool), envFile string) (*Config, error) {
	fileVals := map[string]string{}
	if envFile != "" {
		var err error
		if fileVals, err = readEnvFile(envFile); err != nil {
			return nil, err
		}
	}
	get := func(name string) (string, bool) {
		if v, ok := lookup(name); ok {
			return v, true
		}
		v, ok := fileVals[name]
		return v, ok
	}

	var cfg Config
	var errs []error
	v := reflect.ValueOf(&cfg).Elem()
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		env := f.Tag.Get("env")
		if env == "" || env == "-" {
			continue
		}
		raw, ok := get(env)
		if f.Tag.Get("secret") == "true" {
			if path, fok := get(env + "_FILE"); fok && path != "" {
				if ok && raw != "" {
					errs = append(errs, fmt.Errorf("%s and %s_FILE are both set; use one", env, env))
					continue
				}
				b, err := os.ReadFile(path)
				if err != nil {
					errs = append(errs, fmt.Errorf("%s_FILE: %w", env, err))
					continue
				}
				raw, ok = strings.TrimRight(string(b), "\r\n"), true
			}
		}
		if !ok || raw == "" {
			raw = f.Tag.Get("default")
		}
		if raw == "" {
			if slices.Contains(strings.Split(f.Tag.Get("required"), ","), string(mode)) {
				errs = append(errs, fmt.Errorf("%s is required for %s", env, mode))
			}
			continue
		}
		if err := setField(v.Field(i), raw); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", env, err))
		}
	}
	errs = append(errs, cfg.validate(mode)...)
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return &cfg, nil
}

func setField(f reflect.Value, raw string) error {
	switch f.Interface().(type) {
	case string:
		f.SetString(raw)
	case Secret:
		f.Set(reflect.ValueOf(NewSecret(raw)))
	case time.Duration:
		d, err := time.ParseDuration(raw)
		if err != nil {
			return err
		}
		f.SetInt(int64(d))
	case float64:
		n, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return err
		}
		f.SetFloat(n)
	case int64:
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return err
		}
		f.SetInt(n)
	case int:
		n, err := strconv.Atoi(raw)
		if err != nil {
			return err
		}
		f.SetInt(int64(n))
	case bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return err
		}
		f.SetBool(b)
	default:
		return fmt.Errorf("unsupported field type %s", f.Type())
	}
	return nil
}

// previewZoneFinder is a variable so tests can replace DNS lookups.
var previewZoneFinder = previewhost.Zone

func defaultPreviewHost(panelHost string) string {
	ctx, cancel := context.WithTimeout(context.Background(), previewhost.LookupTimeout)
	defer cancel()
	if preview, _, ok := previewhost.DefaultPreviewWith(ctx, panelHost, previewZoneFinder); ok {
		return preview
	}
	return "p." + panelHost
}

func (c *Config) validate(mode Mode) []error {
	var errs []error
	if c.BusinessTZ != "" {
		loc, err := time.LoadLocation(c.BusinessTZ)
		if err != nil {
			errs = append(errs, fmt.Errorf("ZEROSTACK_BUSINESS_TZ: unknown time zone %q", c.BusinessTZ))
		}
		c.Location = loc
	}
	if c.LogFormat != "json" && c.LogFormat != "text" {
		errs = append(errs, fmt.Errorf("ZEROSTACK_LOG_FORMAT must be json or text, got %q", c.LogFormat))
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("ZEROSTACK_LOG_LEVEL must be debug, info, warn or error, got %q", c.LogLevel))
	}
	if c.DevMode && c.PanelHost != "" && c.PanelHost != "localhost" && c.PanelHost != "127.0.0.1" {
		errs = append(errs, fmt.Errorf("ZEROSTACK_DEV is only allowed with ZEROSTACK_PANEL_HOST=localhost"))
	}
	if c.TestHolds && !c.DevMode {
		errs = append(errs, fmt.Errorf("ZEROSTACK_TEST_HOLDS is only allowed with ZEROSTACK_DEV=true"))
	}
	if c.AgentShapes != "" && !c.DevMode {
		errs = append(errs, fmt.Errorf("ZEROSTACK_AGENT_SHAPES is only allowed with ZEROSTACK_DEV=true"))
	}
	if c.SessionIdle <= 0 || c.SessionMax < c.SessionIdle {
		errs = append(errs, fmt.Errorf("ZEROSTACK_SESSION_IDLE must be positive and not longer than ZEROSTACK_SESSION_MAX"))
	}
	switch {
	case c.PreviewHost == "off":
		c.PreviewHost, c.PreviewURL = "", ""
	case c.PreviewHost == "" && c.PanelHost != "" && mode == ModeControl:
		// Control resolves the default once; origin serves PreviewHost from the published manifest.
		c.PreviewHost = defaultPreviewHost(c.PanelHost)
	}
	if c.PreviewHost != "" {
		c.PreviewHost = strings.ToLower(strings.TrimSuffix(c.PreviewHost, "."))
		if c.PreviewHost == c.PanelHost || strings.ContainsAny(c.PreviewHost, ":/ ") {
			errs = append(errs, fmt.Errorf("ZEROSTACK_PREVIEW_HOST must be a host name different from the panel host"))
		}
		if c.PreviewURL == "" {
			c.PreviewURL = "https://" + c.PreviewHost
		}
		c.PreviewURL = strings.TrimSuffix(c.PreviewURL, "/")
	}
	errs = append(errs, c.validateBackup()...)
	switch c.UpdateMode {
	case "", "in-app", "image", "off":
	default:
		errs = append(errs, fmt.Errorf("ZEROSTACK_UPDATE_MODE must be in-app, image or off, got %q", c.UpdateMode))
	}
	if c.UpdateURL != "" {
		u, err := url.Parse(c.UpdateURL)
		local := err == nil && u.Host != "" && localHost(u.Hostname())
		if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
			u.Scheme != "https" && !(u.Scheme == "http" && local) {
			errs = append(errs, fmt.Errorf("ZEROSTACK_UPDATE_URL must be an https URL without credentials or query (http:// only on a private network)"))
		}
	}
	switch c.Proxy {
	case "none", "caddy", "traefik":
	default:
		errs = append(errs, fmt.Errorf("ZEROSTACK_PROXY must be caddy, traefik or none"))
	}
	if c.OriginAccessLogSample < 0 || c.OriginAccessLogSample > 1 {
		errs = append(errs, fmt.Errorf("ZEROSTACK_ORIGIN_ACCESS_LOG_SAMPLE must be between 0 and 1"))
	}
	if c.OriginReload < 100*time.Millisecond {
		errs = append(errs, fmt.Errorf("ZEROSTACK_ORIGIN_RELOAD must be at least 100ms"))
	}
	if c.AuditRetention < 0 {
		errs = append(errs, fmt.Errorf("ZEROSTACK_AUDIT_RETENTION must be a positive duration"))
	}
	if c.MailTime != "" {
		if _, _, ok := parseClock(c.MailTime); !ok {
			errs = append(errs, fmt.Errorf("ZEROSTACK_MAIL_TIME must be HH:MM (24-hour), got %q", c.MailTime))
		}
	}
	if c.PanelHost != "" && strings.ContainsAny(c.PanelHost, ":/ ") {
		errs = append(errs, fmt.Errorf("ZEROSTACK_PANEL_HOST must be a bare host name such as panel.example.com"))
	}
	if c.DNSServer != "" {
		if _, _, err := net.SplitHostPort(c.DNSServer); err != nil {
			errs = append(errs, fmt.Errorf("ZEROSTACK_DNS_SERVER must be host:port, got %q", c.DNSServer))
		}
	}
	return errs
}

var (
	bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	prefixName = regexp.MustCompile(`^[A-Za-z0-9_-]+(/[A-Za-z0-9_-]+)*$`)
)

// localHost reports whether a host is this machine, a private address or a name without a dot
// (a container on the same network). Only there may backups travel without TLS.
func localHost(host string) bool {
	if a, err := netip.ParseAddr(host); err == nil {
		return a.IsLoopback() || a.IsPrivate()
	}
	return !strings.Contains(host, ".")
}

func validEndpoint(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && localHost(u.Hostname())
}

// ValidStorage checks a storage address the way the ZEROSTACK_S3_* variables are checked.
func ValidStorage(endpoint, bucket, prefix string) bool {
	return validEndpoint(endpoint) && bucketName.MatchString(bucket) && prefixName.MatchString(prefix)
}

// Backups reports whether backup storage is configured in the environment.
func (c *Config) Backups() bool { return c.S3Endpoint != "" }

// DefaultUpdateURL is the root under which the fixed channel-stable and channel-prerelease
// folders serve release.json and release.json.sig when ZEROSTACK_UPDATE_URL is empty.
const DefaultUpdateURL = "https://github.com/badursun/zerostack-hosting-panel/releases/download"

func (c *Config) validateBackup() []error {
	var errs []error
	if _, err := time.Parse("15:04", c.BackupTime); err != nil && c.BackupTime != "" {
		errs = append(errs, fmt.Errorf("ZEROSTACK_BACKUP_TIME must be HH:MM, got %q", c.BackupTime))
	}
	if !c.Backups() {
		if c.S3Bucket != "" || c.S3AccessKey != "" || c.S3SecretKey.Reveal() != "" {
			errs = append(errs, fmt.Errorf("ZEROSTACK_S3_ENDPOINT is required when other ZEROSTACK_S3_* values are set"))
		}
		return errs
	}
	if !validEndpoint(c.S3Endpoint) {
		errs = append(errs, fmt.Errorf("ZEROSTACK_S3_ENDPOINT must be a URL such as https://s3.example.com (http:// only on a private network)"))
	}
	if !bucketName.MatchString(c.S3Bucket) {
		errs = append(errs, fmt.Errorf("ZEROSTACK_S3_BUCKET is missing or not a bucket name"))
	}
	if !prefixName.MatchString(c.S3Prefix) {
		errs = append(errs, fmt.Errorf("ZEROSTACK_S3_PREFIX may contain letters, digits, - and _, separated by /"))
	}
	if c.S3AccessKey == "" || c.S3SecretKey.Reveal() == "" {
		errs = append(errs, fmt.Errorf("ZEROSTACK_S3_ACCESS_KEY and ZEROSTACK_S3_SECRET_KEY are required for backups"))
	}
	return errs
}

func readEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("config file: %w", err)
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, val, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("config file %s:%d: expected KEY=value", path, n)
		}
		val = strings.TrimSpace(val)
		if len(val) >= 2 && (val[0] == '"' && val[len(val)-1] == '"' || val[0] == '\'' && val[len(val)-1] == '\'') {
			val = val[1 : len(val)-1]
		}
		out[strings.TrimSpace(k)] = val
	}
	return out, sc.Err()
}

// Print writes every variable with its effective value; secrets are redacted.
func (c *Config) Print(w interface{ Write([]byte) (int, error) }) {
	v := reflect.ValueOf(c).Elem()
	t := v.Type()
	for i := range t.NumField() {
		env := t.Field(i).Tag.Get("env")
		if env == "" || env == "-" {
			continue
		}
		fmt.Fprintf(w, "%s=%v\n", env, v.Field(i).Interface())
	}
}

// parseClock parses a strict HH:MM 24-hour time.
func parseClock(s string) (hour, minute int, ok bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, 0, false
	}
	for _, i := range []int{0, 1, 3, 4} {
		if s[i] < '0' || s[i] > '9' {
			return 0, 0, false
		}
	}
	hour = int(s[0]-'0')*10 + int(s[1]-'0')
	minute = int(s[3]-'0')*10 + int(s[4]-'0')
	if hour > 23 || minute > 59 {
		return 0, 0, false
	}
	return hour, minute, true
}

// MailTimeOfDay returns the configured reminder time of day, defaulting to 09:00.
func (c *Config) MailTimeOfDay() (hour, minute int) {
	t := c.MailTime
	if t == "" {
		t = "09:00"
	}
	if h, m, ok := parseClock(t); ok {
		return h, m
	}
	return 9, 0
}
