package control

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// tempOrphanAge protects temporary entries another process may still be using (an admin
// restore sharing the volume, or an update self-check). Older leftovers are safe to remove.
const tempOrphanAge = time.Hour

// tempOrphanPatterns are the exact temporary names this program creates in control/tmp.
var tempOrphanPatterns = []*regexp.Regexp{
	regexp.MustCompile(`^upload-.*\.zip$`),
	regexp.MustCompile(`^file-.*$`),
	regexp.MustCompile(`^url-.*\.zip$`),
	regexp.MustCompile(`^git-.*$`),
	regexp.MustCompile(`^backup-.*$`),
	regexp.MustCompile(`^restore-.*$`),
	regexp.MustCompile(`^recover-.*$`),
	regexp.MustCompile(`^manifest-.*$`),
	regexp.MustCompile(`^audit-download-.*$`),
	regexp.MustCompile(`^audit-archive-.*$`),
	regexp.MustCompile(`^minify-.*$`),
	regexp.MustCompile(`^images-.*$`),
}

func isTempOrphanName(name string) bool {
	for _, re := range tempOrphanPatterns {
		if re.MatchString(name) {
			return true
		}
	}
	return false
}

// cleanupTempOrphans removes stale temporary files and directories left in control/tmp by an
// interrupted process. Only the top-level entries whose names match our temporary patterns,
// only regular files or directories, and only when older than age; symbolic links are neither
// followed nor removed, and nothing outside the directory can be reached.
func cleanupTempOrphans(dataDir string, now time.Time, age time.Duration) ([]string, error) {
	dir := filepath.Join(dataDir, "control", "tmp")
	st, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var removed []string
	var errs []error
	for _, e := range entries {
		name := e.Name()
		if !isTempOrphanName(name) {
			continue
		}
		info, err := root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		mode := info.Mode()
		if mode&os.ModeSymlink != 0 || (!mode.IsRegular() && !mode.IsDir()) {
			continue
		}
		if now.Sub(info.ModTime()) < age {
			continue
		}
		if err := root.RemoveAll(name); err != nil {
			errs = append(errs, err)
			continue
		}
		removed = append(removed, filepath.Join(dir, name))
	}
	return removed, errors.Join(errs...)
}
