package aitools

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

func TestCleanTerminal(t *testing.T) {
	for _, item := range []struct{ raw, want string }{
		{"\x1b[32mok\x1b[0m done\r\n", "ok done\n"},
		{"downloading 10%\rdownloading 55%\rdownloading 100%\r\nok\n", "downloading 100%\nok\n"},
		{"\x1b]0;user@host: ~\x07user@host:~$ ", "user@host:~$ "},
		{"abc\b\bX\n", "aX\n"},
		{"? Project name: › \x1b[2Kfirst\n\x1b[1A\x1b[2K? Project name: › shop\n", "? Project name: › shop\n"},
		{"old screen\n\x1b[2J\x1b[Hnew\n", "new\n"},
		{"tab\there\n", "tab  here\n"},
		{"中文输出\n", "中文输出\n"},
	} {
		got, used := cleanTerminal([]byte(item.raw))
		if got != item.want || used != len(item.raw) {
			t.Errorf("%q = %q (%d of %d), want %q", item.raw, got, used, len(item.raw), item.want)
		}
	}
	// A sequence or a character cut at the end waits for the next read.
	for _, raw := range []string{"ok\x1b[3", "ok\x1b", "ok\xe4\xb8", "ok\r"} {
		got, used := cleanTerminal([]byte(raw))
		if got != "ok" || used != 2 {
			t.Errorf("%q = %q, used %d", raw, got, used)
		}
	}
}

func TestPromptState(t *testing.T) {
	for text, want := range map[string]string{
		"user@host:~/shop$ ":                      "shell",
		"root@box:/srv# ":                         "shell",
		"PS D:\\code\\shop> ":                     "shell",
		"[sudo] password for dev: ":               "password",
		"Enter passphrase for key 'id_ed25519': ": "password",
		"请输入密码：":                                  "password",
		"? Project name: › ":                      "input",
		"Ok to proceed? (y) ":                     "input",
		"Compiling...\n":                          "",
		"":                                        "",
	} {
		if got := promptState(text, strings.HasSuffix(text, "\n")); got != want {
			t.Errorf("%q = %q, want %q", text, got, want)
		}
	}
}

// TestHostTerminal runs the host terminal scripts with this computer's sh;
// a stand-in for util-linux script runs the shell without a pseudo terminal.
func TestHostTerminal(t *testing.T) {
	deps, ws, _ := workspaceDeps(t)
	shim := t.TempDir()
	stand := "#!/bin/sh\nif [ \"$1\" = -V ]; then echo 'script from util-linux 2.39'; exit 0; fi\nsh -c \"$2\" > \"$3\" 2>&1\n"
	if err := os.WriteFile(filepath.Join(shim, "script"), []byte(stand), 0o755); err != nil {
		t.Fatal(err)
	}
	sh, _ := exec.LookPath("sh")
	shimPath, _ := exec.Command(sh, "-c", `cd "$1" && pwd`, "sh", filepath.ToSlash(shim)).Output()
	if runtime.GOOS == "windows" {
		// Git Bash ps only has the MSYS table format. Emulate the one
		// procps query used by termClose, or it can only signal the parent
		// and every run of this fixture leaves a shell and tail -f behind.
		standPS := `#!/bin/sh
if [ "$1" = -o ] && [ "$2" = pgid= ] && [ "$3" = -p ]; then
  /usr/bin/ps -l | awk -v p="$4" '$1==p {print $3}' | tee "$0.group"
else
  exec /usr/bin/ps "$@"
fi
`
		if err := os.WriteFile(filepath.Join(shim, "ps"), []byte(standPS), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	deps.workspaceRun = func(ctx context.Context, hostID, script string) (hostexec.Result, error) {
		if strings.Contains(script, "\t") {
			t.Error("tab in a host script")
		}
		command := exec.CommandContext(ctx, sh, "-s")
		command.Stdin = strings.NewReader(script)
		command.Env = append(os.Environ(), "PATH="+strings.TrimSpace(string(shimPath))+":"+os.Getenv("PATH"))
		command.WaitDelay = 3 * time.Second
		out, err := command.CombinedOutput()
		if errors.Is(err, exec.ErrWaitDelay) {
			err = nil
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			err = nil
		}
		return hostexec.Result{Output: string(out)}, err
	}
	ctx := ai.WithRequestID(context.Background(), "run1")
	opened, err := deps.termOpenTool(ctx, wsCall(ws, map[string]any{"name": "dev", "shell": "bash"}))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	id := opened.(map[string]any)["termId"].(string)
	t.Cleanup(func() { _ = deps.termClose(context.Background(), workspaceCall{ws: ws}, id) })
	sent, err := deps.termSendTool(ctx, wsCall(ws, map[string]any{"termId": id, "text": "cd src && echo marker-$((40+2)) && pwd", "waitFor": "marker-42", "timeoutSec": float64(20)}))
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if output := sent.(map[string]any)["output"].(string); !strings.Contains(output, "marker-42") {
		t.Fatalf("send output = %v", sent)
	}
	// The shell kept its place.
	sent, err = deps.termSendTool(ctx, wsCall(ws, map[string]any{"termId": id, "text": "echo here-$(basename \"$PWD\")", "waitFor": "here-src", "timeoutSec": float64(20)}))
	if err != nil || !strings.Contains(sent.(map[string]any)["output"].(string), "here-src") {
		t.Fatalf("state = %v, %v", sent, err)
	}
	// The person types in the work panel; the assistant reads it.
	if err := deps.WorkspaceTerminalInput(ctx, "u1", "admin", ws.ID, id, "echo from-person", "", true, false); err != nil {
		t.Fatal(err)
	}
	read, err := deps.termReadTool(ctx, wsCall(ws, map[string]any{"termId": id, "waitFor": "from-person", "timeoutSec": float64(20)}))
	if err != nil {
		t.Fatal(err)
	}
	if view := read.(map[string]any); !strings.Contains(view["userTyped"].(string), "echo from-person") {
		t.Fatalf("read = %v", view)
	}
	// A password the person types is not passed on.
	if err := deps.WorkspaceTerminalInput(ctx, "u1", "admin", ws.ID, id, "hunter2", "", true, true); err != nil {
		t.Fatal(err)
	}
	read, err = deps.termReadTool(ctx, wsCall(ws, map[string]any{"termId": id, "timeoutSec": float64(5)}))
	if err != nil {
		t.Fatal(err)
	}
	if typed, _ := read.(map[string]any)["userTyped"].(string); strings.Contains(typed, "hunter2") || !strings.Contains(typed, "输入了密码") {
		t.Fatalf("secret typed = %q", typed)
	}
	panel, err := deps.WorkspaceTerminalRead(ctx, "u1", "admin", ws.ID, id, -1)
	if err != nil || !strings.Contains(panel.(map[string]any)["text"].(string), "marker-42") {
		t.Fatalf("panel read = %v, %v", panel, err)
	}
	listed, err := deps.termListTool(ctx, wsCall(ws, nil))
	if err != nil {
		t.Fatal(err)
	}
	terminals := listed.(map[string]any)["terminals"].([]termInfo)
	if len(terminals) != 1 || terminals[0].ID != id || terminals[0].Name != "dev" || !terminals[0].Alive {
		t.Fatalf("list = %+v", terminals)
	}
	if _, err := deps.termCloseTool(ctx, wsCall(ws, map[string]any{"termId": id})); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		group, err := os.ReadFile(filepath.Join(shim, "ps.group"))
		if err != nil || len(strings.TrimSpace(string(group))) == 0 {
			t.Fatalf("missing MSYS terminal process group: %v", err)
		}
		waitForExit := `for i in 1 2 3 4 5; do
  left=$(/usr/bin/ps -l | awk -v g="$1" '$3==g {print $1,$NF}')
  [ -z "$left" ] && exit 0
  sleep 1
done
echo "$left"; exit 1`
		if out, err := exec.Command(sh, "-c", waitForExit, "sh", strings.TrimSpace(string(group))).CombinedOutput(); err != nil {
			t.Fatalf("terminal process group survived term_close: %v %s", err, out)
		}
	}
	if _, err := deps.termReadTool(ctx, wsCall(ws, map[string]any{"termId": "t0000000000"})); !errors.Is(err, errTermMissing) {
		t.Fatalf("missing terminal = %v", err)
	}
	if _, err := deps.termReadTool(ctx, wsCall(ws, map[string]any{"termId": "../x"})); !errors.Is(err, errTermID) {
		t.Fatalf("bad id = %v", err)
	}
}

func TestTerminalConfirmation(t *testing.T) {
	deps := &Deps{}
	if deps.askForTerminal(context.Background(), ai.LocalCall{Arguments: map[string]any{"termId": "t0123456789", "key": "Ctrl+C"}}) {
		t.Fatal("a key asked for confirmation")
	}
	if termRisk(map[string]any{"text": "rm -rf /srv/data"}) != hostexec.RiskDestructive || termRisk(map[string]any{"key": "Enter"}) != hostexec.RiskRead {
		t.Fatal("risk")
	}
	if !strings.Contains(termSummary(map[string]any{"termId": "t0123456789", "text": "npm install"}), "npm install") {
		t.Fatal("summary")
	}
}

func TestMaskTerminal(t *testing.T) {
	got := maskTerminal("$ pwd\n/srv/shop\nDB_PASSWORD=hunter2 PORT=3000\ntoken: abc123\n")
	if strings.Contains(got, "hunter2") || strings.Contains(got, "abc123") || !strings.Contains(got, "/srv/shop") || !strings.Contains(got, "PORT=3000") {
		t.Fatalf("masked = %q", got)
	}
}

// A save keeps .server-panel at mode 700 as root; terminals and language
// servers run as the folder's owner, who must own .server-panel itself.
func TestOwnerPanelDir(t *testing.T) {
	w := workspaceCall{ws: ai.Workspace{Root: "/tmp/site/", Owner: "nginx"}}
	got := ownerPanelDir(w, "term")
	want := "chown 'nginx' '/tmp/site/.server-panel' 2>/dev/null; chown -R 'nginx' '/tmp/site/.server-panel/term' 2>/dev/null"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, owner := range []string{"", "root", "$(id)"} {
		if got := ownerPanelDir(workspaceCall{ws: ai.Workspace{Root: "/srv/a", Owner: owner}}, "lsp"); got != "" {
			t.Fatalf("owner %q: got %q, want nothing", owner, got)
		}
	}
}
