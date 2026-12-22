package mail

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"time"
)

// ResendProvider sends mail through Resend's HTTPS API. It sends an Idempotency-Key per
// message so retrying the same provider with the same key is safe within Resend's 24-hour
// idempotency window.
type ResendProvider struct {
	cfg     ResendConfig
	BaseURL string // default https://api.resend.com; overridden in tests
	Client  *http.Client
	Timeout time.Duration // default 10s
}

// NewResendProvider builds a Resend provider; cfg.APIKey must already hold the secret.
func NewResendProvider(cfg ResendConfig) *ResendProvider {
	return &ResendProvider{cfg: cfg}
}

func (p *ResendProvider) Name() string { return ProviderResend }

func (p *ResendProvider) timeout() time.Duration {
	if p.Timeout > 0 {
		return p.Timeout
	}
	return 10 * time.Second
}

type resendAttachment struct {
	Filename    string `json:"filename"`
	Content     string `json:"content"`
	ContentType string `json:"content_type,omitempty"`
	ContentID   string `json:"content_id,omitempty"`
}

type resendRequest struct {
	From        string             `json:"from"`
	To          []string           `json:"to"`
	Subject     string             `json:"subject"`
	Text        string             `json:"text"`
	HTML        string             `json:"html,omitempty"`
	Attachments []resendAttachment `json:"attachments,omitempty"`
}

// Send posts one e-mail to Resend.
func (p *ResendProvider) Send(ctx context.Context, m Message, idempotencyKey string) (Result, error) {
	if p.cfg.APIKey == "" || !validFrom(p.cfg.From) {
		return Result{Outcome: Rejected, ProviderFault: true, Error: "Resend is not configured"}, nil
	}
	to := m.ToAll
	if len(to) == 0 {
		to = []string{m.To}
	}
	for _, raw := range to {
		if _, err := parseBareAddress(raw); err != nil {
			return Result{Outcome: Rejected, Error: "invalid recipient address"}, nil
		}
	}
	if len(to) == 0 {
		return Result{Outcome: Rejected, Error: "invalid recipient address"}, nil
	}
	from := m.From
	if from == "" {
		from = p.cfg.From
	}
	if !validFrom(from) {
		return Result{Outcome: Rejected, ProviderFault: true, Error: "invalid sender address"}, nil
	}
	var attachments []resendAttachment
	if hasInlineLogo(m.HTML) {
		attachments = append(attachments, resendAttachment{
			Filename:    MailLogoFilename,
			Content:     base64.StdEncoding.EncodeToString(logoPNG()),
			ContentType: "image/png",
			ContentID:   MailLogoContentID,
		})
	}
	body, err := json.Marshal(resendRequest{From: from, To: to, Subject: cleanHeader(m.Subject), Text: m.Text, HTML: m.HTML, Attachments: attachments})
	if err != nil {
		return Result{Outcome: Transient, Error: "cannot encode request"}, nil
	}
	base := p.BaseURL
	if base == "" {
		base = "https://api.resend.com"
	}
	timeout := p.timeout()
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var wrote atomic.Bool
	reqCtx = httptrace.WithClientTrace(reqCtx, &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				wrote.Store(true)
			}
		},
	})
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, strings.TrimSuffix(base, "/")+"/emails", bytes.NewReader(body))
	if err != nil {
		return Result{Outcome: Transient, Error: "cannot build request"}, nil
	}
	req.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", idempotencyKey)
	req.Header.Set("User-Agent", "ZeroStack")

	client := p.Client
	if client == nil {
		client = &http.Client{
			Timeout:       timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	res, err := client.Do(req)
	if err != nil {
		if wrote.Load() {
			return Result{Outcome: Unknown, Error: "no response after request was sent: " + err.Error()}, nil
		}
		return Result{Outcome: Transient, Error: "request failed: " + err.Error()}, nil
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	snippet := strings.TrimSpace(string(raw))
	if len(snippet) > 200 {
		snippet = snippet[:200]
	}
	fail := func(out Outcome, fault bool) Result {
		msg := fmt.Sprintf("HTTP %d", res.StatusCode)
		if snippet != "" {
			msg += ": " + snippet
		}
		return Result{Outcome: out, ProviderFault: fault, Error: msg}
	}
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		var parsed struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(raw, &parsed)
		return Result{Outcome: Accepted, ProviderMessageID: parsed.ID}, nil
	case res.StatusCode == http.StatusTooManyRequests:
		return fail(Transient, false), nil
	case res.StatusCode == http.StatusConflict:
		r := fail(Transient, false)
		r.Conflict = true
		return r, nil
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusPaymentRequired || res.StatusCode == http.StatusForbidden:
		return fail(Rejected, true), nil
	case res.StatusCode >= 400 && res.StatusCode < 500:
		return fail(Rejected, false), nil
	case res.StatusCode >= 500:
		return fail(Transient, false), nil
	default:
		return fail(Transient, false), nil
	}
}
