//go:build windows

package main

import (
	"encoding/base64"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Open dialogs on a dedicated, pre-warmed STA OS thread so Windows Shell
// initialization never blocks the UI thread or WebView2.
//
// Key anti-freeze measures:
//  1. A single persistent STA thread keeps COM + Shell DLLs warm across opens
//     (and warmFileDialog() pre-loads them in the background after startup).
//  2. Show(0) avoids cross-thread HWND ownership (AttachThreadInput stalls
//     between a worker thread and WebView2's main UI thread).
//  3. SetFolder() jumps straight to a local directory (last used or Downloads)
//     and sets FOS_NOCHANGEDIR | FOS_DONTADDTORECENT | FOS_NOVALIDATE, avoiding
//     Windows Quick Access / offline SMB / cloud shell extension hangs (10-30s).

var (
	clsidFileOpenDialog = windows.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4dde, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidFileOpenDialog   = windows.GUID{Data1: 0xd57c7288, Data2: 0xd4ad, Data3: 0x4768, Data4: [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
	iidShellItem        = windows.GUID{Data1: 0x43826d1e, Data2: 0xe718, Data3: 0x42ee, Data4: [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}

	procCoUninitialize           = ole32.NewProc("CoUninitialize")
	procSHCreateItemFromParsing  = shell32.NewProc("SHCreateItemFromParsingName")
)

const (
	fosNoChangeDir     = 0x00000008
	fosPickFolders     = 0x00000020
	fosForceFileSystem = 0x00000040
	fosNoValidate      = 0x00000100
	fosAllowMulti      = 0x00000200
	fosPathMustExist   = 0x00000800
	fosFileMustExist   = 0x00001000
	fosDontAddToRecent = 0x02000000
	sigdnFileSysPath   = 0x80058000

	// IFileOpenDialog vtable slots.
	slotShow        = 3
	slotSetFileType = 4
	slotSetOptions  = 9
	slotGetOptions  = 10
	slotSetFolder   = 12
	slotSetTitle    = 17
	slotGetResult   = 20
	slotGetResults  = 27
	// IShellItem and IShellItemArray.
	slotDisplayName = 5
	slotArrayCount  = 7
	slotArrayItemAt = 8
)

// dialogOpen keeps one dialog of ours open at a time; a second click while
// the first is still loading would otherwise stack another.
var dialogOpen atomic.Bool

type fileDialogSpec struct {
	owner   uintptr
	title   string
	folders bool
	multi   bool
	// filter is a display name and a pattern list such as "*.png;*.jpg".
	filterName, filter string
	// allFilesName, when non-empty alongside filter, adds a second "*.*" filter.
	allFilesName string
	// start, when it is a folder, is where the dialog opens (else the last
	// folder picked).
	start string
}

type dialogJob struct {
	warm bool
	spec fileDialogSpec
	done func(paths []string)
}

var (
	dialogWorkerOnce sync.Once
	dialogJobs       chan dialogJob

	lastPickedMu  sync.Mutex
	lastPickedDir string
)

func startDialogWorker() {
	dialogWorkerOnce.Do(func() {
		dialogJobs = make(chan dialogJob, 4)
		go func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			procCoInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED
			defer procCoUninitialize.Call()
			for job := range dialogJobs {
				if job.warm {
					// Pre-load Shell COM DLLs in background so the first click is instant.
					if dlg := coCreate(&clsidFileOpenDialog, &iidFileOpenDialog); dlg != 0 {
						comRelease(dlg)
					}
					continue
				}
				paths := showFileDialog(job.spec)
				if len(paths) > 0 {
					dir := paths[0]
					if !job.spec.folders {
						dir = filepath.Dir(dir)
					}
					setLastPickedDir(dir)
				}
				dialogOpen.Store(false)
				if job.done != nil {
					job.done(paths)
				}
			}
		}()
	})
}

// warmFileDialog pre-loads Windows Shell COM on the dedicated dialog thread
// shortly after startup so the first upload click does not pay cold-start latency.
func warmFileDialog() {
	startDialogWorker()
	go func() {
		time.Sleep(1500 * time.Millisecond)
		select {
		case dialogJobs <- dialogJob{warm: true}:
		default:
		}
	}()
}

func setLastPickedDir(dir string) {
	dir = filepath.Clean(strings.TrimSpace(dir))
	if dir == "" {
		return
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return
	}
	lastPickedMu.Lock()
	lastPickedDir = dir
	lastPickedMu.Unlock()
}

func defaultDialogDir() string {
	lastPickedMu.Lock()
	dir := lastPickedDir
	lastPickedMu.Unlock()
	if dir != "" {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	for _, sub := range []string{"Downloads", "Desktop", "Pictures", ""} {
		cand := home
		if sub != "" {
			cand = filepath.Join(home, sub)
		}
		if info, err := os.Stat(cand); err == nil && info.IsDir() {
			return cand
		}
	}
	return ""
}

func setDialogInitialFolder(dialog uintptr, dir string) {
	if dialog == 0 || dir == "" {
		return
	}
	ptr, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return
	}
	var item uintptr
	hr, _, _ := procSHCreateItemFromParsing.Call(
		uintptr(unsafe.Pointer(ptr)),
		0,
		uintptr(unsafe.Pointer(&iidShellItem)),
		uintptr(unsafe.Pointer(&item)),
	)
	if int32(hr) < 0 || item == 0 {
		return
	}
	defer comRelease(item)
	comCall(dialog, slotSetFolder, item)
}

// openDialogAsync shows the dialog on the persistent STA thread and calls done
// on the UI thread with the chosen paths (none when cancelled).
func openDialogAsync(spec fileDialogSpec, done func(paths []string)) bool {
	return openDialogAsyncRaw(spec, func(paths []string) {
		ui(func() {
			if spec.owner != 0 {
				procSetForegroundWindow.Call(spec.owner)
			}
			done(paths)
		})
	})
}

// openDialogAsyncRaw runs done directly on the worker goroutine so heavy file
// reads (e.g., readAIImages) never block the UI thread.
func openDialogAsyncRaw(spec fileDialogSpec, done func(paths []string)) bool {
	if !dialogOpen.CompareAndSwap(false, true) {
		return false
	}
	startDialogWorker()
	dialogJobs <- dialogJob{spec: spec, done: done}
	return true
}

func showFileDialog(spec fileDialogSpec) []string {
	dialog := coCreate(&clsidFileOpenDialog, &iidFileOpenDialog)
	if dialog == 0 {
		return nil
	}
	defer comRelease(dialog)
	var options uint32
	comCall(dialog, slotGetOptions, uintptr(unsafe.Pointer(&options)))
	options |= fosForceFileSystem | fosPathMustExist | fosNoChangeDir | fosDontAddToRecent | fosNoValidate
	if spec.folders {
		options |= fosPickFolders
	} else {
		options |= fosFileMustExist
	}
	if spec.multi {
		options |= fosAllowMulti
	}
	comCall(dialog, slotSetOptions, uintptr(options))
	start := defaultDialogDir()
	if spec.start != "" {
		if info, err := os.Stat(spec.start); err == nil && info.IsDir() {
			start = spec.start
		}
	}
	setDialogInitialFolder(dialog, start)
	if title, err := windows.UTF16PtrFromString(spec.title); err == nil && spec.title != "" {
		comCall(dialog, slotSetTitle, uintptr(unsafe.Pointer(title)))
	}
	if spec.filter != "" {
		name, _ := windows.UTF16PtrFromString(spec.filterName)
		pattern, _ := windows.UTF16PtrFromString(spec.filter)
		if spec.allFilesName != "" {
			allName, _ := windows.UTF16PtrFromString(spec.allFilesName)
			allSpec, _ := windows.UTF16PtrFromString("*.*")
			filters := [2]struct{ name, spec *uint16 }{{name, pattern}, {allName, allSpec}}
			comCall(dialog, slotSetFileType, 2, uintptr(unsafe.Pointer(&filters[0])))
		} else {
			filters := [1]struct{ name, spec *uint16 }{{name, pattern}}
			comCall(dialog, slotSetFileType, 1, uintptr(unsafe.Pointer(&filters[0])))
		}
	}
	// Pass 0 as hwndOwner: owning by a window on the main UI thread triggers
	// cross-thread AttachThreadInput stalls with WebView2.
	// Unowned, it can open behind the client's window when another program
	// had the focus; it is brought to the front once it shows.
	if spec.title != "" {
		go raiseDialog(spec.title)
	}
	if hr := comCall(dialog, slotShow, 0); int32(hr) < 0 {
		return nil // cancelled (ERROR_CANCELLED) or failed
	}
	if !spec.multi {
		var item uintptr
		if hr := comCall(dialog, slotGetResult, uintptr(unsafe.Pointer(&item))); int32(hr) < 0 || item == 0 {
			return nil
		}
		defer comRelease(item)
		if path := shellItemPath(item); path != "" {
			return []string{path}
		}
		return nil
	}
	var list uintptr
	if hr := comCall(dialog, slotGetResults, uintptr(unsafe.Pointer(&list))); int32(hr) < 0 || list == 0 {
		return nil
	}
	defer comRelease(list)
	var count uint32
	comCall(list, slotArrayCount, uintptr(unsafe.Pointer(&count)))
	paths := []string{}
	for index := uint32(0); index < count; index++ {
		var item uintptr
		if hr := comCall(list, slotArrayItemAt, uintptr(index), uintptr(unsafe.Pointer(&item))); int32(hr) < 0 || item == 0 {
			continue
		}
		if path := shellItemPath(item); path != "" {
			paths = append(paths, path)
		}
		comRelease(item)
	}
	return paths
}

// raiseDialog finds the dialog by its title for up to two seconds and puts
// it in front.
func raiseDialog(title string) {
	name, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	class, _ := windows.UTF16PtrFromString("#32770")
	for range 40 {
		if hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(name))); hwnd != 0 {
			procSetForegroundWindow.Call(hwnd)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func shellItemPath(item uintptr) string {
	var name *uint16
	if hr := comCall(item, slotDisplayName, sigdnFileSysPath, uintptr(unsafe.Pointer(&name))); int32(hr) < 0 || name == nil {
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(name)))
	return windows.UTF16PtrToString(name)
}

// pickFolderAsync asks for a folder without holding the UI thread.
func (a *App) pickFolderAsync(w *Window, caption string, done func(path string)) {
	a.pickFolderAsyncFrom(w, caption, "", done)
}

// pickFolderAsyncFrom is pickFolderAsync opening in start. A dialog already
// open is brought to the front instead of doing nothing.
func (a *App) pickFolderAsyncFrom(w *Window, caption, start string, done func(path string)) {
	if dialogOpen.Load() {
		go raiseDialog(caption)
	}
	openDialogAsync(fileDialogSpec{owner: w.hwnd, title: caption, folders: true, start: start}, func(paths []string) {
		if len(paths) == 1 && paths[0] != "" {
			done(filepath.Clean(paths[0]))
		}
	})
}

// Pictures for the assistant's message box: at most four, 10 MB each, sent
// to the page as data URLs (the page shrinks them as it does dropped ones).
const (
	aiImagesMax   = 4
	aiImageLimit  = 10 << 20
	aiImageFilter = "*.png;*.jpg;*.jpeg;*.webp;*.gif"
)

func (a *App) pickAIImages(w *Window, room int) {
	room = min(max(room, 1), aiImagesMax)
	spec := fileDialogSpec{owner: w.hwnd, title: a.t("选择要发给 AI 的图片", "Choose pictures for the AI"), multi: room > 1, filterName: a.t("图片", "Pictures"), filter: aiImageFilter}
	if !openDialogAsyncRaw(spec, func(paths []string) {
		// Read & base64-encode off the UI thread so large images never stutter UI.
		images := readAIImages(paths, room)
		ui(func() {
			if spec.owner != 0 {
				procSetForegroundWindow.Call(spec.owner)
			}
			w.emit(map[string]any{"t": "aiImages", "files": images})
		})
	}) {
		w.emit(map[string]any{"t": "aiImages", "busy": true})
	}
}

type aiImage struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	DataURL string `json:"dataUrl,omitempty"`
	Error   string `json:"error,omitempty"`
}

func readAIImages(paths []string, room int) []aiImage {
	images := []aiImage{}
	for _, path := range paths {
		if len(images) >= room {
			break
		}
		name := filepath.Base(path)
		if !strings.Contains(aiImageFilter, strings.ToLower(filepath.Ext(name))) || filepath.Ext(name) == "" {
			continue
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if info.Size() > aiImageLimit {
			images = append(images, aiImage{Name: name, Error: "too_large"})
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		kind := http.DetectContentType(data)
		if !strings.HasPrefix(kind, "image/") {
			continue
		}
		images = append(images, aiImage{Name: name, Type: kind, DataURL: "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data)})
	}
	return images
}

// --- Universal fast <input type="file"> picker for WebView2 ---

type pickedFileEntry struct {
	panelID string
	path    string
	name    string
	mime    string
	size    int64
	mtime   int64
	expires time.Time
}

type pickedFileStore struct {
	mu    sync.Mutex
	items map[string]pickedFileEntry
}

var pickedFiles = &pickedFileStore{items: map[string]pickedFileEntry{}}

func (s *pickedFileStore) register(panelID, path string) (token string, meta map[string]any, ok bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", nil, false
	}
	name := filepath.Base(path)
	ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	if ct == "" {
		ct = "application/octet-stream"
	}
	tok := randomToken()
	now := time.Now()
	s.mu.Lock()
	// Opportunistically prune expired tokens.
	for k, v := range s.items {
		if now.After(v.expires) {
			delete(s.items, k)
		}
	}
	s.items[tok] = pickedFileEntry{
		panelID: panelID,
		path:    path,
		name:    name,
		mime:    ct,
		size:    info.Size(),
		mtime:   info.ModTime().UnixMilli(),
		expires: now.Add(10 * time.Minute),
	}
	s.mu.Unlock()
	return tok, map[string]any{
		"name":  name,
		"type":  ct,
		"size":  info.Size(),
		"mtime": info.ModTime().UnixMilli(),
		"url":   "/__local/picked/" + tok,
	}, true
}

func (s *pickedFileStore) take(panelID, token string) (pickedFileEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.items[token]
	if !ok {
		return pickedFileEntry{}, false
	}
	if time.Now().After(entry.expires) || entry.panelID != panelID {
		if time.Now().After(entry.expires) {
			delete(s.items, token)
		}
		return pickedFileEntry{}, false
	}
	delete(s.items, token)
	return entry, true
}

// acceptToFilter converts an HTML <input accept="..."> attribute into a Windows
// IFileOpenDialog pattern string (e.g. "*.png;*.jpg;*.webp").
func acceptToFilter(accept string) string {
	parts := strings.Split(accept, ",")
	seen := map[string]bool{}
	out := []string{}
	add := func(pat string) {
		if !seen[pat] {
			seen[pat] = true
			out = append(out, pat)
		}
	}
	for _, raw := range parts {
		p := strings.ToLower(strings.TrimSpace(raw))
		if p == "" || p == "*/*" {
			continue
		}
		switch {
		case strings.HasPrefix(p, "."):
			ext := strings.TrimLeft(p, ".")
			if ext != "" && !strings.ContainsAny(ext, "*?; /\\") {
				add("*." + ext)
			}
		case p == "image/*":
			for _, ext := range []string{"*.png", "*.jpg", "*.jpeg", "*.webp", "*.gif", "*.avif", "*.svg", "*.ico", "*.bmp"} {
				add(ext)
			}
		case p == "text/*":
			for _, ext := range []string{"*.txt", "*.csv", "*.tsv", "*.log", "*.json", "*.yaml", "*.yml", "*.conf", "*.md"} {
				add(ext)
			}
		case p == "application/json":
			add("*.json")
		case p == "application/zip":
			add("*.zip")
		}
	}
	return strings.Join(out, ";")
}

// pickFilesForInput replaces WebView2's blocking <input type="file"> dialog
// with our fast, pre-warmed native dialog and exposes chosen files through
// one-time panel-scoped loopback URLs.
func (a *App) pickFilesForInput(w *Window, reqID, accept string, multi bool) {
	filter := acceptToFilter(accept)
	filterName := a.t("支持的文件", "Supported files")
	if strings.Contains(strings.ToLower(accept), "image/") || strings.Contains(strings.ToLower(accept), ".png") {
		filterName = a.t("图片文件", "Image files")
	}
	spec := fileDialogSpec{
		owner:        w.hwnd,
		title:        a.t("选择文件", "Choose files"),
		multi:        multi,
		filterName:   filterName,
		filter:       filter,
		allFilesName: a.t("所有文件", "All files"),
	}
	panelID := w.panelID
	if !openDialogAsyncRaw(spec, func(paths []string) {
		metas := make([]map[string]any, 0, len(paths))
		for _, p := range paths {
			if _, meta, ok := pickedFiles.register(panelID, p); ok {
				metas = append(metas, meta)
			}
		}
		ui(func() {
			if spec.owner != 0 {
				procSetForegroundWindow.Call(spec.owner)
			}
			w.emit(map[string]any{"t": "pickedFiles", "id": reqID, "files": metas})
		})
	}) {
		w.emit(map[string]any{"t": "pickedFiles", "id": reqID, "busy": true, "files": []any{}})
	}
}
