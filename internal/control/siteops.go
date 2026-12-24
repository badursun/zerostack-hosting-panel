package control

import (
	"context"
	"errors"

	"github.com/badursun/zerostack-hosting-panel/internal/archive"
	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/siteops"
)

// newSiteOps builds the shared operation layer (ADR-0028) over the publisher, writing its
// audit entries like the panel's own.
func (s *Server) newSiteOps() *siteops.Layer {
	l := siteops.New(s.pub, s.recordOp)
	if s.cfg.PreviewHost != "" {
		l.SetPreviewURL(s.cfg.PreviewURL)
	}
	return l
}

// recordOp writes one audit entry for an operation of the layer. It has no request: the actor
// is the principal, an MCP call or an agent session.
func (s *Server) recordOp(ctx context.Context, actor, action, target string, err error, details map[string]any) {
	result := audit.OK
	if err != nil {
		result = audit.Failed
		if details == nil {
			details = map[string]any{}
		}
		var pe *publish.Error
		var ae *archive.Error
		switch {
		case errors.Is(err, siteops.ErrDenied):
			result = audit.Denied
			details["error"] = siteops.ErrDenied.Code
		case errors.As(err, &pe):
			details["error"] = pe.Code
		case errors.As(err, &ae):
			details["error"] = ae.Code
		default:
			details["error"] = "internal"
		}
	}
	e := audit.Entry{At: s.nowTime(), Actor: actor, Action: action, Target: target, Result: result, Details: details}
	if p := mcpPrincipalFrom(ctx); p != nil {
		e.IP = p.IP // the MCP client's address, as the panel's handlers record it
	}
	if err := s.audit.Record(context.WithoutCancel(ctx), e); err != nil {
		s.log.Error("audit write failed", "action", action, "error", err)
	}
}
