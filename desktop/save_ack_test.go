package main

import (
	"os"
	"strings"
	"testing"
)

// A file download the native side never answered was lost without a word
// (found in acceptance, r390). The client acknowledges each request before
// any dialog, and says so in its capabilities so the page can time it.
func TestSaveFileIsAcknowledgedBeforeAnything(t *testing.T) {
	read := func(name string) string {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(data), "\r\n", "\n")
	}
	bridge := read("bridge.go")
	save := bridge[strings.Index(bridge, "\tcase \"saveFile\":"):]
	save = save[:strings.Index(save, "\tcase \"localRootAdd\":")]
	ack := strings.Index(save, `w.emit(map[string]any{"t": "saveAck", "id": m.ID})`)
	if ack < 0 || ack > strings.Index(save, "a.consent(") || ack > strings.Index(save, "a.saveFile(") {
		t.Fatalf("saveFile must be acknowledged first:\n%s", save)
	}
	if !strings.Contains(read("gateway.go"), `"saveAck": true`) {
		t.Fatal("the saveAck capability is not advertised")
	}
}
