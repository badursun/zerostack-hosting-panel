package mail

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SMTPProvider sends mail through an SMTP server using a small own client over net.Conn
// with deadlines (the standard net/smtp client has no context support). Certificate
// verification is always on; there is no "skip verify" option. Hosts on private networks
// are allowed (local relays); plain text is allowed only for localhost relays.
type SMTPProvider struct {
	cfg         SMTPConfig
	Timeout     time.Duration  // per network operation (default 30s)
	DialTimeout time.Duration  // connect timeout (default 10s)
	rootCAs     *x509.CertPool // tests only; nil uses the system roots
	now         func() time.Time
}

// NewSMTPProvider builds an SMTP provider; cfg.Password must already hold the secret.
func NewSMTPProvider(cfg SMTPConfig) *SMTPProvider {
	return &SMTPProvider{cfg: cfg}
}

func (p *SMTPProvider) Name() string { return ProviderSMTP }

func (p *SMTPProvider) timeout() time.Duration {
	if p.Timeout > 0 {
		return p.Timeout
	}
	return 30 * time.Second
}

func (p *SMTPProvider) dialTimeout() time.Duration {
	if p.DialTimeout > 0 {
		return p.DialTimeout
	}
	return 10 * time.Second
}

func (p *SMTPProvider) clock() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

func (p *SMTPProvider) deadline(ctx context.Context) time.Time {
	d := p.clock().Add(p.timeout())
	if cd, ok := ctx.Deadline(); ok && cd.Before(d) {
		d = cd
	}
	return d
}

type smtpConn struct {
	conn net.Conn
	r    *bufio.Reader
	w    *bufio.Writer
}

func (c *smtpConn) wrap(conn net.Conn) {
	c.conn = conn
	c.r = bufio.NewReader(conn)
	c.w = bufio.NewWriter(conn)
}

// A server's reply is short: RFC 5321 allows 512 octets per line. Longer lines and replies are
// refused instead of read into memory, before and after TLS alike.
const (
	maxReplyLine = 4 << 10
	maxReply     = 64 << 10
)

var errReplyTooLong = errors.New("server reply too long")

func (c *smtpConn) read(ctx context.Context, p *SMTPProvider) (int, []string, error) {
	_ = c.conn.SetDeadline(p.deadline(ctx))
	var lines []string
	total := 0
	for {
		line, err := c.readLine()
		if err != nil {
			return 0, lines, err
		}
		if total += len(line); total > maxReply {
			return 0, lines, errReplyTooLong
		}
		line = strings.TrimRight(line, "\r\n")
		if len(line) < 3 {
			return 0, lines, fmt.Errorf("short server reply")
		}
		code, err := strconv.Atoi(line[:3])
		if err != nil {
			return 0, lines, fmt.Errorf("malformed server reply")
		}
		lines = append(lines, line)
		if len(line) == 3 || line[3] == ' ' {
			return code, lines, nil
		}
	}
}

// readLine reads one line of at most maxReplyLine bytes.
func (c *smtpConn) readLine() (string, error) {
	var b []byte
	for {
		part, err := c.r.ReadSlice('\n')
		if len(b)+len(part) > maxReplyLine {
			return "", errReplyTooLong
		}
		b = append(b, part...)
		if err == bufio.ErrBufferFull {
			continue
		}
		return string(b), err
	}
}

func (c *smtpConn) cmd(ctx context.Context, p *SMTPProvider, line string) (int, []string, error) {
	_ = c.conn.SetDeadline(p.deadline(ctx))
	if _, err := c.w.WriteString(line + "\r\n"); err != nil {
		return 0, nil, err
	}
	if err := c.w.Flush(); err != nil {
		return 0, nil, err
	}
	return c.read(ctx, p)
}

func replyError(stage string, code int, lines []string, faultOn5xx bool) Result {
	msg := stage
	if len(lines) > 0 {
		msg += ": " + lines[len(lines)-1]
	}
	switch {
	case code >= 500:
		return Result{Outcome: Rejected, ProviderFault: faultOn5xx, Error: msg}
	case code >= 400:
		return Result{Outcome: Transient, Error: msg}
	default:
		return Result{Outcome: Transient, Error: fmt.Sprintf("%s: unexpected reply %d", stage, code)}
	}
}

func transientErr(stage string, err error) Result {
	if err == nil {
		return Result{Outcome: Transient, Error: stage}
	}
	return Result{Outcome: Transient, Error: stage + ": " + err.Error()}
}

func authReplyError(code int, lines []string) Result {
	msg := "AUTH"
	if len(lines) > 0 {
		msg += ": " + lines[len(lines)-1]
	}
	switch {
	case code >= 500:
		return Result{Outcome: Rejected, ProviderFault: true, Error: msg}
	case code >= 400:
		return Result{Outcome: Transient, Error: msg}
	default:
		return Result{Outcome: Transient, Error: msg}
	}
}

func parseEHLO(lines []string) (startTLS bool, auth []string) {
	for i, line := range lines {
		if i == 0 {
			continue // server greeting line
		}
		text := line
		if len(text) > 4 {
			text = text[4:]
		}
		fields := strings.Fields(strings.ToUpper(text))
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "STARTTLS":
			startTLS = true
		case "AUTH":
			auth = append(auth, fields[1:]...)
		}
	}
	return startTLS, auth
}

func authMechanism(caps []string) string {
	for _, want := range []string{"PLAIN", "LOGIN"} {
		if slices.Contains(caps, want) {
			return want
		}
	}
	return ""
}

// Send hands one message to the SMTP server.
func (p *SMTPProvider) Send(ctx context.Context, m Message, _ string) (Result, error) {
	fromRaw := m.From
	if fromRaw == "" {
		fromRaw = p.cfg.From
	}
	fromAddr, headerFrom, err := parseFrom(fromRaw)
	if err != nil {
		return Result{Outcome: Rejected, ProviderFault: true, Error: "invalid sender address"}, nil
	}
	toList := m.ToAll
	if len(toList) == 0 {
		toList = []string{m.To}
	}
	var rcptAddrs, rcptHeaders []string
	for _, raw := range toList {
		addr, err := parseBareAddress(raw)
		if err != nil {
			return Result{Outcome: Rejected, Error: "invalid recipient address"}, nil
		}
		rcptAddrs = append(rcptAddrs, addr)
		rcptHeaders = append(rcptHeaders, addr)
	}
	if len(rcptAddrs) == 0 {
		return Result{Outcome: Rejected, Error: "invalid recipient address"}, nil
	}
	if p.cfg.TLS == TLSNone && !localRelayHost(p.cfg.Host) {
		return Result{Outcome: Rejected, ProviderFault: true, Error: "plain SMTP is only allowed for a localhost relay"}, nil
	}
	if !validTLS(p.cfg.TLS) || !validHost(p.cfg.Host) || p.cfg.Port < 1 || p.cfg.Port > 65535 {
		return Result{Outcome: Rejected, ProviderFault: true, Error: "invalid SMTP configuration"}, nil
	}
	if p.cfg.Username != "" && (p.cfg.TLS == TLSNone || p.cfg.Password == "") {
		return Result{Outcome: Rejected, ProviderFault: true, Error: "SMTP authentication requires TLS and a password"}, nil
	}
	// Build the message before talking to the server so a build failure never reaches DATA.
	raw, err := buildSMTPMessage(m, headerFrom, strings.Join(rcptHeaders, ", "), p.clock())
	if err != nil {
		return transientErr("build message", err), nil
	}

	addr := net.JoinHostPort(p.cfg.Host, strconv.Itoa(p.cfg.Port))
	var conn net.Conn
	if p.cfg.TLS == TLSImplicit {
		td := &tls.Dialer{
			NetDialer: &net.Dialer{Timeout: p.dialTimeout()},
			Config: &tls.Config{
				ServerName: p.cfg.Host, MinVersion: tls.VersionTLS12, RootCAs: p.rootCAs,
			},
		}
		conn, err = td.DialContext(ctx, "tcp", addr)
	} else {
		nd := &net.Dialer{Timeout: p.dialTimeout()}
		conn, err = nd.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return transientErr("connect", err), nil
	}
	defer conn.Close()
	c := &smtpConn{}
	c.wrap(conn)

	// Greeting.
	code, lines, err := c.read(ctx, p)
	if err != nil {
		return transientErr("greeting", err), nil
	}
	if code != 220 {
		return replyError("greeting", code, lines, true), nil
	}

	helo := cleanHeader(m.Helo)
	if helo == "" || strings.ContainsAny(helo, " \t") {
		helo = "localhost"
	}
	doEHLO := func() (bool, []string, *Result) {
		code, lines, err := c.cmd(ctx, p, "EHLO "+helo)
		if err != nil {
			r := transientErr("EHLO", err)
			return false, nil, &r
		}
		if code != 250 {
			r := replyError("EHLO", code, lines, true)
			return false, nil, &r
		}
		st, auth := parseEHLO(lines)
		return st, auth, nil
	}
	starttls, authCaps, fail := doEHLO()
	if fail != nil {
		return *fail, nil
	}

	if p.cfg.TLS == TLSStartTLS {
		if !starttls {
			return Result{Outcome: Transient, Error: "STARTTLS is not offered by the server"}, nil
		}
		code, lines, err = c.cmd(ctx, p, "STARTTLS")
		if err != nil {
			return transientErr("STARTTLS", err), nil
		}
		if code != 220 {
			return replyError("STARTTLS", code, lines, true), nil
		}
		_ = conn.SetDeadline(p.deadline(ctx))
		tconn := tls.Client(conn, &tls.Config{ServerName: p.cfg.Host, MinVersion: tls.VersionTLS12, RootCAs: p.rootCAs})
		if err := tconn.HandshakeContext(ctx); err != nil {
			return transientErr("TLS handshake", err), nil
		}
		conn = tconn
		c.wrap(conn)
		_, authCaps, fail = doEHLO()
		if fail != nil {
			return *fail, nil
		}
		starttls = true
	}
	_ = starttls

	if p.cfg.Username != "" {
		switch authMechanism(authCaps) {
		case "PLAIN":
			token := base64.StdEncoding.EncodeToString([]byte("\x00" + p.cfg.Username + "\x00" + p.cfg.Password))
			code, lines, err = c.cmd(ctx, p, "AUTH PLAIN "+token)
			if err != nil {
				return transientErr("AUTH", err), nil
			}
			if code != 235 {
				return authReplyError(code, lines), nil
			}
		case "LOGIN":
			code, lines, err = c.cmd(ctx, p, "AUTH LOGIN")
			if err != nil {
				return transientErr("AUTH", err), nil
			}
			if code != 334 {
				return authReplyError(code, lines), nil
			}
			code, lines, err = c.cmd(ctx, p, base64.StdEncoding.EncodeToString([]byte(p.cfg.Username)))
			if err != nil {
				return transientErr("AUTH", err), nil
			}
			if code != 334 {
				return authReplyError(code, lines), nil
			}
			code, lines, err = c.cmd(ctx, p, base64.StdEncoding.EncodeToString([]byte(p.cfg.Password)))
			if err != nil {
				return transientErr("AUTH", err), nil
			}
			if code != 235 {
				return authReplyError(code, lines), nil
			}
		default:
			return Result{Outcome: Transient, Error: "server does not offer AUTH PLAIN or LOGIN"}, nil
		}
	}

	// Envelope.
	code, lines, err = c.cmd(ctx, p, "MAIL FROM:<"+fromAddr+">")
	if err != nil {
		return transientErr("MAIL FROM", err), nil
	}
	if code != 250 {
		return replyError("MAIL FROM", code, lines, true), nil
	}
	// One address that is gone must not keep the mail from the others; only when the server says
	// "later" for one is the whole mail tried again later.
	var refused []string
	for _, toAddr := range rcptAddrs {
		code, lines, err = c.cmd(ctx, p, "RCPT TO:<"+toAddr+">")
		if err != nil {
			return transientErr("RCPT TO", err), nil
		}
		if code != 250 && code != 251 {
			res := replyError("RCPT TO", code, lines, false)
			if res.Outcome != Rejected || len(refused)+1 == len(rcptAddrs) {
				return res, nil
			}
			refused = append(refused, toAddr+": "+res.Error)
		}
	}
	code, lines, err = c.cmd(ctx, p, "DATA")
	if err != nil {
		return transientErr("DATA", err), nil
	}
	if code != 354 {
		fault := !slices.Contains([]int{550, 551, 552, 553, 554}, code)
		return replyError("DATA", code, lines, fault), nil
	}

	// From here on the message body is handed to the server: any write or read failure
	// means the server may have accepted it (Unknown / timeout outcome).
	_ = conn.SetDeadline(p.deadline(ctx))
	if _, err := c.w.Write(raw); err != nil {
		return Result{Outcome: Unknown, Error: "connection lost while sending message data: " + err.Error()}, nil
	}
	if err := c.w.Flush(); err != nil {
		return Result{Outcome: Unknown, Error: "connection lost while sending message data: " + err.Error()}, nil
	}
	code, lines, err = c.read(ctx, p)
	if err != nil {
		return Result{Outcome: Unknown, Error: "no reply after message data: " + err.Error()}, nil
	}
	switch {
	case code >= 200 && code < 300:
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := c.w.WriteString("QUIT\r\n"); err == nil {
			_ = c.w.Flush()
			_, _, _ = c.read(context.Background(), p) // best effort
		}
		return Result{Outcome: Accepted, Error: strings.Join(refused, "; ")}, nil
	case code >= 400:
		return replyError("message", code, lines, false), nil
	default:
		return Result{Outcome: Unknown, Error: fmt.Sprintf("unexpected reply after message data: %d", code)}, nil
	}
}

func parseFrom(raw string) (addr, header string, err error) {
	if raw == "" || strings.ContainsAny(raw, "\r\n") {
		return "", "", fmt.Errorf("invalid sender")
	}
	a, err := mail.ParseAddress(raw)
	if err != nil || a.Address == "" {
		return "", "", fmt.Errorf("invalid sender")
	}
	clean := mail.Address{Name: cleanHeader(a.Name), Address: a.Address}
	return a.Address, clean.String(), nil
}

func parseBareAddress(raw string) (string, error) {
	if raw == "" || strings.ContainsAny(raw, "\r\n\t ") {
		return "", fmt.Errorf("invalid address")
	}
	a, err := mail.ParseAddress(raw)
	if err != nil || a.Name != "" || a.Address != raw {
		return "", fmt.Errorf("invalid address")
	}
	return a.Address, nil
}

func wrap76(b []byte) string {
	enc := base64.StdEncoding.EncodeToString(b)
	var sb strings.Builder
	for len(enc) > 76 {
		sb.WriteString(enc[:76])
		sb.WriteString("\r\n")
		enc = enc[76:]
	}
	sb.WriteString(enc)
	sb.WriteString("\r\n")
	return sb.String()
}

func newBoundary(prefix string) (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(raw[:]), nil
}

// buildSMTPMessage renders RFC 5322 headers and a multipart/alternative body, with header
// values cleaned of line breaks. An HTML part that refers to the brand logo becomes a
// multipart/related part with the logo attached inline by Content-ID, so mail clients never
// fetch a remote image. The returned bytes are CRLF-delimited and dot-stuffed.
func buildSMTPMessage(m Message, fromHeader, toAddr string, now time.Time) ([]byte, error) {
	subject := cleanHeader(m.Subject)
	messageID := cleanHeader(m.MessageID)
	if messageID == "" {
		messageID = "<" + sanitizeLocalPart(m.Key) + "@localhost>"
	}
	boundary, err := newBoundary("zs-")
	if err != nil {
		return nil, err
	}

	var b strings.Builder
	writeHeader := func(k, v string) {
		b.WriteString(k)
		b.WriteString(": ")
		b.WriteString(v)
		b.WriteString("\r\n")
	}
	writeHeader("From", fromHeader)
	writeHeader("To", toAddr)
	writeHeader("Subject", mime.QEncoding.Encode("utf-8", subject))
	writeHeader("Date", now.Format(time.RFC1123Z))
	writeHeader("Message-ID", messageID)
	writeHeader("MIME-Version", "1.0")
	writeHeader("Auto-Submitted", "auto-generated")
	writeHeader("Content-Type", `multipart/alternative; boundary="`+boundary+`"`)
	b.WriteString("\r\n")

	part := func(contentType, body string) {
		b.WriteString("--")
		b.WriteString(boundary)
		b.WriteString("\r\n")
		writeHeader("Content-Type", contentType)
		writeHeader("Content-Transfer-Encoding", "base64")
		b.WriteString("\r\n")
		b.WriteString(wrap76([]byte(body)))
	}
	part("text/plain; charset=utf-8", m.Text)
	if m.HTML != "" {
		if hasInlineLogo(m.HTML) {
			related, err := newBoundary("zs-rel-")
			if err != nil {
				return nil, err
			}
			b.WriteString("--")
			b.WriteString(boundary)
			b.WriteString("\r\n")
			writeHeader("Content-Type", `multipart/related; boundary="`+related+`"`)
			b.WriteString("\r\n")
			// The HTML alternative and its inline logo are a related body inside alternative.
			b.WriteString("--")
			b.WriteString(related)
			b.WriteString("\r\n")
			writeHeader("Content-Type", "text/html; charset=utf-8")
			writeHeader("Content-Transfer-Encoding", "base64")
			b.WriteString("\r\n")
			b.WriteString(wrap76([]byte(m.HTML)))
			b.WriteString("--")
			b.WriteString(related)
			b.WriteString("\r\n")
			writeHeader("Content-Type", `image/png; name="`+MailLogoFilename+`"`)
			writeHeader("Content-Transfer-Encoding", "base64")
			writeHeader("Content-ID", "<"+MailLogoContentID+">")
			writeHeader("Content-Disposition", `inline; filename="`+MailLogoFilename+`"`)
			b.WriteString("\r\n")
			b.WriteString(wrap76(logoPNG()))
			b.WriteString("--")
			b.WriteString(related)
			b.WriteString("--\r\n")
		} else {
			part("text/html; charset=utf-8", m.HTML)
		}
	}
	b.WriteString("--")
	b.WriteString(boundary)
	b.WriteString("--\r\n")

	// Dot-stuffing (RFC 5321 4.5.2) and the terminating line.
	lines := strings.Split(b.String(), "\r\n")
	for i, line := range lines {
		if strings.HasPrefix(line, ".") {
			lines[i] = "." + line
		}
	}
	raw := strings.Join(lines, "\r\n")
	if !strings.HasSuffix(raw, "\r\n") {
		raw += "\r\n"
	}
	raw += ".\r\n"
	return []byte(raw), nil
}
