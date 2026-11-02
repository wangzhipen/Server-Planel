//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// A file on a server opened in a program on this computer. The page reads the
// file and writes it back (it holds the connection and the version check); the
// program keeps the copy on disk, opens it, and tells the page each time the
// person saves it.

const (
	localEditLimit = 1 << 20
	localEditPoll  = 700 * time.Millisecond
	localEditKeep  = 48 * time.Hour
)

type localEdit struct {
	id     string
	window *Window
	file   string
	stop   chan struct{}
	mu     sync.Mutex
	synced string // hash of what the server has, as far as this copy knows
}

func editsDir() string { return filepath.Join(dataDir(), "edits") }

// cleanEdits removes copies from earlier runs that nobody is editing any more.
func cleanEdits() {
	entries, err := os.ReadDir(editsDir())
	if err != nil {
		return
	}
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > localEditKeep {
			_ = os.RemoveAll(filepath.Join(editsDir(), entry.Name()))
		}
	}
}

func contentHash(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// safeFileName keeps a server's file name usable on Windows.
func safeFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimRight(name, ". ")
	if name == "" || name == "." {
		name = "file.txt"
	}
	return name
}

// openLocalEdit writes the copy and opens it; choose asks Windows which program to use.
func (a *App) openLocalEdit(w *Window, id, name, content string, choose bool) string {
	if !validEditID(id) {
		return "bad request"
	}
	if len(content) > localEditLimit {
		return "too large"
	}
	if a.edits == nil {
		a.edits = map[string]*localEdit{}
	}
	if old := a.edits[id]; old != nil {
		old.close()
	}
	dir := filepath.Join(editsDir(), id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		logf("local edit: %v", err)
		return "cannot write"
	}
	file := filepath.Join(dir, safeFileName(name))
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		logf("local edit: %v", err)
		return "cannot write"
	}
	edit := &localEdit{id: id, window: w, file: file, stop: make(chan struct{}), synced: contentHash([]byte(content))}
	a.edits[id] = edit
	go edit.watch(a)
	openInEditor(file, choose)
	return ""
}

func validEditID(id string) bool {
	if len(id) < 6 || len(id) > 40 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// openInEditor uses the program Windows has for the file's type, Notepad when
// there is none, or asks which one when the person wants to choose.
func openInEditor(file string, choose bool) {
	if choose {
		if err := exec.Command("rundll32.exe", "shell32.dll,OpenAs_RunDLL", file).Start(); err == nil {
			return
		}
	}
	r, _, _ := procShellExecuteW.Call(0, up("open"), up(file), 0, 0, swShowNormal)
	if r <= 32 {
		if err := exec.Command("notepad.exe", file).Start(); err != nil {
			logf("local edit: open: %v", err)
		}
	}
}

// watch sends the page each save. A save counts once the file has held still
// for one more look, so a program writing in pieces is read whole.
func (e *localEdit) watch(a *App) {
	ticker := time.NewTicker(localEditPoll)
	defer ticker.Stop()
	var lastMod time.Time
	var lastSize int64 = -1
	if info, err := os.Stat(e.file); err == nil {
		lastMod, lastSize = info.ModTime(), info.Size()
	}
	changed := false
	for {
		select {
		case <-e.stop:
			return
		case <-ticker.C:
		}
		info, err := os.Stat(e.file)
		if err != nil {
			// Some editors save by replacing the file; it is back in a moment.
			continue
		}
		if !info.ModTime().Equal(lastMod) || info.Size() != lastSize {
			lastMod, lastSize = info.ModTime(), info.Size()
			changed = true
			continue
		}
		if !changed {
			continue
		}
		changed = false
		if info.Size() > localEditLimit {
			ui(func() { e.tell(a, map[string]any{"error": "too large"}) })
			continue
		}
		content, err := os.ReadFile(e.file)
		if err != nil {
			continue
		}
		hash := contentHash(content)
		e.mu.Lock()
		same := hash == e.synced
		e.mu.Unlock()
		if same {
			continue
		}
		if !utf8.Valid(content) {
			ui(func() { e.tell(a, map[string]any{"error": "encoding"}) })
			continue
		}
		text := string(content)
		ui(func() { e.tell(a, map[string]any{"content": text, "hash": hash}) })
	}
}

func (e *localEdit) tell(a *App, event map[string]any) {
	if a.edits[e.id] != e || a.windows[e.window.hwnd] != e.window {
		return
	}
	event["t"] = "localEditChanged"
	event["id"] = e.id
	e.window.emit(event)
}

// markSynced records what the server now holds, so the same text is not sent again.
func (e *localEdit) markSynced(content string) {
	e.mu.Lock()
	e.synced = contentHash([]byte(content))
	e.mu.Unlock()
}

func (e *localEdit) close() {
	select {
	case <-e.stop:
	default:
		close(e.stop)
	}
}

func (a *App) stopLocalEdit(id string) {
	if edit := a.edits[id]; edit != nil {
		edit.close()
		delete(a.edits, id)
	}
}

// stopEditsOf ends a closed window's edits: nothing is left to save them.
func (a *App) stopEditsOf(w *Window) {
	for id, edit := range a.edits {
		if edit.window == w {
			edit.close()
			delete(a.edits, id)
		}
	}
}
