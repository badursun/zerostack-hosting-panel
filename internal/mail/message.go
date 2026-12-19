// Package mail sends e-mail through SMTP or Resend and turns site expiry dates into
// idempotent renewal reminders (P6).
package mail

import "context"

// Provider names stored on attempts and used in settings.
const (
	ProviderSMTP   = "smtp"
	ProviderResend = "resend"
)

// Outcome is how an attempt ended. Unknown is stored as "timeout" and means the provider
// may have accepted the message: it is never resent blindly.
type Outcome string

const (
	Accepted  Outcome = "accepted"
	Rejected  Outcome = "rejected"
	Transient Outcome = "transient"
	Unknown   Outcome = "timeout"
)

// Message is one e-mail to one recipient.
type Message struct {
	Key       string // stable key for the message (Message-ID local part and idempotency)
	MessageID string // RFC 5322 Message-ID header, including angle brackets
	From      string // sender address or "Name <address>"
	FromName  string // optional display name (e.g. the site name) on top of the provider sender
	To        string
	ToAll     []string // optional multiple recipients in one mail (overrides To when set)
	Subject   string
	Text      string
	HTML      string
	Helo      string // EHLO argument (the panel host)
}

// Result is the classified outcome of one delivery attempt.
type Result struct {
	Outcome           Outcome
	ProviderFault     bool // Rejected because of account/config/quota: fallback is allowed
	Conflict          bool // Resend answered 409: the idempotency key was already used
	ProviderMessageID string
	Error             string // with Accepted: the addresses that were refused
}

// Provider sends one message. idempotencyKey is stable across retries of the same message.
type Provider interface {
	Name() string
	Send(ctx context.Context, m Message, idempotencyKey string) (Result, error)
}

// Error is an API-facing refusal with a stable code and optional parameters.
type Error struct {
	Code   string
	Params map[string]any
}

func (e *Error) Error() string { return e.Code }

func refusal(code string, params ...map[string]any) *Error {
	e := &Error{Code: code}
	if len(params) > 0 {
		e.Params = params[0]
	}
	return e
}
