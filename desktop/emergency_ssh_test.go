//go:build windows

package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func testEmergencyStore(t *testing.T) *emergencyStore {
	t.Helper()
	xor := func(data []byte) ([]byte, error) {
		out := make([]byte, len(data))
		for index, value := range data {
			out[index] = value ^ 0x5a
		}
		return out, nil
	}
	return &emergencyStore{file: filepath.Join(t.TempDir(), emergencyFile), seal: xor, open: xor}
}

func TestEmergencyAddKeepsOnlyTheSealedKey(t *testing.T) {
	store := testEmergencyStore(t)
	entry, err := store.add(emergencyInput{Name: "web", Address: "10.0.0.5", User: "root"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if entry.Key != nil || entry.Port != 22 || !strings.HasPrefix(entry.PublicKey, "ssh-ed25519 ") {
		t.Fatalf("entry = %+v", entry)
	}
	stored, err := store.get(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored.Key, []byte("PRIVATE KEY")) {
		t.Fatal("the key was stored unsealed")
	}
	opened, _ := store.open(stored.Key)
	signer, err := ssh.ParsePrivateKey(opened)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))); !strings.HasPrefix(entry.PublicKey, got) {
		t.Fatalf("public key %q does not match %q", entry.PublicKey, got)
	}
	listed, _ := store.list()
	if len(listed) != 1 || listed[0].Key != nil {
		t.Fatalf("list = %+v", listed)
	}
}

func TestEmergencyRefusesBadInput(t *testing.T) {
	store := testEmergencyStore(t)
	for _, input := range []emergencyInput{
		{Name: "", Address: "a", User: "root"},
		{Name: "x", Address: "a b", User: "root"},
		{Name: "x", Address: "a", User: "root;rm"},
		{Name: "x", Address: "a", User: "root", Port: 70000},
		{Name: "x", Address: "a", User: "root", PrivateKey: "not a key"},
	} {
		if _, err := store.add(input, time.Now()); err == nil {
			t.Errorf("%+v was accepted", input)
		}
	}
}

func TestEmergencyImportsAKey(t *testing.T) {
	_, private, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKeyWithPassphrase(private, "", []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(pem.EncodeToMemory(block))
	if _, _, err := emergencyKey(emergencyInput{PrivateKey: text}); err == nil || !strings.Contains(err.Error(), "passphrase") {
		t.Fatalf("missing passphrase: %v", err)
	}
	_, public, err := emergencyKey(emergencyInput{PrivateKey: text, Passphrase: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	signer, _ := ssh.NewSignerFromKey(private)
	if !strings.HasPrefix(public, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))) {
		t.Fatalf("public = %q", public)
	}
}

func TestEmergencyPinsTheHostKey(t *testing.T) {
	store := testEmergencyStore(t)
	entry, err := store.add(emergencyInput{Name: "web", Address: "10.0.0.5", User: "root"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	first, _ := newTestHostKey(t)
	second, _ := newTestHostKey(t)
	pinned := false
	if err := store.hostKeyCheck(entry, &pinned)("", &net.TCPAddr{}, first); err != nil || !pinned {
		t.Fatalf("first use: %v pinned=%v", err, pinned)
	}
	entry, _ = store.get(entry.ID)
	if entry.Fingerprint != ssh.FingerprintSHA256(first) {
		t.Fatalf("fingerprint = %q", entry.Fingerprint)
	}
	pinned = false
	if err := store.hostKeyCheck(entry, &pinned)("", &net.TCPAddr{}, first); err != nil || pinned {
		t.Fatalf("same key: %v pinned=%v", err, pinned)
	}
	if err := store.hostKeyCheck(entry, &pinned)("", &net.TCPAddr{}, second); err == nil || !strings.Contains(err.Error(), "host key changed") {
		t.Fatalf("changed key: %v", err)
	}
	if err := store.change(entry.ID, func(stored *emergencyEntry) bool { stored.Fingerprint = ""; return true }); err != nil {
		t.Fatal(err)
	}
	entry, _ = store.get(entry.ID)
	if err := store.hostKeyCheck(entry, &pinned)("", &net.TCPAddr{}, second); err != nil {
		t.Fatalf("after trusting again: %v", err)
	}
	if err := store.change(entry.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.get(entry.ID); err == nil {
		t.Fatal("deleted entry still there")
	}
}

func newTestHostKey(t *testing.T) (ssh.PublicKey, ssh.Signer) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return signer.PublicKey(), signer
}
