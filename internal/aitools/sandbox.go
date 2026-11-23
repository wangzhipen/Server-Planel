package aitools

import (
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// The command sandbox of a host workspace (DA11, decision D14: off unless
// the person turns it on per workspace). Commands then run in bubblewrap,
// or in a transient systemd unit when bwrap is missing and the Agent runs
// as root: the whole file system is read-only except the workspace root and
// a private /tmp, and with "nonet" there is no network. Caches go to /tmp so
// builds still work. Windows client workspaces have no sandbox.

// sandboxCaches points the usual build caches at the private /tmp.
var sandboxCaches = [][2]string{
	{"XDG_CACHE_HOME", "/tmp/.sp-cache"},
	{"GOCACHE", "/tmp/.sp-cache/go-build"},
	{"npm_config_cache", "/tmp/.sp-cache/npm"},
	{"YARN_CACHE_FOLDER", "/tmp/.sp-cache/yarn"},
	{"PIP_CACHE_DIR", "/tmp/.sp-cache/pip"},
}

const sandboxMissing = "ERR 这个工作区开了命令沙箱，但主机上没有 bwrap（bubblewrap），面板的 Agent 也不是 root、用不了 systemd-run：请在主机上安装 bubblewrap，或在 AI 助手的「权限」里关掉这个工作区的沙箱"

func sandboxed(ws ai.Workspace) bool {
	return ws.Backend != ai.WorkspaceOnClient && (ws.Sandbox == ai.SandboxOn || ws.Sandbox == ai.SandboxNoNet)
}

// sandboxCheck sets SB to the sandbox the host has, or stops the script;
// empty when the workspace has no sandbox.
func sandboxCheck(ws ai.Workspace) string {
	if !sandboxed(ws) {
		return ""
	}
	return "if command -v bwrap >/dev/null 2>&1; then SB=bwrap; elif [ \"$(id -u)\" = 0 ] && command -v systemd-run >/dev/null 2>&1; then SB=systemd; else echo " + shQuote(sandboxMissing) + "; exit 3; fi; export SB"
}

// workspaceCommand is command run in dir as the workspace's owner, in the
// sandbox when it is on, as one simple command (it may follow timeout or
// nohup). seconds bounds the systemd unit.
func workspaceCommand(ws ai.Workspace, dir, command string, seconds int) string {
	if !sandboxed(ws) {
		return asOwner(ws.Owner, "cd "+shQuote(dir)+" && "+command)
	}
	noNet := ws.Sandbox == ai.SandboxNoNet
	root := shQuote(ws.Root)
	bwrap := []string{"bwrap", "--ro-bind / /", "--dev /dev", "--proc /proc", "--unshare-pid", "--tmpfs /tmp", "--bind " + root + " " + root, "--die-with-parent", "--chdir " + shQuote(dir)}
	if noNet {
		bwrap = append(bwrap, "--unshare-net")
	}
	unit := []string{"systemd-run", "--quiet", "--wait", "--pipe", "--collect", "-p ProtectSystem=strict", "-p ReadWritePaths=" + root, "-p PrivateTmp=yes", "-p WorkingDirectory=" + shQuote(dir), "-p RuntimeMaxSec=" + strconv.Itoa(max(seconds, 60))}
	if noNet {
		unit = append(unit, "-p PrivateNetwork=yes")
	}
	if ws.Owner != "" && ws.Owner != "root" && ownerName.MatchString(ws.Owner) {
		unit = append(unit, "--uid="+shQuote(ws.Owner))
	}
	for _, cache := range sandboxCaches {
		bwrap = append(bwrap, "--setenv "+cache[0]+" "+cache[1])
		unit = append(unit, "--setenv="+cache[0]+"="+cache[1])
	}
	// bwrap runs as the owner (it needs no root); systemd-run starts the unit
	// as root and drops to the owner itself.
	inBwrap := asOwner(ws.Owner, strings.Join(bwrap, " ")+" sh -c "+shQuote(command))
	inUnit := strings.Join(unit, " ") + " sh -lc " + shQuote(command)
	return "sh -c " + shQuote("if [ \"$SB\" = bwrap ]; then exec "+inBwrap+"; else exec "+inUnit+"; fi")
}
