//go:build windows

package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// updatePublicKey verifies every update. The panel can be reached over plain
// HTTP, so what it serves is only trusted after this signature checks out: the
// private key never leaves the machine that builds releases.
//
//go:embed update_public_key.txt
var updatePublicKey string

const maxUpdateSize = 200 << 20

// UpdateInfo is /desktop/update.json on the panel.
type UpdateInfo struct {
	Version   string `json:"version"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature"`
}

// Updater fetches new versions from the connected panel and swaps them in on
// the next start.
type Updater struct {
	mu     sync.Mutex
	state  string // idle, checking, latest, downloading, ready or failed
	target string
	path   string
	kick   chan struct{}
}

func newUpdater() *Updater { return &Updater{state: "idle", kick: make(chan struct{}, 1)} }

func (u *Updater) readyVersion() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.state == "ready" {
		return u.target
	}
	return ""
}

func (u *Updater) status() map[string]any {
	u.mu.Lock()
	defer u.mu.Unlock()
	return map[string]any{"state": u.state, "version": u.target}
}

func (u *Updater) set(state, target string) {
	u.mu.Lock()
	u.state = state
	if target != "" {
		u.target = target
	}
	u.mu.Unlock()
	ui(func() {
		if app != nil {
			app.broadcastState()
		}
	})
}

func (u *Updater) start() {
	if strings.TrimSpace(updatePublicKey) == "" {
		return
	}
	go func() {
		// Soon after the start: the interface is built in, so a client behind its
		// panel should catch up before the mismatch is felt.
		time.Sleep(5 * time.Second)
		for {
			u.check()
			select {
			case <-u.kick:
			case <-time.After(6 * time.Hour):
			}
		}
	}()
}

func (u *Updater) checkNow() {
	select {
	case u.kick <- struct{}{}:
	default:
	}
}

func (u *Updater) check() {
	origin, pin := "", ""
	done := make(chan struct{})
	ui(func() {
		if panel := app.config.currentPanel(); panel != nil {
			origin, pin = panel.URL, panel.CertPin
		}
		close(done)
	})
	<-done
	if origin == "" {
		return
	}
	u.mu.Lock()
	ready := u.state == "ready"
	u.mu.Unlock()
	if ready {
		return
	}
	u.set("checking", "")
	info, err := fetchUpdateInfo(origin, pin)
	if err != nil {
		logf("update check: %v", err)
		u.set("failed", "")
		return
	}
	if !newerVersion(info.Version, Version) {
		u.set("latest", "")
		return
	}
	u.set("downloading", info.Version)
	path, err := downloadUpdate(origin, pin, info)
	if err != nil {
		logf("update download: %v", err)
		u.set("failed", "")
		return
	}
	u.mu.Lock()
	u.path = path
	u.mu.Unlock()
	u.set("ready", info.Version)
}

func fetchUpdateInfo(origin, pin string) (*UpdateInfo, error) {
	client := http.Client{Timeout: 15 * time.Second, Transport: newPanelTransport(pin)}
	response, err := client.Get(origin + "/desktop/update.json")
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errStatus(response.StatusCode)
	}
	info := &UpdateInfo{}
	if err := json.NewDecoder(io.LimitReader(response.Body, 64*1024)).Decode(info); err != nil {
		return nil, err
	}
	return info, nil
}

type errStatus int

func (e errStatus) Error() string { return "http " + strconv.Itoa(int(e)) }

type verifyError string

func (e verifyError) Error() string { return string(e) }

// signedMessage binds the signature to both the file and its version, so an
// old build cannot be replayed as a new one.
func signedMessage(version, digest string) []byte {
	return []byte("server-panel-desktop-update\n" + version + "\n" + digest + "\n")
}

func verifyUpdate(info *UpdateInfo, digest string) error {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(updatePublicKey))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return verifyError("update key is not usable")
	}
	signature, err := base64.StdEncoding.DecodeString(info.Signature)
	if err != nil {
		return verifyError("signature is not readable")
	}
	if !strings.EqualFold(digest, info.SHA256) {
		return verifyError("download does not match its checksum")
	}
	if !ed25519.Verify(ed25519.PublicKey(key), signedMessage(info.Version, strings.ToLower(digest)), signature) {
		return verifyError("signature does not verify")
	}
	return nil
}

func downloadUpdate(origin, pin string, info *UpdateInfo) (string, error) {
	if info.Size <= 0 || info.Size > maxUpdateSize {
		return "", verifyError("update size is out of range")
	}
	// Check the metadata before spending the download on it.
	key, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(updatePublicKey))
	signature, _ := base64.StdEncoding.DecodeString(info.Signature)
	if len(key) != ed25519.PublicKeySize || !ed25519.Verify(ed25519.PublicKey(key), signedMessage(info.Version, strings.ToLower(info.SHA256)), signature) {
		return "", verifyError("signature does not verify")
	}
	client := http.Client{Timeout: 10 * time.Minute, Transport: newPanelTransport(pin)}
	response, err := client.Get(origin + "/desktop/" + exeName)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", errStatus(response.StatusCode)
	}
	path := filepath.Join(dataDir(), "update-"+info.Version+".exe")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	_, err = io.Copy(io.MultiWriter(file, hash), io.LimitReader(response.Body, maxUpdateSize))
	file.Close()
	if err != nil {
		os.Remove(path)
		return "", err
	}
	if err := verifyUpdate(info, hex.EncodeToString(hash.Sum(nil))); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

// apply swaps the verified file in. A running exe can be renamed but not
// overwritten; the leftover is removed on the next start.
func (u *Updater) apply() {
	u.mu.Lock()
	path := u.path
	u.mu.Unlock()
	if path == "" {
		return
	}
	current, err := os.Executable()
	if err != nil {
		return
	}
	old := current + ".old"
	_ = os.Remove(old)
	if err := os.Rename(current, old); err != nil {
		logf("update rename: %v", err)
		u.set("failed", "")
		return
	}
	if err := copyFile(path, current); err != nil {
		logf("update copy: %v", err)
		_ = os.Rename(old, current)
		u.set("failed", "")
		return
	}
	_ = os.Remove(path)
	app.relaunch()
}

func cleanupAfterUpdate() {
	if current, err := os.Executable(); err == nil {
		_ = os.Remove(current + ".old")
	}
}

// newerVersion compares dotted numbers. Anything unreadable is never "newer".
func newerVersion(candidate, current string) bool {
	a, ok1 := versionParts(candidate)
	b, ok2 := versionParts(current)
	if !ok1 || !ok2 {
		return false
	}
	for index := 0; index < len(a) || index < len(b); index++ {
		var x, y int
		if index < len(a) {
			x = a[index]
		}
		if index < len(b) {
			y = b[index]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func versionParts(version string) ([]int, bool) {
	fields := strings.Split(strings.TrimPrefix(strings.TrimSpace(version), "v"), ".")
	parts := make([]int, 0, len(fields))
	for _, field := range fields {
		value, err := strconv.Atoi(field)
		if err != nil {
			return nil, false
		}
		parts = append(parts, value)
	}
	return parts, len(parts) > 0
}

func hiddenProcess() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
