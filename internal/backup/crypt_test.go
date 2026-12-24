package backup

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

func TestCryptRoundTripAndTampering(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	for _, size := range []int{0, 1, chunkSize - 1, chunkSize, chunkSize + 1, 3*chunkSize + 17} {
		plain := make([]byte, size)
		for i := range plain {
			plain[i] = byte(rand.IntN(256))
		}
		var sealed bytes.Buffer
		w, err := encrypt(&sealed, key)
		if err != nil {
			t.Fatal(err)
		}
		for rest := plain; len(rest) > 0; { // uneven writes
			n := min(len(rest), 10_007)
			w.Write(rest[:n])
			rest = rest[n:]
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := decrypt(&out, bytes.NewReader(sealed.Bytes()), key); err != nil || !bytes.Equal(out.Bytes(), plain) {
			t.Fatalf("size %d: %v", size, err)
		}
		flipped := bytes.Clone(sealed.Bytes())
		flipped[len(flipped)-1] ^= 1
		bad := map[string][]byte{"flipped": flipped, "truncated": sealed.Bytes()[:sealed.Len()-1], "extended": append(bytes.Clone(sealed.Bytes()), 0), "empty": nil}
		if size > chunkSize { // cut exactly at a chunk boundary
			bad["missing last chunk"] = sealed.Bytes()[:len(cryptMagic)+prefixSize+chunkSize+16]
		}
		for name, b := range bad {
			if err := decrypt(&bytes.Buffer{}, bytes.NewReader(b), key); !errors.Is(err, ErrDecrypt) {
				t.Errorf("size %d, %s: %v", size, name, err)
			}
		}
		if err := decrypt(&bytes.Buffer{}, bytes.NewReader(sealed.Bytes()), bytes.Repeat([]byte{8}, 32)); !errors.Is(err, ErrDecrypt) {
			t.Errorf("wrong key accepted: %v", err)
		}
	}
}

func seal(t *testing.T, master []byte, purpose, name string, plain []byte) []byte {
	t.Helper()
	var enc bytes.Buffer
	w, err := EncryptStream(&enc, master, purpose, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return enc.Bytes()
}

func TestExportedStreamHelpersRoundTrip(t *testing.T) {
	master := []byte("0123456789abcdef0123456789abcdef")
	plain := []byte("audit line 1\naudit line 2\n")
	sealed := seal(t, master, PurposeAudit, "2026-12", plain)
	if !bytes.HasPrefix(sealed, []byte(cryptMagicV2)) {
		t.Fatalf("new files use the bound format: %q", sealed[:6])
	}
	var out bytes.Buffer
	legacy, err := DecryptStream(&out, bytes.NewReader(sealed), master, PurposeAudit, "2026-12")
	if err != nil || legacy || !bytes.Equal(out.Bytes(), plain) {
		t.Fatalf("round trip: %q legacy %v err %v", out.Bytes(), legacy, err)
	}
	if _, err := DecryptStream(&bytes.Buffer{}, bytes.NewReader(sealed), []byte("ffffffffffffffffffffffffffffffff"), PurposeAudit, "2026-12"); err == nil {
		t.Fatal("wrong key decrypted")
	}
}

// A file sealed for one purpose or name never opens as another: a stored database copy cannot
// be served as an audit archive, nor one restore point's database as another's.
func TestBoundFilesDoNotOpenElsewhere(t *testing.T) {
	master := []byte("0123456789abcdef0123456789abcdef")
	db := seal(t, master, PurposeDatabase, "20261224T000000Z.sqlite.gz.enc", []byte("SQLite format 3"))
	for _, c := range []struct{ purpose, name string }{
		{PurposeAudit, "20261224T000000Z.sqlite.gz.enc"},
		{PurposeDatabase, "20261101T000000Z.sqlite.gz.enc"},
	} {
		if _, err := DecryptStream(&bytes.Buffer{}, bytes.NewReader(db), master, c.purpose, c.name); !errors.Is(err, ErrDecrypt) {
			t.Fatalf("%s/%s opened: %v", c.purpose, c.name, err)
		}
	}
}

// Files written before the bound format still open (restore points mix both), and say so.
func TestOlderFormatStillOpens(t *testing.T) {
	master := []byte("0123456789abcdef0123456789abcdef")
	var old bytes.Buffer
	w, err := encrypt(&old, secrets.Derive(master, "backup"))
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("older copy"))
	w.Close()
	var out bytes.Buffer
	legacy, err := DecryptStream(&out, bytes.NewReader(old.Bytes()), master, PurposeDatabase, "any.sqlite.gz.enc")
	if err != nil || !legacy || out.String() != "older copy" {
		t.Fatalf("older format: %q legacy %v err %v", out.String(), legacy, err)
	}
}
