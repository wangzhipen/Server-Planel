//go:build windows

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func termCall(t *testing.T, op clientOp, args map[string]any) map[string]any {
	t.Helper()
	raw, _ := json.Marshal(args)
	result, err := op(context.Background(), nil, raw)
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	encoded, _ := json.Marshal(result)
	out := map[string]any{}
	_ = json.Unmarshal(encoded, &out)
	return out
}

func termText(out map[string]any) string {
	data, _ := base64.StdEncoding.DecodeString(out["data"].(string))
	return string(data)
}

func TestAITerminals(t *testing.T) {
	root := resolvedTempDir(t)
	if refusedAIRoot(root) {
		alt, err := os.MkdirTemp(filepath.VolumeName(root)+string(filepath.Separator), "sp-ai-test-")
		if err != nil {
			t.Skip("no folder outside AppData to test with")
		}
		t.Cleanup(func() { _ = os.RemoveAll(alt) })
		root = alt
	}
	real, _ := filepath.EvalSymlinks(root)
	setAIRoots([]LocalRoot{{ID: "r1", Path: real}})
	t.Cleanup(func() { setAIRoots(nil) })
	shells := []string{"cmd"}
	if gitBash() != "" {
		shells = append(shells, "bash")
	}
	for index, shell := range shells {
		id := "t00000000a" + string(rune('0'+index))
		termCall(t, opTermOpen, map[string]any{"root": real, "id": id, "name": "test", "shell": shell})
		defer termCall(t, opTermClose, map[string]any{"root": real, "id": id})
		termCall(t, opTermRead, map[string]any{"root": real, "id": id, "offset": -1, "quiet": 1, "timeout": 15})
		// The answer is not in the typed line, so finding it means the shell ran it.
		line, want := "echo marker-%OS%-ok\r", "marker-Windows_NT-ok\n"
		if shell == "bash" {
			line, want = "echo marker-$((40+2))-ok\r", "marker-42-ok\n"
		}
		termCall(t, opTermWrite, map[string]any{"root": real, "id": id, "data": base64.StdEncoding.EncodeToString([]byte(line)), "user": true})
		out := termCall(t, opTermRead, map[string]any{"root": real, "id": id, "offset": -1, "wait": want, "timeout": 30})
		if out["found"] != true || !strings.Contains(termText(out), "marker-") {
			t.Fatalf("%s read = %v %q", shell, out, termText(out))
		}
		if out["user"] == nil {
			t.Fatalf("%s: what the person typed was not passed on", shell)
		}
		list := termCall(t, opTermList, map[string]any{"root": real})
		if len(list["terminals"].([]any)) != index+1 {
			t.Fatalf("list = %v", list)
		}
	}
	// Another folder does not see or reach them.
	other := t.TempDir()
	if _, err := opTermList(context.Background(), nil, json.RawMessage(`{"root":`+strconvQuote(other)+`}`)); err == nil {
		t.Fatal("a folder that was not granted listed terminals")
	}
	// Ending one ends its shell.
	termCall(t, opTermClose, map[string]any{"root": real, "id": "t00000000a0"})
	out := termCall(t, opTermRead, map[string]any{"root": real, "id": "t00000000a0", "offset": -2, "timeout": 5})
	if out["alive"] == true {
		t.Fatalf("closed terminal still alive: %v", out)
	}
}

func strconvQuote(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}
