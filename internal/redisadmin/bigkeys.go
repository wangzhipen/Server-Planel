package redisadmin

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Big keys: one SCAN step at a time, each key's size (MEMORY USAGE, Redis
// 4+) and length. The browser walks the cursor and keeps the overall top
// list, so no single call blocks Redis for long.

// BigKey is one key with its size.
type BigKey struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Length int64  `json:"length"` // bytes of a string, members of anything else
	Bytes  int64  `json:"bytes"`  // memory used; 0 when Redis cannot say
}

// TypeTotal adds up one type in a step.
type TypeTotal struct {
	Keys  int64 `json:"keys"`
	Bytes int64 `json:"bytes"`
}

// BigKeyPage is one step: the biggest keys it saw and totals per type.
type BigKeyPage struct {
	Cursor  string               `json:"cursor"`
	Scanned int                  `json:"scanned"`
	Keys    []BigKey             `json:"keys"`
	Types   map[string]TypeTotal `json:"types"`
}

const bigKeysPerStep = 50

const bigKeyScript = `local r = redis.call('SCAN', ARGV[1], 'MATCH', ARGV[2], 'COUNT', tonumber(ARGV[3]))
local out = {}
for i, k in ipairs(r[2]) do
  local t = redis.call('TYPE', k)['ok']
  local n = 0
  if t == 'string' then n = redis.call('STRLEN', k)
  elseif t == 'hash' then n = redis.call('HLEN', k)
  elseif t == 'list' then n = redis.call('LLEN', k)
  elseif t == 'set' then n = redis.call('SCARD', k)
  elseif t == 'zset' then n = redis.call('ZCARD', k)
  elseif t == 'stream' then n = redis.call('XLEN', k) end
  local m = redis.pcall('MEMORY', 'USAGE', k, 'SAMPLES', 5)
  if type(m) ~= 'number' then m = 0 end
  out[i] = {k, t, n, m}
end
return cjson.encode({r[1], out})`

// BigKeys runs one step of the big key scan.
func (s *Service) BigKeys(ctx context.Context, user hosts.User, hostID string, conn Conn, cursor, pattern string, count int) (BigKeyPage, error) {
	if cursor == "" {
		cursor = "0"
	}
	if _, err := strconv.ParseUint(cursor, 10, 64); err != nil {
		return BigKeyPage{}, fmt.Errorf("%w: cursor", ErrInvalid)
	}
	if pattern == "" {
		pattern = "*"
	}
	if len(pattern) > 512 {
		return BigKeyPage{}, fmt.Errorf("%w: pattern", ErrInvalid)
	}
	if count <= 0 || count > 1000 {
		count = 500
	}
	output, err := s.exec(ctx, user, hostID, conn, "EVAL", bigKeyScript, "0", cursor, pattern, strconv.Itoa(count))
	if err != nil {
		return BigKeyPage{}, err
	}
	return parseBigKeys(output)
}

func parseBigKeys(output string) (BigKeyPage, error) {
	var decoded []json.RawMessage
	if err := json.Unmarshal([]byte(output), &decoded); err != nil || len(decoded) != 2 {
		return BigKeyPage{}, fmt.Errorf("%w: unexpected reply %s", ErrRedisFailed, firstLine(output))
	}
	page := BigKeyPage{Keys: []BigKey{}, Types: map[string]TypeTotal{}}
	_ = json.Unmarshal(decoded[0], &page.Cursor)
	var rows [][]json.RawMessage
	// cjson encodes an empty list as {}.
	if json.Unmarshal(decoded[1], &rows) == nil {
		for _, row := range rows {
			if len(row) != 4 {
				continue
			}
			var key BigKey
			_ = json.Unmarshal(row[0], &key.Name)
			_ = json.Unmarshal(row[1], &key.Type)
			_ = json.Unmarshal(row[2], &key.Length)
			_ = json.Unmarshal(row[3], &key.Bytes)
			page.Scanned++
			total := page.Types[key.Type]
			total.Keys++
			total.Bytes += key.Bytes
			page.Types[key.Type] = total
			page.Keys = append(page.Keys, key)
		}
	}
	sort.Slice(page.Keys, func(i, j int) bool {
		if page.Keys[i].Bytes != page.Keys[j].Bytes {
			return page.Keys[i].Bytes > page.Keys[j].Bytes
		}
		return page.Keys[i].Length > page.Keys[j].Length
	})
	if len(page.Keys) > bigKeysPerStep {
		page.Keys = page.Keys[:bigKeysPerStep]
	}
	return page, nil
}
