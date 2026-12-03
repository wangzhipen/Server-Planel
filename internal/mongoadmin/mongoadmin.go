// Package mongoadmin manages a MongoDB server on a host through mongosh:
// on the host itself, or inside a Docker container (docker exec). Passwords
// travel in the process environment, never on a command line.
package mongoadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
)

var (
	ErrInvalid  = errors.New("mongodb request is invalid")
	ErrNoClient = errors.New("主机上没有 mongosh，请先安装 MongoDB（软件商店）或填写运行 MongoDB 的容器名")
	ErrFailed   = errors.New("mongodb")
)

// The environment slots below are on every Agent's allowlist of secret
// variables (softwarebroker.AllowedSecretEnvKey); mongosh reads them through
// process.env, so Agents released before MongoDB management need no update.
const (
	loginSecret = "REDISCLI_AUTH"
	newSecret   = "MYSQL_PWD"
)

// Conn says where the server is and how to log in.
type Conn struct {
	Port      int    `json:"port"`
	Container string `json:"container,omitempty"`
	Username  string `json:"username,omitempty"`
	AuthDB    string `json:"authDb,omitempty"`
	Password  string `json:"-"`
}

// Request is one action. NewPassword is for createUser and password.
type Request struct {
	Action      string `json:"action"`
	DB          string `json:"db,omitempty"`
	Collection  string `json:"collection,omitempty"`
	Name        string `json:"name,omitempty"`
	Role        string `json:"role,omitempty"`
	Limit       int    `json:"limit,omitempty"`
	NewPassword string `json:"-"`
}

var (
	dbName         = regexp.MustCompile(`^[A-Za-z0-9_-]{1,63}$`)
	collectionName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,120}$`)
	userName       = regexp.MustCompile(`^[A-Za-z0-9_.@-]{1,64}$`)
	container      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	roles          = map[string]bool{"read": true, "readWrite": true, "dbAdmin": true, "dbOwner": true, "userAdmin": true, "root": true, "readAnyDatabase": true, "readWriteAnyDatabase": true}
	// Changes, as opposed to reads.
	Changes = map[string]bool{"createDatabase": true, "dropDatabase": true, "dropCollection": true, "createUser": true, "dropUser": true, "password": true}
	reads   = map[string]bool{"info": true, "collections": true, "documents": true, "users": true}
)

// Check refuses anything the script must not see.
func Check(conn Conn, request Request) error {
	if conn.Port < 1 || conn.Port > 65535 || conn.Container != "" && !container.MatchString(conn.Container) ||
		conn.Username != "" && !userName.MatchString(conn.Username) || conn.AuthDB != "" && !dbName.MatchString(conn.AuthDB) ||
		strings.ContainsAny(conn.Password+request.NewPassword, "\x00\r\n") || len(conn.Password) > 512 || len(request.NewPassword) > 512 {
		return ErrInvalid
	}
	if !Changes[request.Action] && !reads[request.Action] {
		return ErrInvalid
	}
	needDB := request.Action != "info" && request.Action != "users"
	if needDB && !dbName.MatchString(request.DB) {
		return fmt.Errorf("%w: 数据库名只能用字母、数字、下划线和短横线", ErrInvalid)
	}
	switch request.Action {
	case "documents", "dropCollection", "createDatabase":
		if !collectionName.MatchString(request.Collection) || strings.HasPrefix(request.Collection, "system.") && request.Action != "documents" {
			return fmt.Errorf("%w: 集合名不正确", ErrInvalid)
		}
	case "createUser", "dropUser", "password":
		if !userName.MatchString(request.Name) {
			return fmt.Errorf("%w: 用户名不正确", ErrInvalid)
		}
	}
	if request.Action == "createUser" && !roles[request.Role] {
		return fmt.Errorf("%w: 角色不正确", ErrInvalid)
	}
	if (request.Action == "createUser" || request.Action == "password") && len(request.NewPassword) < 8 {
		return fmt.Errorf("%w: 密码至少 8 位", ErrInvalid)
	}
	if request.Action == "dropDatabase" && (request.DB == "admin" || request.DB == "local" || request.DB == "config") {
		return fmt.Errorf("%w: 不能删除系统数据库", ErrInvalid)
	}
	return nil
}

// script is the mongosh program; P holds the request.
const script = `const P = %s;
const out = (v) => print("__SPJSON__" + EJSON.stringify(v, { relaxed: true }));
try {
  if (P.user) db.getSiblingDB(P.authDb || "admin").auth(P.user, process.env.REDISCLI_AUTH || "");
  const admin = db.getSiblingDB("admin");
  const d = P.db ? db.getSiblingDB(P.db) : null;
  switch (P.action) {
    case "info": {
      const list = admin.runCommand({ listDatabases: 1 });
      out({ version: admin.runCommand({ buildInfo: 1 }).version, totalSize: list.totalSize, databases: list.databases.map((x) => ({ name: x.name, size: x.sizeOnDisk, empty: x.empty })) });
      break;
    }
    case "collections":
      out(d.getCollectionInfos({}, { nameOnly: true }).map((c) => {
        let s = {};
        try { s = d.runCommand({ collStats: c.name }); } catch (e) {}
        return { name: c.name, type: c.type, count: s.count || 0, size: s.size || 0, storage: s.storageSize || 0, indexes: s.nindexes || 0 };
      }));
      break;
    case "documents":
      out({ total: d.getCollection(P.collection).estimatedDocumentCount(), documents: d.getCollection(P.collection).find({}).limit(P.limit).toArray() });
      break;
    case "users":
      out(admin.runCommand({ usersInfo: { forAllDBs: true } }).users.map((u) => ({ user: u.user, db: u.db, roles: u.roles.map((r) => r.role + "@" + r.db) })));
      break;
    case "createDatabase": d.createCollection(P.collection); out({ done: true }); break;
    case "dropDatabase": d.dropDatabase(); out({ done: true }); break;
    case "dropCollection": d.getCollection(P.collection).drop(); out({ done: true }); break;
    case "createUser": d.createUser({ user: P.name, pwd: process.env.MYSQL_PWD, roles: [{ role: P.role, db: P.db }] }); out({ done: true }); break;
    case "dropUser": d.dropUser(P.name); out({ done: true }); break;
    case "password": d.changeUserPassword(P.name, process.env.MYSQL_PWD); out({ done: true }); break;
  }
} catch (e) {
  print("__SPERR__" + String(e.message || e).split("\n")[0]);
}`

// Command is the shell command and its secret environment.
func Command(conn Conn, request Request) (string, map[string]string) {
	limit := request.Limit
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	params, _ := json.Marshal(map[string]any{"action": request.Action, "db": request.DB, "collection": request.Collection, "name": request.Name, "role": request.Role, "limit": limit, "user": conn.Username, "authDb": conn.AuthDB})
	program := fmt.Sprintf(script, params)
	args := fmt.Sprintf("--quiet --norc --host 127.0.0.1 --port %d --eval %s", conn.Port, shellquote.Quote(program))
	env := map[string]string{}
	pass := ""
	if conn.Password != "" {
		env[loginSecret] = conn.Password
		pass += "-e " + loginSecret + " "
	}
	if request.NewPassword != "" {
		env[newSecret] = request.NewPassword
		pass += "-e " + newSecret + " "
	}
	if conn.Container != "" {
		return "command -v docker >/dev/null 2>&1 || { echo __NO_MONGOSH__; exit 0; }; docker exec " + pass + shellquote.Quote(conn.Container) + " sh -c 'command -v mongosh >/dev/null 2>&1 || { echo __NO_MONGOSH__; exit 0; }; exec mongosh \"$@\"' mongosh " + args, env
	}
	return `M=$(command -v mongosh 2>/dev/null); [ -n "$M" ] || { echo __NO_MONGOSH__; exit 0; }; "$M" ` + args, env
}

// Parse reads the program's answer into out.
func Parse(output string, out any) error {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "__SPJSON__"):
			return json.Unmarshal([]byte(strings.TrimPrefix(line, "__SPJSON__")), out)
		case strings.HasPrefix(line, "__SPERR__"):
			return fmt.Errorf("%w: %s", ErrFailed, strings.TrimPrefix(line, "__SPERR__"))
		case line == "__NO_MONGOSH__":
			return ErrNoClient
		}
	}
	first := strings.TrimSpace(output)
	if index := strings.IndexByte(first, '\n'); index >= 0 {
		first = first[:index]
	}
	if len(first) > 300 {
		first = first[:300]
	}
	if first == "" {
		first = "mongosh 没有输出"
	}
	return fmt.Errorf("%w: %s", ErrFailed, first)
}

// EnvRunner is hostexec.Executor.RunWithSecretEnv.
type EnvRunner func(ctx context.Context, user hosts.User, hostID, command string, env map[string]string, timeout time.Duration) (hostexec.Result, error)

type Service struct{ Run EnvRunner }

// Do runs one request and returns its answer as JSON.
func (s *Service) Do(ctx context.Context, user hosts.User, hostID string, conn Conn, request Request) (json.RawMessage, error) {
	if err := Check(conn, request); err != nil {
		return nil, err
	}
	command, env := Command(conn, request)
	result, err := s.Run(ctx, user, hostID, command, env, 45*time.Second)
	if err != nil {
		return nil, err
	}
	var out json.RawMessage
	if err := Parse(result.Output, &out); err != nil {
		return nil, err
	}
	return out, nil
}
