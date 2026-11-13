package aitools

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
)

// host_profile (plan A9): one page of what is already known about a host —
// what it is, what the user noted about it, its recent alerts and the panel's
// recent changes to it — read from the panel's own records without touching
// the host, so troubleshooting starts from it instead of probing again.

const profileDays = 7

func (d *Deps) profileTool() ai.LocalTool {
	return ai.LocalTool{
		Name: "host_profile", ReadOnly: true,
		Description: "主机档案：面板已知的这台主机的事实——系统、连接方式、Agent、你记下的用途和备注、最近 7 天的告警和面板里对它的变更。只读面板记录，不连接主机，很快。开始排查或处理某台主机前先调用一次，不用再探测这些；需要实时状态再用 host_diagnose 等工具。",
		Parameters:  object(map[string]any{"hostId": str(hostIDHelp)}),
		Run:         d.hostProfile,
	}
}

func (d *Deps) hostProfile(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	if d.Hosts == nil {
		return nil, errors.New("主机服务不可用")
	}
	host, err := d.Hosts.AuthorizeHost(d.user(call), hostID)
	if err != nil {
		return nil, err
	}
	access := d.hostAccess(ctx, hostID)
	if access == ai.HostAIOff {
		return nil, errors.New("这台主机已关闭 AI 访问")
	}
	since := time.Now().Add(-profileDays * 24 * time.Hour)
	profile := map[string]any{
		"hostId": host.ID, "name": host.Name, "address": host.Address, "os": host.OS,
		"environment": host.Environment, "connection": host.ConnectionMode, "monitoring": host.MonitorType,
		"enabled": host.Enabled, "aiAccess": access, "since": since.UTC().Format(time.RFC3339),
	}
	if d.Agents != nil {
		if record, err := d.Agents.ByHost(ctx, hostID); err == nil {
			profile["agent"] = map[string]any{"version": record.Version, "status": record.Status, "lastHeartbeat": record.LastHeartbeat.UTC().Format(time.RFC3339)}
		}
	}
	if d.Memory != nil {
		if items, err := d.Memory.List(ctx, call.UserID, ai.MemoryHost, hostID, 20); err == nil && len(items) > 0 {
			notes := make([]map[string]any, 0, len(items))
			for _, item := range items {
				notes = append(notes, map[string]any{"key": item.Key, "value": truncate(item.Value, 300)})
			}
			profile["notes"] = notes
		}
	}
	if d.Alerts != nil {
		if items, _, err := d.Alerts.List(ctx, d.user(call), alerts.Filter{HostID: hostID, Limit: 30}); err == nil {
			recent := items[:0:0]
			for _, item := range items {
				if item.State == alerts.Firing || item.LastObservedAt.After(since) {
					recent = append(recent, item)
				}
			}
			if len(recent) > 10 {
				recent = recent[:10]
			}
			profile["alerts"] = alertRows(recent)
		}
	}
	// The audit trail names users, so it is for administrators only.
	if d.Audit != nil && strings.EqualFold(call.Role, "admin") {
		if items, err := d.Audit.List(ctx, audit.Filter{HostID: hostID, ExcludeAction: "api.v8.request", Limit: 300}); err == nil {
			changes := []map[string]any{}
			for _, item := range items {
				if item.CreatedAt.Before(since) || !changeAction(item.Action) {
					continue
				}
				changes = append(changes, map[string]any{"at": item.CreatedAt.UTC().Format(time.RFC3339), "action": item.Action, "target": truncate(item.Target, 120), "outcome": item.Outcome})
				if len(changes) == 15 {
					break
				}
			}
			sort.SliceStable(changes, func(i, j int) bool { return changes[i]["at"].(string) > changes[j]["at"].(string) })
			profile["changes"] = changes
		}
	}
	profile["note"] = "这些是面板记录的事实，不是实时状态；实时状态用 host_diagnose 等工具读取"
	return profile, nil
}
