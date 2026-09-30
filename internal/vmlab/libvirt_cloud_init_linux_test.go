//go:build linux

package vmlab

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type persistentSeedRunner struct {
	outputPath string
	userData   string
}

func (r *persistentSeedRunner) Run(_ context.Context, binary string, args ...string) (string, error) {
	if binary != cloudISOPath {
		return "", ErrUnavailable
	}
	for _, arg := range args {
		if strings.HasPrefix(arg, "-output") {
			continue
		}
		if strings.HasPrefix(arg, "user-data=") {
			data, err := os.ReadFile(strings.TrimPrefix(arg, "user-data="))
			if err != nil {
				return "", err
			}
			r.userData = string(data)
		}
		if strings.HasPrefix(arg, "-output=") {
			r.outputPath = strings.TrimPrefix(arg, "-output=")
		}
	}
	for i, arg := range args {
		if arg == "-output" && i+1 < len(args) {
			r.outputPath = args[i+1]
		}
	}
	if r.outputPath == "" {
		return "", ErrInvalidInput
	}
	return "", os.WriteFile(r.outputPath, make([]byte, 32*1024), 0600)
}

func TestCloudInitUserDataEnablesSSHBeforeGuestReadinessCheck(t *testing.T) {
	spec := ProvisionSpec{
		Username:          "ubuntu",
		AuthorizedKey:     "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFakeAcceptanceKey panel-test",
		SSHHostPrivateKey: "-----BEGIN OPENSSH PRIVATE KEY-----\nacceptance-only\n-----END OPENSSH PRIVATE KEY-----",
		DataDisks:         []DataDisk{{Filesystem: "ext4", MountPoint: "/data"}},
	}
	data := string(cloudInitUserData(spec))
	for _, required := range []string{
		"#cloud-config\n",
		"ssh_deletekeys: false\n",
		"ssh_genkeytypes: []\n",
		"ssh_authorized_keys:",
		"ssh_keys:\n  ed25519_private: |",
		"runcmd:\n  - [systemctl, enable, --now, ssh]",
		"disk_setup:",
		"fs_setup:",
		"mounts:",
	} {
		if !strings.Contains(data, required) {
			t.Fatalf("cloud-init user-data is missing %q", required)
		}
	}
}

func TestPersistentNoCloudUserDataKeepsIdentityWithoutBootstrapSecrets(t *testing.T) {
	data := string(persistentSeedUserData())
	if data != "#cloud-config\nssh_deletekeys: false\nssh_genkeytypes: []\n" {
		t.Fatalf("persistent seed user-data must be minimal and stable, got %q", data)
	}
	for _, forbidden := range []string{"ssh_keys:", "ssh_authorized_keys:", "PRIVATE KEY", "password:"} {
		if strings.Contains(data, forbidden) {
			t.Fatalf("persistent seed user-data contains bootstrap material %q", forbidden)
		}
	}
}

func TestWritePersistentSeedISOReplacesBootstrapMediaWithStableCredentialFreeSeed(t *testing.T) {
	root := filepath.Join(t.TempDir(), "vm-data")
	seedDir := filepath.Join(root, "instances", "00000000-0000-4000-8000-000000000001", "seed")
	if err := os.MkdirAll(seedDir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"user-data":      "ssh_keys: secret-bootstrap-material",
		"meta-data":      "instance-id: 00000000-0000-4000-8000-000000000001\n",
		"network-config": "version: 2\n",
		"seed.iso":       "old-secret-media",
	} {
		if err := os.WriteFile(filepath.Join(seedDir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	runner := &persistentSeedRunner{}
	backend := &LibvirtBackend{DataRoot: root, Runner: runner}
	seedISO := filepath.Join(seedDir, "seed.iso")
	if err := backend.writePersistentSeedISO(context.Background(), seedDir, seedISO); err != nil {
		t.Fatalf("replace bootstrap media: %v", err)
	}
	if runner.userData != string(persistentSeedUserData()) {
		t.Fatalf("ISO builder received non-minimal user-data: %q", runner.userData)
	}
	if runner.outputPath != seedISO+".next" {
		t.Fatalf("ISO must be staged beside the managed seed, got %q", runner.outputPath)
	}
	if _, err := os.Lstat(runner.outputPath); !os.IsNotExist(err) {
		t.Fatalf("staging ISO remains after atomic replacement: %v", err)
	}
	media, err := os.ReadFile(seedISO)
	if err != nil || len(media) != 32*1024 || string(media) == "old-secret-media" {
		t.Fatalf("persistent seed was not replaced: bytes=%d err=%v", len(media), err)
	}
}
