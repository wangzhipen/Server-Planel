//go:build windows

package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoteScriptsOpenAsTextNeverThroughOpenAssociation(t *testing.T) {
	for _, name := range []string{"run.cmd", "run.bat", "run.ps1", "run.exe", "link.lnk", "config.yaml"} {
		file := filepath.Join(t.TempDir(), localEditName(name, false))
		command := editorCommand(file, false)
		if !strings.EqualFold(filepath.Base(command.Path), "notepad.exe") || len(command.Args) != 2 || command.Args[1] != file {
			t.Fatalf("remote %s can execute through association: %v", name, command.Args)
		}
		if filepath.Ext(localEditName(name, true)) != ".txt" {
			t.Fatalf("chooser received executable suffix: %s", name)
		}
	}
}

func TestLocalEditRejectsBinaryAndBrokenEncoding(t *testing.T) {
	for _, content := range [][]byte{[]byte("x\x00y"), []byte("x\uFFFDy"), {0xff, 0xfe}} {
		if editableText(content) {
			t.Fatalf("unsafe editor content accepted: %q", content)
		}
	}
	if !editableText([]byte("你好\n123")) {
		t.Fatal("UTF-8 text rejected")
	}
}

func TestDetachCapacityReservedBeforeHandoff(t *testing.T) {
	a := &App{config: &Config{}}
	w := &Window{panel: &Panel{ID: "fixture"}}
	for _, id := range []string{"da", "db", "dc", "dd", "de", "df", "dg", "dh"} {
		if !a.prepareDetach(w, id) {
			t.Fatalf("capacity refused: %s", id)
		}
	}
	if a.prepareDetach(w, "di") || a.prepareDetach(w, "da") {
		t.Fatal("overflow or duplicate reservation accepted")
	}
	delete(a.detachPending, "da")
	a.config.Detached = []DetachedWindow{{ID: "da"}}
	if a.prepareDetach(w, "da") || a.prepareDetach(w, "di") {
		t.Fatal("persisted windows not counted with reservations")
	}
}
