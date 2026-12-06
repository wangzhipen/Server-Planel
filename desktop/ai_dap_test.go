package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestDAPHelperProcess is the fake debug adapter the client test runs: it
// answers every request, and a "continue" with a "stopped" event too. With
// --client-addr=<addr> it dials back to the client, as Delve does;
// otherwise it speaks on stdio, as debugpy does.
func TestDAPHelperProcess(t *testing.T) {
	if os.Getenv("SP_FAKE_DAP") != "1" {
		return
	}
	var in io.Reader = os.Stdin
	var out io.Writer = os.Stdout
	for _, arg := range os.Args {
		if addr, ok := strings.CutPrefix(arg, "--client-addr="); ok {
			conn, err := net.Dial("tcp", addr)
			if err != nil {
				os.Exit(3)
			}
			in, out = conn, conn
		}
	}
	reader := bufio.NewReader(in)
	for {
		length := -1
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				os.Exit(0)
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			if value, ok := strings.CutPrefix(line, "Content-Length: "); ok {
				length, _ = strconv.Atoi(value)
			}
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(reader, body); err != nil {
			os.Exit(0)
		}
		var message struct {
			Seq     int    `json:"seq"`
			Command string `json:"command"`
		}
		_ = json.Unmarshal(body, &message)
		send := func(value any) {
			data, _ := json.Marshal(value)
			fmt.Fprintf(out, "Content-Length: %d\r\n\r\n%s", len(data), data)
		}
		send(map[string]any{"type": "response", "request_seq": message.Seq, "success": true, "command": message.Command})
		if message.Command == "continue" {
			send(map[string]any{"type": "event", "event": "stopped", "body": map[string]any{"reason": "breakpoint"}})
		}
		if message.Command == "disconnect" {
			os.Exit(0)
		}
	}
}

func dapTestFrame(seq int, command string) string {
	body, _ := json.Marshal(map[string]any{"seq": seq, "type": "request", "command": command})
	return base64.StdEncoding.EncodeToString(append([]byte("Content-Length: "+strconv.Itoa(len(body))+"\r\n\r\n"), body...))
}

func TestDAPOps(t *testing.T) {
	root := grantTemp(t)
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Skip(err)
	}
	bin := t.TempDir()
	for _, name := range []string{"fakedap.exe", "fakedlv.exe"} {
		if err := os.WriteFile(filepath.Join(bin, name), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SP_FAKE_DAP", "1")
	allowedDAPAdapters["fakedap"] = []string{"-test.run=TestDAPHelperProcess"}
	allowedDAPAdapters["fakedlv"] = []string{"-test.run=TestDAPHelperProcess", "--", "--client-addr={addr}"}
	t.Cleanup(func() { delete(allowedDAPAdapters, "fakedap"); delete(allowedDAPAdapters, "fakedlv") })
	ctx := context.Background()

	if _, err := runOp(t, ctx, "dap.start", map[string]any{"root": root, "lang": "go", "candidates": []string{"fakedap"}}); err == nil {
		t.Fatal("a language server's name was taken for a debugger")
	}
	blocked, err := runOp(t, ctx, "dap.start", map[string]any{"root": root, "lang": "debug-go", "candidates": []string{"cmd", "powershell"}})
	if err != nil || blocked.(map[string]any)["missing"] != true {
		t.Fatalf("expected programs off the list to be ignored, got %v %v", blocked, err)
	}
	if _, err := runOp(t, ctx, "dap.start", map[string]any{"root": `C:\Windows`, "lang": "debug-go", "candidates": []string{"fakedap"}}); err == nil {
		t.Fatal("ungranted folder accepted")
	}
	if _, err := runOp(t, ctx, "dap.start", map[string]any{"root": root, "lang": "debug-go", "cwd": `C:\Windows`, "candidates": []string{"fakedap"}}); err == nil {
		t.Fatal("working folder outside the project accepted")
	}

	for _, adapter := range []struct{ name, lang string }{{"fakedap", "debug-python"}, {"fakedlv", "debug-go"}} {
		started, err := runOp(t, ctx, "dap.start", map[string]any{"root": root, "lang": adapter.lang, "candidates": []string{"no-such-adapter", adapter.name}})
		if err != nil || started.(map[string]any)["server"] != adapter.name {
			t.Fatalf("%s start: %v %v", adapter.name, started, err)
		}
		scratch, _ := started.(map[string]any)["scratch"].(string)
		if info, err := os.Stat(scratch); err != nil || !info.IsDir() {
			t.Fatalf("%s scratch folder: %q %v", adapter.name, scratch, err)
		}
		exchange := func(frame string, seqs []int, events []string) string {
			t.Helper()
			out, err := runOp(t, ctx, "dap.exchange", map[string]any{"root": root, "lang": adapter.lang, "data": frame, "seqs": seqs, "events": events, "timeout": 10})
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := base64.StdEncoding.DecodeString(out.(map[string]any)["data"].(string))
			return string(raw)
		}
		if got := exchange(dapTestFrame(1, "initialize"), []int{1}, nil); !strings.Contains(got, `"request_seq":1`) {
			t.Fatalf("%s initialize: %q", adapter.name, got)
		}
		if got := exchange(dapTestFrame(2, "continue"), nil, []string{"stopped"}); !strings.Contains(got, `"event":"stopped"`) {
			t.Fatalf("%s stopped: %q", adapter.name, got)
		}
		if _, err := runOp(t, ctx, "dap.stop", map[string]any{"root": root, "lang": adapter.lang}); err != nil {
			t.Fatal(err)
		}
		out, _ := runOp(t, ctx, "dap.exchange", map[string]any{"root": root, "lang": adapter.lang, "data": "", "timeout": 1})
		if out.(map[string]any)["missing"] != true {
			t.Fatalf("%s still answers after stop", adapter.name)
		}
	}
}

func TestDAPWanted(t *testing.T) {
	wanted := dapWanted(map[int]bool{4: true}, map[string]bool{"stopped": true})
	for body, want := range map[string]bool{
		`{"type":"response","request_seq":4}`:          true,
		`{"type":"response","request_seq":5}`:          false,
		`{"type":"event","event":"stopped"}`:           true,
		`{"type":"event","event":"output"}`:            false,
		`{"type":"request","command":"runInTerminal"}`: true,
		`not json`: false,
	} {
		if got := wanted([]byte(body)); got != want {
			t.Errorf("%s: got %v", body, got)
		}
	}
}
