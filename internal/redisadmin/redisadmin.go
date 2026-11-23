// Package redisadmin manages a Redis server through redis-cli on its host:
// the server summary (INFO), a key browser (SCAN), a value viewer per type,
// slow queries, and a few edits (delete a key, change its TTL, set a string).
// Reads run small Lua scripts that answer in JSON (cjson), so keys and
// values with any bytes come back intact. The password goes in the
// REDISCLI_AUTH environment variable, never on the command line.
package redisadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var (
	ErrInvalid     = errors.New("invalid Redis request")
	ErrNoClient    = errors.New("redis-cli was not found on the host")
	ErrRedisFailed = errors.New("redis command failed")
)

// Conn says where Redis is: an address the host reaches, or a Docker
// container (redis-cli then runs inside it).
type Conn struct {
	Host      string `json:"host"`
	Port      int    `json:"port"`
	DB        int    `json:"db"`
	Container string `json:"container,omitempty"`
	Password  string `json:"-"`
}

func (c Conn) validate() error {
	if c.Host == "" {
		c.Host = "127.0.0.1"
	}
	if c.Port < 1 || c.Port > 65535 || c.DB < 0 || c.DB > 255 || len(c.Host) > 253 || strings.ContainsAny(c.Host, " \t\n'\"`$;&|<>\\") {
		return fmt.Errorf("%w: connection", ErrInvalid)
	}
	if c.Container != "" && !validContainer(c.Container) {
		return fmt.Errorf("%w: container name", ErrInvalid)
	}
	if strings.ContainsAny(c.Password, "\x00\n\r") || len(c.Password) > 512 {
		return fmt.Errorf("%w: password", ErrInvalid)
	}
	return nil
}

func validContainer(name string) bool {
	if len(name) == 0 || len(name) > 128 {
		return false
	}
	if name[0] == '-' || name[0] == '.' {
		return false
	}
	for _, char := range name {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '_' || char == '-' || char == '.') {
			return false
		}
	}
	return true
}

var quote = shellquote.Quote

// command builds the shell command running redis-cli with args.
// When includeInlineAuth is false, conn.Password is omitted from the command
// string and must be injected via the process environment (REDISCLI_AUTH).
func command(conn Conn, args ...string) string {
	return buildCommand(conn, true, args...)
}

func commandWithEnv(conn Conn, args ...string) (string, map[string]string) {
	cmd := buildCommand(conn, false, args...)
	if conn.Password == "" {
		return cmd, nil
	}
	return cmd, map[string]string{"REDISCLI_AUTH": conn.Password}
}

func buildCommand(conn Conn, includeInlineAuth bool, args ...string) string {
	host := conn.Host
	if host == "" {
		host = "127.0.0.1"
	}
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		quoted = append(quoted, quote(arg))
	}
	cli := fmt.Sprintf("--no-auth-warning -h %s -p %d -n %d --raw %s", quote(host), conn.Port, conn.DB, strings.Join(quoted, " "))
	auth := ""
	if includeInlineAuth && conn.Password != "" {
		auth = "REDISCLI_AUTH=" + quote(conn.Password) + " "
	}
	if conn.Container != "" {
		passEnv := ""
		if conn.Password != "" {
			passEnv = "-e REDISCLI_AUTH "
		}
		return auth + "docker exec " + passEnv + quote(conn.Container) + " redis-cli " + cli
	}
	return `RC=$(command -v redis-cli 2>/dev/null || ls /www/server/redis/src/redis-cli /usr/local/redis/bin/redis-cli /opt/server-panel/software/redis*/bin/redis-cli 2>/dev/null | head -n 1); [ -n "$RC" ] || { echo "__NO_REDIS_CLI__"; exit 127; }; ` + auth + `"$RC" ` + cli
}

// Runner runs a command on a host (hostexec.Executor.Run).
type Runner func(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (hostexec.Result, error)

// EnvRunner runs a command on a host with allowlisted secret environment
// variables delivered out-of-band (hostexec.Executor.RunWithSecretEnv), keeping
// credentials off remote shell command lines and /proc/<pid>/cmdline.
type EnvRunner func(ctx context.Context, user hosts.User, hostID, command string, env map[string]string, timeout time.Duration) (hostexec.Result, error)

type Service struct {
	Run        Runner
	RunWithEnv EnvRunner
}

func (s *Service) exec(ctx context.Context, user hosts.User, hostID string, conn Conn, args ...string) (string, error) {
	if s == nil || (s.Run == nil && s.RunWithEnv == nil) {
		return "", errors.New("redis management is unavailable")
	}
	if err := conn.validate(); err != nil {
		return "", err
	}
	var (
		result hostexec.Result
		err    error
	)
	if s.RunWithEnv != nil {
		cmd, env := commandWithEnv(conn, args...)
		result, err = s.RunWithEnv(ctx, user, hostID, cmd, env, 30*time.Second)
		// Windows Agents and Agents released before the env channel cannot
		// take the password out of band (an older Agent drops the field and
		// redis answers NOAUTH): keep Redis working there the old way.
		if len(env) > 0 && s.Run != nil && (errors.Is(err, hostexec.ErrUnavailable) || (err != nil && strings.Contains(err.Error(), "does not support secret environment")) ||
			(err == nil && strings.HasPrefix(strings.TrimSpace(result.Output), "NOAUTH"))) {
			result, err = s.Run(ctx, user, hostID, command(conn, args...), 30*time.Second)
		}
	} else {
		result, err = s.Run(ctx, user, hostID, command(conn, args...), 30*time.Second)
	}
	if err != nil {
		return "", err
	}
	output := strings.TrimRight(result.Output, "\r\n")
	if strings.Contains(output, "__NO_REDIS_CLI__") {
		return "", ErrNoClient
	}
	// redis-cli prints server errors ("NOAUTH", "WRONGPASS", "ERR …") and
	// connection failures with exit 0 or 1.
	for _, prefix := range []string{"NOAUTH", "WRONGPASS", "ERR ", "WRONGTYPE", "NOPERM", "Could not connect", "LOADING", "MISCONF", "(error)"} {
		if strings.HasPrefix(output, prefix) {
			return "", fmt.Errorf("%w: %s", ErrRedisFailed, firstLine(output))
		}
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf("%w: %s", ErrRedisFailed, firstLine(output))
	}
	return output, nil
}

func firstLine(value string) string {
	if index := strings.IndexByte(value, '\n'); index >= 0 {
		value = value[:index]
	}
	if len(value) > 300 {
		value = value[:300]
	}
	return strings.TrimSpace(value)
}

// Info is the server summary.
type Info struct {
	Version        string            `json:"version"`
	Mode           string            `json:"mode"`
	Role           string            `json:"role"`
	UptimeSeconds  int64             `json:"uptimeSeconds"`
	Clients        int64             `json:"clients"`
	UsedMemory     int64             `json:"usedMemory"`
	PeakMemory     int64             `json:"peakMemory"`
	MaxMemory      int64             `json:"maxMemory"`
	EvictionPolicy string            `json:"evictionPolicy"`
	OpsPerSecond   int64             `json:"opsPerSecond"`
	HitRate        float64           `json:"hitRate"` // percent; -1 without lookups
	Keyspace       map[string]int64  `json:"keyspace"`
	AOF            bool              `json:"aof"`
	LastSave       int64             `json:"lastSave"`
	LastSaveOK     bool              `json:"lastSaveOk"`
	Raw            map[string]string `json:"raw"`
}

// ParseInfo reads INFO output.
func ParseInfo(output string) Info {
	raw := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if key, value, ok := strings.Cut(line, ":"); ok {
			raw[key] = value
		}
	}
	number := func(key string) int64 { value, _ := strconv.ParseInt(raw[key], 10, 64); return value }
	info := Info{Version: raw["redis_version"], Mode: raw["redis_mode"], Role: raw["role"], UptimeSeconds: number("uptime_in_seconds"), Clients: number("connected_clients"), UsedMemory: number("used_memory"), PeakMemory: number("used_memory_peak"), MaxMemory: number("maxmemory"), EvictionPolicy: raw["maxmemory_policy"], OpsPerSecond: number("instantaneous_ops_per_sec"), AOF: raw["aof_enabled"] == "1", LastSave: number("rdb_last_save_time"), LastSaveOK: raw["rdb_last_bgsave_status"] == "ok", Keyspace: map[string]int64{}, HitRate: -1, Raw: raw}
	hits, misses := number("keyspace_hits"), number("keyspace_misses")
	if hits+misses > 0 {
		info.HitRate = float64(int64(float64(hits)/float64(hits+misses)*10000)) / 100
	}
	for key, value := range raw {
		if strings.HasPrefix(key, "db") {
			for _, part := range strings.Split(value, ",") {
				if name, count, ok := strings.Cut(part, "="); ok && name == "keys" {
					info.Keyspace[key], _ = strconv.ParseInt(count, 10, 64)
				}
			}
		}
	}
	return info
}

func (s *Service) Info(ctx context.Context, user hosts.User, hostID string, conn Conn) (Info, error) {
	output, err := s.exec(ctx, user, hostID, conn, "INFO")
	if err != nil {
		return Info{}, err
	}
	info := ParseInfo(output)
	if info.Version == "" {
		return Info{}, fmt.Errorf("%w: %s", ErrRedisFailed, firstLine(output))
	}
	return info, nil
}

// Key is one key in a scan page.
type Key struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	TTLms int64  `json:"ttlMs"` // -1 no expiry
}

// Page is one SCAN step.
type Page struct {
	Cursor string `json:"cursor"` // "0" when the scan is complete
	Keys   []Key  `json:"keys"`
}

const scanScript = `local r = redis.call('SCAN', ARGV[1], 'MATCH', ARGV[2], 'COUNT', tonumber(ARGV[3]))
local keys = {}
for i, k in ipairs(r[2]) do
  keys[i] = {k, redis.call('TYPE', k)['ok'], redis.call('PTTL', k)}
end
return cjson.encode({r[1], keys})`

// Scan lists keys matching pattern from cursor, about count per step.
func (s *Service) Scan(ctx context.Context, user hosts.User, hostID string, conn Conn, cursor, pattern string, count int) (Page, error) {
	if cursor == "" {
		cursor = "0"
	}
	if _, err := strconv.ParseUint(cursor, 10, 64); err != nil {
		return Page{}, fmt.Errorf("%w: cursor", ErrInvalid)
	}
	if pattern == "" {
		pattern = "*"
	}
	if count <= 0 || count > 2000 {
		count = 500
	}
	if len(pattern) > 512 {
		return Page{}, fmt.Errorf("%w: pattern", ErrInvalid)
	}
	output, err := s.exec(ctx, user, hostID, conn, "EVAL", scanScript, "0", cursor, pattern, strconv.Itoa(count))
	if err != nil {
		return Page{}, err
	}
	var decoded []json.RawMessage
	if err := json.Unmarshal([]byte(output), &decoded); err != nil || len(decoded) != 2 {
		return Page{}, fmt.Errorf("%w: unexpected reply %s", ErrRedisFailed, firstLine(output))
	}
	page := Page{Keys: []Key{}}
	_ = json.Unmarshal(decoded[0], &page.Cursor)
	var rows [][]json.RawMessage
	// cjson encodes an empty list as {}.
	if json.Unmarshal(decoded[1], &rows) == nil {
		for _, row := range rows {
			if len(row) != 3 {
				continue
			}
			var key Key
			_ = json.Unmarshal(row[0], &key.Name)
			_ = json.Unmarshal(row[1], &key.Type)
			_ = json.Unmarshal(row[2], &key.TTLms)
			page.Keys = append(page.Keys, key)
		}
	}
	sort.Slice(page.Keys, func(i, j int) bool { return page.Keys[i].Name < page.Keys[j].Name })
	return page, nil
}

// Value is a key's content: a string's first 64 KiB, or the first 200
// members of a hash, list, set or sorted set, or 50 stream entries.
type Value struct {
	Type   string          `json:"type"`
	TTLms  int64           `json:"ttlMs"`
	Length int64           `json:"length"`
	Value  string          `json:"value,omitempty"`
	Items  json.RawMessage `json:"items,omitempty"`
}

const valueScript = `local k = KEYS[1]
local t = redis.call('TYPE', k)['ok']
local out = {type = t, ttl = redis.call('PTTL', k), len = 0}
if t == 'string' then out.len = redis.call('STRLEN', k); out.value = redis.call('GETRANGE', k, 0, 65535)
elseif t == 'hash' then out.len = redis.call('HLEN', k); out.items = redis.call('HSCAN', k, 0, 'COUNT', 200)[2]
elseif t == 'list' then out.len = redis.call('LLEN', k); out.items = redis.call('LRANGE', k, 0, 199)
elseif t == 'set' then out.len = redis.call('SCARD', k); out.items = redis.call('SSCAN', k, 0, 'COUNT', 200)[2]
elseif t == 'zset' then out.len = redis.call('ZCARD', k); out.items = redis.call('ZRANGE', k, 0, 199, 'WITHSCORES')
elseif t == 'stream' then out.len = redis.call('XLEN', k); out.items = redis.call('XREVRANGE', k, '+', '-', 'COUNT', 50)
end
return cjson.encode(out)`

func validKey(key string) error {
	if key == "" || len(key) > 1024 || strings.ContainsRune(key, 0) {
		return fmt.Errorf("%w: key", ErrInvalid)
	}
	return nil
}

func (s *Service) Get(ctx context.Context, user hosts.User, hostID string, conn Conn, key string) (Value, error) {
	if err := validKey(key); err != nil {
		return Value{}, err
	}
	output, err := s.exec(ctx, user, hostID, conn, "EVAL", valueScript, "1", key)
	if err != nil {
		return Value{}, err
	}
	var decoded struct {
		Type  string          `json:"type"`
		TTL   int64           `json:"ttl"`
		Len   int64           `json:"len"`
		Value string          `json:"value"`
		Items json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal([]byte(output), &decoded); err != nil {
		return Value{}, fmt.Errorf("%w: unexpected reply %s", ErrRedisFailed, firstLine(output))
	}
	items := decoded.Items
	if string(items) == "{}" {
		items = json.RawMessage("[]")
	}
	return Value{Type: decoded.Type, TTLms: decoded.TTL, Length: decoded.Len, Value: decoded.Value, Items: items}, nil
}

const setScript = `local ttl = redis.call('PTTL', KEYS[1])
redis.call('SET', KEYS[1], ARGV[1])
if ttl > 0 then redis.call('PEXPIRE', KEYS[1], ttl) end
return 'OK'`

// Edit changes a key: "delete", "expire" (seconds; 0 removes the expiry) or
// "set" (a string value, keeping the key's expiry).
func (s *Service) Edit(ctx context.Context, user hosts.User, hostID string, conn Conn, action, key, value string, seconds int64) error {
	if err := validKey(key); err != nil {
		return err
	}
	var err error
	switch action {
	case "delete":
		_, err = s.exec(ctx, user, hostID, conn, "DEL", key)
	case "expire":
		if seconds < 0 || seconds > 10*365*24*3600 {
			return fmt.Errorf("%w: ttl", ErrInvalid)
		}
		if seconds == 0 {
			_, err = s.exec(ctx, user, hostID, conn, "PERSIST", key)
		} else {
			_, err = s.exec(ctx, user, hostID, conn, "EXPIRE", key, strconv.FormatInt(seconds, 10))
		}
	case "set":
		if len(value) > 4096 || strings.ContainsRune(value, 0) {
			return fmt.Errorf("%w: value (at most 4096 characters here)", ErrInvalid)
		}
		_, err = s.exec(ctx, user, hostID, conn, "EVAL", setScript, "1", key, value)
	default:
		return fmt.Errorf("%w: action", ErrInvalid)
	}
	return err
}

// SlowEntry is one slow query.
type SlowEntry struct {
	ID         int64    `json:"id"`
	Time       int64    `json:"time"`
	DurationUS int64    `json:"durationUs"`
	Command    []string `json:"command"`
}

const slowScript = `return cjson.encode(redis.call('SLOWLOG', 'GET', 20))`

func (s *Service) SlowLog(ctx context.Context, user hosts.User, hostID string, conn Conn) ([]SlowEntry, error) {
	output, err := s.exec(ctx, user, hostID, conn, "EVAL", slowScript, "0")
	if err != nil {
		return nil, err
	}
	var rows [][]json.RawMessage
	out := []SlowEntry{}
	if json.Unmarshal([]byte(output), &rows) != nil {
		return out, nil
	}
	for _, row := range rows {
		if len(row) < 4 {
			continue
		}
		var entry SlowEntry
		_ = json.Unmarshal(row[0], &entry.ID)
		_ = json.Unmarshal(row[1], &entry.Time)
		_ = json.Unmarshal(row[2], &entry.DurationUS)
		_ = json.Unmarshal(row[3], &entry.Command)
		out = append(out, entry)
	}
	return out, nil
}
