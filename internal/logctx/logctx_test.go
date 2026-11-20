package logctx

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"testing"
)

func TestFieldsMergeAndReachTheLine(t *testing.T) {
	var out bytes.Buffer
	previous, flags := log.Writer(), log.Flags()
	log.SetOutput(&out)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(previous); log.SetFlags(flags) })

	ctx := With(context.Background(), Fields{RequestID: "req-12345678", User: "alice", Module: "docker"})
	ctx = With(ctx, Fields{Host: "web-1"})
	Error(ctx, "container start failed", "error", errors.New("no such image"))
	line := out.String()
	for _, want := range []string{"ERROR container start failed", "request_id=req-12345678", "user=alice", "host=web-1", "module=docker", `error="no such image"`} {
		if !strings.Contains(line, want) {
			t.Fatalf("line lacks %q: %s", want, line)
		}
	}
	out.Reset()
	Info(context.Background(), "no request")
	if strings.Contains(out.String(), "request_id") {
		t.Fatalf("empty fields must be left out: %s", out.String())
	}
	if From(nil) != (Fields{}) || RequestID(context.Background()) != "" {
		t.Fatal("no fields expected")
	}
}

func TestAcceptIDRefusesUnsafeIDs(t *testing.T) {
	if got := AcceptID(" 0f8c2d1e-aaaa-bbbb-cccc-123456789abc "); got != "0f8c2d1e-aaaa-bbbb-cccc-123456789abc" {
		t.Fatalf("kept: %q", got)
	}
	for _, bad := range []string{"", "short", "a b c d e f g h", "abc\nERROR forged line", strings.Repeat("x", 81), "abcdefgh\"quoted"} {
		got := AcceptID(bad)
		if got == bad || len(got) != 36 {
			t.Fatalf("%q accepted as %q", bad, got)
		}
	}
}

func TestModuleOf(t *testing.T) {
	for path, want := range map[string]string{
		"/api/v8/hosts/h1/docker/containers": "docker",
		"/api/v8/hosts":                      "hosts",
		"/api/v8/hosts/h1":                   "hosts",
		"/api/v8/ai/chat":                    "ai",
		"/login":                             "",
	} {
		if got := ModuleOf(path); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
}

// O-02: a request the browser abandoned is logged as info, not as an error.
func TestCanceledRequestIsNotAnError(t *testing.T) {
	var out bytes.Buffer
	previous, flags := log.Writer(), log.Flags()
	log.SetOutput(&out)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(previous); log.SetFlags(flags) })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	Error(ctx, "software request failed", "error", context.Canceled)
	if line := out.String(); strings.Contains(line, "ERROR") || !strings.Contains(line, "INFO software request failed (request canceled)") {
		t.Fatalf("line=%s", line)
	}
}
