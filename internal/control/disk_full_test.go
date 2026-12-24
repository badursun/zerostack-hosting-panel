package control

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/auth"
	"github.com/badursun/zerostack-hosting-panel/internal/diskfull"
	"syscall"
	"testing"
)

func TestSiteAPIRefusesInvalidArchiveNameWith422(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	for _, name := range []string{"a?b.html", "a#b.html"} {
		rec := e.multipart("POST", "/api/sites", cookie, csrf,
			map[string]string{"name": "Bad", "domain": "bad.example.com", "expires_on": "2030-01-01"},
			zipBytes(t, map[string]string{"index.html": "x", name: "x"}))
		if rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != "archive.invalid_name" ||
			!strings.Contains(rec.Body.String(), `"entry":"`+name+`"`) {
			t.Fatalf("%q: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	rec := e.do(req{method: "GET", path: "/api/sites", cookie: cookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"sites":[]`) {
		t.Fatalf("rejected archive left a site: %s", rec.Body.String())
	}
}

func TestDiskFullIsMappedOnceTo507(t *testing.T) {
	t.Parallel()
	s := &Server{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, err := range []error{
		syscall.ENOSPC,
		&os.PathError{Op: "write", Path: "/data/x", Err: syscall.ENOSPC},
		fmt.Errorf("publish: %w", syscall.EDQUOT),
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/sites", nil)
		s.writeDomainError(rec, req, err)
		if rec.Code != http.StatusInsufficientStorage {
			t.Fatalf("%v: status %d, body %s", err, rec.Code, rec.Body.String())
		}
		var body struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error.Code != "disk_full" {
			t.Fatalf("%v: body %s (%v)", err, rec.Body.String(), err)
		}
	}
	// Non-disk errors keep the generic internal answer.
	rec := httptest.NewRecorder()
	s.writeDomainError(rec, httptest.NewRequest(http.MethodPost, "/api/sites", nil), os.ErrPermission)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("permission error: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDiskFullErrorCode(t *testing.T) {
	t.Parallel()
	if got := errorCode(fmt.Errorf("git checkout: %w", syscall.ENOSPC)); got != "disk_full" {
		t.Fatalf("source error code: %q", got)
	}
	if got := storageCode(fmt.Errorf("temp write: %w", syscall.EDQUOT)); got != "disk_full" {
		t.Fatalf("storage error code: %q", got)
	}
}

func TestSetupWriteFailureIsNotAlreadyDone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	// A full database while creating the first administrator must be reported as disk_full,
	// not as "an administrator already exists" (nobody could sign in then).
	d, err := sql.Open("sqlite", "file:control-setup-full?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`CREATE TABLE t (b BLOB)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`PRAGMA max_page_count = 2`); err != nil {
		t.Fatal(err)
	}
	_, fullErr := d.Exec(`INSERT INTO t VALUES (?)`, make([]byte, 1<<20))
	if fullErr == nil || !diskfull.IsFull(fullErr) {
		t.Fatalf("could not make a SQLITE_FULL error: %v", fullErr)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/setup", nil)
	e.s.writeAdminCreateError(rec, req, fullErr)
	if rec.Code != http.StatusInsufficientStorage || !strings.Contains(rec.Body.String(), `"code":"disk_full"`) {
		t.Fatalf("SQLite full setup: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	e.s.writeAdminCreateError(rec, req, auth.ErrAdminExists)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"setup.already_done"`) {
		t.Fatalf("existing admin: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	e.s.writeAdminCreateError(rec, req, errors.New("database is closed"))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"code":"internal"`) {
		t.Fatalf("other DB failure: %d %s", rec.Code, rec.Body.String())
	}
}
