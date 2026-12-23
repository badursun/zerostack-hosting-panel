//go:build integration

package control

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/mail"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// P12 §8: real Caddy and Traefik containers in front of the real forms listener and control
// panel, with a fake SMTP server behind the delivery loop. Each proxy gets its own containers
// and its own temporary installation.
func TestFormsAcceptanceRealProxies(t *testing.T) {
	t.Parallel()
	accRequireDocker(t)
	for _, kind := range []string{"caddy", "traefik"} {
		kind := kind
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			accProxyAcceptance(t, kind)
		})
	}
}

// Each web server has a network of documentation addresses and a fixed address in it. Visitors come from
// the gateway of that network, which is not trusted.
var accNetworks = map[string]struct{ subnet, proxy string }{
	"caddy":   {"198.51.100.0/24", "198.51.100.2"},
	"traefik": {"203.0.113.0/24", "203.0.113.2"},
}

// accTrustedProxies are the private networks and loopback that the compose files trust, and the one address
// of the web server. On Linux its requests come from that address, on macOS Docker passes them on from loopback.
func accTrustedProxies(kind string) string {
	return "127.0.0.0/8,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,::1/128," + accNetworks[kind].proxy + "/32"
}

func accRequireDocker(t *testing.T) {
	t.Helper()
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("docker not available")
	}
}

func accListen(t *testing.T, address string) (net.Listener, int) {
	t.Helper()
	ln, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln, ln.Addr().(*net.TCPAddr).Port
}

func accDocker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func accDockerPort(t *testing.T, container, port string) int {
	t.Helper()
	_, portText, err := net.SplitHostPort(accDocker(t, "port", container, port))
	if err != nil {
		t.Fatalf("docker port %s %s: %v", container, port, err)
	}
	n, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("docker port %s %s: %v", container, port, err)
	}
	return n
}

func accEventually(t *testing.T, what string, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

type accResult struct {
	Status int
	Header http.Header
	Body   string
	Err    error
}

func accThrough(addr, host, method, path, body string, headers map[string]string) accResult {
	c := &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}}
	req, err := http.NewRequest(method, "https://"+host+path, strings.NewReader(body))
	if err != nil {
		return accResult{Err: err}
	}
	req.Host = host
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		return accResult{Err: err}
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return accResult{Status: res.StatusCode, Header: res.Header, Body: string(b)}
}

func accDirectForms(port int, host, method, path string) accResult {
	req, err := http.NewRequest(method, "http://127.0.0.1:"+strconv.Itoa(port)+path, nil)
	if err != nil {
		return accResult{Err: err}
	}
	req.Host = host
	c := &http.Client{Timeout: 5 * time.Second}
	res, err := c.Do(req)
	if err != nil {
		return accResult{Err: err}
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return accResult{Status: res.StatusCode, Header: res.Header, Body: string(b)}
}

func accJSONCode(body string) string {
	var m struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal([]byte(body), &m)
	return m.Error.Code
}

func accNoCookies(h http.Header) bool { return len(h.Values("Set-Cookie")) == 0 }

// --- fake SMTP that captures the DATA of accepted mails ------------------------------------

type accMail struct {
	rcpt []string
	data string
}

type accSMTP struct {
	ln   net.Listener
	mu   sync.Mutex
	msgs []accMail
}

func accStartSMTP(t *testing.T) *accSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &accSMTP{ln: ln}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.handle(conn)
		}
	}()
	return s
}

func (s *accSMTP) port() int { return s.ln.Addr().(*net.TCPAddr).Port }

func (s *accSMTP) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.msgs)
}

func (s *accSMTP) snapshot() []accMail {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]accMail, len(s.msgs))
	copy(out, s.msgs)
	return out
}

func (s *accSMTP) handle(conn net.Conn) {
	defer conn.Close()
	br := bufio.NewReader(conn)
	wr := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
	wr("220 fake")
	var rcpts []string
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		u := strings.ToUpper(strings.TrimRight(line, "\r\n"))
		switch {
		case strings.HasPrefix(u, "EHLO"):
			wr("250 fake")
		case strings.HasPrefix(u, "MAIL FROM"):
			wr("250 ok")
		case strings.HasPrefix(u, "RCPT TO:"):
			addr := strings.TrimSpace(strings.TrimPrefix(u, "RCPT TO:"))
			addr = strings.TrimSuffix(strings.TrimPrefix(addr, "<"), ">")
			rcpts = append(rcpts, strings.ToLower(addr))
			wr("250 ok")
		case u == "DATA":
			wr("354 go ahead")
			var data strings.Builder
			for {
				l, err := br.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" || l == ".\n" {
					break
				}
				data.WriteString(l)
			}
			s.mu.Lock()
			s.msgs = append(s.msgs, accMail{rcpt: append([]string(nil), rcpts...), data: data.String()})
			s.mu.Unlock()
			wr("250 queued")
		case u == "QUIT":
			wr("221 bye")
			return
		default:
			wr("500 unknown")
		}
	}
}

func accDecodeMailParts(raw string) string {
	lines := strings.Split(raw, "\r\n")
	current := ""
	collecting := false
	var buf strings.Builder
	var out []string
	flush := func() {
		if buf.Len() == 0 {
			return
		}
		clean := strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, buf.String())
		if dec, err := base64.StdEncoding.DecodeString(clean); err == nil && strings.Contains(current, "text/plain") {
			out = append(out, string(dec))
		}
		buf.Reset()
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "Content-Type:") {
			flush()
			current = line
			collecting = false
			continue
		}
		if strings.HasPrefix(strings.ToLower(line), "content-transfer-encoding:") {
			continue
		}
		if line == "" || strings.HasPrefix(line, "--") {
			if collecting {
				flush()
				collecting = false
			}
			continue
		}
		if current != "" {
			collecting = true
			buf.WriteString(line)
			buf.WriteString("\r\n")
		}
	}
	flush()
	return strings.Join(out, "\n")
}

// --- origin stub for preview and ordinary site paths --------------------------------------

func accOriginStub(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "origin:%s:%s xff=%s", r.Host, r.URL.Path, r.Header.Get("X-Forwarded-For"))
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}

// accOpenSlow sends POST headers and only part of the body through the proxy and leaves
// the connection open, as a slow sender does.
func accOpenSlow(addr, host string) (net.Conn, error) {
	raw, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	conn := tls.Client(raw, &tls.Config{InsecureSkipVerify: true, ServerName: host})
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := conn.Handshake(); err != nil {
		raw.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	head := fmt.Sprintf("POST /_zerostack/form HTTP/1.1\r\nHost: %s\r\nOrigin: https://%s\r\nContent-Type: application/x-www-form-urlencoded\r\nAccept: application/json\r\nContent-Length: 100000\r\n\r\nmessage=slow", host, host)
	if _, err := conn.Write([]byte(head)); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// accSlowBodyPhase uses a fresh installation behind the same proxy so the three body
// places of the address are free: three slow bodies fill them, and after the 10 s body
// timeout a normal submission must pass again (not 503). The proxy itself may keep the
// slow client connections waiting while the forms listener already let them go.
func accSlowBodyPhase(t *testing.T, kind, addr string, adminPort, apiPort int, dynDir string, originPort int) {
	t.Helper()
	controlLn, controlPort := accListen(t, "0.0.0.0:0")
	formsLn, formsPort := accListen(t, "0.0.0.0:0")
	panelHost := "panel-slow-" + kind + ".example.com"
	siteHost := "slow-" + kind + "-" + strconv.FormatInt(time.Now().UnixNano()%100000000, 36) + ".example.com"
	e := newEnvWith(t, func(c *config.Config) {
		c.PanelHost = panelHost
		c.ControlAddr = fmt.Sprintf("0.0.0.0:%d", controlPort)
		c.FormsAddr = fmt.Sprintf("0.0.0.0:%d", formsPort)
		c.Proxy = kind
		if kind == "caddy" {
			c.CaddyAdmin = fmt.Sprintf("http://127.0.0.1:%d", adminPort)
			c.CaddyServer = "srv0"
		} else {
			c.TraefikDir = dynDir
			c.TraefikEntryPoints = "websecure"
			c.TraefikAPI = fmt.Sprintf("http://127.0.0.1:%d", apiPort)
		}
		c.OriginUpstream = fmt.Sprintf("http://host.docker.internal:%d", originPort)
		c.FormsUpstream = fmt.Sprintf("http://host.docker.internal:%d", formsPort)
		c.TrustedProxies = accTrustedProxies(kind)
		c.UpdateMode = "off"
	})
	e.s.controlListener = controlLn
	e.s.formsListener = formsLn
	ctx := context.Background()
	zipPath := filepath.Join(t.TempDir(), "site.zip")
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	w, err := zw.Create("index.html")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(w, "<!doctype html><html><body>slow</body></html>")
	_ = zw.Close()
	_ = zf.Close()
	site, _, err := e.s.pub.Create(ctx, publish.CreateInput{
		Name: "Slow", Domain: siteHost, ExpiresOn: "2030-01-01", ZipPath: zipPath, Source: "site.zip", OwnerEmail: "owner@example.com",
	})
	if err != nil {
		t.Fatalf("create slow site: %v", err)
	}
	enabled := true
	if _, err := e.s.forms.UpdateSiteForms(ctx, site.ID, &enabled, nil, nil); err != nil {
		t.Fatalf("enable slow forms: %v", err)
	}
	runCtx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- e.s.Run(runCtx) }()
	defer func() {
		cancel()
		select {
		case err := <-runDone:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("slow control Run: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("slow control Run did not stop")
		}
	}()
	accEventually(t, "slow forms route through proxy", 40*time.Second, func() bool {
		r := accThrough(addr, siteHost, http.MethodGet, "/_zerostack/form-helper.js", "", nil)
		return r.Err == nil && r.Status == 200 && strings.Contains(r.Body, "/_zerostack/form/token")
	})
	conns := make([]net.Conn, 0, 3)
	for i := 0; i < 3; i++ {
		conn, err := accOpenSlow(addr, siteHost)
		if err != nil {
			t.Fatalf("open slow body %d: %v", i, err)
		}
		conns = append(conns, conn)
	}
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()
	accEventually(t, "three slow bodies held by the forms listener", 5*time.Second, func() bool {
		return e.s.forms.BodyReadsInFlight() == 3
	})
	// With all three body places of the address filled, a fourth complete request is refused.
	headers := map[string]string{
		"Origin": "https://" + siteHost, "Content-Type": "application/x-www-form-urlencoded", "Accept": "application/json",
	}
	busy := accThrough(addr, siteHost, http.MethodPost, "/_zerostack/form", url.Values{
		"message": {"busy"}, "_zs_trap": {"filled"},
	}.Encode(), headers)
	if busy.Err != nil || busy.Status != http.StatusServiceUnavailable || accJSONCode(busy.Body) != "form.busy" {
		t.Fatalf("fourth body while three slow bodies are held: %d %v %s", busy.Status, busy.Err, busy.Body)
	}
	// The 10 s body timeout must free the places without us closing the slow client connections.
	accEventually(t, "slow body places freed by the timeout", 20*time.Second, func() bool {
		return e.s.forms.BodyReadsInFlight() == 0
	})
	probe := accThrough(addr, siteHost, http.MethodPost, "/_zerostack/form", url.Values{
		"message": {"probe"}, "_zs_trap": {"filled"},
	}.Encode(), headers)
	if probe.Err != nil || probe.Status != 200 || !strings.Contains(probe.Body, `"status":"sent"`) {
		t.Fatalf("after slow bodies the forms listener still held its body places: %d %v %s", probe.Status, probe.Err, probe.Body)
	}
}

func accProxyAcceptance(t *testing.T, kind string) {
	suffix := kind + "-" + strconv.FormatInt(time.Now().UnixNano()%100000000, 36)
	siteHost := "forms-" + suffix + ".example.com"
	previewHost := "preview-" + suffix + ".example.com"
	panelHost := "panel-" + suffix + ".example.com"

	controlLn, controlPort := accListen(t, "0.0.0.0:0")
	formsLn, formsPort := accListen(t, "0.0.0.0:0")
	originPort := accOriginStub(t)
	var httpsPort, adminPort, apiPort int

	// Panel route in the proxy: the panel host is not managed by ZeroStack's site routes.
	containerName := "zs-forms-accept-" + kind + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	// A visitor outside the private networks must reach the proxy from an untrusted
	// documentation address, as a public visitor does.
	networkName := "zs-forms-net-" + kind + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	accDocker(t, "network", "create", "--driver", "bridge", "--subnet", accNetworks[kind].subnet, networkName)
	t.Cleanup(func() { exec.Command("docker", "network", "rm", networkName).Run() })
	var containerArgs []string
	containerArgs = append(containerArgs, "run", "-d", "--rm", "--name", containerName, "--network", networkName, "--ip", accNetworks[kind].proxy, "--add-host", "host.docker.internal:host-gateway")
	var dynDir string
	if kind == "caddy" {
		dir := t.TempDir()
		cfg := map[string]any{
			"admin": map[string]any{"listen": "0.0.0.0:2019", "origins": []string{"127.0.0.1"}},
			"apps": map[string]any{
				"http": map[string]any{"servers": map[string]any{"srv0": map[string]any{
					"listen": []string{":443"},
					"routes": []any{map[string]any{
						"@id":   "acc-panel",
						"match": []any{map[string]any{"host": []string{panelHost}}},
						"handle": []any{map[string]any{"handler": "reverse_proxy", "upstreams": []any{
							map[string]any{"dial": fmt.Sprintf("host.docker.internal:%d", controlPort)},
						}}},
						"terminal": true,
					}},
				}}},
				"tls": map[string]any{"automation": map[string]any{"policies": []any{map[string]any{
					"issuers": []any{map[string]any{"module": "internal"}},
				}}}},
			},
		}
		b, _ := json.Marshal(cfg)
		if err := os.WriteFile(filepath.Join(dir, "config.json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
		containerArgs = append(containerArgs,
			"-p", "127.0.0.1::2019", "-p", "127.0.0.1::443",
			"-v", dir+":/cfg:ro", "caddy:2.10", "caddy", "run", "--config", "/cfg/config.json")
	} else {
		dynDir = t.TempDir()
		panel := fmt.Sprintf("http:\n  routers:\n    acc-panel:\n      rule: Host(`%s`)\n      entryPoints: [websecure]\n      service: acc-panel\n      tls: {}\n  services:\n    acc-panel:\n      loadBalancer:\n        servers:\n          - url: \"http://host.docker.internal:%d\"\n", panelHost, controlPort)
		if err := os.WriteFile(filepath.Join(dynDir, "panel.yml"), []byte(panel), 0o644); err != nil {
			t.Fatal(err)
		}
		containerArgs = append(containerArgs,
			"-p", "127.0.0.1::8080", "-p", "127.0.0.1::443",
			"-v", dynDir+":/dyn", "traefik:v3.6",
			"--providers.file.directory=/dyn", "--providers.file.watch=true",
			"--entrypoints.websecure.address=:443", "--api.insecure=true", "--log.level=ERROR")
	}
	accDocker(t, containerArgs...)
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", containerName).Run() })
	httpsPort = accDockerPort(t, containerName, "443")
	if kind == "caddy" {
		adminPort = accDockerPort(t, containerName, "2019")
	} else {
		apiPort = accDockerPort(t, containerName, "8080")
	}

	// Wait for the proxy's control API before control starts applying routes.
	if kind == "caddy" {
		accEventually(t, "caddy admin", 30*time.Second, func() bool {
			res, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/config/", adminPort))
			if err == nil {
				res.Body.Close()
			}
			return err == nil && res.StatusCode == 200
		})
	} else {
		accEventually(t, "traefik api", 30*time.Second, func() bool {
			res, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/http/routers", apiPort))
			if err == nil {
				res.Body.Close()
			}
			return err == nil && res.StatusCode == 200
		})
	}

	smtp := accStartSMTP(t)
	e := newEnvWith(t, func(c *config.Config) {
		c.PanelHost = panelHost
		c.ControlAddr = fmt.Sprintf("0.0.0.0:%d", controlPort)
		c.FormsAddr = fmt.Sprintf("0.0.0.0:%d", formsPort)
		c.Proxy = kind
		if kind == "caddy" {
			c.CaddyAdmin = fmt.Sprintf("http://127.0.0.1:%d", adminPort)
			c.CaddyServer = "srv0"
		} else {
			c.TraefikDir = dynDir
			c.TraefikEntryPoints = "websecure"
			c.TraefikAPI = fmt.Sprintf("http://127.0.0.1:%d", apiPort)
		}
		c.OriginUpstream = fmt.Sprintf("http://host.docker.internal:%d", originPort)
		c.FormsUpstream = fmt.Sprintf("http://host.docker.internal:%d", formsPort)
		c.PreviewHost = previewHost
		c.PreviewURL = "https://" + previewHost
		c.TrustedProxies = accTrustedProxies(kind)
		c.UpdateMode = "off"
	})
	e.s.controlListener = controlLn
	e.s.formsListener = formsLn
	ctx := context.Background()

	zipPath := filepath.Join(t.TempDir(), "site.zip")
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	w, err := zw.Create("index.html")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(w, "<!doctype html><html><body>acceptance</body></html>")
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zf.Close(); err != nil {
		t.Fatal(err)
	}
	site, _, err := e.s.pub.Create(ctx, publish.CreateInput{
		Name: "Acceptance", Domain: siteHost, ExpiresOn: "2030-01-01", ZipPath: zipPath, Source: "site.zip", OwnerEmail: "owner@example.com",
	})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	enabled := true
	if _, err := e.s.forms.UpdateSiteForms(ctx, site.ID, &enabled, nil, nil); err != nil {
		t.Fatalf("enable forms: %v", err)
	}
	st, err := e.s.mailer.LoadSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st.Primary = mail.ProviderSMTP
	st.FallbackEnabled = false
	st.SMTP = mail.SMTPConfig{Host: "127.0.0.1", Port: smtp.port(), TLS: mail.TLSNone, From: "ZeroStack <no-reply@example.com>"}
	if _, err := e.s.mailer.UpdateSettings(ctx, st); err != nil {
		t.Fatalf("mail settings: %v", err)
	}

	runCtx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- e.s.Run(runCtx) }()
	stop := sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-runDone:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("control Run: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("control Run did not stop")
		}
	})
	defer stop()

	addr := fmt.Sprintf("127.0.0.1:%d", httpsPort)
	// The site's forms path reaches the forms listener through the real proxy.
	accEventually(t, "forms route through proxy", 40*time.Second, func() bool {
		r := accThrough(addr, siteHost, http.MethodGet, "/_zerostack/form-helper.js", "", nil)
		return r.Err == nil && r.Status == 200 && strings.Contains(r.Body, "/_zerostack/form/token")
	})
	// The panel host reaches control, and the preview host reaches origin.
	accEventually(t, "panel through proxy", 30*time.Second, func() bool {
		r := accThrough(addr, panelHost, http.MethodGet, "/api/health", "", nil)
		return r.Err == nil && r.Status == 200 && strings.Contains(r.Body, `"status":"ok"`)
	})
	accEventually(t, "preview through proxy", 30*time.Second, func() bool {
		r := accThrough(addr, previewHost, http.MethodGet, "/", "", nil)
		return r.Err == nil && r.Status == 200 && strings.HasPrefix(r.Body, "origin:"+previewHost)
	})

	// A real form submission through the proxy reaches the fake SMTP server.
	var token string
	accEventually(t, "token through proxy", 20*time.Second, func() bool {
		r := accThrough(addr, siteHost, http.MethodGet, "/_zerostack/form/token", "", nil)
		if r.Err != nil || r.Status != 200 || !accNoCookies(r.Header) {
			return false
		}
		var out struct {
			Token string `json:"token"`
		}
		if json.Unmarshal([]byte(r.Body), &out) != nil || out.Token == "" {
			return false
		}
		token = out.Token
		return true
	})
	time.Sleep(2100 * time.Millisecond) // more than the two seconds since a token was issued
	messageText := "hello through " + kind + " ğüş"
	body := url.Values{
		"email":     {"visitor@example.com"},
		"message":   {messageText},
		"_zs_token": {token},
		"_zs_page":  {"/contact?email=secret#x"},
	}.Encode()
	res := accThrough(addr, siteHost, http.MethodPost, "/_zerostack/form", body, map[string]string{
		"Origin": "https://" + siteHost, "Content-Type": "application/x-www-form-urlencoded", "Accept": "application/json",
		"X-Forwarded-For": "198.51.100.200", "CF-Connecting-IP": "203.0.113.200",
	})
	if res.Err != nil || res.Status != 200 || !strings.Contains(res.Body, `"status":"sent"`) || !accNoCookies(res.Header) {
		t.Fatalf("submit through %s: %d %v %s", kind, res.Status, res.Err, res.Body)
	}
	accEventually(t, "mail to fake SMTP", 15*time.Second, func() bool { return smtp.count() >= 1 })
	mails := smtp.snapshot()
	if len(mails) != 1 || len(mails[0].rcpt) != 1 || mails[0].rcpt[0] != "owner@example.com" {
		t.Fatalf("delivered mail: %+v", mails)
	}
	text := accDecodeMailParts(mails[0].data)
	if !strings.Contains(text, messageText) || !strings.Contains(text, "visitor@example.com") {
		t.Fatalf("mail body misses the form fields: %q", text)
	}

	// The stored page has no query and the forged headers were not taken as the visitor.
	var page, ipHash string
	if err := e.s.forms.Store().R.QueryRow(`SELECT page, ip_hash FROM form_messages ORDER BY id DESC LIMIT 1`).Scan(&page, &ipHash); err != nil {
		t.Fatal(err)
	}
	if page != "/contact" {
		t.Fatalf("stored page = %q", page)
	}
	// The address the proxy forwards to origin is the one the forms listener used, not
	// either value the visitor put in the headers.
	originRes := accThrough(addr, siteHost, http.MethodGet, "/", "", map[string]string{
		"X-Forwarded-For": "198.51.100.200", "CF-Connecting-IP": "203.0.113.200",
	})
	if originRes.Err != nil || originRes.Status != 200 {
		t.Fatalf("origin through proxy: %d %v", originRes.Status, originRes.Err)
	}
	i := strings.Index(originRes.Body, " xff=")
	if i < 0 {
		t.Fatalf("origin stub did not echo X-Forwarded-For: %q", originRes.Body)
	}
	hops := strings.Split(strings.TrimSpace(originRes.Body[i+5:]), ",")
	forwarded := strings.TrimSpace(hops[len(hops)-1])
	if forwarded == "" {
		t.Fatalf("proxy sent no X-Forwarded-For address: %q", originRes.Body)
	}
	var salt []byte
	if err := e.s.forms.Store().R.QueryRow(`SELECT salt FROM form_ip_salts ORDER BY created_at DESC LIMIT 1`).Scan(&salt); err != nil {
		t.Fatal(err)
	}
	hashIP := func(raw string) string {
		a, err := netip.ParseAddr(raw)
		if err != nil {
			t.Fatalf("not an address: %q", raw)
		}
		a = a.Unmap()
		if a.Is6() {
			if p, err := a.Prefix(64); err == nil {
				a = p.Masked().Addr()
			}
		}
		mac := hmac.New(sha256.New, salt)
		mac.Write([]byte(a.String()))
		return hex.EncodeToString(mac.Sum(nil))
	}
	if forwarded == accNetworks[kind].proxy {
		t.Fatalf("the web server names itself as the visitor: %s", forwarded)
	}
	if ipHash != hashIP(forwarded) {
		t.Fatalf("stored ip_hash %s is not the proxy's forwarded address %q", ipHash, forwarded)
	}
	if ipHash == hashIP("198.51.100.200") || ipHash == hashIP("203.0.113.200") {
		t.Fatalf("forged forwarding header became the visitor address (hash %s)", ipHash)
	}

	// Protection cases through the real proxy.
	postHeaders := func(origin, contentType string) map[string]string {
		return map[string]string{"Origin": origin, "Content-Type": contentType, "Accept": "application/json"}
	}
	// Foreign Origin is refused before any work.
	r := accThrough(addr, siteHost, http.MethodPost, "/_zerostack/form", "message=x", postHeaders("https://evil.example", "application/x-www-form-urlencoded"))
	if r.Err != nil || r.Status != http.StatusForbidden || accJSONCode(r.Body) != "form.origin" {
		t.Fatalf("foreign origin: %d %v %s", r.Status, r.Err, r.Body)
	}
	// Oversized body.
	big := url.Values{"message": {strings.Repeat("x", 20000)}}.Encode()
	r = accThrough(addr, siteHost, http.MethodPost, "/_zerostack/form", big, postHeaders("https://"+siteHost, "application/x-www-form-urlencoded"))
	if r.Err != nil || r.Status != http.StatusRequestEntityTooLarge || accJSONCode(r.Body) != "form.too_large" {
		t.Fatalf("big body: %d %v %s", r.Status, r.Err, r.Body)
	}
	// A file part.
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	_ = mw.WriteField("message", "x")
	fw, _ := mw.CreateFormFile("upload", "x.txt")
	_, _ = io.WriteString(fw, "file")
	_ = mw.Close()
	r = accThrough(addr, siteHost, http.MethodPost, "/_zerostack/form", mp.String(), postHeaders("https://"+siteHost, mw.FormDataContentType()))
	if r.Err != nil || r.Status != http.StatusBadRequest || accJSONCode(r.Body) != "form.invalid" {
		t.Fatalf("file part: %d %v %s", r.Status, r.Err, r.Body)
	}
	// 1,000 fields.
	var many strings.Builder
	for i := 0; i < 1000; i++ {
		if i > 0 {
			many.WriteByte('&')
		}
		fmt.Fprintf(&many, "f%d=v", i)
	}
	r = accThrough(addr, siteHost, http.MethodPost, "/_zerostack/form", many.String(), postHeaders("https://"+siteHost, "application/x-www-form-urlencoded"))
	if r.Err != nil || r.Status != http.StatusRequestEntityTooLarge || accJSONCode(r.Body) != "form.too_large" {
		t.Fatalf("1000 fields: %d %v %s", r.Status, r.Err, r.Body)
	}
	// Panel and preview do not carry the forms paths; the forms listener has no panel
	// paths and sets no cookies.
	for _, path := range []string{"/", "/api/session", "/api/health", "/hooks/git/some-site"} {
		r = accDirectForms(formsPort, siteHost, http.MethodGet, path)
		if r.Err != nil || r.Status != http.StatusNotFound || !accNoCookies(r.Header) {
			t.Fatalf("forms listener panel path %s: %d %v cookies=%v", path, r.Status, r.Err, r.Header)
		}
	}
	r = accDirectForms(formsPort, siteHost, http.MethodPost, "/api/session")
	if r.Err != nil || r.Status != http.StatusNotFound || !accNoCookies(r.Header) {
		t.Fatalf("forms listener POST panel path: %d %v", r.Status, r.Err)
	}
	for _, path := range []string{"/_zerostack/form-helper.js", "/_zerostack/form/token"} {
		r = accThrough(addr, panelHost, http.MethodGet, path, "", nil)
		if r.Err != nil || r.Status != http.StatusNotFound || !accNoCookies(r.Header) || strings.Contains(r.Body, "/_zerostack/form/token") {
			t.Fatalf("panel host forms path %s: %d %v %s", path, r.Status, r.Err, r.Body)
		}
	}
	r = accThrough(addr, panelHost, http.MethodPost, "/_zerostack/form", "message=x", postHeaders("https://"+panelHost, "application/x-www-form-urlencoded"))
	if r.Err != nil || r.Status != http.StatusNotFound || !accNoCookies(r.Header) {
		t.Fatalf("panel host POST form: %d %v %s", r.Status, r.Err, r.Body)
	}
	for _, path := range []string{"/_zerostack/form-helper.js", "/_zerostack/form/token"} {
		r = accThrough(addr, previewHost, http.MethodGet, path, "", nil)
		if r.Err != nil || r.Status != 200 || !strings.HasPrefix(r.Body, "origin:"+previewHost+":"+path) {
			t.Fatalf("preview host forms path %s reached something else: %d %v %q", path, r.Status, r.Err, r.Body)
		}
	}
	r = accThrough(addr, previewHost, http.MethodPost, "/_zerostack/form", "message=x", postHeaders("https://"+previewHost, "application/x-www-form-urlencoded"))
	if r.Err != nil || r.Status != 200 || !strings.HasPrefix(r.Body, "origin:"+previewHost+":/_zerostack/form") {
		t.Fatalf("preview host form submit reached something else: %d %v %q", r.Status, r.Err, r.Body)
	}
	if smtp.count() != 1 {
		t.Fatalf("unexpected extra mails: %d", smtp.count())
	}
	// Two installations on one web server remove each other's routes when they bring them in line, every ten
	// minutes. The first one ends before the second begins.
	stop()
	accSlowBodyPhase(t, kind, addr, adminPort, apiPort, dynDir, originPort)
}
