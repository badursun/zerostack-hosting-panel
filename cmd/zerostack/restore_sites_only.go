package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"

	"github.com/badursun/zerostack-hosting-panel/internal/backup"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/control"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// restoreSitesOnly brings the sites of a restore point into this installation without the
// key the backup was made with: the site archives are not encrypted, only the database is.
func restoreSitesOnly(ctx context.Context, cfg *config.Config, m *backup.Manager, snapshot string, dryRun, trust bool, log *slog.Logger, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintf(stderr, "zerostack restore: %v\n", err)
		return 1
	}
	dbPath := control.DBPath(cfg.DataDir)
	d, err := db.Open(ctx, dbPath)
	if err != nil {
		return fail(err)
	}
	defer d.Close()
	pub, err := publish.New(d, cfg.DataDir, cfg.PanelHost, cfg.Location, log)
	if err != nil {
		return fail(err)
	}
	m.DB, m.Pub, m.AllowExternal = d, pub, cfg.AllowExternalRedirects
	plan, err := m.RestoreSitesOnly(ctx, snapshot, pub, true)
	if err != nil {
		return fail(err)
	}
	if !plan.Verified {
		fmt.Fprintf(stdout, "Restore point %s was not made with this installation's key, so it cannot be verified: its site\n"+
			"list and checksums are taken as the storage holds them. Use it only if the storage is your own.\n", plan.Snapshot)
	}
	if dryRun {
		fmt.Fprintf(stdout, "Restore point %s holds %d sites:\n", plan.Snapshot, len(plan.Sites))
		for _, s := range plan.Sites {
			fmt.Fprintf(stdout, "  %s (%s)\n", s.Name, s.Site)
		}
		fmt.Fprintln(stdout, "Dry run: nothing was changed.")
		printSitesOnlyLeftBehind(stdout)
		return 0
	}
	if !plan.Verified && !trust {
		return fail(fmt.Errorf("restore point %s cannot be verified with this key; check it with --dry-run, then add --trust-storage if the storage is your own", plan.Snapshot))
	}
	res, err := m.RestoreSitesOnly(ctx, plan.Snapshot, pub, false)
	if err != nil {
		return fail(err)
	}
	failed := 0
	for _, s := range res.Sites {
		if s.Err != nil {
			failed++
			fmt.Fprintf(stdout, "FAILED    %s (%s): %v\n", s.Name, s.Site, s.Err)
		} else {
			fmt.Fprintf(stdout, "restored  %s (%s): %d files\n", s.Name, s.Site, s.Files)
		}
	}
	fmt.Fprintf(stdout, "Restore point %s: %d of %d sites restored.\n", res.Snapshot, len(res.Sites)-failed, len(res.Sites))
	printSitesOnlyLeftBehind(stdout)
	if failed > 0 {
		fmt.Fprintln(stdout, "Run the same command again to retry the failed sites; restored ones are published again unchanged.")
		return 1
	}
	if err := db.DeleteSetting(ctx, dbPath, control.ControlLeaseKey); err != nil {
		return fail(fmt.Errorf("clear control activity lease: %w", err))
	}
	fmt.Fprintln(stdout, "Start control and origin now.")
	return 0
}

func printSitesOnlyLeftBehind(w io.Writer) {
	fmt.Fprint(w, `Not brought back (they are in the encrypted database of the backup): settings, mail, Cloudflare and
backup storage connections, Git accounts and deploy keys, Turnstile keys, form messages and the audit log.
Set them up again in the panel.
`)
}
