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

// Remote desktop, port forwards, diagnostics and updates had no answer at
// all, so a stuck native side left the page waiting for ever (B4, B10). Every
// request carrying req is acknowledged as soon as it is known, before its
// handler runs, and the client advertises it.
func TestRequestsAreAcknowledgedBeforeTheirHandler(t *testing.T) {
	data, err := os.ReadFile("bridge.go")
	if err != nil {
		t.Fatal(err)
	}
	bridge := strings.ReplaceAll(string(data), "\r\n", "\n")
	ack := strings.Index(bridge, `w.emit(map[string]any{"t": "ack", "req": m.Req})`)
	known := strings.Index(bridge, "bridge: unknown message %q refused")
	handlers := strings.Index(bridge, "\tswitch m.T {\n\tcase \"ready\":")
	if ack < 0 || known < 0 || handlers < 0 || ack < known || ack > handlers {
		t.Fatal("requests must be acknowledged after the known-message check and before the handlers")
	}
	gateway, err := os.ReadFile("gateway.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gateway), `"ack": true`) {
		t.Fatal("the ack capability is not advertised")
	}
}
