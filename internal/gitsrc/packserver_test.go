package gitsrc

// Test fixtures: a minimal Git server over SSH and HTTPS that sends a prepared pack.

import (
	"bufio"
	"compress/zlib"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"io/fs"
	mrand "math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/ssh"
)

func fixturePkt(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }

func fixtureObjHeader(typ int, size int64) []byte {
	b := byte(typ<<4) | byte(size&0x0f)
	size >>= 4
	var out []byte
	for size > 0 {
		out = append(out, b|0x80)
		b = byte(size & 0x7f)
		size >>= 7
	}
	return append(out, b)
}

type fixtureHashWriter struct {
	w io.Writer
	h hash.Hash
}

func (e fixtureHashWriter) Write(p []byte) (int, error) { e.h.Write(p); return e.w.Write(p) }

// fixtureBuildPack writes a pack with one commit, one tree and one blob of blobSize zero bytes.
func fixtureBuildPack(t *testing.T, path string, blobSize int64) (commitHex string) {
	zero := make([]byte, 1<<20)
	bh := sha1.New()
	fmt.Fprintf(bh, "blob %d\x00", blobSize)
	for left := blobSize; left > 0; {
		n := int64(len(zero))
		if left < n {
			n = left
		}
		bh.Write(zero[:n])
		left -= n
	}
	blobID := bh.Sum(nil)
	tree := append([]byte("100644 index.html\x00"), blobID...)
	th := sha1.New()
	fmt.Fprintf(th, "tree %d\x00", len(tree))
	th.Write(tree)
	treeID := th.Sum(nil)
	commit := []byte("tree " + hex.EncodeToString(treeID) + "\nauthor a <a@example.com> 0 +0000\ncommitter a <a@example.com> 0 +0000\n\nm\n")
	ch := sha1.New()
	fmt.Fprintf(ch, "commit %d\x00", len(commit))
	ch.Write(commit)
	commitHex = hex.EncodeToString(ch.Sum(nil))

	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	bw := bufio.NewWriter(f)
	w := fixtureHashWriter{w: bw, h: sha1.New()}
	w.Write([]byte("PACK"))
	binary.Write(w, binary.BigEndian, uint32(2))
	binary.Write(w, binary.BigEndian, uint32(3))
	put := func(typ int, data []byte) {
		w.Write(fixtureObjHeader(typ, int64(len(data))))
		zw := zlib.NewWriter(w)
		zw.Write(data)
		zw.Close()
	}
	put(1, commit)
	put(2, tree)
	w.Write(fixtureObjHeader(3, blobSize))
	zw, _ := zlib.NewWriterLevel(w, zlib.BestCompression)
	for left := blobSize; left > 0; {
		n := int64(len(zero))
		if left < n {
			n = left
		}
		zw.Write(zero[:n])
		left -= n
	}
	zw.Close()
	bw.Write(w.h.Sum(nil))
	if err := bw.Flush(); err != nil {
		t.Fatal(err)
	}
	return commitHex
}

func fixtureGitServer(t *testing.T, packPath, commitHex string, sent *atomic.Int64) *httptest.Server {
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/info/refs"):
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			body := fixturePkt("# service=git-upload-pack\n") + "0000" +
				fixturePkt(commitHex+" HEAD\x00shallow symref=HEAD:refs/heads/main agent=fixture\n") +
				fixturePkt(commitHex+" refs/heads/main\n") + "0000"
			n, _ := io.WriteString(w, body)
			sent.Add(int64(n))
		case strings.HasSuffix(r.URL.Path, "/git-upload-pack"):
			io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
			n, _ := io.WriteString(w, fixturePkt("shallow "+commitHex+"\n")+"0000"+fixturePkt("NAK\n"))
			sent.Add(int64(n))
			f, err := os.Open(packPath)
			if err != nil {
				return
			}
			defer f.Close()
			m, _ := io.Copy(w, f)
			sent.Add(m)
		default:
			http.NotFound(w, r)
		}
	}))
}

// fixtureBuildRandomPack: one commit, one tree, one incompressible blob of blobSize bytes.
func fixtureBuildRandomPack(t *testing.T, path string, blobSize int64) string {
	gen := func() io.Reader { return io.LimitReader(mrand.New(mrand.NewSource(7)), blobSize) }
	bh := sha1.New()
	fmt.Fprintf(bh, "blob %d\x00", blobSize)
	io.Copy(bh, gen())
	tree := append([]byte("100644 index.html\x00"), bh.Sum(nil)...)
	th := sha1.New()
	fmt.Fprintf(th, "tree %d\x00", len(tree))
	th.Write(tree)
	commit := []byte("tree " + hex.EncodeToString(th.Sum(nil)) + "\nauthor a <a@example.com> 0 +0000\ncommitter a <a@example.com> 0 +0000\n\nm\n")
	ch := sha1.New()
	fmt.Fprintf(ch, "commit %d\x00", len(commit))
	ch.Write(commit)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	bw := bufio.NewWriter(f)
	w := fixtureHashWriter{w: bw, h: sha1.New()}
	w.Write([]byte("PACK"))
	binary.Write(w, binary.BigEndian, uint32(2))
	binary.Write(w, binary.BigEndian, uint32(3))
	put := func(typ int, size int64, data io.Reader) {
		w.Write(fixtureObjHeader(typ, size))
		zw, _ := zlib.NewWriterLevel(w, zlib.NoCompression)
		io.Copy(zw, data)
		zw.Close()
	}
	put(1, int64(len(commit)), bytesReader(commit))
	put(2, int64(len(tree)), bytesReader(tree))
	put(3, blobSize, gen())
	bw.Write(w.h.Sum(nil))
	if err := bw.Flush(); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(ch.Sum(nil))
}

type fixtureBytes struct {
	b []byte
}

func (e *fixtureBytes) Read(p []byte) (int, error) {
	if len(e.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p, e.b)
	e.b = e.b[n:]
	return n, nil
}
func bytesReader(b []byte) io.Reader { return &fixtureBytes{b: b} }

func fixtureDirBytes(dir string) (sum int64) {
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				sum += info.Size()
			}
		}
		return nil
	})
	return sum
}

func fixtureServeSSH(t *testing.T, ln net.Listener, packPath, commitHex string, sent *atomic.Int64) {
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(hostPriv)
	conf := &ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) { return nil, nil }}
	conf.AddHostKey(signer)
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			sc, chans, reqs, err := ssh.NewServerConn(c, conf)
			if err != nil {
				return
			}
			defer sc.Close()
			go ssh.DiscardRequests(reqs)
			for nc := range chans {
				if nc.ChannelType() != "session" {
					nc.Reject(ssh.UnknownChannelType, "")
					continue
				}
				ch, creqs, err := nc.Accept()
				if err != nil {
					return
				}
				go func() {
					for r := range creqs {
						if r.Type != "exec" {
							if r.WantReply {
								r.Reply(r.Type == "env", nil)
							}
							continue
						}
						r.Reply(true, nil)
						go func() {
							defer ch.Close()
							io.WriteString(ch, fixturePkt(commitHex+" HEAD\x00shallow symref=HEAD:refs/heads/main agent=fixture\n")+
								fixturePkt(commitHex+" refs/heads/main\n")+"0000")
							br := bufio.NewReader(ch)
							for { // read pkt-lines until "done"
								var hdr [4]byte
								if _, err := io.ReadFull(br, hdr[:]); err != nil {
									return
								}
								n, _ := strconv.ParseInt(string(hdr[:]), 16, 32)
								if n < 4 {
									continue
								}
								line := make([]byte, n-4)
								if _, err := io.ReadFull(br, line); err != nil {
									return
								}
								if string(line) == "done\n" || string(line) == "done" {
									break
								}
							}
							io.WriteString(ch, fixturePkt("shallow "+commitHex+"\n")+"0000"+fixturePkt("NAK\n"))
							f, err := os.Open(packPath)
							if err != nil {
								return
							}
							defer f.Close()
							n, _ := io.Copy(ch, f)
							sent.Add(n)
							ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
						}()
					}
				}()
			}
		}()
	}
}
