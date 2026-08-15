//go:build integration

package monitoring

import (
	"context"
	"encoding/base64"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

func TestRealDirectMonitoringSample(t *testing.T) {
	host := os.Getenv("V4_SSH_HOST")
	user := os.Getenv("V4_SSH_USER")
	password := os.Getenv("V4_SSH_PASSWORD")
	fingerprint := os.Getenv("V4_SSH_FINGERPRINT")
	if host == "" || user == "" || password == "" || fingerprint == "" {
		t.Skip("set V4_SSH_HOST, V4_SSH_USER, V4_SSH_PASSWORD and V4_SSH_FINGERPRINT for real monitoring validation")
	}
	port, err := strconv.Atoi(os.Getenv("V4_SSH_PORT"))
	if err != nil || port == 0 {
		port = 22
	}
	resolver, err := credentials.NewResolver(credentials.NewMemoryRepository(), base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = resolver.Store("integration-credential", user, password, ""); err != nil {
		t.Fatal(err)
	}
	direct := remote.NewDirectResolver(hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "integration-host", Address: host, SSHPort: port, ConnectionMode: "direct", CredentialID: "integration-credential", Enabled: true}), nil), resolver)
	client := remote.NewSSHClient(remote.SSHClientOptions{ConnectTimeout: 5 * time.Second, HandshakeTimeout: 5 * time.Second, CommandTimeout: 15 * time.Second})
	collector := NewDirectCollector(direct, client, remote.NewFingerprintHostKeyCallback(map[string]string{host + ":" + strconv.Itoa(port): fingerprint}))
	sample, err := collector.Collect(context.Background(), hosts.User{ID: "integration-admin", Role: "admin"}, "integration-host")
	if err != nil {
		t.Fatalf("V4 Go monitoring collection failed: %v", err)
	}
	if sample.Hostname == "" || sample.Memory.TotalBytes <= 0 || sample.CPU.Cores <= 0 || len(sample.Disk) == 0 {
		t.Fatalf("monitoring sample is incomplete: hostname=%t memory=%d cores=%d disks=%d", sample.Hostname != "", sample.Memory.TotalBytes, sample.CPU.Cores, len(sample.Disk))
	}
}
