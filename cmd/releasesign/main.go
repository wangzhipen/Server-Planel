// Command releasesign writes the checksum lists a download is checked with
// and signs them with the release key:
//
//	releasesign -key <private-key-file> -tree DIR     every file of an unpacked package: DIR/PACKAGE.sha256(.sig)
//	releasesign -key <private-key-file> -file FILE    one archive: FILE.sha256(.sig)
//
// The lists are what sha256sum -c reads; the signature is raw Ed25519, what
// openssl pkeyutl -verify -rawin reads. install.sh carries the public key.
// Their first line keeps them apart from the other things this key signs.
// Without a key the lists are written unsigned.
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const listName = "PACKAGE.sha256"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "releasesign:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("releasesign", flag.ContinueOnError)
	keyPath := flags.String("key", "", "private key file; without it the list is not signed")
	checkPublic := flags.String("check-public", "", "verify -key matches any trusted public key listed in this file")
	tree := flags.String("tree", "", "unpacked package")
	file := flags.String("file", "", "archive")
	if err := flags.Parse(args); err != nil {
		return err
	}
	var key ed25519.PrivateKey
	if *keyPath != "" {
		raw, err := os.ReadFile(*keyPath)
		if err != nil {
			return fmt.Errorf("read key: %w", err)
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if err != nil || len(decoded) != ed25519.PrivateKeySize {
			return errors.New("the key file is not usable")
		}
		key = decoded
	}
	if *checkPublic != "" {
		if len(key) == 0 {
			return errors.New("-key is required with -check-public")
		}
		shipped, err := os.ReadFile(*checkPublic)
		if err != nil {
			return fmt.Errorf("read public keys: %w", err)
		}
		public := base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
		if !keyMatchesPublicList(public, shipped) {
			return fmt.Errorf("signing key is not in trusted public key list (%s)", *checkPublic)
		}
		if *tree == "" && *file == "" {
			return nil
		}
	}
	switch {
	case *tree != "" && *file == "":
		list, err := treeList(*tree)
		if err != nil {
			return err
		}
		return write(filepath.Join(*tree, listName), list, key)
	case *file != "" && *tree == "":
		sum, err := hashFile(*file)
		if err != nil {
			return err
		}
		return write(*file+".sha256", fmt.Sprintf("# Server Panel download\n%s  %s\n", sum, filepath.Base(*file)), key)
	}
	return errors.New("give either -tree or -file")
}

func keyMatchesPublicList(public string, raw []byte) bool {
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if line == public {
			return true
		}
	}
	return false
}

func treeList(dir string) (string, error) {
	var lines []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		if entry.IsDir() {
			if name == ".git" || name == ".build" || name == "offline" {
				return filepath.SkipDir
			}
			return nil
		}
		if name == listName || name == listName+".sig" {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("not a regular file: %s", name)
		}
		// sha256sum escapes such names; none belongs in a package.
		if strings.ContainsAny(name, "\\\r\n") {
			return fmt.Errorf("unusable file name: %q", name)
		}
		sum, err := hashFile(path)
		if err != nil {
			return err
		}
		lines = append(lines, sum+"  "+name)
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(lines) == 0 {
		return "", errors.New("the directory is empty")
	}
	sort.Slice(lines, func(i, j int) bool { return lines[i][66:] < lines[j][66:] })
	return "# Server Panel package\n" + strings.Join(lines, "\n") + "\n", nil
}

func hashFile(path string) (string, error) {
	in, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer in.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, in); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func write(path, list string, key ed25519.PrivateKey) error {
	if err := os.WriteFile(path, []byte(list), 0o644); err != nil {
		return err
	}
	if key == nil {
		// A signature of an earlier list must not stay next to this one.
		if err := os.Remove(path + ".sig"); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	return os.WriteFile(path+".sig", ed25519.Sign(key, []byte(list)), 0o644)
}
