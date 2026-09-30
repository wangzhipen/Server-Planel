//go:build linux

package operations

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestWebsiteACLDoesNotExposeMaskedPermissions(t *testing.T) {
	for _, name := range []string{"setfacl", "getfacl"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Fatalf("ACL regression prerequisite missing: %s", name)
		}
	}
	directory := t.TempDir()
	if err := os.Chmod(directory, 0750); err != nil {
		t.Fatal(err)
	}
	run := func(name string, args ...string) string {
		t.Helper()
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s failed: %v %s", name, err, out)
		}
		return string(out)
	}
	run("setfacl", "-m", "u:65534:rwx,m::--x", "--", directory)
	before := run("getfacl", "-cn", "--", directory)
	run("setfacl", "-n", "-m", "u:1:--x", "--", directory)
	after := run("getfacl", "-cn", "--", directory)
	for _, acl := range []string{before, after} {
		if !strings.Contains(acl, "mask::--x") || !strings.Contains(acl, "user:65534:rwx\t#effective:--x") {
			t.Fatalf("masked rights widened: %s", acl)
		}
	}
	if !strings.Contains(after, "user:1:--x") {
		t.Fatal(after)
	}
}

func TestWebsiteTransactionRestoresConfigAndRemovesItsStagingFiles(t *testing.T) {
	for _, failure := range []string{"", "nginx", "reload"} {
		t.Run("failure_"+failure, func(t *testing.T) {
			root := t.TempDir()
			bin := filepath.Join(root, "bin")
			stage := filepath.Join(root, "stage")
			for _, dir := range []string{bin, stage} {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			for name, script := range map[string]string{
				"sudo":      "#!/bin/sh\n[ \"$1\" = -n ] && shift\nexec \"$@\"\n",
				"nginx":     "#!/bin/sh\n[ \"$WEBSITE_TEST_FAILURE\" != nginx ]\n",
				"systemctl": "#!/bin/sh\n[ \"$WEBSITE_TEST_FAILURE\" != reload ]\n",
			} {
				if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
			}
			target := filepath.Join(root, "site.conf")
			if err := os.WriteFile(target, []byte("previous valid config\n"), 0600); err != nil {
				t.Fatal(err)
			}
			command, err := websiteCommand(protocol.OperationRequest{Area: "website", Action: "update", Domain: "vm.example.test", Root: "/var/www/example", Confirm: true})
			if err != nil {
				t.Fatal(err)
			}
			command = strings.ReplaceAll(command, "/etc/nginx/conf.d/server-panel-vm-example-test.conf", target)
			command = strings.ReplaceAll(command, "/tmp/server-panel-", stage+"/server-panel-")
			run := exec.Command("sh", "-c", command)
			run.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "WEBSITE_TEST_FAILURE="+failure)
			out, err := run.CombinedOutput()
			if (failure == "") != (err == nil) {
				t.Fatalf("transaction outcome: %v %s", err, out)
			}
			config, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if failure != "" && string(config) != "previous valid config\n" {
				t.Fatalf("failed update lost previous config: %s", config)
			}
			if failure == "" && !strings.Contains(string(config), "server_name vm.example.test") {
				t.Fatal("candidate not applied")
			}
			files, err := os.ReadDir(stage)
			if err != nil || len(files) != 0 {
				t.Fatalf("staging leaked: %v %v", files, err)
			}
		})
	}
}
