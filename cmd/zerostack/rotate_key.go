package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/control"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/forms"
	"github.com/badursun/zerostack-hosting-panel/internal/fslock"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

const rotateKeySteps = "  zerostack admin gen-key > new.key            # keep this file safe until the end\n" +
	"  docker compose stop control origin\n" +
	"  docker compose run --rm --no-deps -T control admin rotate-key < new.key\n" +
	"  # put the new key into .env as ZEROSTACK_SECRET_KEY, then\n" +
	"  docker compose up -d"

// rotateKeyHook lets tests stop the rotation between the forms and the control database.
var rotateKeyHook func(stage string) error

// adminRotateKey re-encrypts everything stored under ZEROSTACK_SECRET_KEY with a new key read
// from the first line of stdin. Control must be stopped. The forms database and the control
// database each change in one transaction; a row already under the new key is skipped, so a
// run that stopped half-way is completed by running the same command again.
func adminRotateKey(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("admin rotate-key", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configFile := fs.String("config", "", "env file with ZEROSTACK_* settings")
	dryRun := fs.Bool("dry-run", false, "check that everything opens under the current key and count it; change nothing")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(config.ModeAdmin, os.LookupEnv, *configFile)
	if err != nil {
		fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
		return 1
	}
	if code, done := useInstalledRelease(cfg, append([]string{"admin", "rotate-key"}, args...), stderr); done {
		return code
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "zerostack admin rotate-key: "+format+"\n", a...)
		return 1
	}
	oldKey, err := secrets.ParseKey(cfg.SecretKey.Reveal())
	if err != nil {
		return fail("current key: %v", err)
	}
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fail("read the new key from stdin: %v", err)
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return fail("give the new key on stdin (make one with `zerostack admin gen-key`):\n%s", rotateKeySteps)
	}
	newKey, err := secrets.ParseKey(line)
	if err != nil {
		return fail("new key: %v", err)
	}
	oldID, newID := secrets.KeyID(oldKey), secrets.KeyID(newKey)
	if oldID == newID {
		return fail("the new key is the configured key (%s); make a new one with `zerostack admin gen-key`", oldID)
	}

	ctx := context.Background()
	dbPath := control.DBPath(cfg.DataDir)
	if _, err := os.Stat(dbPath); err != nil {
		return fail("no control database at %s: %v", dbPath, err)
	}
	now := time.Now()
	if active, last, err := control.CheckControlLease(ctx, dbPath, now); err != nil {
		return fail("read control activity lease: %v", err)
	} else if active {
		wait := int((control.ControlLeaseRemaining(last, now) + time.Second - 1) / time.Second)
		return fail("control is running (activity lease updated %s); if control just stopped, retry within %d seconds; stop control and origin first:\n%s",
			last.UTC().Format(time.RFC3339), wait, rotateKeySteps)
	}
	if !fslock.Supported {
		return fail("this platform cannot lock the data directory; stop control and origin and verify they are not running")
	}
	lockDir := filepath.Join(cfg.DataDir, "control", "tmp")
	if err := os.MkdirAll(lockDir, 0o700); err != nil {
		return fail("prepare data directory lock: %v", err)
	}
	lock, ok, err := fslock.TryExclusivePath(lockDir)
	if err != nil {
		return fail("lock data directory: %v", err)
	}
	if !ok {
		return fail("control is running; stop control and origin first:\n%s", rotateKeySteps)
	}
	defer lock.Close()

	fmt.Fprintf(stdout, "current key: %s\nnew key:     %s\n", oldID, newID)
	if *dryRun {
		fmt.Fprintln(stdout, "dry run: nothing is changed")
	}

	var formsRes forms.RotateResult
	if fp := control.FormsDBPath(cfg.DataDir); fileExists(fp) {
		store, err := forms.Open(ctx, fp)
		if err != nil {
			return fail("open forms database: %v", err)
		}
		formsRes, err = forms.RotateKey(ctx, store, oldKey, newKey, *dryRun)
		store.Close()
		if err != nil {
			return fail("form messages: %v (nothing in the forms database was changed)", err)
		}
	}
	if rotateKeyHook != nil {
		if err := rotateKeyHook("forms-done"); err != nil {
			return fail("%v", err)
		}
	}

	d, err := db.Open(ctx, dbPath)
	if err != nil {
		return fail("open control database: %v", err)
	}
	defer d.Close()
	var secretsRes secrets.RotateResult
	errDryRun := errors.New("dry run")
	err = d.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		secretsRes, err = secrets.RotateTx(ctx, tx, oldKey, newKey, *dryRun)
		if err != nil {
			return err
		}
		if rotateKeyHook != nil {
			if err := rotateKeyHook("secrets-done"); err != nil {
				return err
			}
		}
		if *dryRun {
			return errDryRun
		}
		// Session CSRF tokens are derived from the key: every session ends.
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions`); err != nil {
			return err
		}
		// The new key has not been copied to a safe place yet.
		_, err = tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, control.KeyBackupSettingKey)
		return err
	})
	if err != nil && !errors.Is(err, errDryRun) {
		msg := "control database: %v (nothing in the control database was changed"
		if !*dryRun && formsRes.Messages > 0 {
			msg += "; form messages are already under the new key, so run the same command again with the same new key"
		}
		return fail(msg+")", err)
	}
	fmt.Fprintf(stdout, "secrets: %d re-encrypted, %d already under the new key\n", secretsRes.Secrets, secretsRes.Already)
	fmt.Fprintf(stdout, "form messages: %d re-encrypted, %d already under the new key\n", formsRes.Messages, formsRes.Already)
	if *dryRun {
		fmt.Fprintln(stdout, "dry run finished: everything opens under the current key; run again without --dry-run to change it")
		return 0
	}
	_ = audit.New(d.W, d.R).Record(ctx, audit.Entry{Actor: "cli", Action: "secrets.rotate_key", Result: audit.OK, Details: map[string]any{
		"from": oldID, "to": newID, "secrets": secretsRes.Secrets, "form_messages": formsRes.Messages,
	}})
	fmt.Fprint(stdout, `
Done. Every stored secret is now under the new key; all sessions ended.
Next:
  1. Put the new key into the installation's environment file as ZEROSTACK_SECRET_KEY
     (replacing the old one) and start ZeroStack again. Until then it cannot read its secrets.
  2. Copy the new key to a safe place, away from this server, and confirm it in the panel.
  3. Take a backup now (Settings > Backups > Back up now).
Restore points taken before this change open only with the old key: the panel shows them as
taken with a different key. Keep the old key as long as you may need them; on a new server they
can be recovered fully with the old key (rotate again afterwards).
`)
	return 0
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
