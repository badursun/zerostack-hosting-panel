package diskfull

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"

	_ "modernc.org/sqlite"
)

func TestFilesystemErrors(t *testing.T) {
	for _, err := range []error{
		syscall.ENOSPC,
		fmt.Errorf("write object: %w", syscall.ENOSPC),
		&os.PathError{Op: "write", Path: "/data/x", Err: syscall.ENOSPC},
		syscall.EDQUOT,
		errors.Join(errors.New("one"), fmt.Errorf("quota: %w", syscall.EDQUOT)),
	} {
		if !IsFull(err) {
			t.Errorf("not recognized as disk full: %v", err)
		}
	}
	for _, err := range []error{nil, errors.New("no space left"), syscall.EACCES, os.ErrNotExist} {
		if IsFull(err) {
			t.Errorf("wrongly recognized as disk full: %v", err)
		}
	}
}

func TestSQLiteFull(t *testing.T) {
	d, err := sql.Open("sqlite", "file:diskfull-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`CREATE TABLE t (b BLOB)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`PRAGMA max_page_count = 2`); err != nil {
		t.Fatal(err)
	}
	big := make([]byte, 1<<20)
	_, err = d.Exec(`INSERT INTO t VALUES (?)`, big)
	if err == nil {
		t.Skip("SQLite did not return SQLITE_FULL for a one-page database")
	}
	if !IsFull(err) {
		t.Fatalf("SQLite full error not recognized: %T %v", err, err)
	}
}
