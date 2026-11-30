//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Copies of a panel's backups on this computer, so losing the server does
// not lose them. Every day the client fetches the newest bundle, encrypted
// with a recovery code made here (the panel keeps only its hash), opens it to
// prove it is whole, and keeps the last few. The code is sealed to this
// Windows account; the person keeps their own note of it for the day this
// computer is gone too. See docs/desktop-threat-model.md.

const (
	copyEvery       = 20 * time.Hour      // the panel makes one a day
	copyRetry       = 30 * time.Minute    // after a failure
	copyCheckEvery  = 7 * 24 * time.Hour  // stored copies are read again
	copyDrillEvery  = 30 * 24 * time.Hour // restored in a throwaway machine
	copyDrillRetry  = 24 * time.Hour      // after one that could not run
	copyMaxDownload = int64(64 << 30)     // a bundle is never larger
	copyTick        = 5 * time.Minute
	copyKeepDefault = 14
)

var copyFileName = regexp.MustCompile(`^panel-backup-[0-9]{8}T[0-9]{6}Z\.tar\.gz\.enc$`)

// copyDataName is a bundle of the recordings and stored backups.
var copyDataName = regexp.MustCompile(`^panel-files-[0-9]{8}T[0-9]{6}Z\.tar\.gz\.enc$`)

// copyState is one panel's settings and how it is going, kept as a file.
type copyState struct {
	ID      string `json:"id"` // names this computer to the panel
	Enabled bool   `json:"enabled"`
	Dir     string `json:"dir"`
	Keep    int    `json:"keep"`
	MaxGB   int    `json:"maxGb"`
	Sealed  string `json:"sealed"` // the recovery code, sealed to this Windows account
	// The newest stored copy.
	Name   string    `json:"name,omitempty"`
	SHA256 string    `json:"sha256,omitempty"`
	At     time.Time `json:"at,omitzero"`
	// The newest stored bundle of recordings and stored backups.
	FilesName   string    `json:"filesName,omitempty"`
	FilesSHA256 string    `json:"filesSha256,omitempty"`
	FilesAt     time.Time `json:"filesAt,omitzero"`
	// The last attempt, and why it failed.
	TriedAt   time.Time `json:"triedAt,omitzero"`
	Problem   string    `json:"problem,omitempty"`
	CheckedAt time.Time `json:"checkedAt,omitzero"`
	Damaged   []string  `json:"damaged,omitempty"`
	// DrillTried is also set when a drill could not run at all.
	DrillTried time.Time  `json:"drillTried,omitzero"`
	DrillSkip  string     `json:"drillSkip,omitempty"`
	Drill      *copyDrill `json:"drill,omitempty"`
}

type copyDrill struct {
	OK      bool      `json:"ok"`
	At      time.Time `json:"at"`
	File    string    `json:"file"`
	Message string    `json:"message,omitempty"`
	Tables  int       `json:"tables,omitempty"`
	told    bool
}

type panelCopies struct {
	mu     sync.Mutex
	states map[string]*copyState
	doing  map[string]string // panel -> download | check | drill
	// fetched is how far the download under way is: bytes here, bytes in all.
	fetched map[string][2]int64
	pause   time.Duration // before going on with a download that stopped
	wake    chan struct{}
	// pick asks for a folder; "" when the person closed the dialog.
	pick func(panelID string) string
	// drill restores a stored copy in a throwaway machine (panelcopy_drill.go).
	drill func(ctx context.Context, panel Panel, file, code string) (copyDrill, error)
	now   func() time.Time
}

func newPanelCopies() *panelCopies {
	return &panelCopies{states: map[string]*copyState{}, doing: map[string]string{}, fetched: map[string][2]int64{}, pause: 20 * time.Second, wake: make(chan struct{}, 1), now: time.Now}
}

var thePanelCopies = newPanelCopies()

func copyStatePath(panelID string) string {
	return filepath.Join(dataDir(), "copies", panelID+".json")
}

// state is a panel's settings; c.mu is held.
func (c *panelCopies) state(panelID string) *copyState {
	if state := c.states[panelID]; state != nil {
		return state
	}
	state := &copyState{}
	if raw, err := os.ReadFile(copyStatePath(panelID)); err == nil && json.Unmarshal(raw, state) != nil {
		logf("copies: the settings of %s cannot be read", panelID)
		*state = copyState{}
	}
	c.states[panelID] = state
	return state
}

// change updates a panel's settings and writes them.
func (c *panelCopies) change(panelID string, change func(*copyState)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	state := c.state(panelID)
	change(state)
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	path := copyStatePath(panelID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func (c *panelCopies) read(panelID string) copyState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return *c.state(panelID)
}

func (s copyState) code() (string, error) {
	sealed, err := base64.StdEncoding.DecodeString(s.Sealed)
	if err != nil {
		return "", err
	}
	plain, err := unprotectData(sealed)
	return string(plain), err
}

// folder is where a panel's copies are: their own folder in the chosen one.
func (s copyState) folder(panelID string) string { return filepath.Join(s.Dir, "ServerPanel-"+panelID) }

// copyFiles lists the stored copies, newest first (their names carry the time).
func copyFiles(dir string) []os.FileInfo { return filesNamed(dir, copyFileName) }

func filesNamed(dir string, names *regexp.Regexp) []os.FileInfo {
	entries, _ := os.ReadDir(dir)
	files := []os.FileInfo{}
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() && names.MatchString(entry.Name()) {
			files = append(files, info)
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name() > files[j].Name() })
	return files
}

// copiesToDrop says which copies go: beyond keep, or once the kept ones fill
// the space given. The newest always stays.
func copiesToDrop(files []os.FileInfo, keep int, limit int64) []string {
	drop := []string{}
	total := int64(0)
	for index, file := range files {
		total += file.Size()
		if index > 0 && (index >= keep || (limit > 0 && total > limit)) {
			drop = append(drop, file.Name())
			total -= file.Size()
		}
	}
	return drop
}

// begin claims a panel for one kind of work.
func (c *panelCopies) begin(panelID, what string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.doing[panelID] != "" {
		return false
	}
	c.doing[panelID] = what
	return true
}

func (c *panelCopies) end(panelID string) {
	c.mu.Lock()
	delete(c.doing, panelID)
	c.mu.Unlock()
}

// panelDirect asks the panel itself with the login its gateway holds. It does
// not go through the gateway's port, so copies go on while the client is
// locked: the lock keeps people out, not the backups.
func panelDirect(ctx context.Context, gateway *Gateway, method, path string, in any) (*http.Response, error) {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, gateway.route.Load().url+path, body)
	if err != nil {
		return nil, err
	}
	if in != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Origin", gateway.route.Load().url)
	gateway.addPanelCookies(request)
	response, err := gateway.RoundTrip(request)
	if err != nil {
		return nil, fmt.Errorf("the panel did not answer: %w", err)
	}
	gateway.absorbCookies(response)
	if response.StatusCode == http.StatusOK {
		return response, nil
	}
	defer response.Body.Close()
	var problem struct {
		Message string `json:"message"`
	}
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	_ = json.Unmarshal(raw, &problem)
	if problem.Message == "" {
		problem.Message = http.StatusText(response.StatusCode)
	}
	return nil, &copyRefusal{response.StatusCode, problem.Message}
}

type copyRefusal struct {
	status  int
	message string
}

func (e *copyRefusal) Error() string {
	switch e.status {
	case http.StatusUnauthorized:
		return "signed-out"
	case http.StatusForbidden:
		return "needs-admin"
	}
	return e.message
}

const copiesAPI = "/api/v8/settings/panel-backups"

type copyBundle struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// download fetches the newest bundle when there is a newer one than here.
func (c *panelCopies) download(ctx context.Context, gateway *Gateway) error {
	panelID := gateway.panel.ID
	state := c.read(panelID)
	code, err := state.code()
	if err != nil {
		return errors.New("code-unreadable")
	}
	response, err := panelDirect(ctx, gateway, http.MethodGet, copiesAPI, nil)
	if err != nil {
		return err
	}
	var list struct {
		Bundles []copyBundle `json:"bundles"`
		Files   []copyBundle `json:"files"`
	}
	err = json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&list)
	response.Body.Close()
	if err != nil {
		return fmt.Errorf("the panel's answer was not understood: %w", err)
	}
	newest := newestBundle(list.Bundles, copyFileName)
	if newest.Name == "" {
		return errors.New("no-backups")
	}
	dir := state.folder(panelID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("the folder cannot be used: %w", err)
	}
	target := filepath.Join(dir, newest.Name+".enc")
	if _, err := os.Stat(target); err == nil && newest.Name == state.Name {
		return c.downloadFiles(ctx, gateway, dir, newestBundle(list.Files, copyDataName), code)
	}
	if err := c.fetch(ctx, gateway, dir, newest, state.ID, code); err != nil {
		return err
	}
	for _, name := range copiesToDrop(copyFiles(dir), state.Keep, int64(state.MaxGB)<<30) {
		_ = os.Remove(filepath.Join(dir, name))
	}
	logf("copies: stored %s of %s", newest.Name, panelID)
	if err := c.change(panelID, func(s *copyState) {
		s.Name, s.SHA256, s.At = newest.Name, newest.SHA256, c.now()
		// A damaged one was fetched again, or dropped as too old.
		damaged := []string{}
		for _, name := range s.Damaged {
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil && name != newest.Name+".enc" {
				damaged = append(damaged, name)
			}
		}
		s.Damaged = damaged
	}); err != nil {
		return err
	}
	return c.downloadFiles(ctx, gateway, dir, newestBundle(list.Files, copyDataName), code)
}

// report tells the panel what is here.
func (c *panelCopies) report(ctx context.Context, gateway *Gateway) error {
	panelID := gateway.panel.ID
	state := c.read(panelID)
	name, _ := os.Hostname()
	files := copyFiles(state.folder(panelID))
	kept, size := 0, int64(0)
	for _, file := range files {
		damaged := false
		for _, bad := range state.Damaged {
			damaged = damaged || bad == file.Name()
		}
		if damaged {
			continue
		}
		if kept++; file.Name() == state.Name+".enc" {
			size = file.Size()
		}
	}
	in := map[string]any{"id": state.ID, "computer": name, "kept": kept, "problem": state.Problem, "name": state.Name, "sha256": state.SHA256, "size": size}
	if state.Drill != nil && !state.Drill.told {
		in["drill"] = state.Drill
	}
	response, err := panelDirect(ctx, gateway, http.MethodPost, copiesAPI+"/copies", in)
	if err != nil {
		return err
	}
	response.Body.Close()
	if state.Drill != nil {
		c.mu.Lock()
		state.Drill.told = true
		c.mu.Unlock()
	}
	return nil
}

// removed reports whether the panel no longer expects copies from here.
func removedByPanel(err error) bool {
	var refusal *copyRefusal
	return errors.As(err, &refusal) && refusal.status == http.StatusNotFound
}

// run downloads now and says how it went.
func (c *panelCopies) run(ctx context.Context, gateway *Gateway) {
	panelID := gateway.panel.ID
	if !c.begin(panelID, "download") {
		return
	}
	defer c.end(panelID)
	before := c.read(panelID)
	err := c.download(ctx, gateway)
	if !removedByPanel(err) {
		_ = c.change(panelID, func(s *copyState) {
			s.TriedAt, s.Problem = c.now(), ""
			if err != nil {
				s.Problem = err.Error()
			}
		})
		if err != nil && before.Problem != err.Error() {
			logf("copies: %s: %v", panelID, err)
		}
		err = c.report(ctx, gateway)
	}
	if removedByPanel(err) {
		logf("copies: the panel %s removed this computer", panelID)
		_ = c.change(panelID, func(s *copyState) { s.Enabled, s.Problem = false, "removed" })
	}
}

// check reads every stored copy again and names the damaged ones.
func (c *panelCopies) check(panelID string) error {
	if !c.begin(panelID, "check") {
		return errors.New("busy")
	}
	defer c.end(panelID)
	state := c.read(panelID)
	code, err := state.code()
	if err != nil {
		return errors.New("code-unreadable")
	}
	damaged := []string{}
	dir := state.folder(panelID)
	for _, file := range copyFiles(dir) {
		sum, err := verifyCopy(filepath.Join(dir, file.Name()), code)
		if err != nil || (file.Name() == state.Name+".enc" && sum != state.SHA256) {
			logf("copies: %s of %s is damaged: %v", file.Name(), panelID, err)
			damaged = append(damaged, file.Name())
		}
	}
	for _, file := range filesNamed(dir, copyDataName) {
		sum, err := verifyCopy(filepath.Join(dir, file.Name()), code)
		if err != nil || (file.Name() == state.FilesName+".enc" && sum != state.FilesSHA256) {
			logf("copies: %s of %s is damaged: %v", file.Name(), panelID, err)
			damaged = append(damaged, file.Name())
		}
	}
	return c.change(panelID, func(s *copyState) {
		s.CheckedAt, s.Damaged = c.now(), damaged
		for _, name := range damaged {
			if name == s.Name+".enc" {
				// Fetched again on the next run.
				s.Name, s.SHA256, s.At = "", "", time.Time{}
			}
			if name == s.FilesName+".enc" {
				s.FilesName, s.FilesSHA256, s.FilesAt = "", "", time.Time{}
			}
		}
	})
}

// runDrill restores the newest copy in a throwaway machine. A drill that
// cannot run here (no lab, no image, no network) is not a failed one.
func (c *panelCopies) runDrill(ctx context.Context, panel Panel) {
	if c.drill == nil || !c.begin(panel.ID, "drill") {
		return
	}
	defer c.end(panel.ID)
	state := c.read(panel.ID)
	code, err := state.code()
	if err != nil || state.Name == "" {
		return
	}
	result, err := c.drill(ctx, panel, filepath.Join(state.folder(panel.ID), state.Name+".enc"), code)
	_ = c.change(panel.ID, func(s *copyState) {
		s.DrillTried, s.DrillSkip = c.now(), ""
		if err != nil {
			s.DrillSkip = err.Error()
			return
		}
		result.At, result.File = c.now(), state.Name
		s.Drill = &result
	})
	logf("copies: drill of %s: %+v %v", panel.ID, result, err)
}

// due says what a panel needs now: "download", "check", "drill" or "".
func (s copyState) due(now time.Time, missing bool) string {
	switch {
	case !s.Enabled:
		return ""
	case s.Problem != "" || missing:
		if now.Sub(s.TriedAt) >= copyRetry {
			return "download"
		}
	case now.Sub(s.TriedAt) >= copyEvery || now.Before(s.TriedAt.Add(-time.Hour)):
		return "download"
	}
	if s.Name == "" {
		return ""
	}
	if now.Sub(s.CheckedAt) >= copyCheckEvery && now.Sub(s.At) >= time.Hour {
		return "check"
	}
	drilled := s.Drill != nil && now.Sub(s.Drill.At) < copyDrillEvery
	if !drilled && now.Sub(s.DrillTried) >= copyDrillRetry {
		return "drill"
	}
	return ""
}

// loop runs for the life of the client; gateways lists the panels.
func (c *panelCopies) loop(gateways func() []*Gateway) {
	// Starting up is busy enough.
	time.Sleep(time.Minute)
	for {
		for _, gateway := range gateways() {
			c.tend(gateway)
		}
		select {
		case <-c.wake:
		case <-time.After(copyTick):
		}
	}
}

func (c *panelCopies) tend(gateway *Gateway) {
	defer func() {
		if failure := recover(); failure != nil {
			logf("copies: %v", failure)
		}
	}()
	panelID := gateway.panel.ID
	state := c.read(panelID)
	if !state.Enabled {
		return
	}
	_, err := os.Stat(filepath.Join(state.folder(panelID), state.Name+".enc"))
	// Recordings found damaged are fetched again soon, as a backup is.
	what := state.due(c.now(), state.Name == "" || err != nil || (state.FilesName == "" && len(state.Damaged) > 0))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancel()
	switch what {
	case "download":
		c.run(ctx, gateway)
	case "check":
		if c.check(panelID) == nil && gateway.hasSession() {
			_ = c.report(ctx, gateway)
		}
	case "drill":
		if onBattery() {
			return
		}
		c.runDrill(ctx, gateway.panel)
		if gateway.hasSession() {
			_ = c.report(ctx, gateway)
		}
	}
}

// view is what the settings page shows.
func (c *panelCopies) view(panelID string) map[string]any {
	c.mu.Lock()
	state, doing, fetched := *c.state(panelID), c.doing[panelID], c.fetched[panelID]
	c.mu.Unlock()
	answer := map[string]any{"enabled": state.Enabled, "configured": state.Sealed != "", "id": state.ID, "dir": state.Dir, "keep": state.Keep, "maxGb": state.MaxGB, "name": state.Name, "problem": state.Problem, "damaged": state.Damaged, "doing": doing, "drill": state.Drill, "drillSkip": state.DrillSkip}
	for key, at := range map[string]time.Time{"at": state.At, "triedAt": state.TriedAt, "checkedAt": state.CheckedAt, "filesAt": state.FilesAt} {
		if !at.IsZero() {
			answer[key] = at
		}
	}
	if fetched[1] > 0 {
		answer["fetched"], answer["fetchTotal"] = fetched[0], fetched[1]
	}
	files, size := 0, int64(0)
	if state.Dir != "" {
		for _, file := range filesNamed(state.folder(panelID), copyDataName) {
			size += file.Size()
		}
		for _, file := range copyFiles(state.folder(panelID)) {
			files++
			size += file.Size()
		}
		answer["freeBytes"] = diskFreeMB(state.Dir) << 20
	}
	answer["files"], answer["bytes"] = files, size
	return answer
}

func copyCodeHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// serveCopies answers the settings page: GET the state, POST an action.
func (g *Gateway) serveCopies(writer http.ResponseWriter, request *http.Request) {
	c, panelID := thePanelCopies, g.panel.ID
	answer := func(value map[string]any) {
		writer.Header().Set("Content-Type", "application/json")
		writer.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(writer).Encode(value)
	}
	if request.Method == http.MethodGet {
		answer(c.view(panelID))
		return
	}
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var input struct {
		Action string `json:"action"`
		Keep   int    `json:"keep"`
		MaxGB  int    `json:"maxGb"`
	}
	if json.NewDecoder(io.LimitReader(request.Body, 16<<10)).Decode(&input) != nil {
		http.Error(writer, "invalid request", http.StatusBadRequest)
		return
	}
	if input.Keep != 0 || input.MaxGB != 0 {
		if input.Keep < 3 || input.Keep > 90 || input.MaxGB < 1 || input.MaxGB > 1024 {
			http.Error(writer, "invalid settings", http.StatusBadRequest)
			return
		}
	}
	state := c.read(panelID)
	failed := func(err error) bool {
		if err != nil {
			http.Error(writer, err.Error(), http.StatusInternalServerError)
		}
		return err != nil
	}
	switch input.Action {
	case "prepare":
		// Folder, consent and code; nothing is fetched before the panel's
		// administrator enrolled the code and the page said "start".
		if c.pick == nil {
			http.Error(writer, "refused on this computer", http.StatusForbidden)
			return
		}
		dir := c.pick(panelID)
		if dir == "" {
			answer(map[string]any{"cancelled": true})
			return
		}
		if !g.permit(writer, "panelCopy", dir) {
			return
		}
		code, err := state.code()
		if err != nil || code == "" {
			code = newRecoveryCode()
		}
		sealed, err := protectData([]byte(code))
		if failed(err) {
			return
		}
		id := state.ID
		if id == "" {
			raw := make([]byte, 12)
			_, _ = rand.Read(raw)
			id = "pc-" + hex.EncodeToString(raw)
		}
		keep, maxGB := input.Keep, input.MaxGB
		if keep == 0 {
			keep, maxGB = copyKeepDefault, 10
		}
		if failed(c.change(panelID, func(s *copyState) {
			if !strings.EqualFold(s.Dir, dir) {
				s.Name, s.SHA256, s.At = "", "", time.Time{}
				s.FilesName, s.FilesSHA256, s.FilesAt = "", "", time.Time{}
			}
			s.ID, s.Dir, s.Keep, s.MaxGB, s.Sealed = id, dir, keep, maxGB, base64.StdEncoding.EncodeToString(sealed)
		})) {
			return
		}
		name, _ := os.Hostname()
		answer(map[string]any{"id": id, "computer": name, "code": code, "codeHash": copyCodeHash(code), "dir": dir})
	case "start":
		if state.Sealed == "" || state.Dir == "" {
			http.Error(writer, "not prepared", http.StatusConflict)
			return
		}
		if failed(c.change(panelID, func(s *copyState) { s.Enabled, s.Problem, s.TriedAt = true, "", time.Time{} })) {
			return
		}
		c.poke()
		answer(c.view(panelID))
	case "settings":
		if input.Keep == 0 {
			http.Error(writer, "invalid settings", http.StatusBadRequest)
			return
		}
		if failed(c.change(panelID, func(s *copyState) { s.Keep, s.MaxGB = input.Keep, input.MaxGB })) {
			return
		}
		answer(c.view(panelID))
	case "run":
		if !state.Enabled {
			http.Error(writer, "not enabled", http.StatusConflict)
			return
		}
		go c.run(context.Background(), g)
		time.Sleep(200 * time.Millisecond)
		answer(c.view(panelID))
	case "check":
		if state.Sealed == "" {
			http.Error(writer, "not enabled", http.StatusConflict)
			return
		}
		go func() {
			if c.check(panelID) == nil && c.read(panelID).Enabled {
				_ = c.report(context.Background(), g)
			}
		}()
		time.Sleep(200 * time.Millisecond)
		answer(c.view(panelID))
	case "drill":
		if !state.Enabled {
			http.Error(writer, "not enabled", http.StatusConflict)
			return
		}
		panel := g.panel
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
			defer cancel()
			c.runDrill(ctx, panel)
			_ = c.report(ctx, g)
		}()
		time.Sleep(200 * time.Millisecond)
		answer(c.view(panelID))
	case "reveal":
		if !g.permit(writer, "panelCopyCode", "") {
			return
		}
		code, err := state.code()
		if failed(err) {
			return
		}
		answer(map[string]any{"code": code})
	case "open":
		if state.Dir != "" {
			reveal := state.folder(panelID)
			if state.Name != "" {
				reveal = filepath.Join(reveal, state.Name+".enc")
			}
			revealFile(reveal)
		}
		answer(c.view(panelID))
	case "stop":
		// Files and code stay: what was saved can still be restored.
		if !g.permit(writer, "panelCopyStop", "") {
			return
		}
		if failed(c.change(panelID, func(s *copyState) { s.Enabled, s.Problem = false, "" })) {
			return
		}
		answer(c.view(panelID))
	default:
		http.Error(writer, "unknown action", http.StatusBadRequest)
	}
}

func (c *panelCopies) poke() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// pickCopyFolder asks for the folder copies go to, from a gateway's goroutine.
func (a *App) pickCopyFolder(panelID string) string {
	chosen := make(chan string, 1)
	ui(func() {
		spec := fileDialogSpec{owner: a.ownerFor(panelID), title: a.t("选择保存面板备份的文件夹", "Choose the folder for the panel's backups"), folders: true}
		if !openDialogAsync(spec, func(paths []string) {
			if len(paths) == 1 && paths[0] != "" {
				chosen <- filepath.Clean(paths[0])
				return
			}
			chosen <- ""
		}) {
			chosen <- ""
		}
	})
	return <-chosen
}
