//go:build windows

package rfbserver

import (
	"encoding/binary"
	"errors"
	"runtime"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const maxClipboardFiles = 64

var procDragQueryFile = windows.NewLazySystemDLL("shell32.dll").NewProc("DragQueryFileW")

// FilesClipboard only returns names; file reads and writes still go through
// the Agent's normal allowed-roots file channel.
func (s *gdiScreen) FilesClipboard() ([]string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !openClipboard() {
		return nil, errors.New("clipboard is busy")
	}
	defer procCloseClipboard.Call()
	handle, _, _ := procGetClipboardData.Call(15) // CF_HDROP
	if handle == 0 {
		return []string{}, nil
	}
	count, _, _ := procDragQueryFile.Call(handle, 0xffffffff, 0, 0)
	if count > maxClipboardFiles {
		return nil, errors.New("too many clipboard files")
	}
	paths := make([]string, 0, int(count))
	for i := uintptr(0); i < count; i++ {
		length, _, _ := procDragQueryFile.Call(handle, i, 0, 0)
		if length == 0 || length > 4096 {
			return nil, errors.New("invalid clipboard filename")
		}
		buffer := make([]uint16, int(length)+1)
		copied, _, _ := procDragQueryFile.Call(handle, i, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
		if copied != length {
			return nil, errors.New("clipboard filename changed")
		}
		paths = append(paths, windows.UTF16ToString(buffer))
	}
	return paths, nil
}

func (s *gdiScreen) SetFilesClipboard(paths []string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if len(paths) == 0 || len(paths) > maxClipboardFiles {
		return errors.New("invalid clipboard file count")
	}
	units := []uint16{}
	for _, path := range paths {
		if path == "" || len(path) > 4096 || strings.ContainsRune(path, 0) {
			return errors.New("invalid clipboard filename")
		}
		units = append(units, utf16.Encode([]rune(path))...)
		units = append(units, 0)
	}
	units = append(units, 0)
	data := make([]byte, 20+len(units)*2)
	binary.LittleEndian.PutUint32(data, 20)
	binary.LittleEndian.PutUint32(data[16:], 1) // DROPFILES.fWide
	for i, unit := range units {
		binary.LittleEndian.PutUint16(data[20+i*2:], unit)
	}
	handle, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(data)))
	if handle == 0 {
		return errors.New("clipboard allocation failed")
	}
	transferred := false
	defer func() {
		if !transferred {
			procGlobalFree.Call(handle)
		}
	}()
	pointer, _, _ := procGlobalLock.Call(handle)
	if pointer == 0 {
		return errors.New("clipboard memory lock failed")
	}
	copy(unsafe.Slice((*byte)(globalPointer(pointer)), len(data)), data)
	procGlobalUnlock.Call(handle)
	closeWriter, ok := openClipboardWriter()
	if !ok {
		return errors.New("clipboard is busy")
	}
	defer closeWriter()
	if ok, _, _ := procEmptyClipboard.Call(); ok == 0 {
		return errors.New("clipboard cannot be cleared")
	}
	if result, _, _ := procSetClipboardData.Call(15, handle); result == 0 {
		return errors.New("clipboard file write failed")
	}
	transferred = true
	return nil
}

func (f *followScreen) FilesClipboard() (paths []string, err error) {
	err = errClosed
	f.run(func() { paths, err = f.inner.FilesClipboard() })
	return paths, err
}
func (f *followScreen) SetFilesClipboard(paths []string) (err error) {
	err = errClosed
	f.run(func() { err = f.inner.SetFilesClipboard(paths) })
	return err
}
