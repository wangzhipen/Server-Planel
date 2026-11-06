//go:build windows

package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

func TestClipboardOnlyCopiesFinishedFilesInSamePanelWindow(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "owned.txt")
	os.WriteFile(file, []byte("owned"), 0600)
	window := &Window{panelID: "panel-a", clipboardDownloads: map[string]clipboardDownload{"owned": {path: file, panelID: "panel-a"}, "other": {path: file, panelID: "panel-b"}, "directory": {path: root, panelID: "panel-a"}}}
	if got, err := window.savedClipboardPath("owned"); err != nil || got != file {
		t.Fatalf("owned %s %v", got, err)
	}
	for _, id := range []string{"other", "unknown", "directory"} {
		if _, err := window.savedClipboardPath(id); err == nil {
			t.Fatalf("accepted %s", id)
		}
	}
	if _, err := (&Window{panelID: "panel-a"}).savedClipboardPath("owned"); err == nil {
		t.Fatal("another window can copy this download")
	}
	os.Remove(file)
	if _, err := window.savedClipboardPath("owned"); err == nil {
		t.Fatal("missing file accepted")
	}
}

func TestFileDropPayloadPreservesUnicodeAndDoubleTerminator(t *testing.T) {
	want := `D:\文件 copy.txt`
	data, err := fileDropData(want)
	if err != nil || binary.LittleEndian.Uint32(data) != 20 || binary.LittleEndian.Uint32(data[16:]) != 1 {
		t.Fatalf("DROPFILES header %v", err)
	}
	var units []uint16
	for i := 20; i < len(data); i += 2 {
		units = append(units, binary.LittleEndian.Uint16(data[i:]))
	}
	if units[len(units)-1] != 0 || units[len(units)-2] != 0 || string(utf16.Decode(units[:len(units)-2])) != want {
		t.Fatal("filename or terminators corrupted")
	}
	if _, err := fileDropData("bad\x00path"); err == nil {
		t.Fatal("embedded null accepted")
	}
}
