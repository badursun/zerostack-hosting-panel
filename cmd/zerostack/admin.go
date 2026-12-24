package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/auth"
	"github.com/badursun/zerostack-hosting-panel/internal/buildinfo"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/control"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/fslock"
	"github.com/badursun/zerostack-hosting-panel/internal/launcher"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
	"github.com/badursun/zerostack-hosting-panel/internal/update"
)

const adminUsage = `Usage:
  zerostack admin create [--username NAME] [--password-stdin]  create the single administrator
  zerostack admin reset-password [--password-stdin]           set a new password, end all sessions
  zerostack admin disable-2fa                                  turn off two-factor sign-in, end all sessions
  zerostack admin gen-key                                      print a new ZEROSTACK_SECRET_KEY
  zerostack admin key-id                                       print the configured key's ID
  zerostack admin rotate-key [--dry-run] < new.key             re-encrypt stored secrets under a new key (stop control first)
  zerostack admin rollback [--restore-database]                return to the release before the last update
  zerostack admin remove-routes [--yes]                       remove ZeroStack's routes from the existing proxy (stop control first)
  zerostack admin import-sites [--dry-run] <folder|zip>        add one site per ZIP, with the export tool's site.json (stop control first)
`

func admin(args []string, stdin *os.File, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, adminUsage)
		return 2
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "gen-key":
		fmt.Fprintln(stdout, secrets.GenerateKey())
		return 0
	case "key-id":
		cfg, err := config.Load(config.ModeControl, os.LookupEnv, "")
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if code, done := useInstalledRelease(cfg, append([]string{"admin"}, args...), stderr); done {
			return code
		}
		key, err := secrets.ParseKey(cfg.SecretKey.Reveal())
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintln(stdout, secrets.KeyID(key))
		return 0
	case "rollback":
		return adminRollback(rest, stdout, stderr)
	case "rotate-key":
		return adminRotateKey(rest, stdin, stdout, stderr)
	case "import-sites":
		return adminImportSites(rest, stdout, stderr)
	case "remove-routes":
		return adminRemoveRoutes(rest, stdin, stdout, stderr)
	case "disable-2fa":
		return adminDisable2FA(rest, stdout, stderr)
	case "create", "reset-password":
	default:
		fmt.Fprint(stderr, adminUsage)
		return 2
	}

	fs := flag.NewFlagSet("admin "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	username := fs.String("username", "admin", "administrator username (create only)")
	fromStdin := fs.Bool("password-stdin", false, "read the password from the first line of stdin")
	configFile := fs.String("config", "", "env file with ZEROSTACK_* settings")
	if err := fs.Parse(rest); err != nil {
		return 2
	}
	cfg, err := config.Load(config.ModeAdmin, os.LookupEnv, *configFile)
	if err != nil {
		fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
		return 1
	}
	if code, done := useInstalledRelease(cfg, append([]string{"admin"}, args...), stderr); done {
		return code
	}
	password, err := readPassword(stdin, stderr, *fromStdin)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ctx := context.Background()
	d, err := db.Open(ctx, control.DBPath(cfg.DataDir))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer d.Close()
	store := auth.NewStore(d.W, d.R, nil, cfg.SessionIdle, cfg.SessionMax)
	log := audit.New(d.W, d.R)
	switch cmd {
	case "create":
		err = store.CreateAdmin(ctx, *username, password)
		if err == nil {
			_ = log.Record(ctx, audit.Entry{Actor: "cli", Action: "auth.setup", Target: *username, Result: audit.OK})
			if err := control.MarkReleaseSeen(ctx, d.W, buildinfo.Version); err != nil {
				fmt.Fprintln(stderr, "cannot store the version as seen:", err)
			}
			fmt.Fprintf(stdout, "administrator %q created\n", *username)
		}
	case "reset-password":
		err = store.SetPassword(ctx, password)
		if err == nil {
			_ = log.Record(ctx, audit.Entry{Actor: "cli", Action: "auth.password_reset", Result: audit.OK})
			fmt.Fprintln(stdout, "password changed; all sessions ended")
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// adminDisable2FA is the way back in when the authenticator app and the recovery codes are lost:
// it turns the second sign-in step off, forgets its secret and recovery codes and ends every
// session. It needs no secret key (the secret is deleted, not read).
func adminDisable2FA(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("admin disable-2fa", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configFile := fs.String("config", "", "env file with ZEROSTACK_* settings")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(config.ModeAdmin, os.LookupEnv, *configFile)
	if err != nil {
		fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
		return 1
	}
	if code, done := useInstalledRelease(cfg, append([]string{"admin", "disable-2fa"}, args...), stderr); done {
		return code
	}
	ctx := context.Background()
	d, err := db.Open(ctx, control.DBPath(cfg.DataDir))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer d.Close()
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer tx.Rollback()
	var at int64
	if err := tx.QueryRowContext(ctx, `SELECT totp_enabled_at FROM admin WHERE id = 1`).Scan(&at); err != nil {
		fmt.Fprintln(stderr, "no administrator:", err)
		return 1
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM secrets WHERE name IN ('auth.totp', 'auth.totp.pending')`); err == nil {
		err = auth.DisableTwoFactorTx(ctx, tx)
		if err == nil {
			_, err = tx.ExecContext(ctx, `DELETE FROM sessions`)
		}
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	} else {
		fmt.Fprintln(stderr, err)
		return 1
	}
	_ = audit.New(d.W, d.R).Record(ctx, audit.Entry{Actor: "cli", Action: "auth.2fa_disable", Result: audit.OK, Details: map[string]any{"was_on": at > 0}})
	if at == 0 {
		fmt.Fprintln(stdout, "two-factor sign-in was already off; all sessions ended")
	} else {
		fmt.Fprintln(stdout, "two-factor sign-in turned off; all sessions ended")
	}
	return 0
}

func readPassword(stdin *os.File, stderr io.Writer, fromStdin bool) (string, error) {
	if fromStdin || !term.IsTerminal(int(stdin.Fd())) {
		line, err := bufio.NewReader(stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	fmt.Fprint(stderr, "Password: ")
	a, err := term.ReadPassword(int(stdin.Fd()))
	fmt.Fprintln(stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(stderr, "Repeat password: ")
	b, err := term.ReadPassword(int(stdin.Fd()))
	fmt.Fprintln(stderr)
	if err != nil {
		return "", err
	}
	if string(a) != string(b) {
		return "", errors.New("passwords do not match")
	}
	return string(a), nil
}

// adminRollback undoes the last installed update without needing the panel: it switches the
// healthy release back (or to the embedded binary when the previous release was the image),
// records the administrator's rollback (so the release is not mistaken for a failed trial and
// can be offered again) and, when the new version advanced the database schema (or explicitly
// asked for), restores the pre-update snapshot. It refuses while control holds the data
// directory.
func adminRollback(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("admin rollback", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configFile := fs.String("config", "", "env file with ZEROSTACK_* settings")
	restoreDB := fs.Bool("restore-database", false, "restore the pre-update database snapshot (changes made since the update are lost)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(config.ModeAdmin, os.LookupEnv, *configFile)
	if err != nil {
		fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
		return 1
	}
	if code, done := useInstalledRelease(cfg, append([]string{"admin", "rollback"}, args...), stderr); done {
		return code
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "zerostack admin rollback: "+format+"\n", a...)
		return 1
	}
	ctx := context.Background()
	dbPath := filepath.Join(cfg.DataDir, "control", launcher.Database)
	now := time.Now()
	if active, last, err := control.CheckControlLease(ctx, dbPath, now); err != nil {
		return fail("read control activity lease: %v", err)
	} else if active {
		wait := int((control.ControlLeaseRemaining(last, now) + time.Second - 1) / time.Second)
		return fail("control is running (activity lease updated %s); if control just stopped, retry within %d seconds; stop control and origin first, then run admin rollback while they are stopped:\n%s",
			last.UTC().Format(time.RFC3339), wait, rollbackSteps)
	}
	// control holds this directory shared for its whole life (before it opens the database).
	// Taking it exclusively proves no control process is using the database; refuse before
	// touching any state or database file otherwise.
	if !fslock.Supported {
		return fail("this platform cannot lock the data directory; stop control and origin and verify they are not running before rolling back")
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
		return fail("control is running; stop control and origin first, then run admin rollback while they are stopped:\n%s", rollbackSteps)
	}
	defer lock.Close()
	st, err := launcher.Load(cfg.DataDir)
	if err != nil {
		return fail("%v", err)
	}
	if st.Trial != nil {
		return fail("release %s is still on trial; restart ZeroStack so the launcher can take it back", st.Trial.Version)
	}
	if st.Healthy == nil {
		return fail("no installed release is healthy; the embedded binary is already running")
	}
	raw, found, err := db.ReadSetting(ctx, dbPath, launcher.RollbackSettingKey)
	if err != nil {
		return fail("cannot read the rollback record: %v", err)
	}
	if !found {
		return fail("no rollback record for installed release %s", st.Healthy.Version)
	}
	rec, err := launcher.ParseRollback(raw)
	if err != nil {
		return fail("%v", err)
	}
	if rec.ToVersion != st.Healthy.Version {
		return fail("no rollback record for installed release %s", st.Healthy.Version)
	}
	schema, schemaErr := db.SchemaVersionOf(ctx, dbPath)
	needRestore := schemaErr != nil || schema > rec.FromSchemaVersion
	if needRestore && !*restoreDB {
		if schemaErr != nil {
			return fail("cannot read the database schema (%v); pass --restore-database to restore snapshot %s", schemaErr, rec.Snapshot)
		}
		return fail("the database schema advanced from %d to %d; pass --restore-database to restore %s (changes made since the update are lost)",
			rec.FromSchemaVersion, schema, rec.Snapshot)
	}
	doRestore := *restoreDB
	if doRestore {
		if rec.Snapshot == "" {
			return fail("the rollback record has no database snapshot")
		}
		if err := launcher.RestoreDatabase(cfg.DataDir, rec.Snapshot); err != nil {
			return fail("restore database: %v", err)
		}
		if err := db.RecordUpdateRollback(ctx, dbPath, rec.ToVersion, rec.FromVersion, true); err != nil {
			return fail("record rollback outcome: %v", err)
		}
		if err := db.DeleteSetting(ctx, dbPath, control.ControlLeaseKey); err != nil {
			return fail("clear control activity lease: %v", err)
		}
	}
	next := st
	next.Trial = nil
	// An administrator's rollback is not a failed install: the rolled-back release is not
	// blocked, so the panel can offer the same signed release again. Versions blocked by a
	// real failed trial are kept untouched.
	blocked := next.Blocked[:0]
	for _, v := range next.Blocked {
		if v != st.Healthy.Version {
			blocked = append(blocked, v)
		}
	}
	next.Blocked = blocked
	next.Healthy = nil
	if rec.FromInstalled != nil {
		asset := update.Asset{SHA256: rec.FromInstalled.SHA256, Size: rec.FromInstalled.Size}
		if err := update.Check(update.BinaryPath(launcher.Releases(cfg.DataDir), rec.FromInstalled.Version), asset); err == nil {
			inst := *rec.FromInstalled
			next.Healthy = &inst
		}
	}
	if err := next.Save(cfg.DataDir); err != nil {
		return fail("save release state: %v", err)
	}
	if !doRestore {
		// Without a snapshot restore the database is kept, so the record of this update must
		// be removed by hand (a restored snapshot already holds the state from before it).
		if err := db.DeleteSetting(ctx, dbPath, launcher.RollbackSettingKey); err != nil {
			return fail("remove rollback record: %v", err)
		}
		if err := db.RecordUpdateRollback(ctx, dbPath, rec.ToVersion, rec.FromVersion, false); err != nil {
			return fail("record rollback outcome: %v", err)
		}
		if err := db.DeleteSetting(ctx, dbPath, control.ControlLeaseKey); err != nil {
			return fail("clear control activity lease: %v", err)
		}
	}
	fmt.Fprintf(stdout, "rolled back from %s", st.Healthy.Version)
	if next.Healthy != nil {
		fmt.Fprintf(stdout, " to %s", next.Healthy.Version)
	} else {
		fmt.Fprintf(stdout, " to the embedded binary (previously %s)", rec.FromVersion)
	}
	fmt.Fprintln(stdout)
	if doRestore {
		fmt.Fprintf(stdout, "database restored from %s\n", rec.Snapshot)
		fmt.Fprintln(stdout, "password reverted to the one in the restored database; all sessions ended")
	} else {
		fmt.Fprintln(stdout, "database kept (schema compatible)")
	}
	fmt.Fprintln(stdout, "use this order (control and origin stopped for the rollback):")
	fmt.Fprintln(stdout, rollbackSteps)
	return 0
}

// rollbackSteps is the exact order shown in deploy/OPERATIONS.md and by the rollback command.
const rollbackSteps = "  docker compose stop control origin\n" +
	"  docker compose run --rm --no-deps control admin rollback\n" +
	"  docker compose up -d"

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
