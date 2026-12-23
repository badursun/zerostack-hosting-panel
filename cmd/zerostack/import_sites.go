package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/control"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/fslock"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

const importSitesSteps = "  docker compose stop control origin\n" +
	"  docker compose run --rm --no-deps -v \"$PWD/exports:/exports:ro\" control admin import-sites /exports\n" +
	"  docker compose up -d"

// siteManifestFormat is the sidecar the site export tool writes next to each ZIP.
const siteManifestFormat = "zerostack-site-1"

// maxImportRedirects is the panel's limit of redirect rules per site.
const maxImportRedirects = 1000

type importManifest struct {
	Format    string             `json:"format"`
	Name      string             `json:"name"`
	Domain    string             `json:"domain"`
	Redirects []content.Redirect `json:"redirects"`
}

// importItem is one site to import: a ZIP and what is known about it.
type importItem struct {
	zip, name, domain string
	redirects         []content.Redirect
}

// adminImportSites creates one site per ZIP of a folder (or of a ZIP of ZIPs), each through the
// same publishing as a new site in the panel. Name, domain and redirects come from the export's
// BASE.site.json when there is one, else name and domain from the file name (example.com.zip).
// A site whose domain is taken is skipped, so the command can be run again. Control must be
// stopped; it checks the domains and makes the routes when it starts again.
func adminImportSites(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("admin import-sites", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configFile := fs.String("config", "", "env file with ZEROSTACK_* settings")
	dryRun := fs.Bool("dry-run", false, "list what would be imported; change nothing")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintf(stderr, "usage: zerostack admin import-sites [--dry-run] <folder|zip of zips>\n%s\n", importSitesSteps)
		return 2
	}
	cfg, err := config.Load(config.ModeAdmin, os.LookupEnv, *configFile)
	if err != nil {
		fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
		return 1
	}
	if code, done := useInstalledRelease(cfg, append([]string{"admin", "import-sites"}, args...), stderr); done {
		return code
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "zerostack admin import-sites: "+format+"\n", a...)
		return 1
	}
	ctx := context.Background()
	unlock, err := stoppedControl(ctx, cfg)
	if err != nil {
		return fail("%v; stop control and origin first:\n%s", err, importSitesSteps)
	}
	defer unlock()

	work, err := os.MkdirTemp(filepath.Join(cfg.DataDir, "control", "tmp"), "import-")
	if err != nil {
		return fail("%v", err)
	}
	defer os.RemoveAll(work)
	items, err := importItems(fs.Arg(0), work)
	if err != nil {
		return fail("%v", err)
	}
	if len(items) == 0 {
		return fail("no ZIP files in %s", fs.Arg(0))
	}

	d, err := db.Open(ctx, control.DBPath(cfg.DataDir))
	if err != nil {
		return fail("open control database: %v", err)
	}
	defer d.Close()
	pub, err := publish.New(d, cfg.DataDir, cfg.PanelHost, cfg.Location, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		return fail("%v", err)
	}
	return importSites(ctx, pub, cfg, items, *dryRun, stdout)
}

func importSites(ctx context.Context, pub *publish.Publisher, cfg *config.Config, items []importItem, dryRun bool, stdout io.Writer) int {
	expires := time.Now().In(cfg.Location).AddDate(1, 0, 0).Format(time.DateOnly)
	imported, skipped, failed := 0, 0, 0
	for _, it := range items {
		label := filepath.Base(it.zip)
		if it.domain == "" {
			failed++
			fmt.Fprintf(stdout, "FAILED    %s: no domain (name the file example.com.zip or export it with its site.json)\n", label)
			continue
		}
		domain, err := pub.FreeDomain(ctx, it.domain)
		if err != nil {
			var pe *publish.Error
			if errors.As(err, &pe) && pe.Code == "domain.taken" {
				skipped++
				fmt.Fprintf(stdout, "skipped   %s: %s is already a site here\n", label, it.domain)
				continue
			}
			failed++
			fmt.Fprintf(stdout, "FAILED    %s: domain %s: %v\n", label, it.domain, err)
			continue
		}
		rules := it.redirects
		note := ""
		if len(rules) > maxImportRedirects {
			note = fmt.Sprintf(" (first %d of %d redirects)", maxImportRedirects, len(rules))
			rules = rules[:maxImportRedirects]
		}
		if dryRun {
			fmt.Fprintf(stdout, "would add %s: %q on %s, %d redirects%s\n", label, it.name, domain, len(rules), note)
			continue
		}
		site, rep, err := pub.Create(ctx, publish.CreateInput{Name: it.name, Domain: domain, ExpiresOn: expires, ZipPath: it.zip, Source: label})
		if err != nil {
			failed++
			fmt.Fprintf(stdout, "FAILED    %s: %v\n", label, err)
			continue
		}
		if len(rules) > 0 {
			if err := pub.SetRedirects(ctx, site.ID, rules, cfg.AllowExternalRedirects); err != nil {
				fmt.Fprintf(stdout, "added     %s: %q on %s, %d files; redirects NOT set: %v\n", label, it.name, domain, rep.Files, err)
				imported++
				continue
			}
		}
		imported++
		fmt.Fprintf(stdout, "added     %s: %q on %s, %d files, %d redirects%s\n", label, it.name, domain, rep.Files, len(rules), note)
	}
	if dryRun {
		fmt.Fprintln(stdout, "Dry run: nothing was changed.")
		return 0
	}
	fmt.Fprintf(stdout, "%d added, %d skipped, %d failed. Start control and origin now; the new sites expire on %s (change it in the panel).\n",
		imported, skipped, failed, expires)
	if failed > 0 {
		return 1
	}
	return 0
}

// importItems lists the ZIPs to import: the *.zip files of a folder, or the ZIPs inside a ZIP
// (unpacked into work). Sidecar BASE.site.json files are read beside them.
func importItems(src, work string) ([]importItem, error) {
	info, err := os.Stat(src)
	if err != nil {
		return nil, err
	}
	dir := src
	if !info.IsDir() {
		if dir, err = unpackZipOfZips(src, work); err != nil {
			return nil, err
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var items []importItem
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".zip") {
			continue
		}
		base := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		it := importItem{zip: filepath.Join(dir, e.Name()), name: base}
		if looksLikeDomain(base) {
			it.domain = strings.TrimPrefix(strings.ToLower(base), "www.")
			it.name = it.domain
		}
		if b, err := os.ReadFile(filepath.Join(dir, base+".site.json")); err == nil {
			var m importManifest
			if err := json.Unmarshal(b, &m); err != nil || m.Format != siteManifestFormat {
				return nil, fmt.Errorf("%s.site.json is not a site manifest of the export tool", base)
			}
			if m.Name != "" {
				it.name = m.Name
			}
			if m.Domain != "" {
				it.domain = m.Domain
			}
			it.redirects = m.Redirects
		}
		items = append(items, it)
	}
	slices.SortFunc(items, func(a, b importItem) int { return strings.Compare(a.zip, b.zip) })
	return items, nil
}

func looksLikeDomain(s string) bool {
	return strings.Contains(s, ".") && !strings.ContainsAny(s, " /\\") && !strings.HasPrefix(s, ".") && !strings.HasSuffix(s, ".")
}

// unpackZipOfZips writes the ZIPs and site.json files at the top of a ZIP into a folder.
func unpackZipOfZips(path, work string) (string, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	defer zr.Close()
	dir := filepath.Join(work, "unpacked")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	for _, f := range zr.File {
		name := f.Name
		if strings.ContainsAny(name, "/\\") || f.FileInfo().IsDir() {
			continue // only the top level; nothing outside the folder
		}
		lower := strings.ToLower(name)
		if !strings.HasSuffix(lower, ".zip") && !strings.HasSuffix(lower, ".site.json") {
			continue
		}
		if err := copyZipEntry(f, filepath.Join(dir, name)); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func copyZipEntry(f *zip.File, dst string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, rc); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// stoppedControl makes sure control does not run and holds the data directory lock until the
// returned function is called.
func stoppedControl(ctx context.Context, cfg *config.Config) (func(), error) {
	dbPath := control.DBPath(cfg.DataDir)
	if _, err := os.Stat(dbPath); err != nil {
		return nil, fmt.Errorf("no control database at %s: %w", dbPath, err)
	}
	if active, last, err := control.CheckControlLease(ctx, dbPath, time.Now()); err != nil {
		return nil, fmt.Errorf("read control activity lease: %w", err)
	} else if active {
		return nil, fmt.Errorf("control is running (activity lease updated %s)", last.UTC().Format(time.RFC3339))
	}
	if !fslock.Supported {
		return nil, errors.New("this platform cannot lock the data directory")
	}
	lockDir := filepath.Join(cfg.DataDir, "control", "tmp")
	if err := os.MkdirAll(lockDir, 0o700); err != nil {
		return nil, err
	}
	lock, ok, err := fslock.TryExclusivePath(lockDir)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("control is running")
	}
	return func() { lock.Close() }, nil
}
