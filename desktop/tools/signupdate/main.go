// Command signupdate holds the update signing key. It runs only on the machine
// that builds releases; the private key stays in the file given and is never
// printed.
//
//	signupdate genkey <private-key-file> <public-key-file>
//	signupdate sign <private-key-file> <version> <exe> <update.json>
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

func main() {
	if len(os.Args) < 4 {
		fail("usage: signupdate genkey|sign ...")
	}
	switch os.Args[1] {
	case "genkey":
		if _, err := os.Stat(os.Args[2]); err == nil {
			fail("refusing to replace an existing key: clients trust only the key they shipped with")
		}
		public, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			fail("generate: %v", err)
		}
		if err := os.WriteFile(os.Args[2], []byte(base64.StdEncoding.EncodeToString(private)), 0o600); err != nil {
			fail("write private key: %v", err)
		}
		if err := os.WriteFile(os.Args[3], []byte(base64.StdEncoding.EncodeToString(public)+"\n"), 0o644); err != nil {
			fail("write public key: %v", err)
		}
	case "checkkey":
		// checkkey <private-key-file> <public-key-file>: the private key must
		// be the one whose public half the clients ship with, or every update
		// signed with it is refused.
		raw, err := os.ReadFile(os.Args[2])
		if err != nil {
			fail("read key: %v", err)
		}
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if err != nil || len(key) != ed25519.PrivateKeySize {
			fail("the key file is not usable")
		}
		shipped, err := os.ReadFile(os.Args[3])
		if err != nil {
			fail("read public key: %v", err)
		}
		public := base64.StdEncoding.EncodeToString(ed25519.PrivateKey(key).Public().(ed25519.PublicKey))
		if !keyMatchesPublicList(public, shipped) {
			fail("this update key is not in the trusted key list (%s): installed clients would refuse its updates", os.Args[3])
		}
		fmt.Println("update key matches a trusted public key")
	case "sign":
		if len(os.Args) != 6 {
			fail("usage: signupdate sign <private-key-file> <version> <exe> <update.json>")
		}
		raw, err := os.ReadFile(os.Args[2])
		if err != nil {
			fail("read key: %v", err)
		}
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if err != nil || len(key) != ed25519.PrivateKeySize {
			fail("the key file is not usable")
		}
		file, err := os.Open(os.Args[4])
		if err != nil {
			fail("open exe: %v", err)
		}
		defer file.Close()
		hash := sha256.New()
		size, err := io.Copy(hash, file)
		if err != nil {
			fail("hash exe: %v", err)
		}
		digest := hex.EncodeToString(hash.Sum(nil))
		version := os.Args[3]
		message := []byte("server-panel-desktop-update\n" + version + "\n" + digest + "\n")
		out, _ := json.MarshalIndent(map[string]any{
			"version":   version,
			"size":      size,
			"sha256":    digest,
			"signature": base64.StdEncoding.EncodeToString(ed25519.Sign(ed25519.PrivateKey(key), message)),
		}, "", "  ")
		if err := os.WriteFile(os.Args[5], out, 0o644); err != nil {
			fail("write metadata: %v", err)
		}
	default:
		fail("unknown command %s", os.Args[1])
	}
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
