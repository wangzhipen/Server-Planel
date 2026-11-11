package agentclient

import (
	"bytes"
	"log"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestErrorFramesCarryTheOpeningRequestID(t *testing.T) {
	var out bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(previous) })

	var sent []protocol.TunnelFrame
	send := func(frame protocol.TunnelFrame) error { sent = append(sent, frame); return nil }
	_ = trackRequests(protocol.TunnelFrame{Type: "open", SessionID: "s1", RequestID: "req-abcdef12", Purpose: "docker"}, send)(protocol.TunnelFrame{Type: "opened", SessionID: "s1"})
	reply := trackRequests(protocol.TunnelFrame{Type: "data", SessionID: "s1"}, send)
	_ = reply(protocol.TunnelFrame{Type: "error", SessionID: "s1", Error: "no such container\nsecond line"})
	if got := sent[len(sent)-1].RequestID; got != "req-abcdef12" {
		t.Fatalf("error frame request ID: %q", got)
	}
	line := out.String()
	if !strings.Contains(line, "request_id=req-abcdef12") || !strings.Contains(line, "purpose=docker") || strings.Count(strings.TrimSpace(line), "\n") != 0 {
		t.Fatalf("log line: %q", line)
	}
	_ = trackRequests(protocol.TunnelFrame{Type: "close", SessionID: "s1"}, send)
	if _, ok := sessionRequests.lookup("s1"); ok {
		t.Fatal("a closed session must be forgotten")
	}
}

func TestRequestBookStaysBounded(t *testing.T) {
	book := &requestBook{sessions: map[string]sessionRequest{}}
	for i := 0; i < maxRequestBook*2; i++ {
		book.note(protocol.TunnelFrame{Type: "open", SessionID: strings.Repeat("s", 1) + string(rune('a'+i%26)) + strings.Repeat("x", i%50) + string(rune(i)), RequestID: "req-12345678"})
	}
	if len(book.sessions) > maxRequestBook {
		t.Fatalf("book grew to %d", len(book.sessions))
	}
}
