package proxy

import "context"

// PanelRouteID is the identifier of the panel route written by deploy/install.sh.
const PanelRouteID = "zero-panel"

// PanelRouteFile is the Traefik file deploy/install.sh writes for the panel route.
const PanelRouteFile = "zero-panel.yml"

// CleanupItem is one route or certificate object ZeroStack knows about during removal.
// Removable is false when the object carries one of ZeroStack's names but does not look
// like ZeroStack's own configuration; Reason says why it is left alone.
type CleanupItem struct {
	ID        string // absolute file path for Traefik, @id for Caddy
	Kind      string // "route file", "certificate file", "route" or "certificate"
	Removable bool
	Panel     bool   // the panel route written by deploy/install.sh, which control does not rewrite
	Reason    string // why a non-removable item is skipped
}

// Cleaner is implemented by proxy providers that can list and remove the routes and
// certificates ZeroStack owns, touching nothing else. PlanCleanup never changes anything;
// RemoveCleanup deletes only the removable items it was given and is safe to run again after
// an interruption (already missing items are not errors).
type Cleaner interface {
	PlanCleanup(ctx context.Context) ([]CleanupItem, error)
	RemoveCleanup(ctx context.Context, items []CleanupItem) (removed []string, err error)
}
