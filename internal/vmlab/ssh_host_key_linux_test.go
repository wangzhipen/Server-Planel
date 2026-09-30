//go:build linux

package vmlab

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestNewSSHHostKeyIsAcceptedByOpenSSHKeygen(t *testing.T) {
	privateKey, publicKey, err := newSSHHostKey()
	if err != nil {
		t.Fatalf("generate SSH host key: %v", err)
	}
	if !strings.HasPrefix(privateKey, "-----BEGIN OPENSSH PRIVATE KEY-----") {
		t.Fatalf("cloud-init host key is not in OpenSSH private-key format")
	}
	signer, err := ssh.ParsePrivateKey([]byte(privateKey))
	if err != nil {
		t.Fatalf("generated host key cannot be parsed by Go SSH: %v", err)
	}
	if got := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))); got != publicKey {
		t.Fatal("generated SSH private and public host keys do not match")
	}
	sshKeygen, err := exec.LookPath("ssh-keygen")
	if err != nil {
		t.Skip("ssh-keygen is unavailable in this test environment")
	}
	keyPath := filepath.Join(t.TempDir(), "ssh_host_ed25519_key")
	if err := os.WriteFile(keyPath, []byte(privateKey), 0600); err != nil {
		t.Fatalf("write temporary generated key: %v", err)
	}
	output, err := exec.Command(sshKeygen, "-y", "-P", "", "-f", keyPath).Output()
	if err != nil {
		t.Fatalf("OpenSSH cannot derive the generated host public key: %v", err)
	}
	parsed, _, _, _, err := ssh.ParseAuthorizedKey(output)
	if err != nil {
		t.Fatalf("parse OpenSSH-derived public key: %v", err)
	}
	if string(parsed.Marshal()) != string(signer.PublicKey().Marshal()) {
		t.Fatal("OpenSSH-derived host public key does not match the generated key")
	}
}
