//go:build windows

package main

import (
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Open dialogs off the UI thread. The first time a process opens a shell
// dialog, Windows loads the shell namespace (drives, network places, shell
// extensions), which can take many seconds; on the UI thread that froze the
// whole window, the panel page included. Each dialog runs on its own locked
// OS thread with its own COM apartment, and its result comes back to the UI
// thread through ui(). The dialog is the modern Explorer-style one
// (IFileOpenDialog).

var (
	clsidFileOpenDialog = windows.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4dde, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidFileOpenDialog   = windows.GUID{Data1: 0xd57c7288, Data2: 0xd4ad, Data3: 0x4768, Data4: [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
	procCoUninitialize  = ole32.NewProc("CoUninitialize")
)

const (
	fosPickFolders     = 0x00000020
	fosForceFileSystem = 0x00000040
	fosAllowMulti      = 0x00000200
	fosPathMustExist   = 0x00000800
	fosFileMustExist   = 0x00001000
	sigdnFileSysPath   = 0x80058000

	// IFileOpenDialog vtable slots.
	slotShow        = 3
	slotSetFileType = 4
	slotSetOptions  = 9
	slotGetOptions  = 10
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
}

// openDialogAsync shows the dialog on its own thread and calls done on the
// UI thread with the chosen paths (none when cancelled). It returns false
// when another dialog is still open.
func openDialogAsync(spec fileDialogSpec, done func(paths []string)) bool {
	if !dialogOpen.CompareAndSwap(false, true) {
		return false
	}
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		procCoInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED
		paths := showFileDialog(spec)
		procCoUninitialize.Call()
		dialogOpen.Store(false)
		ui(func() { done(paths) })
	}()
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
	options |= fosForceFileSystem | fosPathMustExist
	if spec.folders {
		options |= fosPickFolders
	} else {
		options |= fosFileMustExist
	}
	if spec.multi {
		options |= fosAllowMulti
	}
	comCall(dialog, slotSetOptions, uintptr(options))
	if title, err := windows.UTF16PtrFromString(spec.title); err == nil && spec.title != "" {
		comCall(dialog, slotSetTitle, uintptr(unsafe.Pointer(title)))
	}
	if spec.filter != "" {
		name, _ := windows.UTF16PtrFromString(spec.filterName)
		pattern, _ := windows.UTF16PtrFromString(spec.filter)
		filters := [1]struct{ name, spec *uint16 }{{name, pattern}}
		comCall(dialog, slotSetFileType, 1, uintptr(unsafe.Pointer(&filters[0])))
	}
	if hr := comCall(dialog, slotShow, spec.owner); int32(hr) < 0 {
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
	openDialogAsync(fileDialogSpec{owner: w.hwnd, title: caption, folders: true}, func(paths []string) {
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
	if !openDialogAsync(spec, func(paths []string) { w.emit(map[string]any{"t": "aiImages", "files": readAIImages(paths, room)}) }) {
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
