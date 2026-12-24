package backup

import (
	"bufio"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"

	"golang.org/x/crypto/chacha20poly1305"

	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

// Encrypted stream: magic, a random 19-byte nonce prefix, then sealed 64 KiB chunks. Each
// chunk's nonce is prefix ‖ counter ‖ last-flag (the STREAM construction), so reordered,
// dropped or truncated chunks do not decrypt.
const (
	cryptMagic   = "ZSBK1\n" // one key for every file, nothing bound to the file (older backups)
	cryptMagicV2 = "ZSBK2\n" // a key per purpose, the purpose and object name bound to every chunk
	chunkSize    = 64 << 10
	prefixSize   = chacha20poly1305.NonceSizeX - 5
)

// ErrDecrypt means the data is damaged or was encrypted with another key.
var ErrDecrypt = errors.New("backup: cannot decrypt: wrong ZEROSTACK_SECRET_KEY or damaged file")

func nonce(prefix []byte, n uint32, last bool) []byte {
	b := make([]byte, 0, chacha20poly1305.NonceSizeX)
	b = append(b, prefix...)
	b = binary.BigEndian.AppendUint32(b, n)
	if last {
		return append(b, 1)
	}
	return append(b, 0)
}

type encryptor struct {
	w      io.Writer
	aead   cipher.AEAD
	ad     []byte
	prefix []byte
	buf    []byte
	n      uint32
}

// encrypt returns a writer sealing everything written to it into w in the older, unbound format;
// only tests and the compatibility checks still write it.
func encrypt(w io.Writer, key []byte) (io.WriteCloser, error) {
	return encryptWith(w, key, cryptMagic, []byte(cryptMagic))
}

// Purposes of the encrypted files: each has its own key, so a file of one kind never opens as
// the other, and the object name is bound to it, so a file moved to another name does not open.
const (
	// FormatBound is how a manifest records a file in the bound format.
	FormatBound = "bound"

	PurposeDatabase = "database" // the control database in a restore point
	PurposeAudit    = "audit"    // an archived month of the audit log
)

func boundAD(purpose, name string) []byte {
	return []byte(cryptMagicV2 + purpose + "\x00" + name)
}

// encryptFor seals w for one purpose and object name with a key derived from master.
func encryptFor(w io.Writer, master []byte, purpose, name string) (io.WriteCloser, error) {
	return encryptWith(w, secrets.Derive(master, "backup/"+purpose), cryptMagicV2, boundAD(purpose, name))
}

func encryptWith(w io.Writer, key []byte, magic string, ad []byte) (io.WriteCloser, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	prefix := make([]byte, prefixSize)
	rand.Read(prefix)
	if _, err := w.Write(append([]byte(magic), prefix...)); err != nil {
		return nil, err
	}
	return &encryptor{w: w, aead: aead, ad: ad, prefix: prefix, buf: make([]byte, 0, chunkSize)}, nil
}

func (e *encryptor) seal(last bool) error {
	if e.n == 1<<32-1 {
		return errors.New("backup: file too large to encrypt")
	}
	_, err := e.w.Write(e.aead.Seal(nil, nonce(e.prefix, e.n, last), e.buf, e.ad))
	e.n++
	e.buf = e.buf[:0]
	return err
}

func (e *encryptor) Write(p []byte) (int, error) {
	total := len(p)
	for len(p) > 0 {
		if len(e.buf) == chunkSize { // more data follows: this chunk is not the last
			if err := e.seal(false); err != nil {
				return 0, err
			}
		}
		n := min(chunkSize-len(e.buf), len(p))
		e.buf = append(e.buf, p[:n]...)
		p = p[n:]
	}
	return total, nil
}

func (e *encryptor) Close() error { return e.seal(true) }

// decrypt copies the plaintext of r, in the older unbound format, to w.
func decrypt(w io.Writer, r io.Reader, key []byte) error {
	br := bufio.NewReaderSize(r, chunkSize+chacha20poly1305.Overhead+1)
	head := make([]byte, len(cryptMagic))
	if _, err := io.ReadFull(br, head); err != nil || string(head) != cryptMagic {
		return ErrDecrypt
	}
	return decryptBody(w, br, key, []byte(cryptMagic))
}

// decryptFor copies the plaintext of r to w. A file in the bound format must have been sealed for
// this purpose and object name; a file in the older format opens with the old shared key, and
// legacy reports it so the caller can check what it got. On error what was written must be
// discarded.
func decryptFor(w io.Writer, r io.Reader, master []byte, purpose, name string) (legacy bool, err error) {
	br := bufio.NewReaderSize(r, chunkSize+chacha20poly1305.Overhead+1)
	head := make([]byte, len(cryptMagic))
	if _, err := io.ReadFull(br, head); err != nil {
		return false, ErrDecrypt
	}
	switch string(head) {
	case cryptMagicV2:
		return false, decryptBody(w, br, secrets.Derive(master, "backup/"+purpose), boundAD(purpose, name))
	case cryptMagic:
		return true, decryptBody(w, br, secrets.Derive(master, "backup"), []byte(cryptMagic))
	}
	return false, ErrDecrypt
}

// decryptBody reads the nonce prefix and the chunks after the magic.
func decryptBody(w io.Writer, br *bufio.Reader, key, ad []byte) error {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return err
	}
	prefix := make([]byte, prefixSize)
	if _, err := io.ReadFull(br, prefix); err != nil {
		return ErrDecrypt
	}
	buf := make([]byte, chunkSize+aead.Overhead())
	for n := uint32(0); ; n++ {
		size, err := io.ReadFull(br, buf)
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
			return ErrDecrypt
		}
		_, peekErr := br.Peek(1)
		last := errors.Is(peekErr, io.EOF)
		if peekErr != nil && !last {
			return peekErr
		}
		plain, err := aead.Open(nil, nonce(prefix, n, last), buf[:size], ad)
		if err != nil {
			return ErrDecrypt
		}
		if _, err := w.Write(plain); err != nil {
			return err
		}
		if last {
			return nil
		}
	}
}

// EncryptStream seals everything written to w for a purpose and an object name (relative to the
// storage prefix), with a key of its own derived from master.
func EncryptStream(w io.Writer, master []byte, purpose, name string) (io.WriteCloser, error) {
	return encryptFor(w, master, purpose, name)
}

// DecryptStream copies the plaintext of r to w; see decryptFor. On error what was written must
// be discarded.
func DecryptStream(w io.Writer, r io.Reader, master []byte, purpose, name string) (legacy bool, err error) {
	return decryptFor(w, r, master, purpose, name)
}

// EncryptStreamOlder writes the older, unbound format. Only tests use it, to check that files
// written before the bound format still open where they should and nowhere else.
func EncryptStreamOlder(w io.Writer, master []byte) (io.WriteCloser, error) {
	return encrypt(w, secrets.Derive(master, "backup"))
}
