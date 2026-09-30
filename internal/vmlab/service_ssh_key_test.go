package vmlab

import (
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestNewSSHHostKeyProducesOpenSSHPrivateKeyAndMatchingPublicKey(t *testing.T) {
	privateKey, publicKey, err := newSSHHostKey()
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	if !strings.HasPrefix(privateKey, "-----BEGIN OPENSSH PRIVATE KEY-----") {
		t.Fatalf("host key is not in the format accepted by cloud-init ssh-keygen")
	}
	signer, err := ssh.ParsePrivateKey([]byte(privateKey))
	if err != nil {
		t.Fatalf("parse generated host key: %v", err)
	}
	if got := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))); got != publicKey {
		t.Fatal("generated private host key does not match the persisted public host key")
	}
}
