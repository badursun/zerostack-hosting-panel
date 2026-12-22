package forms

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// As in internal/db: the container has no place for a temporary file.
func TestTemporaryDataStaysInMemory(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for name, h := range map[string]*sql.DB{"writer": d.W, "reader": d.R} {
		var mode int
		if err := h.QueryRowContext(ctx, `PRAGMA temp_store`).Scan(&mode); err != nil || mode != 2 {
			t.Errorf("%s: temp_store %d %v, want 2 (memory)", name, mode, err)
		}
	}
}
