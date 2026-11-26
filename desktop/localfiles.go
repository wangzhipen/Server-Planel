//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// The file manager's local pane sees only folders the person picked in the
// system's folder dialog. The page names a granted folder by its id and a
// path inside it; it cannot reach anywhere else on this computer.

// LocalRoot is a folder the person let the local pane open.
type LocalRoot struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

const maxLocalRoots = 16

var grantedRoots struct {
	mu    sync.RWMutex
	roots []LocalRoot
}

func setGrantedRoots(roots []LocalRoot) {
	grantedRoots.mu.Lock()
	grantedRoots.roots = append([]LocalRoot(nil), roots...)
	grantedRoots.mu.Unlock()
}

func listGrantedRoots() []LocalRoot {
	grantedRoots.mu.RLock()
	defer grantedRoots.mu.RUnlock()
	return append([]LocalRoot(nil), grantedRoots.roots...)
}

var errOutsideRoot = errors.New("the path is outside the folder")

// resolveLocal turns a granted folder and a relative path into a path on disk
// that stays inside that folder, links included.
func resolveLocal(rootID, relative string) (string, string, error) {
	var root string
	for _, item := range listGrantedRoots() {
		if item.ID == rootID {
			root = item.Path
		}
	}
	if root == "" {
		return "", "", errors.New("this folder is no longer shared with the page")
	}
	relative = strings.ReplaceAll(relative, "/", `\`)
	if filepath.IsAbs(relative) || filepath.VolumeName(relative) != "" || strings.HasPrefix(relative, `\`) {
		return "", "", errOutsideRoot
	}
	cleanRoot := filepath.Clean(root)
	full := filepath.Join(cleanRoot, relative)
	if !within(cleanRoot, full) {
		return "", "", errOutsideRoot
	}
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return "", "", err
	}
	if real, err := filepath.EvalSymlinks(full); err == nil {
		if !within(realRoot, real) {
			return "", "", errOutsideRoot
		}
	} else if !os.IsNotExist(err) {
		return "", "", err
	}
	return cleanRoot, full, nil
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, `..\`) && !filepath.IsAbs(rel)
}

type localEntry struct {
	Name     string `json:"name"`
	Path     string `json:"path"`          // relative to the granted folder, with forward slashes
	Rel      string `json:"rel,omitempty"` // relative to the scanned directory (manifest only)
	Dir      bool   `json:"dir"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

const maxManifestEntries = 5000

var manifestSkipDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	".next":        true,
	".cache":       true,
	"__pycache__":  true,
}

var manifestSkipFiles = map[string]bool{
	".DS_Store": true,
	"Thumbs.db": true,
}

var errManifestLimit = errors.New("manifest limit reached")

// manifestLocal recursively lists regular files under a granted folder (or one
// of its subdirectories) for directory diff/sync. Noisy build/VCS directories
// and hidden/system files are skipped, and output is capped at maxManifestEntries.
func manifestLocal(rootID, relative string) ([]localEntry, bool, error) {
	root, full, err := resolveLocal(rootID, relative)
	if err != nil {
		return nil, false, err
	}
	info, err := os.Stat(full)
	if err != nil || !info.IsDir() {
		return nil, false, errors.New("not a folder")
	}
	entries := make([]localEntry, 0, 128)
	truncated := false
	walkErr := filepath.WalkDir(full, func(current string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if current == full {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if manifestSkipDirs[name] {
				return filepath.SkipDir
			}
			if fi, statErr := d.Info(); statErr == nil {
				if attrs, ok := fi.Sys().(*windows.Win32FileAttributeData); ok && attrs.FileAttributes&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM) != 0 {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if manifestSkipFiles[name] || !d.Type().IsRegular() {
			return nil
		}
		fi, statErr := d.Info()
		if statErr != nil {
			return nil
		}
		if attrs, ok := fi.Sys().(*windows.Win32FileAttributeData); ok && attrs.FileAttributes&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM) != 0 {
			return nil
		}
		if len(entries) >= maxManifestEntries {
			truncated = true
			return errManifestLimit
		}
		rootRel, _ := filepath.Rel(root, current)
		scanRel, _ := filepath.Rel(full, current)
		entries = append(entries, localEntry{
			Name:     name,
			Path:     filepath.ToSlash(rootRel),
			Rel:      filepath.ToSlash(scanRel),
			Dir:      false,
			Size:     fi.Size(),
			Modified: fi.ModTime().Unix(),
		})
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, errManifestLimit) {
		return nil, false, walkErr
	}
	sort.Slice(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].Rel) < strings.ToLower(entries[j].Rel)
	})
	return entries, truncated, nil
}

func listLocal(rootID, relative string) ([]localEntry, error) {
	root, full, err := resolveLocal(rootID, relative)
	if err != nil {
		return nil, err
	}
	items, err := os.ReadDir(full)
	if err != nil {
		return nil, err
	}
	entries := make([]localEntry, 0, len(items))
	for _, item := range items {
		info, err := item.Info()
		if err != nil {
			continue
		}
		// Hidden and system files stay out of the way, as in Explorer by default.
		if attributes, ok := info.Sys().(*windows.Win32FileAttributeData); ok && attributes.FileAttributes&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM) != 0 {
			continue
		}
		rel, _ := filepath.Rel(root, filepath.Join(full, item.Name()))
		entries = append(entries, localEntry{Name: item.Name(), Path: filepath.ToSlash(rel), Dir: item.IsDir(), Size: info.Size(), Modified: info.ModTime().Unix()})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Dir != entries[j].Dir {
			return entries[i].Dir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return entries, nil
}

func (g *Gateway) serveLocalFiles(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	query := request.URL.Query()
	if query.Get("root") == "" {
		roots := listGrantedRoots()
		answer := make([]map[string]string, 0, len(roots))
		for _, root := range roots {
			answer = append(answer, map[string]string{"id": root.ID, "name": filepath.Base(root.Path), "path": root.Path})
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"roots": answer})
		return
	}
	entries, err := listLocal(query.Get("root"), query.Get("path"))
	writer.Header().Set("Content-Type", "application/json")
	if err != nil {
		writer.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(writer).Encode(map[string]any{"error": err.Error()})
		return
	}
	_ = json.NewEncoder(writer).Encode(map[string]any{"entries": entries})
}

func (g *Gateway) serveLocalManifest(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Content-Type", "application/json")
	query := request.URL.Query()
	entries, truncated, err := manifestLocal(query.Get("root"), query.Get("path"))
	if err != nil {
		writer.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(writer).Encode(map[string]any{"error": err.Error()})
		return
	}
	_ = json.NewEncoder(writer).Encode(map[string]any{"entries": entries, "truncated": truncated})
}

// serveLocalFile hands a file in a granted folder to the page, to upload.
func (g *Gateway) serveLocalFile(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	_, full, err := resolveLocal(query.Get("root"), query.Get("path"))
	if err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}
	file, err := os.Open(full)
	if err != nil {
		http.Error(writer, "cannot open the file", http.StatusNotFound)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		http.Error(writer, "not a file", http.StatusBadRequest)
		return
	}
	writer.Header().Set("Content-Type", "application/octet-stream")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(writer, request, "", time.Time{}, file)
}

// Folders are picked off the UI thread (dialogs.go).
var procCoTaskMemFree = ole32.NewProc("CoTaskMemFree")

// addLocalRoot asks for a folder and shares it with the local pane.
func (a *App) addLocalRoot(w *Window) {
	a.pickFolderAsync(w, a.t("选择要在本机栏中打开的文件夹", "Choose a folder to open in the local pane"), func(path string) { a.addLocalRootPath(w, path) })
}

func (a *App) addLocalRootPath(w *Window, path string) {
	for _, root := range a.config.LocalRoots {
		if strings.EqualFold(root.Path, path) {
			w.emit(map[string]any{"t": "localRoots", "added": root.ID})
			return
		}
	}
	root := LocalRoot{ID: randomToken()[:12], Path: path}
	a.config.LocalRoots = append(a.config.LocalRoots, root)
	if len(a.config.LocalRoots) > maxLocalRoots {
		a.config.LocalRoots = a.config.LocalRoots[len(a.config.LocalRoots)-maxLocalRoots:]
	}
	a.config.save()
	setGrantedRoots(a.config.LocalRoots)
	w.emit(map[string]any{"t": "localRoots", "added": root.ID})
}

func (a *App) removeLocalRoot(w *Window, id string) {
	kept := a.config.LocalRoots[:0]
	for _, root := range a.config.LocalRoots {
		if root.ID != id {
			kept = append(kept, root)
		}
	}
	a.config.LocalRoots = kept
	a.config.save()
	setGrantedRoots(a.config.LocalRoots)
	w.emit(map[string]any{"t": "localRoots"})
}

// saveDestination is where a download into a granted folder goes: the name as
// given, or "name (2).ext" when that is taken.
func saveDestination(rootID, relativeDir, name string) (string, error) {
	_, dir, err := resolveLocal(rootID, relativeDir)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", errors.New("the folder does not exist")
	}
	name = cleanFileName(name)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for index := 1; index < 1000; index++ {
		candidate := name
		if index > 1 {
			candidate = stem + " (" + strconv.Itoa(index) + ")" + ext
		}
		dest := filepath.Join(dir, candidate)
		if _, err := os.Lstat(dest); os.IsNotExist(err) {
			return dest, nil
		}
	}
	return "", errors.New("too many files with this name")
}

