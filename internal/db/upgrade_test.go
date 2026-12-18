package db

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// openAtVersion builds a data directory as an older build would have left it: only the
// first upTo migrations are applied, with the same checksums the current build expects.
func openAtVersion(t *testing.T, ctx context.Context, path string, upTo int) {
	t.Helper()
	ms, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	if upTo < 1 || upTo > len(ms) {
		t.Fatalf("bad cutoff %d", upTo)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	w, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if _, err := w.ExecContext(ctx, `CREATE TABLE schema_migrations (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL, checksum TEXT NOT NULL, applied_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, m := range ms[:upTo] {
		tx, err := w.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			tx.Rollback()
			t.Fatalf("old migration %d: %v", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (?, ?, ?, 1)`,
			m.version, m.name, m.checksum); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
}

// TestUpgradeFromEarlierSchemas opens data directories left at every earlier schema version
// with the current build and verifies that all remaining migrations apply and old rows stay.
func TestUpgradeFromEarlierSchemas(t *testing.T) {
	ctx := context.Background()
	current := SchemaVersion()
	for _, cutoff := range []int{1, 5, 8, current - 1} {
		if cutoff >= current {
			continue
		}
		t.Run("from_v"+itoaTest(cutoff), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "control", "zerostack.db")
			openAtVersion(t, ctx, path, cutoff)
			seed, err := sql.Open("sqlite", dsn(path, false))
			if err != nil {
				t.Fatal(err)
			}
			must := func(q string, args ...any) {
				t.Helper()
				if _, err := seed.ExecContext(ctx, q, args...); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			must(`INSERT INTO admin (id, username, password_hash, password_changed_at, created_at) VALUES (1, 'admin', 'hash', 1, 1)`)
			must(`INSERT INTO settings (key, value, updated_at) VALUES ('keep', 'value', 1)`)
			must(`INSERT INTO audit_log (at, actor, ip, action, target, result, details) VALUES (1, 'admin', '192.0.2.0/24', 'auth.login', '', 'ok', '{}')`)
			if cutoff >= 8 {
				must(`INSERT INTO sites (id, name, state, opens_on, expires_on, current_generation, created_at, updated_at)
					VALUES ('s_old', 'Old Site', 'active', '2026-01-01', '2030-01-01', 1, 1, 1)`)
				must(`INSERT INTO site_domains (domain, site_id, is_primary) VALUES ('old.example.com', 's_old', 1)`)
				must(`INSERT INTO publications (site_id, generation, reason, state, created_at, files, bytes, fingerprint, source)
					VALUES ('s_old', 1, 'create', 'committed', 1, 2, 10, 'fp', 'old.zip')`)
				must(`INSERT INTO site_sources (site_id, repo, branch, updated_at) VALUES ('s_old', 'https://github.com/acme/site.git', 'main', 1)`)
				must(`INSERT INTO backup_runs (trigger, state, started_at) VALUES ('manual', 'done', 1)`)
			}
			seed.Close()

			d, err := Open(ctx, path)
			if err != nil {
				t.Fatalf("upgrade from %d: %v", cutoff, err)
			}
			defer d.Close()
			var applied int
			if err := d.R.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&applied); err != nil || applied != current {
				t.Fatalf("applied %d migrations, want %d (%v)", applied, current, err)
			}
			var username, setting, action string
			if err := d.R.QueryRowContext(ctx, `SELECT username FROM admin WHERE id = 1`).Scan(&username); err != nil || username != "admin" {
				t.Fatalf("admin row lost: %q %v", username, err)
			}
			if err := d.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'keep'`).Scan(&setting); err != nil || setting != "value" {
				t.Fatalf("setting lost: %q %v", setting, err)
			}
			if err := d.R.QueryRowContext(ctx, `SELECT action FROM audit_log WHERE actor = 'admin'`).Scan(&action); err != nil || action != "auth.login" {
				t.Fatalf("audit row lost: %q %v", action, err)
			}
			if cutoff < 10 {
				var group string
				if err := d.R.QueryRowContext(ctx, `SELECT action_group FROM audit_log WHERE actor = 'admin'`).Scan(&group); err != nil || group != "auth" {
					t.Fatalf("audit action_group not backfilled: %q %v", group, err)
				}
			}
			if cutoff >= 8 {
				var name string
				if err := d.R.QueryRowContext(ctx, `SELECT name FROM sites WHERE id = 's_old'`).Scan(&name); err != nil || name != "Old Site" {
					t.Fatalf("site lost: %q %v", name, err)
				}
				var domain string
				if err := d.R.QueryRowContext(ctx, `SELECT domain FROM site_domains WHERE site_id = 's_old'`).Scan(&domain); err != nil || domain != "old.example.com" {
					t.Fatalf("domain lost: %q %v", domain, err)
				}
				var repo string
				if err := d.R.QueryRowContext(ctx, `SELECT repo FROM site_sources WHERE site_id = 's_old'`).Scan(&repo); err != nil || repo == "" {
					t.Fatalf("source lost: %q %v", repo, err)
				}
				var runs int
				if err := d.R.QueryRowContext(ctx, `SELECT count(*) FROM backup_runs`).Scan(&runs); err != nil || runs != 1 {
					t.Fatalf("backup run lost: %d %v", runs, err)
				}
				// New tables from later migrations exist and are writable.
				if _, err := d.W.ExecContext(ctx, `INSERT INTO site_analysis (site_id, analyzed_at, result) VALUES ('s_old', 2, '{}')`); err != nil {
					t.Fatalf("new table not usable: %v", err)
				}
			}
			// Reopening is idempotent after the upgrade.
			d.Close()
			d2, err := Open(ctx, path)
			if err != nil {
				t.Fatalf("reopen after upgrade: %v", err)
			}
			d2.Close()
		})
	}
}

func itoaTest(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}
