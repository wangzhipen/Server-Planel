//go:build integration

package database

import (
	"context"
	"encoding/base64"
	"os"
	"strconv"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

func TestRealSSHDatabaseGrant(t *testing.T) {
	address, username, password, fingerprint := os.Getenv("V7_DB_REAL_HOST"), os.Getenv("V7_DB_REAL_USER"), os.Getenv("V7_DB_REAL_PASSWORD"), os.Getenv("V7_DB_REAL_FINGERPRINT")
	if address == "" || username == "" || password == "" || fingerprint == "" {
		t.Skip("set V7_DB_REAL_HOST, V7_DB_REAL_USER, V7_DB_REAL_PASSWORD and V7_DB_REAL_FINGERPRINT")
	}
	port, _ := strconv.Atoi(os.Getenv("V7_DB_REAL_PORT"))
	if port == 0 {
		port = 22
	}
	repo := hosts.NewMemoryRepository(hosts.Host{ID: "v7-accept-db", Name: "v7-accept-db", Address: address, ConnectionMode: "direct", OS: "linux", SSHPort: port, CredentialID: "ssh", Enabled: true})
	access := hosts.NewAccessResolver(repo, nil)
	creds := credentials.NewMemoryRepository()
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	resolver, err := credentials.NewResolver(creds, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = resolver.Store("ssh", username, password, ""); err != nil {
		t.Fatal(err)
	}
	executor := &SSHExecutor{Direct: remote.NewDirectResolver(access, resolver), SSH: remote.NewSSHClient(remote.SSHClientOptions{}), HostKey: remote.NewFingerprintHostKeyCallback(map[string]string{address + ":" + strconv.Itoa(port): fingerprint}), User: hosts.User{ID: "admin", Role: "admin"}, HostID: "v7-accept-db", BackupRoots: []string{"/opt/server-panel/acceptance/v7"}}
	requests := []protocol.DatabaseRequest{
		{Action: "grant", Engine: "mariadb", Port: 13306, AdminUsername: username, AdminPassword: password, Database: "v7_accept_db", User: "v7_accept_user", Confirm: true},
		{Action: "backup", Engine: "mariadb", Port: 13306, AdminUsername: username, AdminPassword: password, Database: "v7_accept_db", BackupPath: "/opt/server-panel/acceptance/v7/v7_accept_db.integration.sql"},
	}
	for _, request := range requests {
		if _, err = executor.Execute(context.Background(), request); err != nil {
			t.Fatalf("action %s failed: %v", request.Action, err)
		}
	}
}

func TestRealSSHDatabaseRestore(t *testing.T) {
	address, username, password, fingerprint, digest := os.Getenv("V7_DB_REAL_HOST"), os.Getenv("V7_DB_REAL_USER"), os.Getenv("V7_DB_REAL_PASSWORD"), os.Getenv("V7_DB_REAL_FINGERPRINT"), os.Getenv("V7_DB_REAL_SHA256")
	if address == "" || username == "" || password == "" || fingerprint == "" || digest == "" {
		t.Skip("set V7_DB_REAL_HOST, V7_DB_REAL_USER, V7_DB_REAL_PASSWORD, V7_DB_REAL_FINGERPRINT and V7_DB_REAL_SHA256")
	}
	port, _ := strconv.Atoi(os.Getenv("V7_DB_REAL_PORT"))
	if port == 0 {
		port = 22
	}
	repo := hosts.NewMemoryRepository(hosts.Host{ID: "v7-accept-db", Name: "v7-accept-db", Address: address, ConnectionMode: "direct", OS: "linux", SSHPort: port, CredentialID: "ssh", Enabled: true})
	access := hosts.NewAccessResolver(repo, nil)
	creds := credentials.NewMemoryRepository()
	resolver, err := credentials.NewResolver(creds, base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = resolver.Store("ssh", username, password, ""); err != nil {
		t.Fatal(err)
	}
	executor := &SSHExecutor{Direct: remote.NewDirectResolver(access, resolver), SSH: remote.NewSSHClient(remote.SSHClientOptions{}), HostKey: remote.NewFingerprintHostKeyCallback(map[string]string{address + ":" + strconv.Itoa(port): fingerprint}), User: hosts.User{ID: "admin", Role: "admin"}, HostID: "v7-accept-db", BackupRoots: []string{"/opt/server-panel/acceptance/v7"}}
	request := protocol.DatabaseRequest{Action: "restore", Engine: "mariadb", Port: 13306, AdminUsername: username, AdminPassword: password, Database: "v7_accept_db", RestoreDatabase: "v7_accept_restore", BackupPath: "/opt/server-panel/acceptance/v7/v7_accept_db.sql", ExpectedSHA256: digest, Confirm: true}
	if _, err = executor.Execute(context.Background(), request); err != nil {
		t.Fatal(err)
	}
}
