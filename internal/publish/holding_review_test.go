package publish

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/holding"
)

func TestGCKeepsHoldingLogos(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	logo, err := f.p.SaveHoldingLogo(ctx, pngLogo())
	if err != nil {
		t.Fatal(err)
	}
	file := f.p.store.ObjectFile(holding.StoreSite, logo.SHA256)
	old := time.Now().Add(-48 * time.Hour)
	for dir := file; filepath.Base(dir) != "sites"; dir = filepath.Dir(dir) {
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.p.GC(ctx, time.Minute, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Errorf("the logo is gone: %v", err)
	}
}
