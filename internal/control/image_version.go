package control

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/buildinfo"
	"github.com/badursun/zerostack-hosting-panel/internal/launcher"
)

// detectImageVersion reports the version of the image/base binary that started this process
// chain. A newly built image passes it through launcher.ImageVersionEnv when it execs an
// installed release; for an older image that did not, the embedded binary at its standard path
// is asked once. When the embedded binary itself is running, the current version is the image
// version.
func detectImageVersion(dataDir string) string {
	if v := strings.TrimSpace(os.Getenv(launcher.ImageVersionEnv)); v != "" {
		return v
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		if absExe, err := filepath.Abs(exe); err == nil {
			if absReleases, err := filepath.Abs(launcher.Releases(dataDir)); err == nil {
				rel, err := filepath.Rel(absReleases, absExe)
				if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					return buildinfo.Version
				}
			}
		}
	}
	if v := probeBinaryVersion("/usr/local/bin/zerostack"); v != "" {
		return v
	}
	return ""
}

func probeBinaryVersion(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		return ""
	}
	fields := strings.Fields(string(out))
	if len(fields) >= 2 && fields[0] == "zerostack" {
		return fields[1]
	}
	return ""
}
