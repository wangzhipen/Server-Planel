//go:build linux

package deploy

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// This runs the actual embedded installer with system commands substituted
// inside one disposable fixture. No real service, account or /etc path is used.
func TestBrokerInstallerRestoresEveryPromotionBoundary(t *testing.T) {
	for _, failure := range []string{"binary", "unit", "environment", "restart", "interrupted", "rollback-stop", "disabled-restart", "rollback-copy", "rollback-member"} {
		t.Run(failure, func(t *testing.T) {
			root := t.TempDir()
			for _, directory := range []string{"bin", "usr/local/sbin", "etc/systemd/system", "run/b", "opt/server-panel"} {
				if err := os.MkdirAll(filepath.Join(root, directory), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for _, socket := range []string{"run/docker.sock", "run/b/broker.sock"} {
				listener, err := net.Listen("unix", filepath.Join(root, socket))
				if err != nil {
					t.Fatal(err)
				}
				defer listener.Close()
			}
			write := func(name, value string, mode os.FileMode) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(root, name), []byte(value), mode); err != nil {
					t.Fatal(err)
				}
			}
			write("bin/id", "#!/bin/sh\ncase \"$1\" in -u) echo 0;; -nG) if [ -f '"+root+"/member' ]; then echo nobody panel-docker-broker; else echo nobody; fi;; esac\n", 0o755)
			write("bin/find", "#!/bin/sh\nexit 0\n", 0o755)
			write("bin/cp", "#!/bin/sh\ncase \"$3\" in *previous.bin) if [ -f '"+root+"/fail-copy' ]; then rm '"+root+"/fail-copy'; exit 1; fi;; esac\nexec /usr/bin/cp \"$@\"\n", 0o755)
			write("bin/getent", "#!/bin/sh\nexit 0\n", 0o755)
			write("bin/groupadd", "#!/bin/sh\nexit 0\n", 0o755)
			write("bin/usermod", "#!/bin/sh\nif [ -f '"+root+"/fail-member' ]; then rm '"+root+"/fail-member'; exit 1; fi\ntouch '"+root+"/member'\n", 0o755)
			write("bin/gpasswd", "#!/bin/sh\nif [ -f '"+root+"/fail-group' ]; then rm '"+root+"/fail-group'; exit 1; fi\nrm -f '"+root+"/member'\n", 0o755)
			write("bin/stat", "#!/bin/sh\ncase \"$2\" in %u) echo 0;; %G) echo docker;; %U:%G:%a) case \"$3\" in *broker.sock) echo root:panel-docker-broker:660;; *) echo nobody:panel-docker-broker:2750;; esac;; *) exec /usr/bin/stat \"$@\";; esac\n", 0o755)
			write("bin/install", "#!/bin/sh\ndir=0; mode=0755\nwhile [ $# -gt 0 ]; do case \"$1\" in -o|-g) shift 2;; -m) mode=$2; shift 2;; -d) dir=1; shift;; *) break;; esac; done\nif [ $dir = 1 ]; then exec /usr/bin/install -d -m \"$mode\" \"$@\"; else exec /usr/bin/install -m \"$mode\" \"$@\"; fi\n", 0o755)
			write("bin/mv", "#!/bin/sh\nlast=''\nfor arg do last=$arg; done\nif [ -f '"+root+"/kill-target' ] && [ \"$last\" = \"$(cat '"+root+"/kill-target')\" ]; then rm '"+root+"/kill-target'; kill -KILL \"$PPID\"; exit 1; fi\nif [ -f '"+root+"/fail-target' ] && [ \"$last\" = \"$(cat '"+root+"/fail-target')\" ]; then rm '"+root+"/fail-target'; exit 1; fi\nexec /usr/bin/mv \"$@\"\n", 0o755)
			write("bin/systemctl", "#!/bin/sh\ncase \"$1\" in is-enabled) if [ ! -f '"+root+"/etc/systemd/system/server-panel-docker-broker.service' ]; then exit 1; fi; if [ -f '"+root+"/enabled' ]; then echo enabled; else echo disabled; fi;; enable) touch '"+root+"/enabled';; show) case \"$*\" in *LoadState*) if [ -f '"+root+"/etc/systemd/system/server-panel-docker-broker.service' ]; then echo loaded; else echo not-found; fi; exit 0;; esac; if [ -f '"+root+"/active' ]; then echo active; else echo inactive; fi;; is-active) case \"$*\" in *docker.service*) exit 0;; *) test -f '"+root+"/active';; esac;; stop|disable) if [ -f '"+root+"/fail-stop' ]; then rm '"+root+"/fail-stop'; exit 1; fi; if [ \"$1\" = disable ]; then rm -f '"+root+"/enabled'; fi; rm -f '"+root+"/active';; restart) if [ -f '"+root+"/fail-restart' ]; then rm '"+root+"/fail-restart'; exit 1; fi; touch '"+root+"/active';; *) exit 0;; esac\n", 0o755)
			installer := strings.ReplaceAll(RestrictedDockerBrokerInstaller, "\r\n", "\n")
			installer = strings.ReplaceAll(installer, "PATH=/usr/sbin:/usr/bin:/sbin:/bin", "PATH="+root+"/bin:/usr/sbin:/usr/bin:/sbin:/bin")
			for _, prefix := range []string{"/usr/local", "/etc", "/run", "/opt"} {
				installer = strings.ReplaceAll(installer, prefix, root+prefix)
			}
			installer = strings.ReplaceAll(installer, root+"/run/server-panel-docker-broker/", root+"/run/b/")
			run := func(action, binary, unit string) error {
				t.Helper()
				write("input.bin", binary, 0o600)
				write("input.unit", unit, 0o600)
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				command := exec.CommandContext(ctx, "/bin/sh", "-s", "--", root+"/input.bin", root+"/input.unit", "nobody", fmt.Sprintf("%x", sha256.Sum256([]byte(binary))), fmt.Sprintf("%x", sha256.Sum256([]byte(unit))), action)
				command.Stdin = strings.NewReader(installer)
				output, err := command.CombinedOutput()
				if err != nil {
					return fmt.Errorf("%w: %s", err, output)
				}
				return nil
			}
			if err := run("install", "old-binary", "old-unit"); err != nil {
				t.Fatal(err)
			}
			dest := root + "/usr/local/sbin/server-panel-docker-broker"
			unit := root + "/etc/systemd/system/server-panel-docker-broker.service"
			environment := root + "/etc/server-panel-docker-broker.env"
			oldEnv, _ := os.ReadFile(environment)
			if failure == "rollback-copy" || failure == "rollback-member" {
				write("fail-target", unit, 0o600)
				if failure == "rollback-copy" {
					write("fail-copy", "1", 0o600)
				} else {
					write("fail-member", "1", 0o600)
				}
			} else if failure == "disabled-restart" {
				if err := os.Remove(root + "/active"); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(root + "/enabled"); err != nil {
					t.Fatal(err)
				}
				write("fail-restart", "1", 0o600)
			} else if failure == "rollback-stop" {
				write("fail-target", unit, 0o600)
				write("fail-stop", "1", 0o600)
			} else if failure == "interrupted" {
				write("kill-target", unit, 0o600)
			} else if failure == "restart" {
				write("fail-restart", "1", 0o600)
			} else {
				target := map[string]string{"binary": dest, "unit": unit, "environment": environment}[failure]
				write("fail-target", target, 0o600)
			}
			failureErr := run("upgrade", "new-binary", "new-unit")
			if failureErr == nil {
				t.Fatal("injected failure reported success")
			}
			if strings.HasPrefix(failure, "rollback-") {
				if strings.Contains(failureErr.Error(), "Previous broker installation restored after failure.") {
					t.Fatal("failed rollback reported success")
				}
				if _, err := os.Stat(root + "/etc/server-panel-docker-broker/install-transaction/ready"); err != nil {
					t.Fatal("failed rollback lost its recovery snapshot")
				}
			}
			if failure != "interrupted" && !strings.HasPrefix(failure, "rollback-") {
				for file, expected := range map[string]string{dest: "old-binary", unit: "old-unit", environment: string(oldEnv)} {
					actual, err := os.ReadFile(file)
					if err != nil || string(actual) != expected {
						t.Fatalf("previous installation lost: %s %v", file, err)
					}
				}
				if failure == "disabled-restart" {
					if _, err := os.Stat(root + "/active"); !os.IsNotExist(err) {
						t.Fatal("inactive service became active after rollback")
					}
					if _, err := os.Stat(root + "/enabled"); !os.IsNotExist(err) {
						t.Fatal("disabled service became enabled after rollback")
					}
				} else if _, err := os.Stat(root + "/active"); err != nil {
					t.Fatal("previous service was not restored")
				}
			}
			if err := run("repair", "new-binary", "new-unit"); err != nil {
				t.Fatal(err)
			}
			write("fail-group", "1", 0o600)
			if err := run("uninstall", "new-binary", "new-unit"); err == nil {
				t.Fatal("group removal failure reported success")
			}
			if _, err := os.Stat(environment); err != nil {
				t.Fatal("uninstall discarded group recovery metadata")
			}
			if err := run("uninstall", "new-binary", "new-unit"); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(dest); !os.IsNotExist(err) {
				t.Fatal("managed binary remained")
			}
			if _, err := os.Stat(root + "/opt/server-panel/compose/server-panel-acceptance-compose-smoke"); err != nil {
				t.Fatal("uninstall removed project data")
			}
		})
	}
}
