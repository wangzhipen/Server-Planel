//go:build linux

package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Execute the installer twice against an isolated filesystem and service
// manager. This catches upgrade/config import failures, not just string drift.
func TestDedicatedV8InstallerImportAndRepeatedUpgrade(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("shell unavailable")
	}
	root := t.TempDir()
	write := func(name, content string, mode os.FileMode) {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile("agent/install-v8-linux.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	for _, prefix := range []string{"/etc/", "/usr/local/", "/var/lib/", "/opt/"} {
		script = strings.ReplaceAll(script, prefix, root+prefix)
	}
	// Ownership is tested on the real installation boundary; this isolated
	// harness must never create system accounts or change host permissions.
	script = strings.ReplaceAll(script, `-g "$ACCOUNT"`, `-g root`)
	script = strings.ReplaceAll(script, `-o "$ACCOUNT"`, `-o root`)
	write("agent/install-v8-linux.sh", script, 0755)
	write("systemd/server-panel-software-broker.service", "[Service]\n", 0644)
	write("source/config.json", "preserved enrollment and transport policy", 0600)
	write("etc/server-panel-agent-v8/installation-owner", "server-panel-v8-linux-v1\n", 0600)
	write("source/agent", "#!/bin/sh\ncase \"$1\" in check-config|migrate-file-roots) exit 0;; *) exit 1;; esac\n", 0755)
	// The source unit uses a shared legacy identity; that identity is read, not modified.
	write("bin/id", "#!/bin/sh\ncase \"$*\" in '-u') echo 0;; '-nG server-panel-v8-agent') echo server-panel-v8-agent;; *) echo 1001;; esac\n", 0755)
	write("bin/getent", "#!/bin/sh\nexit 0\n", 0755)
	write("bin/useradd", "#!/bin/sh\nexit 99\n", 0755)
	write("bin/chown", "#!/bin/sh\nexit 0\n", 0755)
	// install -o/-g needs root; drop them so the harness also runs as a
	// normal user (CI), keeping the modes the installer sets.
	write("bin/install", "#!/bin/sh\nset -- \"$@\" --end\nwhile [ \"$1\" != --end ]; do case \"$1\" in -o|-g) shift 2;; *) set -- \"$@\" \"$1\"; shift;; esac; done\nshift\nexec /usr/bin/install \"$@\"\n", 0755)
	write("bin/stat", "#!/bin/sh\nif [ \"$1\" = '-c' ] && [ \"$2\" = '%U' ]; then echo server-panel-v8-agent; else exec /usr/bin/stat \"$@\"; fi\n", 0755)
	write("bin/systemctl", "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '"+root+"/service-calls'\ncase \"$1\" in show) case \"$*\" in *User*) echo 'User=server-panel-v4-agent';; *) echo 'ExecStart="+root+"/source/config.json';; esac;; cat) echo 'dedicated source unit';; *) exit 0;; esac\n", 0755)
	for i := 0; i < 3; i++ {
		binary := filepath.Join(root, "source/agent")
		if i == 2 {
			binary = filepath.Join(root, "usr/local/libexec/server-panel-v8/server-panel-agent")
		}
		cmd := exec.Command("sh", filepath.Join(root, "agent/install-v8-linux.sh"), binary)
		cmd.Env = append(os.Environ(), "PATH="+root+"/bin:"+os.Getenv("PATH"), "IMPORT_CONFIG="+root+"/source/config.json", "REPLACE_SERVICE=server-panel-agent-v8-web01.service")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("iteration %d: %v %s", i, err, out)
		}
		config, err := os.ReadFile(root + "/etc/server-panel-agent-v8/config.json")
		if err != nil || string(config) != "preserved enrollment and transport policy" {
			t.Fatalf("configuration changed: %v %s", err, config)
		}
	}
	unit, err := os.ReadFile(root + "/etc/systemd/system/server-panel-agent-v8.service")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(unit), "NoNewPrivileges=true") || strings.Contains(string(unit), "SupplementaryGroups=docker") {
		t.Fatal("installation weakened the Agent boundary")
	}
	if !strings.Contains(string(unit), "ReadWriteDirectories=/") || strings.Contains(string(unit), "ReadWritePaths=") {
		t.Fatal("installer lost systemd 219 configuration-write compatibility")
	}
	// The Agent cannot write its root-owned configuration directory, so log
	// shipping needs a state directory of its own (r401 production finding).
	if info, err := os.Stat(root + "/var/lib/server-panel-agent-v8"); err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		t.Fatalf("installer did not prepare the Agent state directory: %v", err)
	}
	if !strings.Contains(string(unit), "Environment=SERVER_PANEL_AGENT_STATE_DIR="+root+"/var/lib/server-panel-agent-v8") {
		t.Fatal("the Agent unit does not name its state directory")
	}
	calls, _ := os.ReadFile(root + "/service-calls")
	if strings.Contains(string(calls), "stop server-panel-agent.service") || strings.Contains(string(calls), "stop server-panel-v4-agent.service") {
		t.Fatal("installer touched a legacy service")
	}
}
