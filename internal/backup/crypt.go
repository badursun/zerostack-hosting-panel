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
	cryptMagic = "ZSBK1\n"
	chunkSize  = 64 << 10
	prefixSize = chacha20poly1305.NonceSizeX - 5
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
	prefix []byte
	buf    []byte
	n      uint32
}

// encrypt returns a writer sealing everything written to it into w; Close finishes the stream.
func encrypt(w io.Writer, key []byte) (io.WriteCloser, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	prefix := make([]byte, prefixSize)
	rand.Read(prefix)
	if _, err := w.Write(append([]byte(cryptMagic), prefix...)); err != nil {
		return nil, err
	}
	return &encryptor{w: w, aead: aead, prefix: prefix, buf: make([]byte, 0, chunkSize)}, nil
}

func (e *encryptor) seal(last bool) error {
	if e.n == 1<<32-1 {
		return errors.New("backup: file too large to encrypt")
	}
	_, err := e.w.Write(e.aead.Seal(nil, nonce(e.prefix, e.n, last), e.buf, []byte(cryptMagic)))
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

// decrypt copies the plaintext of r to w. On error, what was written must be discarded.
func decrypt(w io.Writer, r io.Reader, key []byte) error {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return err
	}
	br := bufio.NewReaderSize(r, chunkSize+aead.Overhead()+1)
	head := make([]byte, len(cryptMagic)+prefixSize)
	if _, err := io.ReadFull(br, head); err != nil || string(head[:len(cryptMagic)]) != cryptMagic {
		return ErrDecrypt
	}
	prefix := head[len(cryptMagic):]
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
		plain, err := aead.Open(nil, nonce(prefix, n, last), buf[:size], []byte(cryptMagic))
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

// EncryptStream seals everything written to w with the backup key derived from master.
// It is used by the audit archive so archives share the backup key and stream format.
func EncryptStream(w io.Writer, master []byte) (io.WriteCloser, error) {
	return encrypt(w, secrets.Derive(master, "backup"))
}

// DecryptStream copies the plaintext of r (encrypted with the backup key derived from
// master) to w. On error what was written must be discarded.
func DecryptStream(w io.Writer, r io.Reader, master []byte) error {
	return decrypt(w, r, secrets.Derive(master, "backup"))
}
