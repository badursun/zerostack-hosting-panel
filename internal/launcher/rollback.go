package launcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/badursun/zerostack-hosting-panel/internal/fsutil"
)

const rollbackFile = "rollback.json"

// RollbackRecord remembers how to undo an installed update: the release that was running
// before, the database snapshot taken before it, and whether that release was an installed
// one (otherwise the embedded binary is the previous version). It lives beside state.json and
// is only read by `zerostack admin rollback`; the launcher itself does not need it.
type RollbackRecord struct {
	FromVersion       string     `json:"from_version"`
	FromSchemaVersion int        `json:"from_schema_version"`
	FromInstalled     *Installed `json:"from_installed,omitempty"`
	ToVersion         string     `json:"to_version"`
	Snapshot          string     `json:"snapshot"`
}

// RollbackPath is where the rollback record is stored.
func RollbackPath(dataDir string) string { return filepath.Join(Releases(dataDir), rollbackFile) }

// LoadRollback reads the rollback record. A missing file is not an error.
func LoadRollback(dataDir string) (RollbackRecord, bool, error) {
	var r RollbackRecord
	b, err := os.ReadFile(RollbackPath(dataDir))
	if errors.Is(err, fs.ErrNotExist) {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return RollbackRecord{}, false, fmt.Errorf("rollback record: %w", err)
	}
	return r, true, nil
}

// SaveRollback writes the rollback record atomically.
func SaveRollback(dataDir string, r RollbackRecord) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(RollbackPath(dataDir), b, 0o644)
}

// RestoreDatabase puts the pre-update snapshot back in place of <data dir>/control/zerostack.db.
func RestoreDatabase(dataDir, snapshot string) error {
	return restoreDatabase(filepath.Join(dataDir, "control"), snapshot)
}
