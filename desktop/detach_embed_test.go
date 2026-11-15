package main

import (
	"os"
	"strings"
	"testing"
)

// "移到独立窗口" left a blank window and froze every native feature: the new
// window's view was created from inside the page's message callback, and a
// failed view left Embed waiting on the UI thread for good (found in
// acceptance, r390).
func TestDetachedWindowIsCreatedOutsideTheMessageCallbackAndFailsCleanly(t *testing.T) {
	read := func(name string) string {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(data), "\r\n", "\n")
	}
	bridge := read("bridge.go")
	commit := bridge[strings.Index(bridge, `case "windowCommit":`):]
	commit = commit[:strings.Index(commit, `case "pin":`)]
	if !strings.Contains(commit, "ui(func() {\n\t\t\topened := a.openDetached(panel, path, id)") {
		t.Fatalf("windowCommit must open the window from the UI queue:\n%s", commit)
	}
	if strings.Contains(strings.Split(commit, "ui(func()")[0], "a.openDetached(") {
		t.Fatal("windowCommit still opens the window inside the callback")
	}

	window := read("window.go")
	if !strings.Contains(window, "if !view.Embed(w.hwnd) {\n\t\tw.embedFailed()\n\t\treturn\n\t}") {
		t.Fatal("a failed Embed must close the window")
	}
	main := read("main.go")
	if !strings.Contains(main, "return a.windows[window.hwnd] == window") {
		t.Fatal("openDetached must report a window that could not be created")
	}
	if !strings.Contains(main, "log.SetOutput(file)") {
		t.Fatal("the WebView2 library's log must reach desktop.log")
	}
}
