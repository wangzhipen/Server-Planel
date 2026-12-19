// Command pluginsign makes publisher keys and signs plugin manifests.
//
//	pluginsign keygen -key publisher.key            writes a private key, prints the public key
//	pluginsign sign -key publisher.key -publisher acme manifest.json > plugin.signed.json
//
// Administrators add the public key under Plugins → Trusted publishers; the
// private key stays with the publisher.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/plugin"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "pluginsign:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pluginsign keygen -key FILE | sign -key FILE -publisher NAME MANIFEST")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	keyPath := flags.String("key", "", "private key file")
	publisher := flags.String("publisher", "", "publisher name")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if *keyPath == "" {
		return errors.New("-key is required")
	}
	switch args[0] {
	case "keygen":
		public, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		file, err := os.OpenFile(*keyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if _, err := file.WriteString(base64.StdEncoding.EncodeToString(private.Seed()) + "\n"); err != nil {
			file.Close()
			return err
		}
		if err := file.Close(); err != nil {
			return err
		}
		fmt.Fprintln(out, base64.StdEncoding.EncodeToString(public))
		return nil
	case "sign":
		if flags.NArg() != 1 || *publisher == "" {
			return errors.New("usage: pluginsign sign -key FILE -publisher NAME MANIFEST")
		}
		raw, err := os.ReadFile(*keyPath)
		if err != nil {
			return err
		}
		rawKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if err != nil || len(rawKey) != ed25519.SeedSize {
			return fmt.Errorf("the key file is not a pluginsign key (expected base64-encoded %d-byte Ed25519 seed; keep plugin publisher keys separate from release signing keys)", ed25519.SeedSize)
		}
		manifest, err := os.ReadFile(flags.Arg(0))
		if err != nil {
			return err
		}
		data, err := plugin.SignManifest(ed25519.NewKeyFromSeed(rawKey), *publisher, manifest)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, string(data))
		return err
	}
	return fmt.Errorf("unknown command %q", args[0])
}
