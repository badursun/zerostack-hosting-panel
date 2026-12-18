package backup

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"testing"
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
