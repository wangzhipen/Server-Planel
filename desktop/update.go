//go:build windows

package main

import (
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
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

const (
	maxUpdateSize = 200 << 20
	betaExeName   = "ServerPanel-beta.exe"
	// How long a new version gets to show its interface before it is taken back.
	updateProofTime = 90 * time.Second
	// The regular check, and the least time between two checks prompted by
	// coming back to the window.
	updateCheckEvery = 3 * time.Minute
	updateCheckGap   = time.Minute
)

// UpdateInfo is /desktop/update.json on the panel.
type UpdateInfo struct {
	Version   string `json:"version"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature"`
	file      string
}

// NoteItem is one change in a release; Area is panel, agent or client.
type NoteItem struct {
	Area string `json:"area"`
	ZH   string `json:"zh"`
	EN   string `json:"en"`
}

// ReleaseNote is one release in the panel's /desktop/changelog.json.
type ReleaseNote struct {
	Release int        `json:"release"`
	Date    string     `json:"date"`
	Items   []NoteItem `json:"items"`
}

// Updater looks for new versions on the connected panel every few minutes.
// A new version is offered with what changed; once the user chooses to take
// it, it is downloaded, verified and switched to without them restarting.
type Updater struct {
	mu     sync.Mutex
	state  string // idle, checking, latest, available, downloading, ready or failed
	target string
	path   string
	info   *UpdateInfo
	notes  []ReleaseNote
	// notesFailed: the notes could not be fetched, which the dialog says
	// instead of "no notes" (B9-03).
	notesFailed bool
	// failedDownload: the last failure was the download, not the check.
	failedDownload bool
	kick           chan struct{}
	// lastCheck is when the last check began; announced is the last version
	// the tray said was available, so each is announced once.
	lastCheck time.Time
	announced string
	// waitingFor is how many downloads a ready update waits on before it
	// restarts the client.
	waitingFor int
	// minVersion is the oldest client the panel works with; below it the
	// update is taken without asking.
	minVersion string
	required   bool
	applying   bool
}

// resumeAfterDownloads switches to a ready update once the last download
// it was waiting on has ended.
func (u *Updater) resumeAfterDownloads(remaining int) {
	u.mu.Lock()
	waiting := u.state == "ready" && u.waitingFor > 0
	if waiting {
		u.waitingFor = remaining
	}
	u.mu.Unlock()
	if !waiting {
		return
	}
	if remaining == 0 {
		u.apply()
		return
	}
	u.set("ready", "")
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

// snapshot is the state and the version it is about, for the tray menu.
func (u *Updater) snapshot() (string, string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.state, u.target
}

func (u *Updater) status() map[string]any {
	u.mu.Lock()
	defer u.mu.Unlock()
	notes := u.notes
	if notes == nil {
		notes = []ReleaseNote{}
	}
	return map[string]any{"state": u.state, "version": u.target, "notes": notes, "notesFailed": u.notesFailed, "downloadFailed": u.failedDownload, "waitingFor": u.waitingFor, "required": u.required, "minVersion": u.minVersion}
}

func (u *Updater) set(state, target string) {
	u.mu.Lock()
	u.state = state
	if target != "" {
		u.target = target
	}
	u.mu.Unlock()
	u.broadcast()
}

// broadcast tells the open windows the update state.
func (u *Updater) broadcast() {
	ui(func() {
		if app != nil {
			app.broadcastState()
		}
	})
}

func (u *Updater) start() {
	if keys, err := parseUpdatePublicKeys(updatePublicKey); err != nil || len(keys) == 0 {
		return
	}
	go func() {
		// Soon after the start: the interface is built in, so a client behind its
		// panel should catch up before the mismatch is felt.
		time.Sleep(5 * time.Second)
		for {
			u.check()
			// Often enough that a panel release reaches the client within
			// minutes even when nothing else prompts a check (see checkSoon).
			wait := updateCheckEvery
			select {
			case <-u.kick:
			case <-time.After(wait):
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

// checkSoon checks now unless one ran a moment ago: the window coming to
// the front, the network changing or the panel answering again after a gap
// (a panel release restarts it) are when a new version is most likely.
func (u *Updater) checkSoon() {
	u.mu.Lock()
	recent := time.Since(u.lastCheck) < updateCheckGap
	u.mu.Unlock()
	if !recent {
		u.checkNow()
	}
}

// shouldAnnounce says whether version is new to the tray, and remembers it.
func (u *Updater) shouldAnnounce(version string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if version == "" || version == u.announced {
		return false
	}
	u.announced = version
	return true
}

func (u *Updater) check() {
	origin, pin, channel, skip, source := "", "", "", "", ""
	done := make(chan struct{})
	ui(func() {
		if panel := app.config.currentPanel(); panel != nil {
			origin, pin = panel.URL, panel.CertPin
		}
		channel, skip = app.config.UpdateChannel, app.config.SkipVersion
		source = app.config.UpdateSource
		close(done)
	})
	<-done
	if origin == "" {
		return
	}
	u.mu.Lock()
	u.lastCheck = time.Now()
	busy := u.state == "ready" || u.state == "downloading"
	offered := u.state == "available"
	u.mu.Unlock()
	if busy {
		return
	}
	// A version on offer stays on offer while a later check fails.
	if !offered {
		u.set("checking", "")
	}
	compat, err := fetchPanelCompat(origin, pin)
	if err != nil {
		logf("update compat: %v", err)
	}
	required := belowMinimum(Version, compat.MinClient)
	u.mu.Lock()
	u.minVersion, u.required = compat.MinClient, required
	u.mu.Unlock()
	from, fromPin := updateOrigin(origin, pin, source)
	info, err := fetchChannelInfo(from, fromPin, channel)
	if err != nil {
		logf("update check: %v", err)
		if !offered {
			u.set("failed", "")
		}
		return
	}
	// A version gone back from is skipped, unless the panel no longer works
	// with this one.
	if !newerVersion(info.Version, Version) || (info.Version == skip && !required) {
		u.mu.Lock()
		u.info, u.notes, u.failedDownload = nil, nil, false
		u.mu.Unlock()
		u.set("latest", "")
		return
	}
	notes, err := fetchNotes(from, fromPin, releaseOf(Version), releaseOf(info.Version))
	if err != nil {
		logf("update notes: %v", err)
	}
	u.mu.Lock()
	// A download started while this check ran (the user's, or the one an
	// earlier check took): leave it be rather than offer the version again.
	if u.state == "downloading" || u.state == "ready" {
		u.mu.Unlock()
		return
	}
	u.info, u.notes, u.notesFailed, u.failedDownload = info, notes, err != nil, false
	u.state, u.target = "available", info.Version
	u.mu.Unlock()
	u.broadcast()
	if required && info.Version != skip {
		// The panel no longer works with this client: take the update now.
		logf("update %s required: this client %s is older than the panel's minimum %s", info.Version, Version, compat.MinClient)
		go u.download()
		return
	}
	if required {
		// It was taken and could not start here: taking it again by itself
		// would restart the client every few minutes. It stays on offer.
		logf("update %s required but it did not start here before; waiting for the user", info.Version)
	}
	if u.shouldAnnounce(info.Version) {
		ui(func() {
			if app != nil && app.tray != nil {
				app.tray.clickPath, app.tray.clickWindow = updateClickPath, nil
				app.tray.balloon("Server Panel", fmt.Sprintf(app.t("客户端有新版本 %s，打开窗口可查看更新内容并一键更新，不用退出重开。", "Client version %s is available: open the window to see what changed and update in one click, without quitting."), info.Version), niifInfo)
			}
		})
	}
}

// download fetches the version on offer and, once it verifies, switches to
// it. The user asked for it, so nothing else needs confirming.
func (u *Updater) download() {
	// Claim the download before anything else: a check that ends while this
	// one starts must not start a second download of the same file (two of
	// them fought over the file and both failed).
	u.mu.Lock()
	info := u.info
	ok := info != nil && (u.state == "available" || u.state == "failed")
	if ok {
		u.state = "downloading"
	}
	u.mu.Unlock()
	if !ok {
		return
	}
	origin, pin := "", ""
	done := make(chan struct{})
	ui(func() {
		if panel := app.config.currentPanel(); panel != nil {
			origin, pin = panel.URL, panel.CertPin
		}
		origin, pin = updateOrigin(origin, pin, app.config.UpdateSource)
		close(done)
	})
	<-done
	if origin == "" {
		u.set("available", "")
		return
	}
	u.set("downloading", info.Version)
	path, err := downloadUpdate(origin, pin, info)
	if err != nil {
		logf("update download: %v", err)
		u.mu.Lock()
		u.failedDownload = true
		u.mu.Unlock()
		u.set("failed", "")
		return
	}
	u.mu.Lock()
	u.path = path
	u.mu.Unlock()
	u.set("ready", info.Version)
	ui(u.apply)
}

// fetchNotes is what changed for the client (its own changes and the panel
// pages built into it) after release from, up to release to.
func fetchNotes(origin, pin string, from, to int) ([]ReleaseNote, error) {
	client := http.Client{Timeout: 45 * time.Second, Transport: newPanelTransport(pin)}
	request, err := http.NewRequest(http.MethodGet, origin+"/desktop/changelog.json", nil)
	if err != nil {
		return nil, err
	}
	// The panel transport turns off automatic compression (it proxies
	// bodies as they are), so ask for gzip here: the notes are ~190 KB and
	// timed out on a slow server link (B9-03).
	request.Header.Set("Accept-Encoding", "gzip")
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errStatus(response.StatusCode)
	}
	var body io.Reader = response.Body
	if response.Header.Get("Content-Encoding") == "gzip" {
		unzipped, err := gzip.NewReader(response.Body)
		if err != nil {
			return nil, err
		}
		defer unzipped.Close()
		body = unzipped
	}
	var all []ReleaseNote
	if err := json.NewDecoder(io.LimitReader(body, 4<<20)).Decode(&all); err != nil {
		return nil, err
	}
	return pickNotes(all, from, to), nil
}

func pickNotes(all []ReleaseNote, from, to int) []ReleaseNote {
	notes := []ReleaseNote{}
	for _, entry := range all {
		if entry.Release <= from || (to > 0 && entry.Release > to) {
			continue
		}
		items := []NoteItem{}
		for _, item := range entry.Items {
			if item.Area == "client" || item.Area == "panel" {
				items = append(items, item)
			}
		}
		if len(items) > 0 && len(notes) < 30 {
			notes = append(notes, ReleaseNote{Release: entry.Release, Date: entry.Date, Items: items})
		}
	}
	return notes
}

// releaseOf is the release number in a client version: 325 in "2.0.325".
func releaseOf(version string) int {
	parts, ok := versionParts(version)
	if !ok || len(parts) < 3 {
		return 0
	}
	return parts[len(parts)-1]
}

// fetchChannelInfo is what this client should be on. The beta channel follows
// whichever is newer, so its users are never behind the stable version.
func fetchChannelInfo(origin, pin, channel string) (*UpdateInfo, error) {
	stable, err := fetchUpdateInfo(origin, pin, "update.json")
	if stable != nil {
		stable.file = exeName
	}
	if channel != "beta" {
		return stable, err
	}
	beta, betaErr := fetchUpdateInfo(origin, pin, "update-beta.json")
	if betaErr != nil {
		return stable, err
	}
	beta.file = betaExeName
	return pickChannel(stable, beta), nil
}

func pickChannel(stable, beta *UpdateInfo) *UpdateInfo {
	if stable == nil || newerVersion(beta.Version, stable.Version) {
		return beta
	}
	return stable
}

func fetchUpdateInfo(origin, pin, name string) (*UpdateInfo, error) {
	client := http.Client{Timeout: 15 * time.Second, Transport: newPanelTransport(pin)}
	response, err := client.Get(origin + "/desktop/" + name)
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

// parseUpdatePublicKeys decodes one or more base64-encoded Ed25519 public keys
// from update_public_key.txt (one per line, ignoring blank lines and '#'
// comments) so desktop updates support smooth dual-key rotation windows.
func parseUpdatePublicKeys(text string) ([]ed25519.PublicKey, error) {
	var keys []ed25519.PublicKey
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(line)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return nil, verifyError("update key is not usable")
		}
		keys = append(keys, ed25519.PublicKey(raw))
	}
	if len(keys) == 0 {
		return nil, verifyError("update key is not usable")
	}
	return keys, nil
}

func verifyUpdate(info *UpdateInfo, digest string) error {
	keys, err := parseUpdatePublicKeys(updatePublicKey)
	if err != nil {
		return err
	}
	signature, err := base64.StdEncoding.DecodeString(info.Signature)
	if err != nil {
		return verifyError("signature is not readable")
	}
	if !strings.EqualFold(digest, info.SHA256) {
		return verifyError("download does not match its checksum")
	}
	msg := signedMessage(info.Version, strings.ToLower(digest))
	for _, key := range keys {
		if ed25519.Verify(key, msg, signature) {
			return nil
		}
	}
	return verifyError("signature does not verify")
}

func downloadUpdate(origin, pin string, info *UpdateInfo) (string, error) {
	if info.Size <= 0 || info.Size > maxUpdateSize {
		return "", verifyError("update size is out of range")
	}
	// Check the metadata before spending the download on it.
	if err := verifyUpdate(info, info.SHA256); err != nil {
		return "", err
	}
	path := filepath.Join(dataDir(), "update-"+info.Version+".exe")
	// Already fetched on an earlier run that wasn't restarted into it.
	if digest, err := fileDigest(path); err == nil && verifyUpdate(info, digest) == nil {
		return path, nil
	}
	// An interrupted download (network, sleep, power) carries on from where
	// it stopped the next time.
	part := path + ".part"
	client := &http.Client{Timeout: 10 * time.Minute, Transport: newPanelTransport(pin)}
	digest, err := fetchResumable(client, origin+"/desktop/"+info.file, part, info.Size)
	if err != nil {
		return "", err
	}
	if err := verifyUpdate(info, digest); err != nil {
		os.Remove(part)
		return "", err
	}
	if err := os.Rename(part, path); err != nil {
		return "", err
	}
	return path, nil
}

func fileDigest(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// updatePendingPath exists from the swap until the new version proves it runs.
func updatePendingPath() string { return filepath.Join(dataDir(), "update-pending") }

// apply swaps the verified file in and starts it. A running exe can be renamed
// but not overwritten, so this process carries on from the renamed file, without
// windows, until the new version proves itself: a version that can't start can't
// take itself back.
func (u *Updater) apply() {
	u.mu.Lock()
	if u.applying {
		u.mu.Unlock()
		return
	}
	path, target, info := u.path, u.target, u.info
	if path == "" {
		u.mu.Unlock()
		return
	}
	// A restart now would cut the downloads under way: switch once they end.
	if count := len(app.downloads); count > 0 {
		u.waitingFor = count
		u.mu.Unlock()
		logf("update %s waits for %d downloads", target, count)
		u.set("ready", target)
		return
	}
	u.waitingFor = 0
	u.applying = true
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.applying = false
		u.mu.Unlock()
	}()
	current, err := os.Executable()
	if err != nil {
		return
	}
	staged, err := stageExecutable(path, current)
	if err != nil {
		logf("update copy: %v", err)
		u.set("failed", "")
		return
	}
	if info == nil {
		logf("update verify: missing update metadata")
		_ = os.Remove(staged)
		u.set("failed", "")
		return
	}
	digest, err := fileDigest(staged)
	if err == nil {
		err = verifyUpdate(info, digest)
	}
	if err != nil {
		logf("update verify staged failed: %v", err)
		_ = os.Remove(staged)
		u.set("failed", "")
		return
	}
	if err := switchExecutable(current, staged); err != nil {
		logf("update rename: %v", err)
		_ = os.Remove(staged)
		u.set("failed", "")
		return
	}
	_ = os.Remove(path)
	if err := os.WriteFile(updatePendingPath(), []byte(target), 0o600); err != nil {
		logf("update pending: %v", err)
	}
	app.config.PrevVersion = Version
	app.relaunch(func(command *exec.Cmd) {
		if command == nil {
			takeBackUpdate(target)
			return
		}
		watchUpdate(command, target)
	})
}

// watchUpdate waits for the new version's interface to come up, and takes the
// version back if the program ends or nothing has come up in time.
func watchUpdate(command *exec.Cmd, target string) {
	ended := make(chan struct{})
	go func() {
		_ = command.Wait()
		close(ended)
	}()
	deadline := time.After(updateProofTime)
	for {
		select {
		case <-ended:
			if updateProved() {
				return
			}
			logf("update %s ended before showing its interface", target)
			takeBackUpdate(target)
			return
		case <-deadline:
			if updateProved() {
				return
			}
			logf("update %s showed no interface in %s", target, updateProofTime)
			_ = command.Process.Kill()
			<-ended
			takeBackUpdate(target)
			return
		case <-time.After(500 * time.Millisecond):
			if updateProved() {
				logf("update %s is running", target)
				return
			}
		}
	}
}

func updateProved() bool {
	_, err := os.Stat(updatePendingPath())
	return os.IsNotExist(err)
}

// takeBackUpdate runs in the old version, from the file it was renamed to.
func takeBackUpdate(target string) {
	current, err := os.Executable()
	if err != nil {
		return
	}
	// Windows may name either path for a renamed program: this one is the .old file.
	original := strings.TrimSuffix(current, ".old")
	_ = os.Remove(original + ".bad")
	if err := os.Rename(original, original+".bad"); err != nil {
		logf("update take back: %v", err)
	}
	if err := os.Rename(original+".old", original); err != nil {
		logf("update take back: %v", err)
		return
	}
	_ = os.Remove(updatePendingPath())
	config := loadConfig()
	config.SkipVersion, config.RolledBack, config.PrevVersion = target, target, ""
	config.save()
	if err := relaunchCommand(original).Start(); err != nil {
		logf("update take back: %v", err)
	}
}

// markRunning is the new version's proof, once its interface has come up.
func (u *Updater) markRunning() {
	if updateProved() {
		return
	}
	_ = os.Remove(updatePendingPath())
	go func() {
		// The old version leaves once it sees this, and only then frees its file.
		time.Sleep(3 * time.Second)
		cleanupAfterUpdate()
	}()
}

// cleanupAfterUpdate keeps the version before this one, to go back to by hand.
func cleanupAfterUpdate() {
	current, err := os.Executable()
	if err != nil {
		return
	}
	_ = os.Remove(current + ".bad")
	removeOldDownloads()
	if !updateProved() {
		return
	}
	if _, err := os.Stat(current + ".old"); err != nil {
		return
	}
	_ = os.Remove(current + ".prev")
	_ = os.Rename(current+".old", current+".prev")
}

// removeOldDownloads drops fetched updates this version has already passed.
func removeOldDownloads() {
	files, _ := filepath.Glob(filepath.Join(dataDir(), "update-*.exe"))
	parts, _ := filepath.Glob(filepath.Join(dataDir(), "update-*.exe.part"))
	for _, file := range append(files, parts...) {
		version := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(file), "update-"), ".part"), ".exe")
		if !newerVersion(version, Version) {
			_ = os.Remove(file)
		}
	}
}

// canRollBack says there is an earlier version to go back to.
func canRollBack() bool {
	current, err := os.Executable()
	if err != nil {
		return false
	}
	_, err = os.Stat(current + ".prev")
	return err == nil && app.config.PrevVersion != ""
}

// rollBack goes back to the version before this one, and doesn't come back to
// this one by itself.
func (u *Updater) rollBack() {
	if !canRollBack() {
		return
	}
	text := fmt.Sprintf(app.t("退回到上一个版本 %s 吗？客户端会重启，之后不再自动更新到 %s。", "Go back to the previous version, %s? The client restarts and won't update to %s by itself again."), app.config.PrevVersion, Version)
	if messageBox(0, text, "Server Panel", mbYesNo|mbIconWarn) != idYes {
		return
	}
	current, err := os.Executable()
	if err != nil {
		return
	}
	_ = os.Remove(current + ".bad")
	if err := os.Rename(current, current+".bad"); err != nil {
		logf("roll back: %v", err)
		return
	}
	if err := os.Rename(current+".prev", current); err != nil {
		logf("roll back: %v", err)
		_ = os.Rename(current+".bad", current)
		return
	}
	logf("rolled back from %s to %s", Version, app.config.PrevVersion)
	app.config.SkipVersion, app.config.PrevVersion = Version, ""
	app.relaunch(nil)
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
