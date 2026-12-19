package mail

import (
	"context"
	"errors"
	stdmail "net/mail"
	"strings"
	"time"
)

// SendNowResult is the classified outcome of one immediate SendNow call.
type SendNowResult struct {
	Outcome           Outcome
	Provider          string
	ProviderMessageID string
	Error             string
	ProviderFault     bool
}

// SendNow sends one message immediately: first the configured service, then the fallback
// when it is enabled and configured, using the caller's Key as the idempotency key for every
// attempt so a retry with the same Message is safe. An unknown outcome (the text was handed
// over and no reply came) is never tried through the fallback and is returned as Unknown.
func (s *Service) SendNow(ctx context.Context, m Message) (SendNowResult, error) {
	if m.Key == "" {
		return SendNowResult{}, refusal("mail.message_key_required")
	}
	st, err := s.store.Load(ctx)
	if err != nil {
		return SendNowResult{}, err
	}
	if st.Primary == "" {
		return SendNowResult{}, ErrNotConfigured
	}
	order := []string{st.Primary}
	if st.FallbackEnabled {
		if other := OtherProvider(st.Primary); other != "" && other != st.Primary && st.IsConfigured(other) {
			order = append(order, other)
		}
	}
	tried := 0
	var last SendNowResult
	for _, name := range order {
		provider, perr := s.providerFor(ctx, st, name)
		if perr != nil {
			if errors.Is(perr, ErrNotConfigured) {
				last = SendNowResult{Outcome: Rejected, Provider: name, Error: "provider is not configured", ProviderFault: true}
				continue
			}
			last = SendNowResult{Outcome: Transient, Provider: name, Error: SanitizeError(perr.Error(), s.secretValues(ctx, st)...)}
			continue
		}
		tried++
		msg := m
		if msg.MessageID == "" {
			msg.MessageID = s.messageID(m.Key)
		}
		if msg.Helo == "" {
			msg.Helo = s.panelHost
		}
		from := s.senderFor(st, provider.Name())
		if msg.From != "" {
			from = msg.From
		}
		if msg.FromName != "" {
			if a, err := stdmail.ParseAddress(from); err == nil && a.Address != "" {
				from = (&stdmail.Address{Name: cleanHeader(msg.FromName), Address: a.Address}).String()
			}
		}
		msg.From = from
		sendCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		res, sendErr := provider.Send(sendCtx, msg, m.Key)
		cancel()
		if sendErr != nil {
			res = Result{Outcome: Transient, Error: sendErr.Error()}
		}
		if res.Outcome == "" {
			res.Outcome = Transient
		}
		errText := ""
		if res.Outcome != Accepted {
			errText = SanitizeError(res.Error, s.secretValues(ctx, st)...)
		}
		out := SendNowResult{
			Outcome: res.Outcome, Provider: provider.Name(), ProviderMessageID: res.ProviderMessageID,
			Error: errText, ProviderFault: res.Outcome == Rejected && res.ProviderFault,
		}
		if res.Outcome == Accepted {
			return out, nil
		}
		if res.Outcome == Unknown || res.Conflict {
			out.Outcome = Unknown
			if res.Conflict && errText == "" {
				out.Error = "idempotency key conflict"
			}
			if out.Error == "" {
				out.Error = "outcome unknown"
			}
			out.Error = strings.TrimSpace(out.Error)
			return out, nil
		}
		last = out
	}
	if tried == 0 && last.Provider == "" {
		return SendNowResult{}, ErrNotConfigured
	}
	return last, nil
}
