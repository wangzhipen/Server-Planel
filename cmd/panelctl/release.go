package main

import (
	"crypto/ed25519"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/dapenginfo/server-panel-v4/internal/updates"
)

// releaseKey and releaseKeys are replaced in tests.
var (
	releaseKey  func() (ed25519.PublicKey, error)
	releaseKeys = updates.PublicKeys
)

// releaseVerify is run by root (deploy/panel-upgrade.sh) with the installed,
// trusted panelctl before a package the panel downloaded is installed. It
// prints the release version and exits non-zero on any doubt.
func releaseVerify(args []string, output io.Writer) error {
	f := flag.NewFlagSet("release-verify", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	current := f.String("current", "", "the running release; the package must be newer")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 2 {
		return errors.New("usage: panelctl release-verify [--current version] feed.json package.tar.gz")
	}
	var keys []ed25519.PublicKey
	if releaseKey != nil {
		key, err := releaseKey()
		if err != nil {
			return err
		}
		keys = []ed25519.PublicKey{ed25519.PublicKey(key)}
	} else {
		var err error
		keys, err = releaseKeys()
		if err != nil {
			return err
		}
	}
	feed, err := updates.VerifyPackageWithKeys(keys, f.Arg(0), f.Arg(1), *current)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, feed.Version)
	return err
}
