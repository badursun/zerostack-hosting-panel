package control

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

// TestDiskFullDeleteSiteThenGcFreesSpace runs on a small tmpfs where the disk is actually
// full. It is skipped in ordinary unit runs; a Linux container starts it with
// ZEROSTACK_DISK_FULL_TEST_DIR pointing at a directory on that tmpfs.
func TestDiskFullDeleteSiteThenGcFreesSpace(t *testing.T) {
	t.Parallel()
	dataDir := os.Getenv("ZEROSTACK_DISK_FULL_TEST_DIR")
	if dataDir == "" {
		t.Skip("set ZEROSTACK_DISK_FULL_TEST_DIR to a directory on a small limited disk")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	e := newEnvWith(t, func(c *config.Config) { c.DataDir = dataDir })
	ctx := t.Context()
	cookie, csrf := e.login()

	// One real site with a 1 MB object, suspended so it can be deleted.
	payload := make([]byte, 1<<20)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	rec := e.multipart("POST", "/api/sites", cookie, csrf,
		map[string]string{"name": "Target", "domain": "target.example.com", "expires_on": "2030-01-01"},
		zipBytes(t, map[string]string{"index.html": string(payload)}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create target site: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Site struct {
			ID string `json:"id"`
		} `json:"site"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.Site.ID == "" {
		t.Fatalf("create response: %s (%v)", rec.Body.String(), err)
	}
	target := created.Site.ID
	rec = e.do(req{method: "POST", path: "/api/sites/" + target + "/state", cookie: cookie, csrf: csrf, origin: origin, body: `{"state":"suspended"}`})
	if rec.Code != http.StatusOK {
		t.Fatalf("suspend target: %d %s", rec.Code, rec.Body.String())
	}

	// 1,100 other sites make the manifest large enough that the old 512 KB reserve would not
	// cover an atomic manifest rewrite while disk-full.
	err := e.s.db.Tx(ctx, func(tx *sql.Tx) error {
		now := time.Now().UnixMilli()
		for i := 0; i < 1100; i++ {
			id := fmt.Sprintf("s_dummy%06d", i)
			if _, err := tx.ExecContext(ctx, `INSERT INTO sites (id, name, state, opens_on, expires_on, current_generation, source_fingerprint, created_at, updated_at)
				VALUES (?, ?, 'active', '2026-01-01', '2030-01-01', 1, '', ?, ?)`, id, "Dummy", now, now); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO site_domains (domain, site_id, is_primary) VALUES (?, ?, 1)`,
				fmt.Sprintf("dummy-%04d.example.com", i), id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.pub.WriteManifest(ctx, ""); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(dataDir, "content", manifest.FileName)
	st, err := os.Stat(manifestPath)
	if err != nil || st.Size() < 80<<10 {
		t.Fatalf("manifest not large enough: %v %v", st, err)
	}
	wantReserve := reserveTarget(dataDir)
	reserveInfo, err := os.Stat(filepath.Join(dataDir, "control", spaceReserveFile))
	if err != nil || reserveInfo.Size() != wantReserve {
		t.Fatalf("reserve before fill: %v %v want %d", reserveInfo, err, wantReserve)
	}

	// Fill the remaining space of the small disk with one filler file.
	filler := filepath.Join(filepath.Dir(dataDir), "filler")
	f, err := os.Create(filler)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1<<20)
	for {
		if _, err := f.Write(buf); err != nil {
			break
		}
	}
	_ = f.Close()
	free, err := defaultFreeDisk(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if free > 64<<10 {
		t.Fatalf("disk not full enough: %d bytes free", free)
	}

	// Deleting the suspended site must succeed on the full disk: database row and manifest
	// are written, and the site is gone from the manifest (origin stops serving it).
	rec = e.do(req{method: "DELETE", path: "/api/sites/" + target, cookie: cookie, csrf: csrf, origin: origin, body: `{"confirm":"Target"}`})
	if rec.Code != http.StatusOK {
		t.Fatalf("delete on full disk: %d %s", rec.Code, rec.Body.String())
	}
	var deletedAt sql.NullInt64
	if err := e.s.db.R.QueryRowContext(ctx, `SELECT deleted_at FROM sites WHERE id = ?`, target).Scan(&deletedAt); err != nil || !deletedAt.Valid {
		t.Fatalf("site not marked deleted: %v %v", deletedAt, err)
	}
	m, err := manifest.Read(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, still := m.Hosts["target.example.com"]; still {
		t.Fatal("deleted site is still in the manifest")
	}
	reserveInfo, err = os.Stat(filepath.Join(dataDir, "control", spaceReserveFile))
	if err != nil || reserveInfo.Size() == 0 {
		t.Fatalf("reserve missing after delete: %v %v", reserveInfo, err)
	}

	// The deletion keeps a short grace for in-flight responses; age the tombstone to simulate
	// that time passing, then run content.gc under the same recovery-space wrapper as the job.
	ageDone := e.s.recoverySpace()
	_, ageErr := e.s.db.W.ExecContext(ctx, `UPDATE sites SET deleted_at = 1 WHERE id = ?`, target)
	ageDone()
	if ageErr != nil {
		t.Fatal(ageErr)
	}
	done := e.s.recoverySpace()
	stGC, err := e.s.pub.GC(ctx, 10*time.Minute, nil)
	done()
	if err != nil {
		t.Fatalf("content.gc on full disk: %v", err)
	}
	if stGC.Sites == 0 {
		t.Fatalf("content.gc removed no site: %+v", stGC)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "content", "sites", target)); !os.IsNotExist(err) {
		t.Fatalf("deleted site content still there: %v", err)
	}
	freeAfter, err := defaultFreeDisk(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if freeAfter < 512<<10 {
		t.Fatalf("space not freed after content.gc: %d bytes free", freeAfter)
	}
	reserveInfo, err = os.Stat(filepath.Join(dataDir, "control", spaceReserveFile))
	if err != nil || reserveInfo.Size() != reserveTarget(dataDir) {
		t.Fatalf("reserve not refilled after gc: %v %v want %d", reserveInfo, err, reserveTarget(dataDir))
	}
}
