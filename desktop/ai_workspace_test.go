package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAIRootRules(t *testing.T) {
	home, _ := os.UserHomeDir()
	for _, refused := range []string{`C:\`, `D:\`, os.Getenv("SystemRoot"), filepath.Join(os.Getenv("SystemRoot"), "System32"), os.Getenv("ProgramFiles"), home, filepath.Join(home, "AppData", "Roaming", "x"), `\\server\share\code`} {
		if refused != "" && !refusedAIRoot(refused) {
			t.Errorf("%s was allowed", refused)
		}
	}
	if refusedAIRoot(filepath.Join(home, "code", "shop")) || refusedAIRoot(`D:\code\shop`) {
		t.Error("a project folder was refused")
	}
	for in, want := range map[string]string{"/d/code/shop": `D:\code\shop`, "/c": `C:\`, "/c/a b/中文": `C:\a b\中文`} {
		if got, ok := windowsPath(in); !ok || got != want {
			t.Errorf("windowsPath(%s) = %s", in, got)
		}
	}
	if _, ok := windowsPath("/srv/app"); ok {
		t.Error("a Linux path became a Windows one")
	}
}

func grantTemp(t *testing.T) string {
	t.Helper()
	// t.TempDir is under AppData\Local\Temp, which is refused; tests grant
	// a folder elsewhere when they can. Resolve it first: the runner's TEMP
	// can be an 8.3 short path (RUNNER~1) that only matches once expanded.
	root := resolvedTempDir(t)
	if refusedAIRoot(root) {
		alt, err := os.MkdirTemp(filepath.Join(filepath.VolumeName(root)+`\`), "sp-ai-test-")
		if err != nil {
			t.Skip("no folder outside AppData to test with")
		}
		t.Cleanup(func() { _ = os.RemoveAll(alt) })
		root = alt
	}
	real, _ := filepath.EvalSymlinks(root)
	setAIRoots([]LocalRoot{{ID: "r1", Path: real}})
	t.Cleanup(func() { setAIRoots(nil) })
	return real
}

func resolvedTempDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	return root
}

func runOp(t *testing.T, ctx context.Context, op string, args any) (any, error) {
	t.Helper()
	raw, _ := json.Marshal(args)
	return clientOps[op](ctx, nil, raw)
}

func TestWorkspaceOps(t *testing.T) {
	if gitBash() == "" {
		t.Skip("no Git for Windows")
	}
	root := grantTemp(t)
	ctx := context.Background()

	// Not granted: refused before anything runs.
	if _, err := runOp(t, ctx, "ws.sh", wsScriptArgs{Root: os.Getenv("SystemRoot"), Script: "echo hi"}); err == nil {
		t.Fatal("ran in an ungranted folder")
	}

	value, err := runOp(t, ctx, "ws.sh", wsScriptArgs{Root: root, Script: "pwd -P\necho out\necho err >&2\nexit 3\n", Seconds: 30})
	if err != nil {
		t.Fatal(err)
	}
	result := value.(wsScriptResult)
	if result.ExitCode != 3 || !strings.Contains(result.Output, "out") || !strings.Contains(result.Output, "err") {
		t.Fatalf("script = %+v", result)
	}
	if first, _, _ := strings.Cut(result.Output, "\n"); !strings.HasPrefix(strings.ToLower(first), "/"+strings.ToLower(root[:1])+"/") {
		t.Fatalf("bash did not start in the folder: %q", first)
	}

	// A file written natively, then read back by the script.
	msys := "/" + strings.ToLower(root[:1]) + filepath.ToSlash(root[2:]) + "/src/新.txt"
	if _, err := runOp(t, ctx, "ws.put", wsPutArgs{Root: root, File: msys, Data: base64.StdEncoding.EncodeToString([]byte("你好\n"))}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "src", "新.txt")); err != nil || string(data) != "你好\n" {
		t.Fatalf("put wrote %q, %v", data, err)
	}
	value, _ = runOp(t, ctx, "ws.sh", wsScriptArgs{Root: root, Script: "cat src/新.txt"})
	if !strings.Contains(value.(wsScriptResult).Output, "你好") {
		t.Fatalf("read back = %q", value.(wsScriptResult).Output)
	}
	// Outside the folder: refused.
	if _, err := runOp(t, ctx, "ws.put", wsPutArgs{Root: root, File: "/c/Windows/evil.txt", Data: ""}); !errors.Is(err, errOutsideRoot) {
		t.Fatalf("outside put = %v", err)
	}
	if _, err := runOp(t, ctx, "ws.put", wsPutArgs{Root: root, File: msys + "/../../../x.txt", Data: ""}); !errors.Is(err, errOutsideRoot) {
		t.Fatalf("climbing put = %v", err)
	}

	// The time limit ends the script and what it started.
	began := time.Now()
	value, err = runOp(t, ctx, "ws.sh", wsScriptArgs{Root: root, Script: "sleep 30; echo late", Seconds: 1})
	if err != nil || !value.(wsScriptResult).TimedOut || time.Since(began) > 15*time.Second {
		t.Fatalf("timeout = %+v, %v after %s", value, err, time.Since(began))
	}
	// So does a stop.
	stop, cancel := context.WithCancel(ctx)
	go func() { time.Sleep(500 * time.Millisecond); cancel() }()
	if _, err := runOp(t, stop, "ws.sh", wsScriptArgs{Root: root, Script: "sleep 30", Seconds: 60}); !errors.Is(err, context.Canceled) {
		t.Fatalf("stop = %v", err)
	}
}
