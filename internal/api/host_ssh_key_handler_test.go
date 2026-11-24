package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
	hostservice "github.com/dapenginfo/server-panel-v4/internal/service/host"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/ssh"
	_ "modernc.org/sqlite"
)

type sshKeyRepository struct{}

func (sshKeyRepository) List(context.Context, hosts.User) ([]hosts.Host, error) {
	return []hosts.Host{sshKeyTestHost()}, nil
}
func (sshKeyRepository) Get(_ context.Context, _ hosts.User, id string) (hosts.Host, error) {
	if id != "host-1" {
		return hosts.Host{}, hosts.ErrDenied
	}
	return sshKeyTestHost(), nil
}

func sshKeyTestHost() hosts.Host {
	return hosts.Host{ID: "host-1", Name: "A", Address: "203.0.113.7", SSHPort: 22, ConnectionMode: "direct", Enabled: true}
}

func newSSHKeyTestKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

type auditLine struct{ action, outcome, message string }

func sshKeyEngine(t *testing.T, presented *ssh.PublicKey, audits *[]auditLine) *gin.Engine {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE hosts (id TEXT PRIMARY KEY, address TEXT NOT NULL, ssh_port INTEGER NOT NULL); INSERT INTO hosts VALUES ('host-1', '203.0.113.7', 22)`); err != nil {
		t.Fatal(err)
	}
	store, err := remote.NewTrustedHostKeyStore(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	check := remote.WithPinnedHostKeys(nil, func(hostname string) (ssh.PublicKey, bool, error) {
		return store.Lookup(context.Background(), hostname)
	})
	handler := NewHostHandler(hostservice.NewHostService(sshKeyRepository{}))
	handler.SetSSHHostKeys(&SSHHostKeys{Store: store, Check: check,
		Scan: func(context.Context, string, int) (ssh.PublicKey, error) {
			if *presented == nil {
				return nil, errors.New("connection refused")
			}
			return *presented, nil
		},
		Audit: func(_ context.Context, _ hosts.User, action, _, outcome, message string) {
			*audits = append(*audits, auditLine{action, outcome, message})
		}})
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", v8server.Principal{ID: "admin-id", Username: "admin", Role: "admin"})
		c.Next()
	})
	RegisterHostRoutes(engine.Group("/api/v8"), handler)
	return engine
}

func sshKeyCall(t *testing.T, engine *gin.Engine, method, body string) (int, map[string]any) {
	t.Helper()
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	request := httptest.NewRequest(method, "/api/v8/hosts/host-1/ssh-host-key", reader)
	request.Header.Set("Content-Type", "application/json")
	record := httptest.NewRecorder()
	engine.ServeHTTP(record, request)
	result := map[string]any{}
	_ = json.Unmarshal(record.Body.Bytes(), &result)
	return record.Code, result
}

func TestSSHHostKeyConfirmFlow(t *testing.T) {
	key := newSSHKeyTestKey(t)
	presented := &key
	var audits []auditLine
	engine := sshKeyEngine(t, presented, &audits)
	fingerprint := ssh.FingerprintSHA256(key)

	code, state := sshKeyCall(t, engine, http.MethodGet, "")
	if code != http.StatusOK || state["status"] != "unknown" || state["trusted"] != nil || state["presented"].(map[string]any)["fingerprint"] != fingerprint {
		t.Fatalf("first look: %d %v", code, state)
	}

	// Confirming without the flag, or another fingerprint, stores nothing.
	if code, _ := sshKeyCall(t, engine, http.MethodPost, `{"fingerprint":"`+fingerprint+`","confirm":false}`); code != http.StatusBadRequest {
		t.Fatalf("unconfirmed trust: %d", code)
	}
	if code, _ := sshKeyCall(t, engine, http.MethodPost, `{"fingerprint":"SHA256:something-else","confirm":true}`); code != http.StatusConflict {
		t.Fatalf("mismatched trust: %d", code)
	}

	code, state = sshKeyCall(t, engine, http.MethodPost, `{"fingerprint":"`+fingerprint+`","confirm":true}`)
	trusted, _ := state["trusted"].(map[string]any)
	if code != http.StatusOK || state["status"] != "trusted" || state["source"] != "panel" || trusted["fingerprint"] != fingerprint || trusted["trustedBy"] != "admin" {
		t.Fatalf("trust: %d %v", code, state)
	}

	// The server's key changes: refused and reported as changed.
	other := newSSHKeyTestKey(t)
	*presented = other
	code, state = sshKeyCall(t, engine, http.MethodGet, "")
	if code != http.StatusOK || state["status"] != "changed" || state["presented"].(map[string]any)["fingerprint"] != ssh.FingerprintSHA256(other) {
		t.Fatalf("changed: %d %v", code, state)
	}

	code, _ = sshKeyCall(t, engine, http.MethodDelete, "")
	if code != http.StatusOK {
		t.Fatalf("reset: %d", code)
	}
	code, state = sshKeyCall(t, engine, http.MethodGet, "")
	if code != http.StatusOK || state["status"] != "unknown" || state["trusted"] != nil {
		t.Fatalf("after reset: %d %v", code, state)
	}

	// Unreachable SSH port.
	*presented = nil
	if code, state = sshKeyCall(t, engine, http.MethodGet, ""); code != http.StatusOK || state["status"] != "unreachable" {
		t.Fatalf("unreachable: %d %v", code, state)
	}

	got := []string{}
	for _, line := range audits {
		got = append(got, line.action+":"+line.outcome)
	}
	if strings.Join(got, ",") != "host.ssh_host_key.trust:failure,host.ssh_host_key.trust:success,host.ssh_host_key.reset:success" {
		t.Fatalf("audits = %v", got)
	}
}

func TestServiceErrorCarriesTheRefusedHostKey(t *testing.T) {
	key := newSSHKeyTestKey(t)
	for _, test := range []struct {
		lookup  remote.HostKeyLookupFunc
		status  string
		message string
	}{
		{lookup: nil, status: "unknown", message: "not trusted yet"},
		{lookup: func(string) (ssh.PublicKey, bool, error) { return newSSHKeyTestKey(t), true, nil }, status: "changed", message: "host key changed"},
	} {
		err := remote.WithPinnedHostKeys(nil, test.lookup)("203.0.113.7:22", &net.TCPAddr{}, key)
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/v8/hosts/host-1/capabilities", nil)
		writeServiceError(ctx, err)
		var body struct {
			Message string `json:"message"`
			Code    string `json:"code"`
			HostKey struct {
				Status, KeyType, Fingerprint string
			} `json:"hostKey"`
		}
		_ = json.Unmarshal(recorder.Body.Bytes(), &body)
		if recorder.Code != http.StatusPreconditionFailed || body.Code != "SSH_HOST_KEY" || body.HostKey.Status != test.status || body.HostKey.Fingerprint != ssh.FingerprintSHA256(key) || !strings.Contains(body.Message, test.message) || len(body.Message) > 180 {
			t.Fatalf("%s: %d %s", test.status, recorder.Code, recorder.Body.String())
		}
	}
}
