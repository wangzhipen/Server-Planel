// Command releasefeed publishes a release to a channel's feed directory on the
// machine that builds releases (ops-review/release/release3.sh):
//
//	releasefeed -key <private-key-file> -package build/pkg/<v>.tar.gz -version <v> -channel stable -out build/feed
//
// It copies the package to <out>/packages/, writes the signed <channel>.json
// next to it and removes packages no channel names any more. The directory is
// what an update source serves; panels verify the signature with the public
// key built into them. The private key is never printed.
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/changelog"
	"github.com/dapenginfo/server-panel-v4/internal/updates"
)

func main() {
	if err := run(os.Args[1:], time.Now); err != nil {
		fmt.Fprintln(os.Stderr, "releasefeed:", err)
		os.Exit(1)
	}
}

func run(args []string, now func() time.Time) error {
	flags := flag.NewFlagSet("releasefeed", flag.ContinueOnError)
	keyPath := flags.String("key", "", "private key file")
	packagePath := flags.String("package", "", "release package")
	version := flags.String("version", "", "release version")
	channel := flags.String("channel", "stable", "stable or test")
	out := flags.String("out", "build/feed", "feed directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if !updates.Channels[*channel] {
		return fmt.Errorf("unknown channel %q", *channel)
	}
	raw, err := os.ReadFile(*keyPath)
	if err != nil {
		return fmt.Errorf("read key: %w", err)
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != ed25519.PrivateKeySize {
		return errors.New("the key file is not usable")
	}
	private := ed25519.PrivateKey(key)

	packages := filepath.Join(*out, "packages")
	if err := os.MkdirAll(packages, 0o755); err != nil {
		return err
	}
	name := *version + ".tar.gz"
	size, sum, err := copyHashed(*packagePath, filepath.Join(packages, name))
	if err != nil {
		return err
	}
	release := changelog.ReleaseOf(*version)
	feed := updates.Feed{Version: *version, Channel: *channel, Package: "packages/" + name, Size: size, SHA256: sum, PublishedAt: now().UTC(), Notes: changelog.Since(release-10, release)}
	feed.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(private, feed.SignedMessage()))
	// What is published must pass the check every panel makes.
	if err := feed.Verify(private.Public().(ed25519.PublicKey)); err != nil {
		return err
	}
	data, err := json.MarshalIndent(feed, "", "  ")
	if err != nil {
		return err
	}
	target := filepath.Join(*out, *channel+".json")
	if err := os.WriteFile(target+".tmp", append(data, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.Rename(target+".tmp", target); err != nil {
		return err
	}
	return prune(*out)
}

func copyHashed(source, target string) (int64, string, error) {
	in, err := os.Open(source)
	if err != nil {
		return 0, "", err
	}
	defer in.Close()
	out, err := os.Create(target + ".part")
	if err != nil {
		return 0, "", err
	}
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(out, hash), in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil && size > updates.MaxPackage {
		err = errors.New("the package is larger than panels accept")
	}
	if err != nil {
		os.Remove(target + ".part")
		return 0, "", err
	}
	return size, hex.EncodeToString(hash.Sum(nil)), os.Rename(target+".part", target)
}

// prune keeps only the packages a channel still names.
func prune(dir string) error {
	keep := map[string]bool{}
	for channel := range updates.Channels {
		data, err := os.ReadFile(filepath.Join(dir, channel+".json"))
		if err != nil {
			continue
		}
		var feed updates.Feed
		if json.Unmarshal(data, &feed) == nil {
			keep[filepath.Base(feed.Package)] = true
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, "packages"))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !keep[entry.Name()] {
			_ = os.Remove(filepath.Join(dir, "packages", entry.Name()))
		}
	}
	return nil
}
