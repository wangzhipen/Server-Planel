package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/dbreplica"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

func replicationRouter(t *testing.T, role string, run dbreplica.Runner, saved bool) (*gin.Engine, memorySettings, *[]dbreplica.Alert) {
	t.Helper()
	resolver, err := credentials.NewResolver(credentials.NewMemoryRepository(), base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.StoreOwned("user-1", "db-1", "root", "db-secret", ""); err != nil {
		t.Fatal(err)
	}
	store := memorySettings{}
	user := hosts.User{ID: "user-1", Role: "admin"}
	if saved {
		raw, _ := json.Marshal(databaseConnection{CredentialID: "db-1", Username: "root", Port: 3306})
		for _, host := range []string{"h1", "h2"} {
			store[databaseConnectionKey(user, host, "mysql")] = string(raw)
		}
	}
	repository := hosts.NewMemoryRepository(
		hosts.Host{ID: "h1", Name: "db-primary", Address: "10.0.0.5", OS: "linux", ConnectionMode: "agent", Enabled: true},
		hosts.Host{ID: "h2", Name: "db-replica", Address: "10.0.0.6", OS: "linux", ConnectionMode: "agent", Enabled: true},
	)
	fired := []dbreplica.Alert{}
	handler := &ReplicationHandler{Service: &dbreplica.Service{Run: run}, Watches: &dbreplica.Watches{Store: store}, Connections: store, Credentials: resolver,
		Hosts: hosts.NewAccessResolver(repository, nil), Fire: func(alert dbreplica.Alert) { fired = append(fired, alert) }}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v8")
	group.Use(func(c *gin.Context) { c.Set("server.panel.principal", server.Principal{ID: "user-1", Role: role}) })
	RegisterReplicationRoutes(group, handler)
	return router, store, &fired
}

func replicaHost(output string) dbreplica.Runner {
	return func(_ context.Context, _ hosts.User, _ string, _ string, _ time.Duration) (string, int, error) {
		return output, 0, nil
	}
}

const replicaOutput = "__VERSION__ 8.0.36|5|1|1\n__BIND__ 0.0.0.0\n__RS__ Source_Host=10.0.0.5\n__RS__ Replica_IO_Running=Yes\n__RS__ Replica_SQL_Running=Yes\n__RS__ Seconds_Behind_Source=3\n__OK__\n"

func TestReplicationRoutesNeedAdminAndASavedConnection(t *testing.T) {
	ran := false
	run := func(context.Context, hosts.User, string, string, time.Duration) (string, int, error) {
		ran = true
		return "", 0, nil
	}
	router, _, _ := replicationRouter(t, "member", run, true)
	if code, _ := storageCall(router, http.MethodGet, "/api/v8/hosts/h1/database-replication?engine=mysql", ""); code != http.StatusForbidden {
		t.Fatalf("member: %d", code)
	}
	router, _, _ = replicationRouter(t, "admin", run, false)
	code, body := storageCall(router, http.MethodGet, "/api/v8/hosts/h1/database-replication?engine=mysql", "")
	if code != http.StatusConflict || body["code"] != "NO_CONNECTION" {
		t.Fatalf("no saved connection: %d %v", code, body)
	}
	if code, _ := storageCall(router, http.MethodGet, "/api/v8/hosts/h1/database-replication?engine=oracle", ""); code != http.StatusBadRequest {
		t.Fatalf("unknown engine: %d", code)
	}
	if ran {
		t.Fatal("nothing should run on the host")
	}
}

func TestReplicationStatusWatchAndStop(t *testing.T) {
	router, store, fired := replicationRouter(t, "admin", replicaHost(replicaOutput), true)
	code, body := storageCall(router, http.MethodGet, "/api/v8/hosts/h2/database-replication?engine=mysql", "")
	status, _ := body["replication"].(map[string]any)
	if code != http.StatusOK || status["role"] != "replica" || body["watch"] != nil {
		t.Fatalf("status: %d %v", code, body)
	}
	if strings.Contains(storeDump(store), "db-secret") {
		t.Fatal("password stored with the watch")
	}
	if code, _ := storageCall(router, http.MethodPut, "/api/v8/hosts/h2/database-replication/watch", `{"engine":"mysql","enabled":true,"maxLagSeconds":5}`); code != http.StatusBadRequest {
		t.Fatalf("threshold under 10 s: %d", code)
	}
	if code, body := storageCall(router, http.MethodPut, "/api/v8/hosts/h2/database-replication/watch", `{"engine":"mysql","enabled":true,"maxLagSeconds":60}`); code != http.StatusOK {
		t.Fatalf("watch: %d %v", code, body)
	}
	if !strings.Contains(store["dbreplica.watches"], `"credentialId":"db-1"`) || strings.Contains(storeDump(store), "db-secret") {
		t.Fatalf("watch stored wrongly: %s", storeDump(store))
	}
	if code, _ := storageCall(router, http.MethodPost, "/api/v8/hosts/h2/database-replication/stop", `{"engine":"mysql","confirm":"db-primary"}`); code != http.StatusBadRequest {
		t.Fatalf("wrong host name accepted: %d", code)
	}
	if code, body := storageCall(router, http.MethodPost, "/api/v8/hosts/h2/database-replication/stop", `{"engine":"mysql","confirm":"db-replica"}`); code != http.StatusOK {
		t.Fatalf("stop: %d %v", code, body)
	}
	if strings.Contains(store["dbreplica.watches"], `"hostId":"h2"`) || len(*fired) != 1 || !(*fired)[0].Resolved {
		t.Fatalf("stop left the watch or its alert: %s %+v", storeDump(store), *fired)
	}
}

func TestReplicationSetupChecksBeforeRunning(t *testing.T) {
	ran := 0
	run := func(context.Context, hosts.User, string, string, time.Duration) (string, int, error) {
		ran++
		return "__UNSUPPORTED__ 数据库不是以系统服务运行（可能在容器里），无法自动修改配置\n", 0, nil
	}
	router, _, _ := replicationRouter(t, "admin", run, true)
	body := `{"engine":"mysql","primaryHostId":"h1","replicaHostId":"h2","primaryAddress":"10.0.0.5","replicaAddress":"10.0.0.6","listen":true,"confirm":"db-primary"}`
	if code, _ := storageCall(router, http.MethodPost, "/api/v8/database-replication/setup", body); code != http.StatusBadRequest || ran != 0 {
		t.Fatalf("confirmed with the primary's name: %d ran %d", code, ran)
	}
	body = strings.Replace(body, `"confirm":"db-primary"`, `"confirm":"db-replica"`, 1)
	code, payload := storageCall(router, http.MethodPost, "/api/v8/database-replication/setup", body)
	if code != http.StatusConflict || !strings.Contains(payload["message"].(string), "容器") {
		t.Fatalf("container refusal: %d %v", code, payload)
	}
}

func storeDump(store memorySettings) string {
	raw, _ := json.Marshal(store)
	return string(raw)
}
