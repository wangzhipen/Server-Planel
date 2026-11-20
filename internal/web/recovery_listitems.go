package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/portmap"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
)

// Some panel objects are one entry of a JSON list kept under a key of a
// key/value table. Deleting one used to keep nothing (B8-06, 2026-11
// inspection); now the entry is kept as it was stored (secrets stay sealed)
// and a restore puts it back in its list.

// listItem names where a deleted object's entry lives.
type listItem struct {
	param string
	kind  string
	table string
	// keys are the setting keys the entry may be in, tried in order.
	keys  func(user hosts.User) []string
	label string
}

var listItems = map[string]listItem{
	"gitdeploy.delete":         {param: "appId", kind: "git_app", table: "settings", keys: fixedKey("gitdeploy.apps"), label: "name"},
	"siteSsl.dnsAccountRemove": {param: "accountId", kind: "dns_account", table: "site_ssl_settings", keys: fixedKey("dns.accounts"), label: "name"},
	"mcp.server.delete":        {param: "serverId", kind: "mcp_server", table: "ai_settings", keys: fixedKey("mcp.servers"), label: "name"},
	"ai.prompt.delete": {param: "promptId", kind: "ai_prompt", table: "settings", label: "title", keys: func(user hosts.User) []string {
		return []string{"ai.prompts.user." + user.ID, "ai.prompts.shared"}
	}},
}

func fixedKey(key string) func(hosts.User) []string {
	return func(hosts.User) []string { return []string{key} }
}

// listItemTables are the tables a list item may be restored into.
var listItemTables = map[string]bool{"settings": true, "site_ssl_settings": true, "ai_settings": true}

type listItemSnapshot struct {
	Table string          `json:"table"`
	Key   string          `json:"key"`
	Item  json.RawMessage `json:"item"`
}

func readList(ctx context.Context, db *sql.DB, table, key string) ([]json.RawMessage, bool, error) {
	if !listItemTables[table] {
		return nil, false, fmt.Errorf("%w: table %q", recovery.ErrInvalid, table)
	}
	var raw string
	err := db.QueryRowContext(ctx, `SELECT value FROM `+table+` WHERE key=?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var list []json.RawMessage
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &list); err != nil {
			return nil, true, err
		}
	}
	return list, true, nil
}

func writeList(ctx context.Context, db *sql.DB, table, key string, list []json.RawMessage, existed bool) error {
	if list == nil {
		list = []json.RawMessage{}
	}
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if existed {
		_, err = db.ExecContext(ctx, `UPDATE `+table+` SET value=? WHERE key=?`, string(data), key)
		return err
	}
	if table == "settings" {
		_, err = db.ExecContext(ctx, `INSERT INTO settings (key,value,updated_at) VALUES (?,?,?)`, key, string(data), time.Now().UTC().Format(time.RFC3339Nano))
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO `+table+` (key,value) VALUES (?,?)`, key, string(data))
	return err
}

func itemField(item json.RawMessage, field string) string {
	var fields map[string]any
	if json.Unmarshal(item, &fields) != nil {
		return ""
	}
	value, _ := fields[field].(string)
	return value
}

func indexOfItem(list []json.RawMessage, id string) int {
	for index, item := range list {
		if itemField(item, "id") == id {
			return index
		}
	}
	return -1
}

func listItemGuard(services *Services, entry listItem) routeGuard {
	return func(c *gin.Context, user hosts.User) (recovery.Capture, bool) {
		id := strings.TrimSpace(c.Param(entry.param))
		if id == "" || services.Database == nil {
			return recovery.Capture{}, false
		}
		keys := entry.keys(user)
		return recovery.Capture{Kind: recovery.KindPanel, Object: id, Storage: recovery.StoragePanel, Take: func(ctx context.Context) (recovery.Taken, error) {
			for _, key := range keys {
				list, _, err := readList(ctx, services.Database, entry.table, key)
				if err != nil {
					return recovery.Taken{}, err
				}
				index := indexOfItem(list, id)
				if index < 0 {
					continue
				}
				data, _ := json.Marshal(listItemSnapshot{Table: entry.table, Key: key, Item: list[index]})
				meta := map[string]string{"type": entry.kind, "list": "true", "key": id}
				if label := itemField(list[index], entry.label); label != "" {
					meta["label"] = label
				}
				return recovery.Taken{Payload: data, Size: int64(len(data)), Manifest: recovery.Manifest{Items: 1}, Meta: meta}, nil
			}
			return recovery.Taken{}, recovery.ErrNothing
		}}, true
	}
}

// listItemRestorer puts a kept entry back in its list.
type listItemRestorer struct{ db *sql.DB }

func decodeListItem(payload []byte) (listItemSnapshot, error) {
	var snapshot listItemSnapshot
	if len(payload) == 0 {
		return snapshot, recovery.ErrGone
	}
	if err := json.Unmarshal(payload, &snapshot); err != nil {
		return snapshot, err
	}
	if !listItemTables[snapshot.Table] || snapshot.Key == "" || len(snapshot.Item) == 0 {
		return snapshot, fmt.Errorf("%w: list item", recovery.ErrInvalid)
	}
	return snapshot, nil
}

func (h listItemRestorer) Preview(ctx context.Context, _ hosts.User, point recovery.Point, payload []byte) (recovery.Preview, error) {
	snapshot, err := decodeListItem(payload)
	if err != nil {
		return recovery.Preview{}, err
	}
	list, _, err := readList(ctx, h.db, snapshot.Table, snapshot.Key)
	if err != nil {
		return recovery.Preview{}, err
	}
	state := "missing"
	if indexOfItem(list, point.Object) >= 0 {
		state = "exists"
	}
	return recovery.Preview{Modes: []string{recovery.ModeAuto}, Items: []recovery.PreviewItem{{Name: firstNonEmpty(point.Label, point.Object), State: state}}}, nil
}

func (h listItemRestorer) Restore(ctx context.Context, _ hosts.User, point *recovery.Point, payload []byte, _ recovery.Options) (recovery.Restoration, error) {
	snapshot, err := decodeListItem(payload)
	if err != nil {
		return recovery.Restoration{}, err
	}
	list, existed, err := readList(ctx, h.db, snapshot.Table, snapshot.Key)
	if err != nil {
		return recovery.Restoration{}, err
	}
	if indexOfItem(list, point.Object) >= 0 {
		return recovery.Restoration{}, fmt.Errorf("%w: it exists again", recovery.ErrInvalid)
	}
	if err := writeList(ctx, h.db, snapshot.Table, snapshot.Key, append(list, snapshot.Item), existed); err != nil {
		return recovery.Restoration{}, err
	}
	list, _, _ = readList(ctx, h.db, snapshot.Table, snapshot.Key)
	return recovery.Restoration{Mode: recovery.ModeAuto, Target: firstNonEmpty(point.Label, point.Object), Verified: indexOfItem(list, point.Object) >= 0, Detail: "entry back in its list", Undo: map[string]string{"table": snapshot.Table, "key": snapshot.Key}}, nil
}

func (h listItemRestorer) Revert(ctx context.Context, _ hosts.User, point *recovery.Point, restoration recovery.Restoration) error {
	table, key := restoration.Undo["table"], restoration.Undo["key"]
	list, existed, err := readList(ctx, h.db, table, key)
	if err != nil || !existed {
		return err
	}
	index := indexOfItem(list, point.Object)
	if index < 0 {
		return nil
	}
	return writeList(ctx, h.db, table, key, append(list[:index], list[index+1:]...), true)
}

func (h listItemRestorer) Discard(context.Context, recovery.Point) error { return nil }

// Port mappings live in the mapping service (rules file plus listeners), so
// they are kept and put back through it.

func portMapGuard(services *Services) routeGuard {
	return func(c *gin.Context, _ hosts.User) (recovery.Capture, bool) {
		id := strings.TrimSpace(c.Param("mappingId"))
		if id == "" || services.PortMap == nil {
			return recovery.Capture{}, false
		}
		return recovery.Capture{Kind: recovery.KindPanel, Object: id, Storage: recovery.StoragePanel, Take: func(context.Context) (recovery.Taken, error) {
			rule, ok := services.PortMap.Kept(id)
			if !ok {
				return recovery.Taken{}, recovery.ErrNothing
			}
			data, _ := json.Marshal(rule)
			meta := map[string]string{"type": "port_mapping", "portmap": "true", "key": id, "label": firstNonEmpty(rule.Name, fmt.Sprintf(":%d", rule.ListenPort))}
			return recovery.Taken{Payload: data, Size: int64(len(data)), Manifest: recovery.Manifest{Items: 1}, Meta: meta}, nil
		}}, true
	}
}

type portMapRestorer struct{ services *Services }

func (h portMapRestorer) rule(payload []byte) (portmap.Rule, error) {
	var rule portmap.Rule
	if len(payload) == 0 {
		return rule, recovery.ErrGone
	}
	if err := json.Unmarshal(payload, &rule); err != nil || rule.ID == "" {
		return rule, fmt.Errorf("%w: port mapping", recovery.ErrInvalid)
	}
	if h.services.PortMap == nil {
		return rule, fmt.Errorf("%w: port mappings are unavailable", recovery.ErrInvalid)
	}
	return rule, nil
}

func (h portMapRestorer) Preview(_ context.Context, _ hosts.User, point recovery.Point, payload []byte) (recovery.Preview, error) {
	rule, err := h.rule(payload)
	if err != nil {
		return recovery.Preview{}, err
	}
	state := "missing"
	if _, ok := h.services.PortMap.Kept(rule.ID); ok {
		state = "exists"
	}
	return recovery.Preview{Modes: []string{recovery.ModeAuto}, Items: []recovery.PreviewItem{{Name: firstNonEmpty(point.Label, rule.ID), State: state, Detail: fmt.Sprintf(":%d → %s:%d", rule.ListenPort, rule.TargetHost, rule.TargetPort)}}}, nil
}

func (h portMapRestorer) Restore(_ context.Context, _ hosts.User, point *recovery.Point, payload []byte, _ recovery.Options) (recovery.Restoration, error) {
	rule, err := h.rule(payload)
	if err != nil {
		return recovery.Restoration{}, err
	}
	if err := h.services.PortMap.PutBack(rule); err != nil {
		if errors.Is(err, portmap.ErrPortInUse) {
			return recovery.Restoration{}, fmt.Errorf("%w: port %d is now used by another mapping", recovery.ErrInvalid, rule.ListenPort)
		}
		return recovery.Restoration{}, err
	}
	_, ok := h.services.PortMap.Kept(rule.ID)
	return recovery.Restoration{Mode: recovery.ModeAuto, Target: firstNonEmpty(point.Label, rule.ID), Verified: ok, Detail: "mapping back"}, nil
}

func (h portMapRestorer) Revert(_ context.Context, _ hosts.User, point *recovery.Point, _ recovery.Restoration) error {
	if h.services.PortMap == nil {
		return nil
	}
	return h.services.PortMap.Withdraw(point.Object)
}

func (h portMapRestorer) Discard(context.Context, recovery.Point) error { return nil }
