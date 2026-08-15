//go:build integration

package monitoring

import (
	"context"
	"database/sql"
	"encoding/base64"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	_ "modernc.org/sqlite"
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
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.Exec(`CREATE TABLE monitoring_samples (host_id TEXT NOT NULL,captured_at INTEGER NOT NULL,cpu_usage REAL NOT NULL,memory_usage REAL NOT NULL,disk_usage REAL NOT NULL,disk_io_read REAL NOT NULL,disk_io_write REAL NOT NULL,network_receive REAL NOT NULL,network_transmit REAL NOT NULL,load_one REAL NOT NULL,process_count INTEGER NOT NULL, PRIMARY KEY(host_id,captured_at))`); err != nil {
		t.Fatal(err)
	}
	service := NewService(collector, NewSQLiteHistoryRepository(database))
	sample, err := service.Current(context.Background(), hosts.User{ID: "integration-admin", Role: "admin"}, "integration-host")
	if err != nil {
		t.Fatalf("V4 Go monitoring collection failed: %v", err)
	}
	if sample.Hostname == "" || sample.Memory.TotalBytes <= 0 || sample.CPU.Cores <= 0 || len(sample.Disk) == 0 || len(sample.Network) == 0 || sample.ProcessCount <= 0 {
		t.Fatalf("monitoring sample is incomplete: hostname=%t memory=%d cores=%d disks=%d", sample.Hostname != "", sample.Memory.TotalBytes, sample.CPU.Cores, len(sample.Disk))
	}
	time.Sleep(1100 * time.Millisecond)
	if _, err = service.Current(context.Background(), hosts.User{ID: "integration-admin", Role: "admin"}, "integration-host"); err != nil {
		t.Fatal(err)
	}
	points, err := service.History(context.Background(), "integration-host", "1h")
	if err != nil || len(points) == 0 {
		t.Fatalf("real monitoring history = %#v, %v", points, err)
	}
}
