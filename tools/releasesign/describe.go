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

const binaryPrefix = "zerostack_"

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
	// Installer files shipped beside the binaries are covered by the same SHA256SUMS, so the
	// installer can verify every file it downloads from the release.
	for _, name := range []string{"compose-standalone.yml", "compose-caddy.yml", "compose-traefik.yml", "Caddyfile"} {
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

// changes is the section of a version. Release candidates describe what is not released yet.
func changes(changelog, version string) (string, error) {
	title := strings.TrimPrefix(version, "v")
	if semver.Prerelease(version) != "" {
		title = "Unreleased"
	}
	var out []string
	found := false
	for line := range strings.Lines(changelog) {
		if rest, ok := strings.CutPrefix(line, "## ["); ok {
			if found {
				break
			}
			name, _, _ := strings.Cut(rest, "]")
			found = name == title
			continue
		}
		if found {
			out = append(out, strings.TrimRight(line, "\r\n"))
		}
	}
	text := strings.TrimSpace(strings.Join(out, "\n"))
	if text == "" {
		return "", fmt.Errorf("the changelog has no section [%s] with contents", title)
	}
	return text, nil
}
