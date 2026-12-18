package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/badursun/zerostack-hosting-panel/internal/fsutil"
)

// ErrMismatch means the downloaded file is not the one the signed description names.
var ErrMismatch = errors.New("downloaded file does not match the release description")

// Downloader fetches an https URL into the file dst.
type Downloader interface {
	Download(ctx context.Context, url, dst string) (string, error)
}

// BinaryPath is where the binary of a version is installed below the releases directory.
func BinaryPath(releases, version string) string {
	return filepath.Join(releases, version, "zerostack")
}

// Fetch downloads a release's binary and puts it at BinaryPath. It does not start or select it.
// The file becomes executable and gets its final name only after its size and hash were checked.
func Fetch(ctx context.Context, dl Downloader, releases string, r Release, a Asset) (string, error) {
	if !ValidVersion(r.Version) {
		return "", ErrInvalid
	}
	if err := os.MkdirAll(releases, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(releases, ".download-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	file := filepath.Join(tmp, "zerostack")
	if _, err := dl.Download(ctx, a.URL, file); err != nil {
		return "", fmt.Errorf("download: %w", err)
	}
	if err := Check(file, a); err != nil {
		return "", err
	}
	if err := os.Chmod(file, 0o755); err != nil {
		return "", err
	}
	// MkdirTemp makes a private directory; origin runs as the same user but the mode should not
	// depend on that.
	if err := os.Chmod(tmp, 0o755); err != nil {
		return "", err
	}
	if err := fsutil.SyncDir(tmp); err != nil {
		return "", err
	}
	dst := filepath.Join(releases, r.Version)
	if Check(BinaryPath(releases, r.Version), a) == nil {
		return BinaryPath(releases, r.Version), nil // installed earlier
	}
	if err := os.RemoveAll(dst); err != nil { // incomplete or damaged
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return "", err
	}
	return BinaryPath(releases, r.Version), fsutil.SyncDir(releases)
}

// Check compares a file with the size and hash of the signed description.
func Check(path string, a Asset) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() != a.Size {
		return ErrMismatch
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, a.Size+1)); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
		return ErrMismatch
	}
	return nil
}
