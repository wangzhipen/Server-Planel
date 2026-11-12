package dbreplica

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var admin = hosts.User{ID: "a", Role: "admin"}

// fakeHosts answers scripts per host and records them.
type fakeHosts struct {
	answer  func(hostID, script string) string
	scripts map[string][]string
}

func (f *fakeHosts) service() *Service {
	f.scripts = map[string][]string{}
	return &Service{Run: func(_ context.Context, _ hosts.User, hostID, script string, _ time.Duration) (string, int, error) {
		f.scripts[hostID] = append(f.scripts[hostID], script)
		// The interactive shell echoes the script first.
		return script + "\n" + f.answer(hostID, script), 0, nil
	}}
}

const mysqlReplicaOutput = `
__VERSION__ 8.0.36|142|1|1
__BIND__ 0.0.0.0
__RS__ Replica_IO_State=Waiting for source to send event
__RS__ Source_Host=10.0.0.5
__RS__ Source_Port=3306
__RS__ Replica_IO_Running=Yes
__RS__ Replica_SQL_Running=Yes
__RS__ Seconds_Behind_Source=12
__RS__ Last_IO_Error=
__RS__ Last_SQL_Error=
__OK__
`

const mysqlPrimaryOutput = `
__VERSION__ 10.11.6-MariaDB-0ubuntu0.24.04.1|1|1|0
__BIND__ 127.0.0.1
__DOWN__ 10.0.0.6:51234	Master has sent all binlog to slave; waiting for more updates
__OK__
`

func mysqlConn() Conn {
	return Conn{Engine: "mysql", Port: 3306, User: "root", Password: "s3cr'et\"pw"}
}
func pgConn() Conn {
	return Conn{Engine: "postgresql", Port: 5432, User: "postgres", Password: "pg:secret"}
}

func TestMySQLStatusParsesReplicaAndPrimary(t *testing.T) {
	host := &fakeHosts{answer: func(hostID, _ string) string {
		if hostID == "replica" {
			return mysqlReplicaOutput
		}
		return mysqlPrimaryOutput
	}}
	service := host.service()
	replica, err := service.Status(context.Background(), admin, "replica", mysqlConn())
	if err != nil || replica.Role != "replica" || replica.ServerID != 142 || !replica.ReadOnly || replica.Replica.SourceHost != "10.0.0.5" || !replica.Replica.IORunning || *replica.Replica.LagSeconds != 12 {
		t.Fatalf("replica = %+v %+v, %v", replica, replica.Replica, err)
	}
	if level, _ := replica.Problem(300); level != "" {
		t.Fatal("healthy replica reported")
	}
	if level, text := replica.Problem(5); level != "warning" || !strings.Contains(text, "12") {
		t.Fatalf("lag problem = %s %s", level, text)
	}
	primary, _ := service.Status(context.Background(), admin, "primary", mysqlConn())
	if primary.Role != "primary" || primary.Engine != "mariadb" || !primary.LocalOnly || len(primary.Replicas) != 1 || primary.Replicas[0].Address != "10.0.0.6" {
		t.Fatalf("primary = %+v", primary)
	}
}

func TestStoppedReplicaIsCritical(t *testing.T) {
	status := parseMySQLStatus("mysql", "__RS__ Master_Host=10.0.0.5\n__RS__ Slave_IO_Running=Connecting\n__RS__ Slave_SQL_Running=Yes\n__RS__ Seconds_Behind_Master=NULL\n__RS__ Last_IO_Error=error connecting to master\n")
	level, text := status.Problem(300)
	if level != "critical" || !strings.Contains(text, "error connecting") || status.Replica.LagSeconds != nil {
		t.Fatalf("%s %s %+v", level, text, status.Replica)
	}
}

func TestPostgresStatus(t *testing.T) {
	standby := parsePostgresStatus("__VERSION__ 16.2|t|replica|*\n__RECV__ 10.0.0.5|5432|streaming\n__LAG__ 0|f\n__OK__\n")
	if standby.Role != "replica" || !standby.Replica.IORunning || !standby.Replica.SQLRunning || *standby.Replica.LagSeconds != 0 || standby.LocalOnly {
		t.Fatalf("standby = %+v %+v", standby, standby.Replica)
	}
	broken := parsePostgresStatus("__VERSION__ 16.2|t|replica|*\n__RECV__ \n__LAG__ 95.5|t\n")
	if level, _ := broken.Problem(60); level != "critical" {
		t.Fatalf("broken standby = %+v", broken.Replica)
	}
	primary := parsePostgresStatus("__VERSION__ 16.2|f|replica|localhost\n__DOWN__ 10.0.0.6|streaming|0.25\n")
	if primary.Role != "primary" || !primary.LocalOnly || *primary.Replicas[0].LagSeconds != 0.25 {
		t.Fatalf("primary = %+v", primary)
	}
}

// Passwords travel only base64-encoded into a 0600 file; no script names
// them in plain text, and none contains a tab (interactive shells complete
// on tabs).
func TestScriptsNeverCarryPlainSecrets(t *testing.T) {
	c := mysqlConn()
	scripts := []string{
		mysqlStatusScript(c), postgresStatusScript(pgConn()),
		mysqlConfigScript(c, 7, true, true), postgresPrimaryScript(pgConn(), "10.0.0.6", true),
		userScript(c, "10.0.0.6", "ReplPassw0rdXYZ"), userScript(pgConn(), "10.0.0.6", "ReplPassw0rdXYZ"),
		mysqlCopyScript(c, "10.0.0.5", 3306, "ReplPassw0rdXYZ"), postgresCopyScript(pgConn(), "10.0.0.5", 5432, "ReplPassw0rdXYZ"),
	}
	for index, script := range scripts {
		for _, secret := range []string{"s3cr'et", "pg:secret", "ReplPassw0rdXYZ"} {
			if strings.Contains(script, secret) {
				t.Fatalf("script %d carries %q", index, secret)
			}
		}
		if strings.Contains(script, "\t") {
			t.Fatalf("script %d contains a tab", index)
		}
		if len(script) > 8000 {
			t.Fatalf("script %d is %d bytes, over the host executor's limit", index, len(script))
		}
		if !strings.Contains(script, "umask 077") {
			t.Fatalf("script %d does not restrict its files", index)
		}
	}
}

func TestSetupRefusesUnsafePairs(t *testing.T) {
	host := &fakeHosts{answer: func(hostID, _ string) string {
		if hostID == "replica" {
			return mysqlReplicaOutput
		}
		return mysqlPrimaryOutput
	}}
	service := host.service()
	request := SetupRequest{Primary: Endpoint{"primary", mysqlConn()}, Replica: Endpoint{"primary", mysqlConn()}, PrimaryAddress: "10.0.0.5", ReplicaAddress: "10.0.0.6"}
	if _, err := service.Setup(context.Background(), admin, request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("same host: %v", err)
	}
	request.Replica.HostID = "replica"
	request.PrimaryAddress = "10.0.0.5; rm -rf /"
	if _, err := service.Setup(context.Background(), admin, request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad address: %v", err)
	}
	request.PrimaryAddress = "10.0.0.5"
	// The primary only listens on 127.0.0.1 and listening was not allowed.
	if _, err := service.Setup(context.Background(), admin, request); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("local-only primary: %v", err)
	}
	request.Listen = true
	// The replica already replicates.
	if _, err := service.Setup(context.Background(), admin, request); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "10.0.0.5") {
		t.Fatalf("busy replica: %v", err)
	}
	request.Replica.Conn.Engine = "postgresql"
	if _, err := service.Setup(context.Background(), admin, request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("mixed engines: %v", err)
	}
}

func TestSetupRunsTheStepsInOrder(t *testing.T) {
	host := &fakeHosts{answer: func(hostID, script string) string {
		switch {
		case strings.Contains(script, "SHOW REPLICA STATUS"):
			if hostID == "replica" {
				return "__VERSION__ 8.0.36|1|1|0\n__BIND__ 0.0.0.0\n__OK__\n"
			}
			return "__VERSION__ 8.0.36|1|1|0\n__BIND__ 0.0.0.0\n__OK__\n"
		case strings.Contains(script, "zz-server-panel-replication.cnf"):
			return "__STEP__ 已写入配置\n__OK__\n"
		case strings.Contains(script, "u.sql"):
			return "__STEP__ 已创建复制账号 sp_repl\n__OK__\n"
		case strings.Contains(script, "job.sh"):
			return "__STEP__ 已在从库上开始复制初始数据\n__OK__\n"
		}
		return "__FAILED__ unexpected\n"
	}}
	service := host.service()
	steps, err := service.Setup(context.Background(), admin, SetupRequest{Primary: Endpoint{"primary", mysqlConn()}, Replica: Endpoint{"replica", mysqlConn()}, PrimaryAddress: "10.0.0.5", ReplicaAddress: "10.0.0.6"})
	if err != nil || len(steps) != 4 {
		t.Fatalf("steps = %+v, %v", steps, err)
	}
	// Both had server-id 1: the replica gets a different one.
	replicaConfig := host.scripts["replica"][1]
	if strings.Contains(replicaConfig, "server-id = 1\n") {
		t.Fatal("replica kept the primary's server id")
	}
	if !strings.Contains(host.scripts["replica"][2], "nc -z -w 5 '10.0.0.5' 3306") {
		t.Fatal("copy does not check the primary is reachable first")
	}
}

func TestSetupStopsAtTheFirstRefusal(t *testing.T) {
	host := &fakeHosts{answer: func(hostID, script string) string {
		if strings.Contains(script, "SHOW REPLICA STATUS") {
			return "__VERSION__ 8.0.36|1|1|0\n__BIND__ 0.0.0.0\n__OK__\n"
		}
		if strings.Contains(script, "zz-server-panel-replication.cnf") {
			return "__UNSUPPORTED__ 数据库不是以系统服务运行（可能在容器里），无法自动修改配置\n"
		}
		t.Fatalf("ran past the refusal: %s", script[:40])
		return ""
	}}
	_, err := host.service().Setup(context.Background(), admin, SetupRequest{Primary: Endpoint{"primary", mysqlConn()}, Replica: Endpoint{"replica", mysqlConn()}, PrimaryAddress: "10.0.0.5", ReplicaAddress: "10.0.0.6"})
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "容器") {
		t.Fatalf("err = %v", err)
	}
}

func TestCopyStatus(t *testing.T) {
	host := &fakeHosts{answer: func(string, string) string {
		return "__STATE__ failed 用复制账号连不上主库\n__LOG__ 读取主库的数据库列表\n__LOG__ 失败：用复制账号连不上主库\n__OK__\n"
	}}
	state, err := host.service().CopyStatus(context.Background(), admin, "replica")
	if err != nil || state.State != "failed" || state.Reason != "用复制账号连不上主库" || !strings.Contains(state.Log, "读取主库") {
		t.Fatalf("state = %+v, %v", state, err)
	}
}

type memorySettings map[string]string

func (m memorySettings) Get(_ context.Context, key string) (string, bool, error) {
	value, ok := m[key]
	return value, ok, nil
}

func (m memorySettings) SetMany(_ context.Context, values map[string]string) error {
	for key, value := range values {
		m[key] = value
	}
	return nil
}

func TestWatchesAndCheck(t *testing.T) {
	watches := &Watches{Store: memorySettings{}}
	ctx := context.Background()
	_ = watches.Set(ctx, Watch{HostID: "replica", Engine: "mysql", CredentialID: "c1", MaxLagSeconds: 5}, false)
	_ = watches.Set(ctx, Watch{HostID: "gone", Engine: "postgresql", CredentialID: "c2"}, false)
	_ = watches.Set(ctx, Watch{HostID: "replica", Engine: "mariadb", CredentialID: "c3", MaxLagSeconds: 5}, false)
	list, _ := watches.List(ctx)
	if len(list) != 2 {
		t.Fatalf("watches = %+v", list)
	}
	if found, ok := watches.Find(ctx, "replica", "mysql"); !ok || found.CredentialID != "c3" {
		t.Fatalf("mysql and mariadb are one watch: %+v", found)
	}
	host := &fakeHosts{answer: func(string, string) string { return mysqlReplicaOutput }}
	alerts := host.service().Check(ctx, list, func(watch Watch) (Conn, error) {
		if watch.CredentialID == "c2" {
			return Conn{}, errors.New("credential not found")
		}
		return mysqlConn(), nil
	})
	if len(alerts) != 2 {
		t.Fatalf("alerts = %+v", alerts)
	}
	for _, alert := range alerts {
		if alert.HostID == "replica" && (alert.Level != "warning" || alert.Resolved || alert.Key != "dbreplica:replica:mysql") {
			t.Fatalf("lagging replica: %+v", alert)
		}
		if alert.HostID == "gone" && !strings.Contains(alert.Text, "重新连接") {
			t.Fatalf("lost credential: %+v", alert)
		}
	}
	_ = watches.Set(ctx, Watch{HostID: "replica", Engine: "mysql"}, true)
	if list, _ := watches.List(ctx); len(list) != 1 {
		t.Fatalf("removal kept %+v", list)
	}
}
