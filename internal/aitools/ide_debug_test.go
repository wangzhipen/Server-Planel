package aitools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestDAPParseAndPattern(t *testing.T) {
	frame := func(body string) string {
		return "Content-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n" + body
	}
	data := "noise from the adapter\n" + frame(`{"seq":1,"type":"response","request_seq":3,"success":true,"command":"initialize"}`) + frame(`{"seq":2,"type":"event","event":"stopped","body":{"reason":"breakpoint","threadId":7}}`) + "Content-Length: 40\r\n\r\n{\"seq\":3"
	messages, rest := dapParse([]byte(data))
	if len(messages) != 2 || messages[0].RequestSeq != 3 || !messages[0].Success || messages[1].Event != "stopped" || string(rest) != "Content-Length: 40\r\n\r\n{\"seq\":3" {
		t.Fatalf("%+v %q", messages, rest)
	}
	pattern := dapWaitPattern([]int{3, 12}, []string{"stopped", "terminated"})
	for _, line := range []string{`{"request_seq":12,"x":1}`, `{"request_seq": 3}`, `"event": "terminated"`, `{"type":"request","command":"runInTerminal"}`} {
		command := exec.Command("grep", "-qE", "--", pattern)
		command.Stdin = strings.NewReader(line)
		if command.Run() != nil {
			t.Fatalf("%q does not match %s", line, pattern)
		}
	}
	command := exec.Command("grep", "-qE", "--", pattern)
	command.Stdin = strings.NewReader(`{"request_seq":123}`)
	if command.Run() == nil {
		t.Fatal("123 is not 12")
	}
}

func TestDAPSessionReadsEvents(t *testing.T) {
	s := &dapSession{seq: 5, state: "running", breakpoints: map[string][]int{}}
	s.take(append(append(
		lspFrame(map[string]any{"seq": 1, "type": "event", "event": "output", "body": map[string]any{"category": "stdout", "output": "hello\n"}}),
		lspFrame(map[string]any{"seq": 2, "type": "request", "command": "runInTerminal", "arguments": map[string]any{}})...),
		lspFrame(map[string]any{"seq": 3, "type": "event", "event": "stopped", "body": map[string]any{"reason": "breakpoint", "threadId": 4}})...))
	if s.state != "stopped" || s.threadID() != 4 || !strings.Contains(string(s.outbox), `"success":false`) {
		t.Fatalf("%+v %s", s, s.outbox)
	}
	snap := s.snapshot()
	if snap["output"] != "hello\n" || snap["state"] != "stopped" {
		t.Fatalf("%+v", snap)
	}
	if _, ok := s.snapshot()["output"]; ok {
		t.Fatal("output is given once")
	}
	if rel, external := debugFramePath("/srv/app", "/srv/app/cmd/main.go"); rel != "cmd/main.go" || external {
		t.Fatal(rel)
	}
	if abs, external := debugFramePath("/srv/app", "/usr/lib/go/src/fmt/print.go"); !external || abs != "/usr/lib/go/src/fmt/print.go" {
		t.Fatal(abs)
	}
	if _, lines, err := debugBreakpointFile("/srv/app", "a.go", []int{9, 3, 9, 0}); err != nil || len(lines) != 2 || lines[0] != 3 {
		t.Fatal(lines, err)
	}
	if _, _, err := debugBreakpointFile("/srv/app", "../etc/passwd", []int{1}); err == nil {
		t.Fatal("outside the workspace")
	}
}

func TestDAPScripts(t *testing.T) {
	run := lspRunScript(dapSpecs["go"])
	if !strings.Contains(run, `0) B=1; set -- 'dap' "--listen=unix:$L/dap.sock" ;;`) || strings.Contains(run, "\t") {
		t.Fatal(run)
	}
	if err := exec.Command("sh", "-n", "-c", run).Run(); err != nil {
		t.Fatalf("%v\n%s", err, run)
	}
	// Windows may have only the Store's python3 alias, which runs nothing.
	if probe, _ := exec.Command("python3", "-c", "print(1)").Output(); strings.TrimSpace(string(probe)) == "1" {
		if out, err := exec.Command("python3", "-c", "import ast,sys; ast.parse(sys.argv[1])", lspSocketBridge).CombinedOutput(); err != nil {
			t.Fatalf("bridge: %v %s", err, out)
		}
	}
}

// TestDebugOnHost debugs a Python and a Go program with the real adapters
// when they are installed (debugpy, dlv), through the host scripts.
func TestDebugOnHost(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("no setsid: the host scripts run only on Linux")
	}
	deps, ws, dir := editDeps(t)
	ctx := ai.WithRequestID(context.Background(), "run-debug")
	debug := func(in EditorDebugInput) map[string]any {
		t.Helper()
		out, err := deps.IDEDebug(ctx, "u1", "admin", ws.ID, in)
		if err != nil {
			t.Fatalf("%s: %v", in.Op, err)
		}
		return out.(map[string]any)
	}
	waitStop := func(state map[string]any) map[string]any {
		t.Helper()
		for i := 0; i < 20 && state["state"] == "running"; i++ {
			state = debug(EditorDebugInput{Op: "poll", Wait: 5})
		}
		if state["state"] != "stopped" {
			t.Fatalf("not stopped: %+v", state)
		}
		return state
	}
	check := func(language, program, file string, line int, local string) {
		t.Helper()
		started := debug(EditorDebugInput{Op: "start", Language: language, Program: program, Breakpoints: map[string][]int{file: {line}}})
		if started["state"] == "missing" {
			t.Logf("%s adapter not installed: %v", language, started["install"])
			return
		}
		state := waitStop(started)
		stop := state["stopped"].(*dapStop)
		if len(stop.Frames) == 0 || stop.Frames[0].Path != file || stop.Frames[0].Line != line {
			t.Fatalf("%s stopped at %+v", language, stop.Frames)
		}
		scopes := debug(EditorDebugInput{Op: "scopes", FrameID: stop.Frames[0].ID})["scopes"].([]map[string]any)
		found := false
		for _, variable := range scopes[0]["variables"].([]DebugVariable) {
			found = found || variable.Name == local
		}
		if !found {
			t.Fatalf("%s locals: %+v", language, scopes)
		}
		value := debug(EditorDebugInput{Op: "evaluate", Expression: local + " * 2", FrameID: stop.Frames[0].ID})
		if !strings.Contains(value["result"].(string), "42") {
			t.Fatalf("%s evaluate: %+v", language, value)
		}
		state = debug(EditorDebugInput{Op: "continue"})
		output := ""
		for i := 0; i < 20 && state["state"] != "ended"; i++ {
			output += stateOut(state)
			state = debug(EditorDebugInput{Op: "poll", Wait: 5})
		}
		output += stateOut(state)
		if state["state"] != "ended" || !strings.Contains(output, "done 21") {
			t.Fatalf("%s end: %+v output %q", language, state, output)
		}
		if again := debug(EditorDebugInput{Op: "poll"}); again["state"] != "none" {
			t.Fatalf("session kept: %+v", again)
		}
	}
	_ = os.MkdirAll(filepath.Join(dir, "py"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "py", "app.py"), []byte("def half(n):\n    total = n // 2\n    return total\n\nprint('done', half(42))\n"), 0o644)
	check("python", "py/app.py", "py/app.py", 3, "total")
	if _, err := exec.LookPath("go"); err == nil {
		_ = os.MkdirAll(filepath.Join(dir, "gocmd"), 0o755)
		_ = os.WriteFile(filepath.Join(dir, "gocmd", "go.mod"), []byte("module example.com/gocmd\n\ngo 1.21\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "gocmd", "main.go"), []byte("package main\n\nimport \"fmt\"\n\nfunc half(n int) int {\n\ttotal := n / 2\n\treturn total\n}\n\nfunc main() {\n\tfmt.Println(\"done\", half(42))\n}\n"), 0o644)
		check("go", "gocmd", "gocmd/main.go", 7, "total")
	}
}

func stateOut(state map[string]any) string {
	text, _ := state["output"].(string)
	return text
}

// TestDebugMissingDebugpy: a host whose Python has no debugpy gets the
// install prompt, not an error, whichever way Python words it.
func TestDebugMissingDebugpy(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("no setsid: the host scripts run only on Linux")
	}
	bin := t.TempDir()
	fake := "#!/bin/sh\necho \"/usr/bin/python3: Error while finding module specification for 'debugpy.adapter' (ModuleNotFoundError: No module named 'debugpy')\" >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "python3"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	deps, ws, dir := editDeps(t)
	_ = os.WriteFile(filepath.Join(dir, "app.py"), []byte("print(1)\n"), 0o644)
	out, err := deps.IDEDebug(ai.WithRequestID(context.Background(), "run-missing"), "u1", "admin", ws.ID, EditorDebugInput{Op: "start", Language: "python", Program: "app.py"})
	if err != nil {
		t.Fatal(err)
	}
	if state := out.(map[string]any); state["state"] != "missing" || state["install"] != "pip install debugpy" {
		t.Fatalf("%+v", state)
	}
}

func TestDebugClientFramePath(t *testing.T) {
	for file, want := range map[string]struct {
		path     string
		external bool
	}{
		`D:\code\shop\main.go`:           {"main.go", false},
		`d:\Code\Shop\pkg\a.go`:          {"pkg/a.go", false},
		`d:/code/shop/cmd/x/main.go`:     {"cmd/x/main.go", false},
		`C:\Program Files\Go\src\fmt.go`: {`C:\Program Files\Go\src\fmt.go`, true},
		`D:\code\shopping\main.go`:       {`D:\code\shopping\main.go`, true},
	} {
		got, external := debugClientFramePath("/d/code/shop", file)
		if got != want.path || external != want.external {
			t.Errorf("%s: got %q %v", file, got, external)
		}
	}
}

func TestDebugClientTransport(t *testing.T) {
	ctx := context.Background()
	var calls []string
	var sent map[string]any
	answer := map[string]any{"server": "dlv", "scratch": `C:\Users\joan\AppData\Roaming\ServerPanel\dap\ab`}
	deps := &Deps{}
	deps.clientExec = func(_ context.Context, userID, deviceID, op string, args, out any) error {
		calls = append(calls, userID+"/"+deviceID+"/"+op)
		encoded, _ := json.Marshal(args)
		sent = map[string]any{}
		_ = json.Unmarshal(encoded, &sent)
		if op == "dap.start" && answer == nil {
			return errors.New("this client cannot run dap.start; update the Server Panel client")
		}
		reply := answer
		if op == "dap.exchange" {
			reply = map[string]any{"data": base64.StdEncoding.EncodeToString([]byte("frame")), "alive": true}
		}
		if out != nil {
			encoded, _ := json.Marshal(reply)
			_ = json.Unmarshal(encoded, out)
		}
		return nil
	}
	w := workspaceCall{ws: ai.Workspace{Backend: ai.WorkspaceOnClient, DeviceID: "device-0001", Root: "/d/code/shop"}, call: ai.LocalCall{UserID: "u1"}, winRoot: `D:\code\shop`}
	client := &clientDAP{lang: "debug-go", cwd: windowsFromBash("/d/code/shop/cmd")}
	server, err := client.start(ctx, deps, w, lspSpec{Lang: "debug-go", Candidates: []lspCandidate{{Name: "dlv"}}})
	if err != nil || server != "dlv" || !strings.HasSuffix(client.scratch, `\dap\ab`) {
		t.Fatalf("start: %q %q %v", server, client.scratch, err)
	}
	if sent["root"] != `D:\code\shop` || sent["cwd"] != `D:\code\shop\cmd` || sent["lang"] != "debug-go" {
		t.Fatalf("start args: %v", sent)
	}
	data, alive, _, err := client.exchange(ctx, deps, w, lspExchange{Send: []byte("x"), Seqs: []int{3}, Events: []string{"stopped"}, Timeout: 5 * time.Second})
	if err != nil || !alive || string(data) != "frame" {
		t.Fatalf("exchange: %q %v %v", data, alive, err)
	}
	if fmt.Sprint(sent["seqs"]) != "[3]" || fmt.Sprint(sent["events"]) != "[stopped]" || sent["data"] != base64.StdEncoding.EncodeToString([]byte("x")) {
		t.Fatalf("exchange args: %v", sent)
	}
	if err := client.stop(ctx, deps, w); err != nil {
		t.Fatal(err)
	}
	if strings.Join(calls, ",") != "u1/device-0001/dap.start,u1/device-0001/dap.exchange,u1/device-0001/dap.stop" {
		t.Fatalf("calls: %v", calls)
	}
	// Python asks for the interpreter by the names Windows uses.
	py := &clientDAP{lang: "debug-python"}
	if _, err := py.start(ctx, deps, w, lspSpec{Lang: "debug-python"}); err != nil || fmt.Sprint(sent["candidates"]) != "[debugpy-adapter python py]" {
		t.Fatalf("python: %v %v", sent, err)
	}
	// Nothing installed, an adapter that quit, and a client too old to debug.
	answer = map[string]any{"missing": true}
	var missing lspMissing
	if _, err := client.start(ctx, deps, w, lspSpec{Lang: "debug-go"}); !errors.As(err, &missing) {
		t.Fatalf("missing: %v", err)
	}
	answer = map[string]any{"server": "dlv", "exited": true, "errTail": "could not launch"}
	if _, err := client.start(ctx, deps, w, lspSpec{Lang: "debug-go"}); !errors.Is(err, errDebugAdapterExited) || !strings.Contains(err.Error(), "could not launch") {
		t.Fatalf("exited: %v", err)
	}
	answer = nil
	if _, err := client.start(ctx, deps, w, lspSpec{Lang: "debug-go"}); !errors.Is(err, errDebugClientOld) {
		t.Fatalf("old client: %v", err)
	}
}

// stepTransport answers each request at once; a step's answer comes with
// the next stopped event in the same read, as debugpy sends it.
type stepTransport struct{ seq int }

func (f *stepTransport) start(context.Context, *Deps, workspaceCall, lspSpec) (string, error) {
	return "fake", nil
}
func (f *stepTransport) stop(context.Context, *Deps, workspaceCall) error { return nil }
func (f *stepTransport) exchange(_ context.Context, _ *Deps, _ workspaceCall, x lspExchange) ([]byte, bool, string, error) {
	messages, _ := dapParse(x.Send)
	out := []byte{}
	for _, message := range messages {
		f.seq++
		body := map[string]any{}
		if message.Command == "stackTrace" {
			body = map[string]any{"stackFrames": []any{map[string]any{"id": 1, "name": "total", "line": 9, "source": map[string]any{"path": "/srv/p/main.py"}}}}
		}
		out = append(out, lspFrame(map[string]any{"seq": f.seq, "type": "response", "request_seq": message.Seq, "command": message.Command, "success": true, "body": body})...)
		if message.Command == "next" {
			f.seq++
			out = append(out, lspFrame(map[string]any{"seq": f.seq, "type": "event", "event": "stopped", "body": map[string]any{"reason": "step", "threadId": 1}})...)
		}
	}
	return out, true, "", nil
}

func TestDebugStepKeepsTheStopThatCameWithTheAnswer(t *testing.T) {
	s := &dapSession{seq: 5, state: "stopped", stop: &dapStop{Reason: "breakpoint", ThreadID: 1}, transport: &stepTransport{}, breakpoints: map[string][]int{}, answers: map[int]dapMessage{}, root: "/srv/p"}
	w := workspaceCall{ws: ai.Workspace{ID: "w1", Root: "/srv/p"}}
	got, err := (&Deps{}).debugStep(context.Background(), w, s, "next")
	if err != nil {
		t.Fatal(err)
	}
	snap, _ := got.(map[string]any)
	if s.state != "stopped" || s.stop == nil || s.stop.Reason != "step" || snap["state"] != "stopped" {
		t.Fatalf("the stop that came with the answer was lost: state %q stop %+v snapshot %v", s.state, s.stop, snap)
	}
	// And the program can go on from there.
	if _, err := (&Deps{}).debugStep(context.Background(), w, s, "continue"); err != nil {
		t.Fatalf("continue after a step: %v", err)
	}
}
