package control

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"

	"github.com/badursun/zerostack-hosting-panel/internal/fslock"
)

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

// cleanupTempOrphans removes temporary files and directories left in control/tmp by an
// interrupted process. It first takes an exclusive lock on the temp directory itself; a
// process that uses the directory (control or an admin command) holds a shared lock for as
// long as it runs, so the cleanup skips the whole directory while anyone is alive and removes
// leftovers as soon as the last holder is gone (a crashed process releases its lock at once).
// Only top-level entries whose names match our temporary patterns and only regular files or
// directories are touched; symbolic links are neither followed nor removed, and nothing
// outside the directory can be reached.
func cleanupTempOrphans(dataDir string) (removed []string, busy bool, err error) {
	if !fslock.Supported {
		return nil, false, nil
	}
	dir := filepath.Join(dataDir, "control", "tmp")
	st, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return nil, false, nil
	}
	lock, ok, err := fslock.TryExclusivePath(dir)
	if err != nil || !ok {
		return nil, !ok && err == nil, err
	}
	defer lock.Close()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, false, err
	}
	defer root.Close()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, false, err
	}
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
		if err := root.RemoveAll(name); err != nil {
			errs = append(errs, err)
			continue
		}
		removed = append(removed, filepath.Join(dir, name))
	}
	return removed, false, errors.Join(errs...)
}
