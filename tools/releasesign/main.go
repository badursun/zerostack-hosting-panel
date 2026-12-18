// Command releasesign makes and uses the key that signs ZeroStack releases.
//
//	releasesign keygen -out FILE       new key pair; the private key goes to FILE (0600)
//	releasesign describe ...           writes release.json, SHA256SUMS and NOTES.md for built binaries
//	releasesign sign   release.json    reads the private key from ZEROSTACK_RELEASE_KEY
//	releasesign verify release.json    checks release.json.sig against the keys in this repository
//
// The private key is never printed. Only its owner may have it: whoever holds it can install
// software on every ZeroStack server.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/update"
)

func main() {
	if err := run(os.Args[1:], os.Getenv("ZEROSTACK_RELEASE_KEY"), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "releasesign:", err)
		os.Exit(1)
	}
}

func run(args []string, key string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: releasesign keygen|describe|sign|verify")
	}
	switch args[0] {
	case "keygen":
		fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
		file := fs.String("out", "", "file for the private key; it must not exist")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *file == "" {
			return errors.New("keygen needs -out FILE")
		}
		return keygen(*file, out)
	case "describe":
		return describeCommand(args[1:])
	case "sign":
		if len(args) != 2 {
			return errors.New("usage: releasesign sign release.json")
		}
		return sign(args[1], key)
	case "verify":
		if len(args) != 2 {
			return errors.New("usage: releasesign verify release.json")
		}
		keys, err := update.EmbeddedKeys()
		if err != nil {
			return err
		}
		return verify(args[1], keys, out)
	}
	return fmt.Errorf("unknown command %q", args[0])
}

func keygen(path string, out io.Writer) error {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(base64.StdEncoding.EncodeToString(priv.Seed()) + "\n"); err != nil {
		f.Close()
		return err
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return err
	}
	fmt.Fprintf(out, "Private key written to %s. Keep it secret and keep an offline copy.\n", path)
	fmt.Fprintf(out, "Public key, for internal/update/keys.txt:\n%s %s\n", update.KeyID(pub), base64.StdEncoding.EncodeToString(pub))
	return nil
}

func sign(path, key string) error {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(key))
	if err != nil || len(seed) != ed25519.SeedSize {
		return errors.New("ZEROSTACK_RELEASE_KEY does not hold a release key") // never quote it
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var r update.Release
	if err := json.Unmarshal(raw, &r); err != nil {
		return err
	}
	if err := r.Validate(); err != nil {
		return err
	}
	return os.WriteFile(path+".sig", update.Sign(raw, ed25519.NewKeyFromSeed(seed)), 0o644)
}

func verify(path string, keys update.Keys, out io.Writer) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(path + ".sig")
	if err != nil {
		return err
	}
	r, err := update.Open(raw, sig, keys)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%s: good signature\n", r.Version)
	return nil
}
