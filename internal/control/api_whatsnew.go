package control

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"time"
)

// "What's new": after an update the panel shows once what the new version brings. The texts are in
// the panel bundle (web/src/whatsnew); the server only keeps which release the administrator last
// saw, so the window appears once per installation and not once per browser.

const whatsNewSetting = "whats_new_seen"

// releaseVersion matches a published release or release candidate; development builds
// (dev, v0.2.0-3-gabc1234) show no window and store nothing.
var releaseVersion = regexp.MustCompile(`^v?([0-9]+\.[0-9]+\.[0-9]+)(?:-rc\.[0-9]+)?$`)

// whatsNewBase is the release a version belongs to: v0.2.0-rc.1 and v0.2.0 both give 0.2.0, so the
// window seen on a release candidate is not shown again for the final release.
func whatsNewBase(version string) string {
	if m := releaseVersion.FindStringSubmatch(version); m != nil {
		return m[1]
	}
	return ""
}

func (s *Server) whatsNewRoutes() []route {
	return []route{{http.MethodPost, "/api/whats-new/seen", true, s.postWhatsNewSeen}}
}

func (s *Server) whatsNewSeen(ctx context.Context) string {
	var v string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, whatsNewSetting).Scan(&v)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		s.log.Error("cannot read the last seen version", "error", err)
	}
	return v
}

// markWhatsNewSeen stores the running release as seen. A new installation calls it too: there is
// nothing new to show on the first day.
func (s *Server) markWhatsNewSeen(ctx context.Context) error {
	return MarkReleaseSeen(ctx, s.db.W, s.updateVersion)
}

// MarkReleaseSeen stores version's release as the last "What's new" seen; a development build
// stores nothing. `zerostack admin create` uses it for the same reason as the setup.
func MarkReleaseSeen(ctx context.Context, w *sql.DB, version string) error {
	base := whatsNewBase(version)
	if base == "" {
		return nil
	}
	_, err := w.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, whatsNewSetting, base, time.Now().UnixMilli())
	return err
}

func (s *Server) postWhatsNewSeen(w http.ResponseWriter, r *http.Request) {
	if err := s.markWhatsNewSeen(r.Context()); err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"whats_new_seen": s.whatsNewSeen(r.Context())})
}
