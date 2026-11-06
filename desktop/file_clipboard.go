//go:build windows

package main

import (
	"encoding/binary"
	"errors"
	"os"
	"strings"
	"unicode/utf16"
	"unsafe"
)

type clipboardDownload struct{ path, panelID string }

func (w *Window) savedClipboardPath(id string) (string, error) {
	entry, ok := w.clipboardDownloads[id]
	if !ok || entry.panelID != w.panelID {
		return "", errors.New("download is outside this panel window")
	}
	info, err := os.Lstat(entry.path)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("saved download unavailable")
	}
	return entry.path, nil
}

func fileDropData(path string) ([]byte, error) {
	if path == "" || strings.ContainsRune(path, 0) || len(path) > 32768 {
		return nil, errors.New("invalid clipboard filename")
	}
	units := append(utf16.Encode([]rune(path)), 0, 0)
	data := make([]byte, 20+len(units)*2)
	binary.LittleEndian.PutUint32(data, 20)
	binary.LittleEndian.PutUint32(data[16:], 1)
	for i, unit := range units {
		binary.LittleEndian.PutUint16(data[20+2*i:], unit)
	}
	return data, nil
}

func (w *Window) copySavedDownload(id string) {
	failure := func() {
		w.emit(map[string]any{"t": "copySavedFile", "id": id, "success": false, "error": w.app.t("文件无法复制，请确认文件仍存在且剪贴板未被占用", "Cannot copy the file; check that it exists and the clipboard is available")})
	}
	path, err := w.savedClipboardPath(id)
	if err != nil {
		failure()
		return
	}
	data, err := fileDropData(path)
	if err != nil {
		failure()
		return
	}
	open := user32.NewProc("OpenClipboard")
	closeBoard := user32.NewProc("CloseClipboard")
	if ok, _, _ := open.Call(w.hwnd); ok == 0 {
		failure()
		return
	}
	defer closeBoard.Call()
	alloc := kernel32.NewProc("GlobalAlloc")
	free := kernel32.NewProc("GlobalFree")
	handle, _, _ := alloc.Call(2, uintptr(len(data)))
	if handle == 0 {
		failure()
		return
	}
	transferred := false
	defer func() {
		if !transferred {
			free.Call(handle)
		}
	}()
	pointer, _, _ := kernel32.NewProc("GlobalLock").Call(handle)
	if pointer == 0 {
		failure()
		return
	}
	// GlobalLock is Windows-owned memory, never a Go-heap pointer.
	address := *(*unsafe.Pointer)(unsafe.Pointer(&pointer))
	copy(unsafe.Slice((*byte)(address), len(data)), data)
	kernel32.NewProc("GlobalUnlock").Call(handle)
	if ok, _, _ := user32.NewProc("EmptyClipboard").Call(); ok == 0 {
		failure()
		return
	}
	if ok, _, _ := user32.NewProc("SetClipboardData").Call(15, handle); ok == 0 {
		failure()
		return
	}
	transferred = true
	w.emit(map[string]any{"t": "copySavedFile", "id": id, "success": true})
}
