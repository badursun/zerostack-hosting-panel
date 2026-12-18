package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newKey(t *testing.T) (ed25519.PrivateKey, Keys) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := ParseKeys("# test\n" + KeyID(pub) + " " + base64.StdEncoding.EncodeToString(pub) + "\n")
	if err != nil || len(keys) != 1 {
		t.Fatalf("keys: %v %v", keys, err)
	}
	return priv, keys
}

func sample(binary []byte) Release {
	sum := sha256.Sum256(binary)
	return Release{Format: Format, Version: "v1.2.0", MinUpdatableFrom: "v1.0.0", SchemaVersion: 13, PublishedAt: time.Unix(1_800_000_000, 0).UTC(),
		Changelog: "### Added\n- A thing", Assets: map[string]Asset{
			"linux/amd64": {URL: "https://example.com/zerostack", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(binary))}}}
}

func TestOpenTrustsOnlyTheSignature(t *testing.T) {
	priv, keys := newKey(t)
	other, _ := newKey(t)
	raw, _ := json.Marshal(sample([]byte("binary")))
	sig := Sign(raw, priv)
	if r, err := Open(raw, sig, keys); err != nil || r.Version != "v1.2.0" {
		t.Fatalf("good release: %v %v", r, err)
	}
	tampered := []byte(strings.Replace(string(raw), "v1.2.0", "v9.2.0", 1))
	// Another key under the trusted key's ID.
	forged := []byte(strings.Fields(string(sig))[0] + " " + strings.Fields(string(Sign(raw, other)))[1])
	// Signed by the right key, but not as a release.
	plain := []byte(strings.Fields(string(sig))[0] + " " + base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw)))
	for name, c := range map[string]struct {
		raw, sig []byte
		keys     Keys
	}{
		"changed contents":      {tampered, sig, keys},
		"unknown key":           {raw, Sign(raw, other), keys},
		"forged key id":         {raw, forged, keys},
		"signature of another":  {raw, plain, keys},
		"no signature":          {raw, nil, keys},
		"no trusted keys":       {raw, sig, Keys{}},
		"not JSON and unsigned": {[]byte("{"), []byte("x y"), keys},
	} {
		if r, err := Open(c.raw, c.sig, c.keys); !errors.Is(err, ErrSignature) || r.Version != "" {
			t.Errorf("%s: %v %+v", name, err, r)
		}
	}
}

func TestSignedButUnusable(t *testing.T) {
	priv, keys := newKey(t)
	for name, change := range map[string]func(*Release){
		"format":          func(r *Release) { r.Format = 2 },
		"path in version": func(r *Release) { r.Version = "v1.2.0/../../x" },
		"build metadata":  func(r *Release) { r.Version = "v1.2.0+x" },
		"short version":   func(r *Release) { r.Version = "v1.2" },
		"min above":       func(r *Release) { r.MinUpdatableFrom = "v1.3.0" },
		"no schema":       func(r *Release) { r.SchemaVersion = 0 },
		"no date":         func(r *Release) { r.PublishedAt = time.Time{} },
		"no assets":       func(r *Release) { r.Assets = nil },
		"http": func(r *Release) {
			r.Assets = map[string]Asset{"linux/amd64": {URL: "http://example.com/z", SHA256: strings.Repeat("a", 64), Size: 1}}
		},
		"hash": func(r *Release) {
			r.Assets = map[string]Asset{"linux/amd64": {URL: "https://example.com/z", SHA256: "A", Size: 1}}
		},
		"huge": func(r *Release) {
			r.Assets = map[string]Asset{"linux/amd64": {URL: "https://example.com/z", SHA256: strings.Repeat("a", 64), Size: MaxBinary + 1}}
		},
		"platform": func(r *Release) {
			r.Assets = map[string]Asset{"../x": {URL: "https://example.com/z", SHA256: strings.Repeat("a", 64), Size: 1}}
		},
	} {
		r := sample([]byte("binary"))
		change(&r)
		raw, _ := json.Marshal(r)
		if _, err := Open(raw, Sign(raw, priv), keys); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestFor(t *testing.T) {
	r := sample([]byte("binary"))
	rc := r
	rc.Version = "v1.3.0-rc.1"
	for _, c := range []struct {
		r                 Release
		version, platform string
		pre               bool
		want              error
	}{
		{r, "v1.1.9", "linux/amd64", false, nil},
		{r, "v1.2.0-rc.3", "linux/amd64", false, nil}, // a release candidate updates to its release
		{r, "v1.2.0", "linux/amd64", false, ErrNotNewer},
		{r, "v1.10.0", "linux/amd64", false, ErrNotNewer}, // numbers, not text
		{r, "v2.0.0", "linux/amd64", false, ErrNotNewer},
		{r, "v0.9.0", "linux/amd64", false, ErrTooOld},
		{r, "v1.1.0", "linux/arm64", false, ErrNoAsset},
		{r, "dev", "linux/amd64", false, ErrNotNewer},
		{r, "edge-0123abc", "linux/amd64", false, ErrNotNewer},
		{rc, "v1.2.0", "linux/amd64", false, ErrPreRelease},
		{rc, "v1.2.0", "linux/amd64", true, nil},
	} {
		if _, err := c.r.For(c.version, c.platform, c.pre); !errors.Is(err, c.want) {
			t.Errorf("%s from %s on %s: %v, want %v", c.r.Version, c.version, c.platform, err, c.want)
		}
	}
}

type fakeDownload func(dst string) error

func (f fakeDownload) Download(_ context.Context, _, dst string) (string, error) { return "", f(dst) }

func TestFetchInstallsOnlyTheSignedBinary(t *testing.T) {
	binary := []byte("the real binary")
	r := sample(binary)
	a := r.Assets["linux/amd64"]
	dir := filepath.Join(t.TempDir(), "releases")
	ctx := context.Background()
	write := func(b []byte) fakeDownload { return func(dst string) error { return os.WriteFile(dst, b, 0o600) } }
	empty := func(when string) {
		t.Helper()
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Fatalf("%s: left behind %v", when, left)
		}
	}
	for name, b := range map[string][]byte{"same size": []byte("the evil binary"), "longer": append(binary, 'x'), "cut off": binary[:5]} {
		if _, err := Fetch(ctx, write(b), dir, r, a); !errors.Is(err, ErrMismatch) {
			t.Fatalf("%s: %v", name, err)
		}
		empty(name)
	}
	if _, err := Fetch(ctx, fakeDownload(func(string) error { return errors.New("offline") }), dir, r, a); err == nil {
		t.Fatal("failed download accepted")
	}
	empty("failed download")

	path, err := Fetch(ctx, write(binary), dir, r, a)
	if err != nil || path != filepath.Join(dir, "v1.2.0", "zerostack") {
		t.Fatalf("install: %s %v", path, err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o755 {
		t.Fatalf("mode: %v %v", st, err)
	}
	// A damaged installation is replaced; a symlink in its place is not followed.
	target := filepath.Join(t.TempDir(), "elsewhere")
	os.WriteFile(target, binary, 0o755)
	os.Remove(path)
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if err := Check(path, a); !errors.Is(err, ErrMismatch) {
		t.Fatalf("symlink: %v", err)
	}
	if path, err = Fetch(ctx, write(binary), dir, r, a); err != nil || Check(path, a) != nil {
		t.Fatalf("repair: %v", err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Fatalf("left behind: %v", left)
	}
}

func TestKeyFile(t *testing.T) {
	if _, err := EmbeddedKeys(); err != nil {
		t.Fatalf("the keys in the repository: %v", err)
	}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	b := base64.StdEncoding.EncodeToString(pub)
	for _, text := range []string{"only-one-field", "0000000000000000 " + b, KeyID(pub) + " AAAA", KeyID(pub) + " " + b + " extra"} {
		if _, err := ParseKeys(text); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
}
