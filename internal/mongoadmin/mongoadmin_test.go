package mongoadmin

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestRequestsAreChecked(t *testing.T) {
	good := Conn{Port: 27017}
	for _, bad := range []struct {
		conn    Conn
		request Request
	}{
		{Conn{Port: 0}, Request{Action: "info"}},
		{Conn{Port: 27017, Container: "a b"}, Request{Action: "info"}},
		{good, Request{Action: "eval"}},
		{good, Request{Action: "collections", DB: "a.b"}},
		{good, Request{Action: "dropDatabase", DB: "admin"}},
		{good, Request{Action: "createUser", DB: "app", Name: "u", Role: "root2", NewPassword: "12345678"}},
		{good, Request{Action: "createUser", DB: "app", Name: "u", Role: "readWrite", NewPassword: "short"}},
		{good, Request{Action: "dropCollection", DB: "app", Collection: "system.users"}},
		{Conn{Port: 27017, Password: "a\nb"}, Request{Action: "info"}},
	} {
		if err := Check(bad.conn, bad.request); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v %+v accepted", bad.conn, bad.request)
		}
	}
	if err := Check(good, Request{Action: "createUser", DB: "app", Name: "app_user", Role: "readWrite", NewPassword: "longenough"}); err != nil {
		t.Fatal(err)
	}
}

func TestCommandKeepsSecretsOut(t *testing.T) {
	sh, shErr := exec.LookPath("sh")
	for _, conn := range []Conn{{Port: 27017, Username: "root", AuthDB: "admin", Password: "s3cret'pw"}, {Port: 27017, Container: "mongo-1", Password: "s3cret'pw"}} {
		command, env := Command(conn, Request{Action: "password", DB: "app", Name: "u", NewPassword: "n3w-secret"})
		if strings.Contains(command, "s3cret") || strings.Contains(command, "n3w-secret") {
			t.Fatal("a password is on the command line")
		}
		if env[loginSecret] != "s3cret'pw" || env[newSecret] != "n3w-secret" {
			t.Fatalf("%v", env)
		}
		if conn.Container != "" && !strings.Contains(command, "docker exec -e REDISCLI_AUTH -e MYSQL_PWD 'mongo-1'") && !strings.Contains(command, "docker exec -e REDISCLI_AUTH -e MYSQL_PWD mongo-1") {
			t.Fatal(command)
		}
		if shErr == nil {
			if output, err := exec.Command(sh, "-n", "-c", command).CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, output)
			}
		}
	}
}

func TestParse(t *testing.T) {
	var out map[string]any
	if err := Parse("Current Mongosh Log ID: x\n__SPJSON__{\"version\":\"7.0.1\"}\n", &out); err != nil || out["version"] != "7.0.1" {
		t.Fatal(err, out)
	}
	if err := Parse("__SPERR__command createUser requires authentication\n", &out); !errors.Is(err, ErrFailed) || !strings.Contains(err.Error(), "requires authentication") {
		t.Fatal(err)
	}
	if err := Parse("__NO_MONGOSH__\n", &out); !errors.Is(err, ErrNoClient) {
		t.Fatal(err)
	}
	if err := Parse("MongoNetworkError: connect ECONNREFUSED 127.0.0.1:27017\n", &out); !errors.Is(err, ErrFailed) || !strings.Contains(err.Error(), "ECONNREFUSED") {
		t.Fatal(err)
	}
}

func TestDo(t *testing.T) {
	var seen map[string]string
	s := &Service{Run: func(_ context.Context, _ hosts.User, _ string, _ string, env map[string]string, _ time.Duration) (hostexec.Result, error) {
		seen = env
		return hostexec.Result{Output: "__SPJSON__[{\"name\":\"orders\"}]\n"}, nil
	}}
	out, err := s.Do(context.Background(), hosts.User{ID: "u"}, "h", Conn{Port: 27017, Password: "pw"}, Request{Action: "collections", DB: "shop"})
	if err != nil || string(out) != `[{"name":"orders"}]` || seen[loginSecret] != "pw" {
		t.Fatal(err, string(out), seen)
	}
}
