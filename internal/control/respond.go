package control

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/diskfull"
	"github.com/badursun/zerostack-hosting-panel/internal/revision"
)

// apiError is the API's error shape: a stable code the UI translates, plus parameters.
type apiError struct {
	Code   string         `json:"code"`
	Params map[string]any `json:"params,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code string, params map[string]any) {
	writeJSON(w, status, map[string]apiError{"error": {Code: code, Params: params}})
}

// writeConflict answers a write based on an old (or missing) state version with 409 and the
// current state, in the same shape the matching GET endpoint returns.
func writeConflict(w http.ResponseWriter, current any) {
	writeJSON(w, http.StatusConflict, map[string]any{
		"error":   apiError{Code: revision.ConflictCode},
		"current": current,
	})
}

// writeDiskFull is the single place a local out-of-space failure becomes an API error: every
// write path answers 507 with disk_full so the panel can show what happened and what to do.
func (s *Server) writeDiskFull(w http.ResponseWriter, r *http.Request, err error) bool {
	if !diskfull.IsFull(err) {
		return false
	}
	s.log.Error("disk full", "method", r.Method, "path", r.URL.Path, "error", err)
	writeError(w, http.StatusInsufficientStorage, "disk_full", nil)
	return true
}

// writeInternal logs an unexpected failure; an out-of-space cause is still reported as disk_full.
func (s *Server) writeInternal(w http.ResponseWriter, r *http.Request, err error) {
	if s.writeDiskFull(w, r, err) {
		return
	}
	s.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	writeError(w, http.StatusInternalServerError, "internal", nil)
}

// maxJSONBody caps request bodies of JSON endpoints.
const maxJSONBody = 1 << 20

// readJSON decodes a JSON body strictly (known fields only, single value, size-limited).
func readJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	return readJSONLimit(w, r, dst, maxJSONBody)
}

func readJSONLimit(w http.ResponseWriter, r *http.Request, dst any, limit int64) bool {
	ct := r.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "request.content_type", nil)
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "request.too_large", nil)
		} else {
			writeError(w, http.StatusBadRequest, "request.invalid_json", nil)
		}
		return false
	}
	if _, err := dec.Token(); err != io.EOF {
		writeError(w, http.StatusBadRequest, "request.invalid_json", nil)
		return false
	}
	return true
}
