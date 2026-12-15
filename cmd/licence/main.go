// Command licence makes the signing key for panel licences and issues
// licence files (internal/license). It runs on the vendor's own computer; the
// private key never goes to a panel.
//
//	licence keygen [-key FILE]
//	    make a signing key (default ~/.server-panel/licence-signing.key) and
//	    print the public key to add to internal/license trustedKeys
//	licence issue -licensee NAME [-edition personal|professional|enterprise]
//	              [-expires 2027-12-31] [-max-hosts N] [-max-users N]
//	              [-note TEXT] [-key FILE] [-out FILE]
//	    sign a licence file (stdout without -out)
//	licence verify FILE
//	    check a licence file against the keys built into this tool
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/license"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "keygen":
		err = keygen(os.Args[2:])
	case "issue":
		err = issue(os.Args[2:])
	case "verify":
		err = verify(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "licence:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: licence keygen|issue|verify (see the package comment)")
	os.Exit(2)
}

func defaultKey() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".server-panel", "licence-signing.key")
}

func keygen(args []string) error {
	flags := flag.NewFlagSet("keygen", flag.ExitOnError)
	path := flags.String("key", defaultKey(), "where to write the private key")
	_ = flags.Parse(args)
	if _, err := os.Stat(*path); err == nil {
		return fmt.Errorf("%s already exists; licences signed with it stop verifying if it is replaced", *path)
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(*path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(*path, []byte(base64.StdEncoding.EncodeToString(private.Seed())+"\n"), 0o600); err != nil {
		return err
	}
	fmt.Println("private key:", *path, "(keep it safe and backed up; anyone with it can issue licences)")
	fmt.Println("public key: ", base64.StdEncoding.EncodeToString(public))
	return nil
}

func readKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New(path + " is not a licence signing key")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func issue(args []string) error {
	flags := flag.NewFlagSet("issue", flag.ExitOnError)
	keyPath := flags.String("key", defaultKey(), "private key")
	licensee := flags.String("licensee", "", "who the panel is licensed to")
	edition := flags.String("edition", "professional", strings.Join(license.Editions, "|"))
	expires := flags.String("expires", "", "last day, YYYY-MM-DD (blank: does not expire)")
	maxHosts := flags.Int("max-hosts", 0, "host limit (0: none)")
	maxUsers := flags.Int("max-users", 0, "user limit (0: none)")
	note := flags.String("note", "", "note shown with the licence")
	out := flags.String("out", "", "file to write (stdout when blank)")
	_ = flags.Parse(args)
	key, err := readKey(*keyPath)
	if err != nil {
		return err
	}
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	content := license.Signed{Version: 1, ID: "L-" + time.Now().UTC().Format("20060102") + "-" + hex.EncodeToString(raw), Licensee: strings.TrimSpace(*licensee), Edition: *edition, IssuedAt: time.Now().UTC().Truncate(time.Second), MaxHosts: *maxHosts, MaxUsers: *maxUsers, Note: strings.TrimSpace(*note)}
	if *expires != "" {
		day, err := time.Parse("2006-01-02", *expires)
		if err != nil {
			return fmt.Errorf("-expires: %w", err)
		}
		content.ExpiresAt = day.Add(24*time.Hour - time.Second) // through the end of that day (UTC)
	}
	text, err := license.Sign(content, key)
	if err != nil {
		return err
	}
	if _, err := license.Parse(text, []ed25519.PublicKey{key.Public().(ed25519.PublicKey)}); err != nil {
		return err
	}
	if *out == "" {
		fmt.Println(text)
		return nil
	}
	if err := os.WriteFile(*out, []byte(text+"\n"), 0o644); err != nil {
		return err
	}
	fmt.Println("issued", content.ID, "to", content.Licensee, "→", *out)
	return nil
}

func verify(args []string) error {
	if len(args) != 1 {
		usage()
	}
	data, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	content, err := license.Parse(string(data), nil)
	if err != nil {
		return err
	}
	status := license.StatusOf(&content, time.Now())
	fmt.Printf("%s · %s · %s", content.ID, content.Licensee, content.Edition)
	if status.ExpiresAt != nil {
		fmt.Printf(" · until %s", status.ExpiresAt.Format("2006-01-02"))
		if status.Expired {
			fmt.Print(" (expired)")
		}
	} else {
		fmt.Print(" · does not expire")
	}
	fmt.Println()
	return nil
}
