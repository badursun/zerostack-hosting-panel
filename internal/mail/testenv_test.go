package mail

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"log/slog"
	"math/big"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

type testEnv struct {
	t    *testing.T
	svc  *Service
	db   *db.DB
	jobs *jobs.Runner
	now  time.Time
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "zerostack.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	key := []byte("0123456789abcdef0123456789abcdef")
	box := secrets.NewBox(key, d.W, d.R)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	rn := jobs.NewRunner(d.W, d.R, logger)
	cats, err := i18n.Load()
	if err != nil {
		t.Fatal(err)
	}
	e := &testEnv{t: t, db: d, jobs: rn, now: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
	svc := NewService(d, box, rn, cats, "panel.example.com", "https://panel.example.com", time.UTC, logger)
	svc.now = func() time.Time { return e.now }
	e.svc = svc
	rn.Register(jobs.Kind{Name: JobReminders, Handler: svc.RunReminders})
	rn.Register(jobs.Kind{Name: JobDeliver, Handler: svc.RunDeliver})
	rn.Register(jobs.Kind{Name: JobRetention, Handler: svc.RunRetention})
	return e
}

func (e *testEnv) addSite(id, name, domain, expires string) {
	e.t.Helper()
	now := e.now.UnixMilli()
	if _, err := e.db.W.Exec(`INSERT INTO sites (id, name, state, opens_on, expires_on, created_at, updated_at)
		VALUES (?, ?, 'active', '2026-01-01', ?, ?, ?)`, id, name, expires, now, now); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.db.W.Exec(`INSERT INTO site_domains (domain, site_id, is_primary) VALUES (?, ?, 1)`, domain, id); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) deleteSite(id string) {
	e.t.Helper()
	if _, err := e.db.W.Exec(`UPDATE sites SET deleted_at = ? WHERE id = ?`, e.now.UnixMilli(), id); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) setExpires(id, expires string) {
	e.t.Helper()
	if _, err := e.db.W.Exec(`UPDATE sites SET expires_on = ? WHERE id = ?`, expires, id); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) saveSettings(in Settings) Settings {
	e.t.Helper()
	st, err := e.svc.UpdateSettings(context.Background(), in)
	if err != nil {
		e.t.Fatalf("save settings: %v", err)
	}
	return st
}

func (e *testEnv) countJobs(kind, state string) int {
	e.t.Helper()
	var n int
	if err := e.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = ? AND state = ?`, kind, state).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *testEnv) latestMessageID() int64 {
	e.t.Helper()
	var id int64
	if err := e.db.R.QueryRow(`SELECT id FROM mail_messages ORDER BY id DESC LIMIT 1`).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *testEnv) attempts(messageID int64) []attemptRow {
	e.t.Helper()
	out, err := e.svc.loadAttempts(context.Background(), messageID)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *testEnv) messageState(messageID int64) string {
	e.t.Helper()
	var state string
	if err := e.db.R.QueryRow(`SELECT state FROM mail_messages WHERE id = ?`, messageID).Scan(&state); err != nil {
		e.t.Fatal(err)
	}
	return state
}

func (e *testEnv) messageSubject(messageID int64) string {
	e.t.Helper()
	var subject string
	if err := e.db.R.QueryRow(`SELECT subject FROM mail_messages WHERE id = ?`, messageID).Scan(&subject); err != nil {
		e.t.Fatal(err)
	}
	return subject
}

func (e *testEnv) eventCount(key string) int {
	e.t.Helper()
	var n int
	if err := e.db.R.QueryRow(`SELECT count(*) FROM notification_events WHERE key = ?`, key).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *testEnv) eventState(key string) string {
	e.t.Helper()
	var state string
	if err := e.db.R.QueryRow(`SELECT state FROM notification_events WHERE key = ?`, key).Scan(&state); err != nil {
		e.t.Fatal(err)
	}
	return state
}

// testCert creates a self-signed certificate for 127.0.0.1/localhost plus a pool trusting it.
func testCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "fake-smtp"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	return cert, pool
}
