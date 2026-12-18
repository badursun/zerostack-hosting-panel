package launcher

import (
	"encoding/json"
	"fmt"
	"path/filepath"
)

// RollbackSettingKey is the settings row that remembers how to undo the last installed
// update: the release that was running before, the database snapshot taken before it, and
// whether that release was an installed one (otherwise the embedded binary is the previous
// version). It lives in the database, so the pre-update snapshot restored when a trial fails
// also brings back the record of the last successful update.
const RollbackSettingKey = "update_rollback"

// RollbackRecord remembers how to undo an installed update.
type RollbackRecord struct {
	FromVersion       string     `json:"from_version"`
	FromSchemaVersion int        `json:"from_schema_version"`
	FromInstalled     *Installed `json:"from_installed,omitempty"`
	ToVersion         string     `json:"to_version"`
	Snapshot          string     `json:"snapshot"`
}

// ParseRollback decodes a stored rollback record.
func ParseRollback(raw string) (RollbackRecord, error) {
	var r RollbackRecord
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return RollbackRecord{}, fmt.Errorf("rollback record: %w", err)
	}
	return r, nil
}

// RestoreDatabase puts the pre-update snapshot back in place of <data dir>/control/zerostack.db.
func RestoreDatabase(dataDir, snapshot string) error {
	return restoreDatabase(filepath.Join(dataDir, "control"), snapshot)
}
