//go:build integration

package web

import (
	"context"
	"database/sql"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	_ "modernc.org/sqlite"
)

func TestRealMonitoringHTTPAPIUsesAuthorizedDirectHost(t *testing.T) {
	host, user, password, fingerprint := os.Getenv("V4_SSH_HOST"), os.Getenv("V4_SSH_USER"), os.Getenv("V4_SSH_PASSWORD"), os.Getenv("V4_SSH_FINGERPRINT")
	if host == "" || user == "" || password == "" || fingerprint == "" {
		t.Skip("set V4_SSH_HOST, V4_SSH_USER, V4_SSH_PASSWORD and V4_SSH_FINGERPRINT for real monitoring HTTP validation")
	}
	port, err := strconv.Atoi(os.Getenv("V4_SSH_PORT"))
	if err != nil || port == 0 {
		port = 22
	}
	secrets, err := credentials.NewResolver(credentials.NewMemoryRepository(), base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = secrets.Store("credential", user, password, ""); err != nil {
		t.Fatal(err)
	}
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.Exec(`CREATE TABLE monitoring_samples (host_id TEXT NOT NULL,captured_at INTEGER NOT NULL,cpu_usage REAL NOT NULL,memory_usage REAL NOT NULL,disk_usage REAL NOT NULL,disk_io_read REAL NOT NULL,disk_io_write REAL NOT NULL,network_receive REAL NOT NULL,network_transmit REAL NOT NULL,load_one REAL NOT NULL,process_count INTEGER NOT NULL, PRIMARY KEY(host_id,captured_at))`); err != nil {
		t.Fatal(err)
	}
	access := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "vmware", Name: "VMware", Address: host, SSHPort: port, ConnectionMode: "direct", CredentialID: "credential", Enabled: true}), nil)
	collector := monitoring.NewDirectCollector(remote.NewDirectResolver(access, secrets), remote.NewSSHClient(remote.SSHClientOptions{ConnectTimeout: 5 * time.Second, HandshakeTimeout: 5 * time.Second}), remote.NewFingerprintHostKeyCallback(map[string]string{host + ":" + strconv.Itoa(port): fingerprint}))
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	authService := auth.NewService(store, time.Hour)
	session, _, err := authService.Login(context.Background(), "admin", "password")
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(Services{Auth: authService, Hosts: access, StaticDir: "../../web/static", Monitor: monitoring.NewService(collector, monitoring.NewSQLiteHistoryRepository(database))})
	current := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/vmware/monitor/current", nil)
	current.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	currentResponse := httptest.NewRecorder()
	server.ServeHTTP(currentResponse, current)
	if currentResponse.Code != http.StatusOK {
		t.Fatalf("real current API = %d", currentResponse.Code)
	}
	time.Sleep(1100 * time.Millisecond)
	currentResponse = httptest.NewRecorder()
	server.ServeHTTP(currentResponse, current)
	if currentResponse.Code != http.StatusOK {
		t.Fatalf("second real current API = %d", currentResponse.Code)
	}
	history := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/vmware/monitor/history?range=1h", nil)
	history.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	historyResponse := httptest.NewRecorder()
	server.ServeHTTP(historyResponse, history)
	if historyResponse.Code != http.StatusOK || len(historyResponse.Body.Bytes()) < 30 {
		t.Fatalf("real history API = %d %s", historyResponse.Code, historyResponse.Body.String())
	}
}
