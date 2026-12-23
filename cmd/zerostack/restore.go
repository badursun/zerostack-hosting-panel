package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/backup"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/control"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/fslock"
	"github.com/badursun/zerostack-hosting-panel/internal/logging"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

const restoreUsage = `Usage:
  zerostack restore --snapshot latest|ID [--partial] [--config FILE]

Rebuilds an empty data directory from a backup: administrator, settings and every site. It needs
the same ZEROSTACK_SECRET_KEY and ZEROSTACK_S3_* values as the lost installation. Run it before
starting control; stop both processes first.
  zerostack restore --list     list the restore points
  zerostack restore --sites-only [--snapshot latest|ID] [--dry-run] [--trust-storage]
      bring back only the sites (files, names, domains, dates, redirects) into this installation;
      needs no old key. Settings, connections, stored passwords and keys, form messages and the
      audit log stay behind. Without the old key the restore point cannot be verified: check it
      with --dry-run, then confirm with --trust-storage that the storage is your own.
`

// restore is the disaster recovery command.
func restore(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, restoreUsage) }
	snapshot := fs.String("snapshot", "", "restore point ID, or latest")
	partial := fs.Bool("partial", false, "finish even if some sites cannot be restored")
	list := fs.Bool("list", false, "list the restore points")
	sitesOnly := fs.Bool("sites-only", false, "bring back only the sites; no old key needed")
	dryRun := fs.Bool("dry-run", false, "with --sites-only: show what would be restored, change nothing")
	trust := fs.Bool("trust-storage", false, "with --sites-only: restore from a restore point this key cannot verify")
	configFile := fs.String("config", "", "env file with ZEROSTACK_* settings")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *sitesOnly && *snapshot == "" {
		*snapshot = "latest"
	}
	if (*dryRun || *trust) && !*sitesOnly {
		fs.Usage()
		return 2
	}
	if *snapshot == "" && !*list || fs.NArg() > 0 {
		fs.Usage()
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintf(stderr, "zerostack restore: %v\n", err)
		return 1
	}
	cfg, err := config.Load(config.ModeControl, os.LookupEnv, *configFile)
	if err != nil {
		return fail(err)
	}
	if code, done := useInstalledRelease(cfg, append([]string{"restore"}, args...), stderr); done {
		return code
	}
	now := time.Now()
	if active, last, err := control.CheckControlLease(context.Background(), control.DBPath(cfg.DataDir), now); err != nil {
		return fail(fmt.Errorf("read control activity lease: %w", err))
	} else if active {
		wait := int((control.ControlLeaseRemaining(last, now) + time.Second - 1) / time.Second)
		return fail(fmt.Errorf("control is running (activity lease updated %s); if control just stopped, retry within %d seconds; stop control and origin first",
			last.UTC().Format(time.RFC3339), wait))
	}
	if !fslock.Supported {
		return fail(fmt.Errorf("this platform cannot lock the data directory; stop control and origin and verify they are not running"))
	}
	tmpDir := filepath.Join(cfg.DataDir, "control", "tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return fail(err)
	}
	// Hold the temp directory exclusively while this restore runs: a control starting meanwhile
	// waits until the restore is finished, and a running control makes this fail closed.
	tempLock, ok, err := fslock.TryExclusivePath(tmpDir)
	if err != nil {
		return fail(fmt.Errorf("lock temporary directory: %w", err))
	}
	if !ok {
		return fail(fmt.Errorf("control or another restore command is running; stop control and origin first"))
	}
	defer tempLock.Close()
	if !cfg.Backups() {
		return fail(fmt.Errorf("ZEROSTACK_S3_ENDPOINT is not set (storage connected in the panel was stored in the lost database; set the same values here)"))
	}
	key, err := secrets.ParseKey(cfg.SecretKey.Reveal())
	if err != nil {
		return fail(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := logging.New(stderr, "text", cfg.LogLevel)
	m := backup.New(control.BackupStore(cfg), cfg.S3Prefix, nil, nil, tmpDir, key, log)
	if *list {
		ids, err := m.SnapshotIDs(ctx)
		if err != nil {
			return fail(err)
		}
		for _, id := range ids {
			fmt.Fprintln(stdout, id)
		}
		return 0
	}
	if *sitesOnly {
		return restoreSitesOnly(ctx, cfg, m, *snapshot, *dryRun, *trust, log, stdout, stderr)
	}
	rec, err := m.Recover(ctx, *snapshot, control.DBPath(cfg.DataDir), *partial, log, func(d *db.DB) (*publish.Publisher, error) {
		return publish.New(d, cfg.DataDir, cfg.PanelHost, cfg.Location, log)
	})
	incomplete := errors.Is(err, backup.ErrIncomplete)
	if errors.Is(err, backup.ErrForeign) {
		return fail(fmt.Errorf("the restore points in this storage were made with another ZEROSTACK_SECRET_KEY; put the old installation's key in .env (backup.wrong_key)"))
	}
	if err != nil && !incomplete {
		return fail(err)
	}
	failed := 0
	for _, s := range rec.Sites {
		if s.Err != nil {
			failed++
			fmt.Fprintf(stdout, "FAILED    %s (%s): %v\n", s.Name, s.Site, s.Err)
		} else {
			fmt.Fprintf(stdout, "restored  %s (%s): %d files\n", s.Name, s.Site, s.Files)
		}
	}
	for _, name := range rec.Dropped {
		fmt.Fprintf(stdout, "skipped   %s: created after its files could be backed up\n", name)
	}
	for _, name := range rec.Deleted {
		fmt.Fprintf(stdout, "skipped   %s: it was deleted while the backup was made\n", name)
	}
	if incomplete {
		fmt.Fprintf(stdout, "Restore point %s: %d of %d sites restored. Nothing was finished: run the same command again, choose another\n"+
			"restore point (--list), or add --partial to start without the failed sites and restore them in the panel later.\n", rec.Snapshot, len(rec.Sites)-failed, len(rec.Sites))
		return 1
	}
	if err := db.DeleteSetting(ctx, control.DBPath(cfg.DataDir), control.ControlLeaseKey); err != nil {
		return fail(fmt.Errorf("clear control activity lease: %w", err))
	}
	fmt.Fprintf(stdout, "Restore point %s: %d of %d sites restored. Start control and origin now.\n", rec.Snapshot, len(rec.Sites)-failed, len(rec.Sites))
	return 0
}
