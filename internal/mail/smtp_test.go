package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeSMTP struct {
	t *testing.T

	mu            sync.Mutex
	ln            net.Listener
	commands      []string
	data          []byte
	messages      int
	cert          *tls.Certificate
	implicitTLS   bool
	authCaps      []string // e.g. ["PLAIN", "LOGIN"]
	authUser      string
	authPass      string
	authFail      bool
	fail421At     string
	fail550At     string
	dropAfterData bool
	loginUser     string
}

func startFakeSMTP(t *testing.T, configure func(*fakeSMTP)) *fakeSMTP {
	t.Helper()
	f := &fakeSMTP{t: t}
	if configure != nil {
		configure(f)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if f.implicitTLS {
		if f.cert == nil {
			t.Fatal("implicitTLS needs a certificate")
		}
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{*f.cert}})
	}
	f.ln = ln
	go f.serve()
	t.Cleanup(func() { ln.Close() })
	return f
}

func (f *fakeSMTP) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *fakeSMTP) record(line string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, line)
}

func (f *fakeSMTP) hasCommand(prefix string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.commands {
		if strings.HasPrefix(strings.ToUpper(c), strings.ToUpper(prefix)) {
			return true
		}
	}
	return false
}

func (f *fakeSMTP) commandList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.commands...)
}

func (f *fakeSMTP) serve() {
	for {
		conn, err := f.ln.Accept()
		if err != nil {
			return
		}
		go f.handle(conn)
	}
}

func (f *fakeSMTP) handle(conn net.Conn) {
	defer conn.Close()
	br := bufio.NewReader(conn)
	bw := bufio.NewWriter(conn)
	write := func(s string) {
		_, _ = bw.WriteString(s + "\r\n")
		_ = bw.Flush()
	}
	write("220 fake ESMTP")
	authStep := 0
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		f.record(line)
		if authStep == 1 {
			userBytes, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(line))
			f.mu.Lock()
			f.loginUser = string(userBytes)
			f.mu.Unlock()
			authStep = 2
			write("334 UGFzc3dvcmQ6")
			continue
		}
		if authStep == 2 {
			passBytes, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(line))
			authStep = 0
			f.mu.Lock()
			ok := !f.authFail && f.loginUser == f.authUser && string(passBytes) == f.authPass
			f.mu.Unlock()
			if ok {
				write("235 ok")
			} else {
				write("535 authentication failed")
			}
			continue
		}
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO"):
			var caps []string
			if f.cert != nil {
				caps = append(caps, "STARTTLS")
			}
			capsAuth := f.authCaps
			if len(capsAuth) == 0 && f.authUser != "" {
				capsAuth = []string{"PLAIN", "LOGIN"}
			}
			if len(capsAuth) > 0 {
				caps = append(caps, "AUTH "+strings.Join(capsAuth, " "))
			}
			if len(caps) == 0 {
				write("250 fake")
				continue
			}
			_, _ = bw.WriteString("250-fake\r\n")
			for i, c := range caps {
				if i == len(caps)-1 {
					_, _ = bw.WriteString("250 " + c + "\r\n")
				} else {
					_, _ = bw.WriteString("250-" + c + "\r\n")
				}
			}
			_ = bw.Flush()
		case upper == "STARTTLS":
			if f.cert == nil {
				write("454 TLS not available")
				continue
			}
			write("220 go ahead")
			tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{*f.cert}})
			if err := tc.Handshake(); err != nil {
				return
			}
			conn = tc
			br = bufio.NewReader(conn)
			bw = bufio.NewWriter(conn)
		case strings.HasPrefix(upper, "AUTH PLAIN "):
			token := strings.TrimSpace(line[len("AUTH PLAIN "):])
			raw, _ := base64.StdEncoding.DecodeString(token)
			parts := strings.Split(string(raw), "\x00")
			if len(parts) == 3 && parts[1] == f.authUser && parts[2] == f.authPass && !f.authFail {
				write("235 ok")
			} else {
				write("535 authentication failed")
			}
		case upper == "AUTH LOGIN":
			if f.authFail {
				write("535 authentication failed")
				continue
			}
			authStep = 1
			write("334 VXNlcm5hbWU6")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			if f.fail421At == "MAIL" {
				write("421 temporary failure")
				continue
			}
			if f.fail550At == "MAIL" {
				write("550 sender rejected")
				continue
			}
			write("250 ok")
		case strings.HasPrefix(upper, "RCPT TO:"):
			if f.fail421At == "RCPT" {
				write("421 temporary failure")
				continue
			}
			if f.fail550At == "RCPT" {
				write("550 mailbox unavailable")
				continue
			}
			write("250 ok")
		case upper == "DATA":
			if f.fail421At == "DATA" {
				write("421 temporary failure")
				continue
			}
			if f.fail550At == "DATA" {
				write("550 message rejected")
				continue
			}
			write("354 end with <CRLF>.<CRLF>")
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
			f.mu.Lock()
			f.data = []byte(data.String())
			f.messages++
			f.mu.Unlock()
			if f.dropAfterData {
				return
			}
			write("250 queued")
		case upper == "QUIT":
			write("221 bye")
			return
		default:
			write("500 unknown command")
		}
	}
}

func testMessage() Message {
	return Message{
		Key:       "renewal:s_1:2027-01-01:7.abc123",
		MessageID: "<renewal-s_1-2027-01-01-7.abc123@panel.example.com>",
		From:      "ZeroStack <no-reply@example.com>",
		To:        "admin@example.com",
		Subject:   "Example expires in 7 days",
		Text:      "Hello,\nThe site expires soon.",
		HTML:      "<p>Hello</p>",
		Helo:      "panel.example.com",
	}
}

func TestSMTPStartTLSFlowWithAuth(t *testing.T) {
	cert, pool := testCert(t)
	f := startFakeSMTP(t, func(f *fakeSMTP) {
		f.cert = &cert
		f.authUser, f.authPass = "user", "secret"
	})
	p := NewSMTPProvider(SMTPConfig{
		Host: "127.0.0.1", Port: f.port(), Username: "user", Password: "secret",
		TLS: TLSStartTLS, From: "ZeroStack <no-reply@example.com>",
	})
	p.rootCAs = pool
	res, err := p.Send(context.Background(), testMessage(), "key")
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != Accepted {
		t.Fatalf("outcome=%v err=%q", res.Outcome, res.Error)
	}
	cmds := f.commandList()
	joined := strings.ToUpper(strings.Join(cmds, "\n"))
	for _, want := range []string{"EHLO PANEL.EXAMPLE.COM", "STARTTLS", "AUTH PLAIN", "MAIL FROM:<NO-REPLY@EXAMPLE.COM>", "RCPT TO:<ADMIN@EXAMPLE.COM>", "DATA", "QUIT"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in commands: %v", want, cmds)
		}
	}
	f.mu.Lock()
	data := string(f.data)
	f.mu.Unlock()
	for _, want := range []string{
		"Subject: Example expires in 7 days", "Message-ID: <renewal-s_1-2027-01-01-7.abc123@panel.example.com>",
		"Content-Type: multipart/alternative;", "Auto-Submitted: auto-generated",
	} {
		if !strings.Contains(data, want) {
			t.Errorf("message lacks %q:\n%s", want, data)
		}
	}
	// The password must only appear as part of the AUTH exchange, never in the message.
	if strings.Contains(data, "secret") {
		t.Fatal("password leaked into the message")
	}
}

func TestSMTPAuthLoginFallbackMechanism(t *testing.T) {
	cert, pool := testCert(t)
	f := startFakeSMTP(t, func(f *fakeSMTP) {
		f.cert = &cert
		f.authUser, f.authPass = "user", "secret"
		f.authCaps = []string{"LOGIN"}
	})
	p := NewSMTPProvider(SMTPConfig{Host: "127.0.0.1", Port: f.port(), Username: "user", Password: "secret",
		TLS: TLSStartTLS, From: "no-reply@example.com"})
	p.rootCAs = pool
	res, _ := p.Send(context.Background(), testMessage(), "key")
	if res.Outcome != Accepted {
		t.Fatalf("LOGIN auth failed: %v %q", res.Outcome, res.Error)
	}
	if !f.hasCommand("AUTH LOGIN") {
		t.Fatalf("AUTH LOGIN not used: %v", f.commandList())
	}
}

func TestSMTPSTARTTLSMissingFailsClosed(t *testing.T) {
	f := startFakeSMTP(t, func(f *fakeSMTP) { f.authUser, f.authPass = "user", "secret" })
	p := NewSMTPProvider(SMTPConfig{Host: "127.0.0.1", Port: f.port(), Username: "user", Password: "secret",
		TLS: TLSStartTLS, From: "no-reply@example.com"})
	res, _ := p.Send(context.Background(), testMessage(), "key")
	if res.Outcome != Transient || !strings.Contains(res.Error, "STARTTLS") {
		t.Fatalf("want transient STARTTLS refusal, got %+v", res)
	}
	if f.hasCommand("AUTH") || f.hasCommand("MAIL FROM") {
		t.Fatalf("credentials or mail were sent without TLS: %v", f.commandList())
	}
}

func TestSMTPBadCertificateFailsClosed(t *testing.T) {
	cert, _ := testCert(t)
	f := startFakeSMTP(t, func(f *fakeSMTP) {
		f.cert = &cert
		f.authUser, f.authPass = "user", "secret"
	})
	p := NewSMTPProvider(SMTPConfig{Host: "127.0.0.1", Port: f.port(), Username: "user", Password: "secret",
		TLS: TLSStartTLS, From: "no-reply@example.com"})
	// No custom roots: the self-signed certificate must be rejected.
	res, _ := p.Send(context.Background(), testMessage(), "key")
	if res.Outcome != Transient || !strings.Contains(res.Error, "TLS") {
		t.Fatalf("want TLS transient refusal, got %+v", res)
	}
	if f.hasCommand("MAIL FROM") || f.hasCommand("AUTH") {
		t.Fatalf("mail/auth sent despite bad certificate: %v", f.commandList())
	}
}

func TestSMTPImplicitTLS(t *testing.T) {
	cert, pool := testCert(t)
	f := startFakeSMTP(t, func(f *fakeSMTP) {
		f.cert = &cert
		f.implicitTLS = true
	})
	p := NewSMTPProvider(SMTPConfig{Host: "127.0.0.1", Port: f.port(), TLS: TLSImplicit, From: "no-reply@example.com"})
	p.rootCAs = pool
	res, _ := p.Send(context.Background(), testMessage(), "key")
	if res.Outcome != Accepted {
		t.Fatalf("implicit TLS failed: %+v", res)
	}
}

func TestSMTPOutcomeClassification(t *testing.T) {
	cases := []struct {
		name        string
		configure   func(*fakeSMTP)
		wantOutcome Outcome
		wantFault   bool
		wantErr     string
	}{
		{"421 before DATA is transient", func(f *fakeSMTP) { f.fail421At = "MAIL" }, Transient, false, "421"},
		{"550 at RCPT is a recipient rejection", func(f *fakeSMTP) { f.fail550At = "RCPT" }, Rejected, false, "550"},
		{"550 at DATA is rejected", func(f *fakeSMTP) { f.fail550At = "DATA" }, Rejected, false, "550"},
		{"drop after DATA is unknown", func(f *fakeSMTP) { f.dropAfterData = true }, Unknown, false, "no reply"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := startFakeSMTP(t, tc.configure)
			p := NewSMTPProvider(SMTPConfig{Host: "127.0.0.1", Port: f.port(), TLS: TLSNone, From: "no-reply@example.com"})
			res, _ := p.Send(context.Background(), testMessage(), "key")
			if res.Outcome != tc.wantOutcome || res.ProviderFault != tc.wantFault || !strings.Contains(res.Error, tc.wantErr) {
				t.Fatalf("got %+v, want outcome=%s fault=%v err~%q", res, tc.wantOutcome, tc.wantFault, tc.wantErr)
			}
		})
	}
}

func TestSMTPAuthFailureIsProviderFault(t *testing.T) {
	cert, pool := testCert(t)
	f := startFakeSMTP(t, func(f *fakeSMTP) {
		f.cert = &cert
		f.authUser, f.authPass = "user", "secret"
		f.authFail = true
	})
	p := NewSMTPProvider(SMTPConfig{Host: "127.0.0.1", Port: f.port(), Username: "user", Password: "secret",
		TLS: TLSStartTLS, From: "no-reply@example.com"})
	p.rootCAs = pool
	res, _ := p.Send(context.Background(), testMessage(), "key")
	if res.Outcome != Rejected || !res.ProviderFault || !strings.Contains(res.Error, "535") {
		t.Fatalf("want rejected provider fault, got %+v", res)
	}
	if f.hasCommand("MAIL FROM") {
		t.Fatal("mail was sent after auth failure")
	}
}

func TestSMTPHeaderInjectionIsNeutralized(t *testing.T) {
	m := testMessage()
	m.Subject = "Alert\r\nBcc: evil@example.com\r\nX-Injected: yes"
	m.From = "ZeroStack <no-reply@example.com>"
	raw, err := buildSMTPMessage(m, "ZeroStack <no-reply@example.com>", "admin@example.com", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	head := string(raw)
	headers := strings.SplitN(head, "\r\n\r\n", 2)[0]
	if strings.Contains(strings.ToLower(headers), "\r\nbcc:") || strings.Contains(strings.ToLower(headers), "\r\nx-injected:") {
		t.Fatalf("header injection succeeded:\n%s", headers)
	}
	if strings.Count(headers, "Subject:") != 1 {
		t.Fatalf("unexpected subject headers:\n%s", headers)
	}
	// Invalid recipients with CRLF are refused before any connection.
	p := NewSMTPProvider(SMTPConfig{Host: "127.0.0.1", Port: 1, TLS: TLSNone, From: "no-reply@example.com"})
	m.To = "admin@example.com\r\nBcc: evil@example.com"
	res, _ := p.Send(context.Background(), m, "key")
	if res.Outcome != Rejected || !strings.Contains(res.Error, "recipient") {
		t.Fatalf("injected recipient not refused: %+v", res)
	}
}

// A server that answers with an endless greeting line, or endless continuation lines, is
// refused after a few kilobytes instead of filling the memory of control.
func TestSMTPEndlessReplyIsRefused(t *testing.T) {
	for name, greet := range map[string]func(net.Conn){
		"one endless line": func(c net.Conn) {
			_, _ = c.Write([]byte("220 "))
			chunk := []byte(strings.Repeat("x", 64<<10))
			for i := 0; i < 64; i++ { // 4 MB, far beyond the limit
				if _, err := c.Write(chunk); err != nil {
					return
				}
			}
		},
		"endless continuation lines": func(c net.Conn) {
			line := []byte("220-" + strings.Repeat("y", 1000) + "\r\n")
			for i := 0; i < 4096; i++ {
				if _, err := c.Write(line); err != nil {
					return
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			go func() {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				defer c.Close()
				greet(c)
			}()
			p := NewSMTPProvider(SMTPConfig{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, TLS: TLSNone, From: "ZeroStack <no-reply@example.com>"})
			res, err := p.Send(context.Background(), testMessage(), "key")
			if err != nil {
				t.Fatal(err)
			}
			if res.Outcome == Accepted || !strings.Contains(res.Error, "too long") {
				t.Fatalf("outcome %v, error %q", res.Outcome, res.Error)
			}
		})
	}
}
