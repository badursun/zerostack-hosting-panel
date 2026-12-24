package provider

import (
	"fmt"
	"net/http"
)

// Options are a provider's settings besides its key.
type Options struct {
	Base  string            // vendor URL; empty = the real one (tests set a fake server)
	HTTP  *http.Client      // nil = HTTPClient()
	Wires map[string]string // OpenCode: model -> wire format, from the settings
}

// New builds a provider of a kind.
func New(kind, id, key string, o Options) (Provider, error) {
	switch kind {
	case KindAnthropic:
		return NewAnthropic(id, key, o.Base, o.HTTP), nil
	case KindOpenAI:
		return NewOpenAI(id, key, o.Base, o.HTTP), nil
	case KindOpenCode:
		return NewOpenCode(id, key, o.Base, o.HTTP, o.Wires), nil
	}
	return nil, fmt.Errorf("provider: unknown kind %q", kind)
}

// ValidWire reports whether w names a wire format.
func ValidWire(w string) bool { return w == WireMessages || w == WireResponses || w == WireChat }
