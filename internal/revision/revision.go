// Package revision gives state a stable version for optimistic concurrency: a client sends
// back the version it read, the server compares it with the current state inside the write
// operation and refuses a stale write with a conflict carrying the current state.
package revision

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// ConflictCode is the API error code for a write based on an old or missing version.
const ConflictCode = "version.conflict"

// Of returns a short stable hash of a JSON-serialisable state value. Struct fields keep their
// declaration order; map keys are sorted by encoding/json, so equal values hash equally.
func Of(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		// All callers pass plain response structures; this only guards against a future mistake.
		b = []byte(err.Error())
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

// Conflict is returned by a state-changing operation whose expected version no longer matches
// the stored state. Current is the shape the matching GET endpoint returns.
type Conflict struct {
	Code    string
	Current any
}

func (e *Conflict) Error() string {
	if e.Code != "" {
		return e.Code
	}
	return ConflictCode
}

// NewConflict builds a conflict error carrying the current state for the client.
func NewConflict(current any) *Conflict {
	return &Conflict{Code: ConflictCode, Current: current}
}
