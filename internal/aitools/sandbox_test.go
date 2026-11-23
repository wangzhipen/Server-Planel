package aitools

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestSandboxedCommands(t *testing.T) {
	plain := ai.Workspace{Root: "/srv/shop", Owner: "deploy"}
	if sandboxCheck(plain) != "" || strings.Contains(workspaceCommand(plain, "/srv/shop", "make", 60), "bwrap") {
		t.Fatal("sandbox without asking")
	}
	// The owner wrapper is one simple command, so it can follow timeout.
	if !strings.HasPrefix(asOwner("deploy", "make"), "sh -c ") {
		t.Fatalf("owner wrapper: %s", asOwner("deploy", "make"))
	}
	client := ai.Workspace{Root: "/d/code", Backend: ai.WorkspaceOnClient, Sandbox: ai.SandboxOn}
	if sandboxCheck(client) != "" {
		t.Fatal("client workspace sandboxed")
	}
	ws := ai.Workspace{Root: "/srv/my shop", Owner: "deploy", Sandbox: ai.SandboxNoNet}
	command := workspaceCommand(ws, "/srv/my shop/web", "npm test && echo 'done'", 300)
	for _, want := range []string{"bwrap", "--unshare-net", "PrivateNetwork=yes", "ProtectSystem=strict", "ReadWritePaths=", "--uid=", "RuntimeMaxSec=300", "GOCACHE"} {
		if !strings.Contains(command, want) {
			t.Fatalf("missing %s in %s", want, command)
		}
	}
	if on := workspaceCommand(ai.Workspace{Root: "/srv/a", Sandbox: ai.SandboxOn}, "/srv/a", "ls", 60); strings.Contains(on, "unshare-net") || strings.Contains(on, "--uid") {
		t.Fatalf("network or uid: %s", on)
	}
	script := commandScript(ws, "/srv/my shop/web", "npm test", 300)
	if !strings.Contains(script, "SB=bwrap") || !strings.Contains(script, "bubblewrap") {
		t.Fatalf("script: %s", script)
	}
	if sh, err := exec.LookPath("sh"); err == nil {
		// The whole script must parse ("inside" is defined by the runner).
		for _, body := range []string{script, commandScript(plain, "/srv/shop", "make", 60)} {
			if out, err := exec.Command(sh, "-n", "-c", body).CombinedOutput(); err != nil {
				t.Fatalf("syntax: %v %s\n%s", err, out, body)
			}
		}
	}
}
