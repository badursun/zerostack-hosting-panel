package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/update"
)

// The oldest version that may update to the next release directly. Raise it only when a release can
// no longer read what an older one left behind.
//
//go:embed min_updatable_from.txt
var minUpdatableFrom string

const (
	binaryPrefix = "zerostack_"
	clientPrefix = "zerostack-mcp_"
)

func describeCommand(args []string) error {
	fs := flag.NewFlagSet("describe", flag.ContinueOnError)
	version := fs.String("version", "", "version, vX.Y.Z or vX.Y.Z-rc.N")
	url := fs.String("url", "", "https address the files will be downloaded from")
	dir := fs.String("dir", "", "directory with the binaries, named zerostack_<os>_<arch>")
	changelog := fs.String("changelog", "CHANGELOG.md", "changelog")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *version == "" || *url == "" || *dir == "" {
		return errors.New("describe needs -version, -url and -dir")
	}
	text, err := os.ReadFile(*changelog)
	if err != nil {
		return err
	}
	return describe(*version, *url, *dir, string(text), time.Now().UTC().Truncate(time.Second))
}

func describe(version, url, dir, changelog string, now time.Time) error {
	notes, err := changes(changelog, version)
	if err != nil {
		return err
	}
	r := update.Release{Format: update.Format, Version: version, MinUpdatableFrom: strings.TrimSpace(minUpdatableFrom),
		SchemaVersion: db.SchemaVersion(), PublishedAt: now, Changelog: notes, Assets: map[string]update.Asset{}}
	if semver.Compare(r.MinUpdatableFrom, version) > 0 {
		r.MinUpdatableFrom = version // before the first release, for trying this out
	}
	files, err := filepath.Glob(filepath.Join(dir, binaryPrefix+"*"))
	if err != nil {
		return err
	}
	var sums strings.Builder
	for _, file := range files {
		name := filepath.Base(file)
		osName, arch, ok := strings.Cut(strings.TrimPrefix(name, binaryPrefix), "_")
		if !ok {
			return fmt.Errorf("%s: want zerostack_<os>_<arch>", name)
		}
		sum, size, err := hashFile(file)
		if err != nil {
			return err
		}
		r.Assets[osName+"/"+arch] = update.Asset{URL: strings.TrimRight(url, "/") + "/" + name, SHA256: sum, Size: size}
		fmt.Fprintf(&sums, "%s  %s\n", sum, name)
	}
	// The MCP bridge for the machines MCP clients run on: zerostack-mcp_<os>_<arch>[.exe].
	clients, err := filepath.Glob(filepath.Join(dir, clientPrefix+"*"))
	if err != nil {
		return err
	}
	for _, file := range clients {
		name := filepath.Base(file)
		osName, arch, ok := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(name, clientPrefix), ".exe"), "_")
		if !ok {
			return fmt.Errorf("%s: want %s<os>_<arch>", name, clientPrefix)
		}
		sum, size, err := hashFile(file)
		if err != nil {
			return err
		}
		if r.Clients == nil {
			r.Clients = map[string]update.Asset{}
		}
		r.Clients[osName+"/"+arch] = update.Asset{URL: strings.TrimRight(url, "/") + "/" + name, SHA256: sum, Size: size}
		fmt.Fprintf(&sums, "%s  %s\n", sum, name)
	}
	// Installer files and the example site archive shipped beside the binaries are covered by
	// the same SHA256SUMS, so the installer can verify every file it downloads from the release.
	for _, name := range []string{"compose-standalone.yml", "compose-caddy.yml", "compose-traefik.yml", "Caddyfile", "test-site.zip"} {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		sum, _, err := hashFile(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(&sums, "%s  %s\n", sum, name)
	}
	if err := r.Validate(); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	for name, body := range map[string][]byte{"release.json": raw, "SHA256SUMS": []byte(sums.String()), "NOTES.md": []byte(notes + "\n")} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

// A changelog section is one `## [...]` section of CHANGELOG.md, with its heading kept
// verbatim so the panel can show the versions it keeps.
type changelogSection struct {
	label   string
	heading string
	lines   []string
	body    string
}

func parseChangelog(changelog string) []changelogSection {
	var sections []changelogSection
	for _, raw := range strings.Split(strings.ReplaceAll(changelog, "\r\n", "\n"), "\n") {
		if rest, ok := strings.CutPrefix(raw, "## ["); ok {
			if name, _, closed := strings.Cut(rest, "]"); closed {
				sections = append(sections, changelogSection{label: strings.TrimSpace(name), heading: raw})
				continue
			}
		}
		if len(sections) > 0 {
			sections[len(sections)-1].lines = append(sections[len(sections)-1].lines, raw)
		}
	}
	for i := range sections {
		sections[i].body = strings.TrimSpace(strings.Join(sections[i].lines, "\n"))
	}
	return sections
}

func sectionVersion(label string) string {
	v := strings.TrimSpace(label)
	if update.ValidVersion(v) {
		return v
	}
	if update.ValidVersion("v" + v) {
		return "v" + v
	}
	return ""
}

// changes is the section of a version plus the sections after minUpdatableFrom that the
// update panel may need when skipping releases. Release candidates describe what is not
// released yet.
func changes(changelog, version string) (string, error) {
	return changesSince(changelog, version, minUpdatableFrom)
}

func changesSince(changelog, version, minimum string) (string, error) {
	title := strings.TrimPrefix(version, "v")
	if !update.ValidVersion(version) {
		return "", fmt.Errorf("invalid version %q", version)
	}
	sections := parseChangelog(changelog)
	target := -1
	targetHeading := ""
	for i, sec := range sections {
		if sectionVersion(sec.label) == version {
			target = i
			targetHeading = sec.heading
			break
		}
	}
	if target == -1 && semver.Prerelease(version) != "" {
		for i, sec := range sections {
			if sec.label == "Unreleased" {
				target = i
				targetHeading = "## [" + title + "]"
				break
			}
		}
	}
	if target == -1 || sections[target].body == "" {
		return "", fmt.Errorf("the changelog has no section [%s] with contents", title)
	}
	floor := sectionVersion(strings.TrimSpace(minimum))
	keep := map[int]string{target: targetHeading}
	for i, sec := range sections {
		if i == target || sec.label == "Unreleased" {
			continue
		}
		secVersion := sectionVersion(sec.label)
		if secVersion == "" {
			continue
		}
		if floor == "" || (semver.Compare(secVersion, floor) > 0 && semver.Compare(secVersion, version) <= 0) {
			keep[i] = sec.heading
		}
	}
	var out []string
	for i, sec := range sections {
		heading, ok := keep[i]
		if !ok || sec.body == "" {
			continue
		}
		out = append(out, heading+"\n\n"+sec.body)
	}
	return strings.Join(out, "\n\n"), nil
}
