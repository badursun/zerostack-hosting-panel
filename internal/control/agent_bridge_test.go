package control

import (
	"context"
	"errors"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/agent/provider"
	"github.com/badursun/zerostack-hosting-panel/internal/agent/session"
)

// brokenProvider reports the tokens used so far together with an error.
type brokenProvider struct{ fakeProvider }

func (*brokenProvider) Stream(context.Context, provider.Request, func(provider.Event)) (provider.Result, error) {
	return provider.Result{Usage: provider.Usage{Input: 900, Output: 40, CacheWrite: 7}}, &provider.Error{Code: provider.CodeNetwork}
}

// Tokens of a call that was stopped or broke off reach the session.
func TestProviderModelKeepsUsageOfAFailedCall(t *testing.T) {
	t.Parallel()
	m := providerModel{resolve: func(context.Context, string) (provider.Provider, error) { return &brokenProvider{}, nil }}
	want := session.Usage{Input: 900, Output: 40, CacheWrite: 7}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	for name, ctx := range map[string]context.Context{"broken": context.Background(), "stopped": stopped} {
		res, err := m.Stream(ctx, session.ModelRequest{Provider: "p1"}, func(session.ModelEvent) {})
		if err == nil || res.Usage != want {
			t.Errorf("%s: usage %+v, error %v", name, res.Usage, err)
		}
		if name == "stopped" && !errors.Is(err, context.Canceled) {
			t.Errorf("stopped: %v", err)
		}
	}
}
