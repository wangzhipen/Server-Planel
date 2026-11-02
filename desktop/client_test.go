//go:build windows

package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizePanelURLKeepsOnlyTheOrigin(t *testing.T) {
	cases := map[string]string{
		"1.2.3.4:8080":            "http://1.2.3.4:8080",
		" http://x.test/app/  ":   "http://x.test",
		"https://x.test:8443/a?b": "https://x.test:8443",
	}
	for input, want := range cases {
		got, err := normalizePanelURL(input)
		if err != nil || got != want {
			t.Fatalf("%q: got %q, %v", input, got, err)
		}
	}
	for _, input := range []string{"", "ftp://x.test", "file:///c:/x"} {
		if _, err := normalizePanelURL(input); err == nil {
			t.Fatalf("%q should be refused", input)
		}
	}
}

func TestDeepLinkCannotLeaveThePanel(t *testing.T) {
	origin, path, ok := parseDeepLink("serverpanel://open?panel=http://1.2.3.4:8080&path=/hosts/h1/terminal")
	if !ok || origin != "http://1.2.3.4:8080" || path != "/hosts/h1/terminal" {
		t.Fatalf("got %q %q %v", origin, path, ok)
	}
	for _, link := range []string{
		"serverpanel://open?path=//evil.test",
		"serverpanel://open?path=https://evil.test",
		`serverpanel://open?path=/\evil.test`,
		"serverpanel://other?path=/x",
		"http://open?path=/x",
	} {
		if _, _, ok := parseDeepLink(link); ok {
			t.Fatalf("%s should be refused", link)
		}
	}
}

func TestNewerVersionComparesNumbers(t *testing.T) {
	if !newerVersion("1.0.10", "1.0.9") || !newerVersion("1.1", "1.0.9") {
		t.Fatal("higher versions should count as newer")
	}
	if newerVersion("1.0.0", "1.0.0") || newerVersion("0.9.9", "1.0.0") || newerVersion("nonsense", "1.0.0") {
		t.Fatal("equal, lower and unreadable versions are not newer")
	}
}

func TestUpdateMustBeSignedForThisVersionAndFile(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	original := updatePublicKey
	updatePublicKey = base64.StdEncoding.EncodeToString(public)
	defer func() { updatePublicKey = original }()
	digest := "ab12"
	sign := func(version string) string {
		return base64.StdEncoding.EncodeToString(ed25519.Sign(private, signedMessage(version, digest)))
	}
	info := &UpdateInfo{Version: "1.2.0", SHA256: digest, Signature: sign("1.2.0")}
	if err := verifyUpdate(info, digest); err != nil {
		t.Fatalf("a good update was refused: %v", err)
	}
	if err := verifyUpdate(info, "ffff"); err == nil {
		t.Fatal("a file that does not match its checksum was accepted")
	}
	replayed := &UpdateInfo{Version: "9.0.0", SHA256: digest, Signature: sign("1.2.0")}
	if err := verifyUpdate(replayed, digest); err == nil {
		t.Fatal("an old signature was accepted for a new version")
	}
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	forged := &UpdateInfo{Version: "1.2.0", SHA256: digest, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(other, signedMessage("1.2.0", digest)))}
	if err := verifyUpdate(forged, digest); err == nil {
		t.Fatal("a signature from another key was accepted")
	}
}

func TestShipsWithAnUpdateKey(t *testing.T) {
	key, err := base64.StdEncoding.DecodeString(trimmed(updatePublicKey))
	if err != nil || len(key) != ed25519.PublicKeySize {
		t.Fatalf("update_public_key.txt is not a public key: %v", err)
	}
}

func trimmed(value string) string {
	for len(value) > 0 && (value[len(value)-1] == '\n' || value[len(value)-1] == '\r' || value[len(value)-1] == ' ') {
		value = value[:len(value)-1]
	}
	return value
}

func TestCreateShortcutWritesALink(t *testing.T) {
	procCoInitializeEx.Call(0, 2)
	target, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "test.lnk")
	createShortcut(path, target)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no shortcut written: %v", err)
	}
	if len(raw) < 4 || raw[0] != 0x4C {
		t.Fatal("the file is not a shell link")
	}
}

func TestDevToolsStayOffUnlessAsked(t *testing.T) {
	for _, arg := range browserArgs(0) {
		if strings.HasPrefix(arg, "--remote-debugging-port") {
			t.Fatalf("got %s", arg)
		}
	}
}

func TestRotateLogMovesOnlyAnOversizedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desktop.log")
	if err := os.WriteFile(path, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	rotateLog(path, 10)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("a small log moved: %v", err)
	}
	rotateLog(path, 3)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a large log stayed: %v", err)
	}
	if raw, err := os.ReadFile(path + ".1"); err != nil || string(raw) != "12345" {
		t.Fatalf("rotated log: %q %v", raw, err)
	}
}

func TestTrayHostPathNamesTheHostAndModule(t *testing.T) {
	hosts := []trayHost{{ID: "a"}, {ID: "b/c"}}
	for command, want := range map[int]string{
		trayHostFirst:                       "/hosts/a",
		trayHostFirst + 2:                   "/hosts/a/terminal",
		trayHostFirst + trayHostActions + 1: "/hosts/b%2Fc/monitoring",
		trayHostFirst + trayHostActions*2:   "",
		trayHostFirst + len(trayActions):    "",
		trayQuit:                            "",
	} {
		if got := trayHostPath(hosts, command); got != want {
			t.Fatalf("command %d: %q, want %q", command, got, want)
		}
	}
}

func TestBadgeMarksTheCornerAndKeepsTheRest(t *testing.T) {
	source, err := icoPNG(appIcoData, 32)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := badgedPNG(source)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := png.Decode(bytes.NewReader(source))
	after, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, _, a := after.At(23, 23).RGBA(); r>>8 != 0xE5 || g>>8 != 0x48 || a>>8 != 0xFF {
		t.Fatalf("dot color: %v", after.At(23, 23))
	}
	if after.At(8, 8) != before.At(8, 8) {
		t.Fatal("the rest of the icon changed")
	}
	if _, err := icoPNG(appIcoData, 33); err == nil {
		t.Fatal("found a size the icon does not have")
	}
}

func TestWindowsAcceptsTheBadgedIcon(t *testing.T) {
	if loadBadgedIcon() == 0 {
		t.Fatal("no icon handle")
	}
}
