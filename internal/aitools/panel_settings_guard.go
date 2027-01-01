package aitools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
)

// Capture only the editable section, excluding runtime info, current client
// addresses and delivery counts. Keep the digest in the saved action only.
// LockSettingsPath serializes both AI check-and-write and direct gateway writes
// to each guarded settings endpoint so no concurrent write can interleave
// between the final GET check and the actual update on this panel instance.
const settingsVersionKey = "_approvedSettingsVersion"

var (
	settingsLocksOnce sync.Once
	settingsPathLocks map[string]*sync.Mutex
)

func initSettingsPathLocks() {
	settingsLocksOnce.Do(func() {
		cat := panelCatalog()
		settingsPathLocks = make(map[string]*sync.Mutex, len(settingsSnapshotKeys))
		for opName := range settingsSnapshotKeys {
			if op, ok := cat.operations[opName]; ok && op.Path != "" {
				settingsPathLocks[op.Path] = &sync.Mutex{}
			}
		}
	})
}

// LockSettingsPath acquires the per-setting write mutex if path is one of the
// 8 guarded settings endpoints, returning an unlock callback (or nil if path is
// not a guarded settings endpoint).
func LockSettingsPath(path string) func() {
	initSettingsPathLocks()
	mu, ok := settingsPathLocks[path]
	if !ok {
		return nil
	}
	mu.Lock()
	return mu.Unlock
}

var errSettingsChanged = errors.New("设置已变更，请重新读取并提交管理员确认")
var settingsSnapshotKeys = map[string]string{
	"settings.modules.update":       "modules",
	"settings.panel.update":         "settings",
	"settings.system.update":        "system",
	"settings.system.login.update":  "login",
	"settings.security.update":      "policy",
	"settings.heartbeat.update":     "heartbeat",
	"notifications.channels.update": "channels",
	"aiops.settings.save":           "settings",
}

func (d *Deps) currentSettingsVersion(ctx context.Context, userID string, op apiOperation) (string, error) {
	unavailable := errors.New("当前设置读取失败，请刷新后重新提交")
	status, raw, err := d.PanelAPI(ctx, userID, "GET", op.Path, nil, nil)
	var result map[string]any
	if err != nil || status != 200 || json.Unmarshal(raw, &result) != nil || result["success"] != true || result["ok"] == false {
		return "", unavailable
	}
	key := settingsSnapshotKeys[op.Name]
	var config any
	switch key {
	case "heartbeat":
		enabled, valid := result["enabled"].(bool)
		endpoint, ok := result["url"].(string)
		if !valid || !ok {
			return "", unavailable
		}
		config = map[string]any{"enabled": enabled, "url": endpoint}
	case "channels":
		rows, ok := result[key].([]any)
		if !ok {
			return "", unavailable
		}
		for _, raw := range rows {
			channel, ok := raw.(map[string]any)
			if !ok || channel == nil {
				return "", unavailable
			}
			delete(channel, "ackError")
			delete(channel, "monthSent")
		}
		config = rows
	default:
		fields, ok := result[key].(map[string]any)
		if !ok || len(fields) == 0 {
			return "", unavailable
		}
		if key == "policy" && fields["entrancePath"] != nil && fields["entrancePath"] != "" {
			return "", errors.New("提交的变更包含敏感字段，请在专用页面操作")
		}
		if op.Name == "aiops.settings.save" {
			delete(fields, "lastBriefAt")
			delete(fields, "lastWeeklyAt")
		}
		config = fields
	}
	data, err := json.Marshal(config)
	if err != nil {
		return "", unavailable
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

type lockedPathKey struct{}

// SettingsWriteGuard shares the lock only with the exact nested gateway
// request. A remote header or a call to another endpoint cannot bypass it.
func SettingsWriteGuard(ctx context.Context, path string) (context.Context, func()) {
	if ctx.Value(lockedPathKey{}) == path {
		return ctx, nil
	}
	unlock := LockSettingsPath(path)
	if unlock == nil {
		return ctx, nil
	}
	return context.WithValue(ctx, lockedPathKey{}, path), unlock
}
