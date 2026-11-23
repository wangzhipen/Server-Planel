package redisadmin

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestCommandKeepsThePasswordOffTheCommandLine(t *testing.T) {
	cmd := command(Conn{Host: "127.0.0.1", Port: 6379, Password: "p'w"}, "GET", "a b")
	if !strings.Contains(cmd, `REDISCLI_AUTH='p'\''w' "$RC" --no-auth-warning -h '127.0.0.1' -p 6379 -n 0 --raw 'GET' 'a b'`) {
		t.Fatalf("command %s", cmd)
	}
	docker := command(Conn{Port: 6379, Container: "redis", Password: "x"}, "INFO")
	if !strings.HasPrefix(docker, "REDISCLI_AUTH='x' docker exec -e REDISCLI_AUTH 'redis' redis-cli ") {
		t.Fatalf("docker command %s", docker)
	}
	if err := (Conn{Port: 6379, Host: "h;rm -rf /"}).validate(); err == nil {
		t.Fatal("unsafe host accepted")
	}
}

func TestCommandWithEnvNeverPutsPasswordInCommand(t *testing.T) {
	cmd, env := commandWithEnv(Conn{Host: "127.0.0.1", Port: 6379, Password: "s3cr3t'pass"}, "GET", "k")
	if strings.Contains(cmd, "s3cr3t") || strings.Contains(cmd, "REDISCLI_AUTH=") {
		t.Fatalf("password leaked into shell command: %q", cmd)
	}
	if env["REDISCLI_AUTH"] != "s3cr3t'pass" {
		t.Fatalf("expected REDISCLI_AUTH in env, got %+v", env)
	}

	dockerCmd, dockerEnv := commandWithEnv(Conn{Port: 6379, Container: "redis", Password: "d0cker-secret"}, "INFO")
	if strings.Contains(dockerCmd, "d0cker-secret") || strings.Contains(dockerCmd, "REDISCLI_AUTH=") {
		t.Fatalf("password leaked into docker command: %q", dockerCmd)
	}
	if !strings.HasPrefix(dockerCmd, "docker exec -e REDISCLI_AUTH 'redis' redis-cli ") {
		t.Fatalf("unexpected docker command: %q", dockerCmd)
	}
	if dockerEnv["REDISCLI_AUTH"] != "d0cker-secret" {
		t.Fatalf("expected REDISCLI_AUTH in docker env, got %+v", dockerEnv)
	}

	// Service.exec must prefer RunWithEnv when configured.
	var gotCmd string
	var gotEnv map[string]string
	svc := &Service{
		Run: func(_ context.Context, _ hosts.User, _, _ string, _ time.Duration) (hostexec.Result, error) {
			t.Fatal("legacy Run should not be called when RunWithEnv is configured")
			return hostexec.Result{}, nil
		},
		RunWithEnv: func(_ context.Context, _ hosts.User, _, c string, e map[string]string, _ time.Duration) (hostexec.Result, error) {
			gotCmd, gotEnv = c, e
			return hostexec.Result{Output: "# Server\r\nredis_version:7.2.4\r\n"}, nil
		},
	}
	if _, err := svc.Info(context.Background(), hosts.User{}, "h1", Conn{Port: 6379, Password: "top-secret"}); err != nil {
		t.Fatalf("Info via RunWithEnv: %v", err)
	}
	if strings.Contains(gotCmd, "top-secret") || gotEnv["REDISCLI_AUTH"] != "top-secret" {
		t.Fatalf("unexpected RunWithEnv call: cmd=%q env=%+v", gotCmd, gotEnv)
	}
}

func TestParseInfo(t *testing.T) {
	info := ParseInfo("# Server\r\nredis_version:7.2.4\r\nrole:master\r\nused_memory:1048576\r\nkeyspace_hits:90\r\nkeyspace_misses:10\r\n# Keyspace\r\ndb0:keys=12,expires=1,avg_ttl=0\r\ndb3:keys=4,expires=0,avg_ttl=0\r\n")
	if info.Version != "7.2.4" || info.UsedMemory != 1048576 || info.HitRate != 90 || info.Keyspace["db0"] != 12 || info.Keyspace["db3"] != 4 {
		t.Fatalf("info %+v", info)
	}
}

func TestScanAndValueReplies(t *testing.T) {
	replies := map[string]hostexec.Result{
		"SCAN":   {Output: `["17",[["user:1","hash",-1],["cache:a","string",5000]]]`},
		"HSCAN":  {Output: `{"type":"hash","ttl":-1,"len":2,"items":["name","alice","age","30"]}`},
		"NOAUTH": {Output: "NOAUTH Authentication required."},
	}
	pick := ""
	service := &Service{Run: func(_ context.Context, _ hosts.User, _, cmd string, _ time.Duration) (hostexec.Result, error) {
		return replies[pick], nil
	}}
	ctx := context.Background()
	conn := Conn{Port: 6379}
	pick = "SCAN"
	page, err := service.Scan(ctx, hosts.User{}, "h1", conn, "0", "*", 100)
	if err != nil || page.Cursor != "17" || len(page.Keys) != 2 || page.Keys[0].Name != "cache:a" || page.Keys[0].TTLms != 5000 {
		t.Fatalf("page %+v err %v", page, err)
	}
	pick = "HSCAN"
	value, err := service.Get(ctx, hosts.User{}, "h1", conn, "user:1")
	if err != nil || value.Type != "hash" || value.Length != 2 || string(value.Items) != `["name","alice","age","30"]` {
		t.Fatalf("value %+v err %v", value, err)
	}
	pick = "NOAUTH"
	if _, err := service.Info(ctx, hosts.User{}, "h1", conn); !errors.Is(err, ErrRedisFailed) || !strings.Contains(err.Error(), "NOAUTH") {
		t.Fatalf("auth error %v", err)
	}
}

func TestParseBigKeys(t *testing.T) {
	page, err := parseBigKeys(`["17",[["a","string",10,72],["b","hash",500,9000],["c","string",3,0]]]`)
	if err != nil || page.Cursor != "17" || page.Scanned != 3 || page.Keys[0].Name != "b" || page.Keys[2].Name != "c" ||
		page.Types["string"].Keys != 2 || page.Types["string"].Bytes != 72 {
		t.Fatalf("%+v %v", page, err)
	}
	if page, err = parseBigKeys(`["0",{}]`); err != nil || page.Scanned != 0 || page.Cursor != "0" {
		t.Fatalf("empty %+v %v", page, err)
	}
	if _, err = parseBigKeys("ERR unknown"); err == nil {
		t.Fatal("bad reply accepted")
	}
}

// An Agent released before the env channel drops the password and redis
// answers NOAUTH; Windows Agents cannot take it at all. Both fall back to the
// inline password so Redis keeps working until the Agent is upgraded.
func TestOlderAgentsFallBackToInlineAuth(t *testing.T) {
	for _, envReply := range []struct {
		result hostexec.Result
		err    error
	}{{hostexec.Result{Output: "NOAUTH Authentication required."}, nil}, {hostexec.Result{}, hostexec.ErrUnavailable}} {
		inline := ""
		svc := &Service{
			Run: func(_ context.Context, _ hosts.User, _, c string, _ time.Duration) (hostexec.Result, error) {
				inline = c
				return hostexec.Result{Output: "# Server\r\nredis_version:7.2.4\r\n"}, nil
			},
			RunWithEnv: func(_ context.Context, _ hosts.User, _, _ string, _ map[string]string, _ time.Duration) (hostexec.Result, error) {
				return envReply.result, envReply.err
			},
		}
		if _, err := svc.Info(context.Background(), hosts.User{}, "h1", Conn{Port: 6379, Password: "pw"}); err != nil || !strings.Contains(inline, "REDISCLI_AUTH=") {
			t.Fatalf("fallback: err=%v inline=%q", err, inline)
		}
	}
}
