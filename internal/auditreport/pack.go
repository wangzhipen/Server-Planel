package auditreport

import (
	"context"
	"errors"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auditcase"
	"github.com/dapenginfo/server-panel-v4/internal/auditrules"
	"github.com/dapenginfo/server-panel-v4/internal/docgen"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/dapenginfo/server-panel-v4/internal/oplog"
)

// HostChain is one host's event chain check.
type HostChain struct {
	HostID string          `json:"hostId"`
	Name   string          `json:"name"`
	Result logaudit.Verify `json:"result"`
	Error  string          `json:"error,omitempty"`
}

// ChainReport is every chain checked now.
type ChainReport struct {
	CheckedAt time.Time           `json:"checkedAt"`
	Panel     *audit.Verification `json:"panel,omitempty"`
	PanelErr  string              `json:"panelError,omitempty"`
	Hosts     []HostChain         `json:"hosts"`
}

func checkChains(ctx context.Context, d Deps, hostIDs []string) ChainReport {
	report := ChainReport{CheckedAt: d.now(), Hosts: []HostChain{}}
	if d.Audit != nil {
		if result, err := d.Audit.Verify(ctx); err != nil {
			report.PanelErr = err.Error()
		} else {
			report.Panel = &result
		}
	}
	if d.LogAudit == nil || d.LogAudit.Store == nil {
		return report
	}
	if hostIDs == nil {
		hostIDs, _ = d.LogAudit.Store.Hosts(ctx)
	}
	for _, hostID := range hostIDs {
		item := HostChain{HostID: hostID, Name: d.hostName(ctx, hostID)}
		result, err := d.LogAudit.Store.Verify(ctx, hostID)
		if err != nil {
			item.Error = err.Error()
		} else {
			item.Result = result
			_ = d.LogAudit.Store.SaveCheck(ctx, hostID, report.CheckedAt, result)
		}
		report.Hosts = append(report.Hosts, item)
	}
	return report
}

const complianceReadme = `等保 2.0 审计证据包 / MLPS 2.0 audit evidence pack
==================================================

本包由面板自动整理，供测评时出示安全审计方面的材料。它只是证据整理，
不代表也不声明系统已通过等级保护测评或符合任何标准；是否符合由测评
机构判断。

This pack is gathered by the panel to show audit-related material during an
assessment. It is evidence only: it does not state or imply that the system
passes an MLPS assessment or complies with any standard. That judgement is
the assessor's.

文件 / Files
- retention.json             保留设置（面板审计、主机审计事件、运行日志）/ retention settings
- chain-verification.json    现在重新校验的结果：面板审计链与每台主机的事件链 / chain checks run now
- chain-heads.json           每条链当前的末端序号 / current chain heads
                             （每日封存随 LA5 加入 / daily seals arrive with LA5）
- accounts.json              面板账号与角色，用于说明管理与审计的职责划分 / accounts and roles
- detection-rules.json       检测规则与当前阈值 / detection rules and thresholds
- weekly-report.html         最近 7 天的审计周报 / the last 7 days' audit report
- samples/panel-events.jsonl 最近的面板操作记录样例 / recent panel operations (sample)
- samples/host-events.jsonl  最近的主机审计事件样例 / recent host audit events (sample)
- manifest.json              每个文件的 SHA-256 / SHA-256 of every file
- manifest.sig               用面板审计密钥对清单做的 HMAC-SHA256 签名 / the manifest signed with the panel's audit key

可在面板 审计 → 检测与调查 → 校验证据包 中上传本包，核对文件是否被改动。
Upload this pack under Audit → Detection & investigations → Verify a package
to check that no file was changed.
`

// Retention is the retention section of the pack.
type Retention struct {
	PanelAuditDays  int    `json:"panelAuditDays"`
	PanelAuditNote  string `json:"panelAuditNote"`
	HostEventDays   int    `json:"hostEventDays"`
	HostEventMinDay int    `json:"hostEventMinimumDays"`
	OpsLogDays      int    `json:"opsLogDays,omitempty"`
	OpsLogCapBytes  int64  `json:"opsLogCapBytes,omitempty"`
	Requirement     string `json:"requirement"`
}

// AccountLine is one panel account in the pack.
type AccountLine struct {
	Username    string `json:"username"`
	Role        string `json:"role"`
	Status      string `json:"status"`
	MFA         bool   `json:"mfa"`
	LastLoginAt string `json:"lastLoginAt,omitempty"`
}

// Accounts is the separation-of-duties section.
type Accounts struct {
	Accounts []AccountLine  `json:"accounts"`
	Roles    map[string]int `json:"roles"`
	Note     string         `json:"note"`
}

// RulesSection lists the rules with their settings.
type RulesSection struct {
	Rules        []auditrules.Rule             `json:"rules"`
	Settings     map[string]auditrules.Setting `json:"settings"`
	WeeklyReport bool                          `json:"weeklyReport"`
}

// WriteCompliance streams the 等保 evidence pack.
func WriteCompliance(ctx context.Context, w io.Writer, d Deps, by string) error {
	now := d.now()
	retention := Retention{HostEventMinDay: logaudit.MinRetentionDays, Requirement: "等保 2.0 要求审计记录留存不少于 6 个月 / MLPS 2.0 asks for at least 6 months of audit records"}
	if d.PanelRetention != nil {
		retention.PanelAuditDays = d.PanelRetention(ctx)
	}
	retention.PanelAuditNote = "0 表示不自动删除 / 0 means records are not removed automatically"
	if d.LogAudit != nil {
		retention.HostEventDays = d.LogAudit.Retention()
	}
	if d.OpLogs != nil {
		if settings, err := d.OpLogs.Settings(ctx); err == nil {
			retention.OpsLogDays, retention.OpsLogCapBytes = settings.RetentionDays, settings.CapBytes
		}
	}
	chains := checkChains(ctx, d, nil)
	heads := []map[string]any{}
	if chains.Panel != nil {
		heads = append(heads, map[string]any{"chain": "panel", "lastSeq": chains.Panel.LastSeq, "firstSeq": chains.Panel.FirstSeq})
	}
	for _, host := range chains.Hosts {
		heads = append(heads, map[string]any{"chain": "host", "hostId": host.HostID, "name": host.Name, "headSeq": host.Result.HeadSeq, "anchorSeq": host.Result.AnchorSeq})
	}
	accounts := Accounts{Accounts: []AccountLine{}, Roles: map[string]int{}, Note: "面板的管理员、成员、只读角色分开授权；只能看审计的“审计员”角色随 LA5 加入。 Admin, member and read-only roles are granted separately; an auditor role that can only read the audit trail arrives with LA5."}
	if d.Users != nil {
		if users, err := d.Users(ctx); err == nil {
			for _, user := range users {
				accounts.Accounts = append(accounts.Accounts, AccountLine{Username: user.Username, Role: user.Role, Status: user.Status, MFA: user.MFAEnabled, LastLoginAt: user.LastLoginAt})
				accounts.Roles[user.Role]++
			}
		}
	}
	rules := RulesSection{Rules: auditrules.Rules}
	if d.Rules != nil {
		if config, err := d.Rules.Config(ctx); err == nil {
			rules.Settings, rules.WeeklyReport = config.Rules, config.WeeklyReport
		}
	}
	weekly, err := BuildWeekly(ctx, d, 7)
	if err != nil {
		return err
	}
	panelSample := []audit.Event{}
	if d.Audit != nil {
		if events, err := d.Audit.List(ctx, audit.Filter{Limit: 200}); err == nil {
			panelSample = events
		}
	}
	hostSample := []logaudit.Event{}
	if d.LogAudit != nil && d.LogAudit.Store != nil {
		if events, _, err := d.LogAudit.Store.List(ctx, logaudit.Filter{Limit: 200}); err == nil {
			hostSample = events
		}
	}
	parts := []auditcase.Part{
		auditcase.TextPart("README.txt", complianceReadme),
		auditcase.JSONPart("retention.json", retention),
		auditcase.JSONPart("chain-verification.json", chains),
		auditcase.JSONPart("chain-heads.json", heads),
		auditcase.JSONPart("accounts.json", accounts),
		auditcase.JSONPart("detection-rules.json", rules),
		auditcase.TextPart("weekly-report.html", docgen.HTML(WeeklyDocument(weekly, docgen.Chinese))),
		auditcase.LinesPart("samples/panel-events.jsonl", panelSample),
		auditcase.LinesPart("samples/host-events.jsonl", hostSample),
	}
	return auditcase.WritePackage(w, "compliance", "等保审计证据包 / MLPS audit evidence", by, now, d.Key, parts)
}

// Limits of an investigation package.
const (
	maxPackageEvents     = 5000
	maxPackageLines      = 5000
	maxPackageRecordings = 30
	maxRecordingBytes    = 512 << 20
)

const investigationReadme = `调查证据包 / Investigation evidence package
==========================================

由面板从一次调查导出。每个文件的 SHA-256 写在 manifest.json 中，
manifest.sig 是用面板审计密钥对清单做的签名。在面板 审计 → 检测与调查 →
校验证据包 中上传本包即可核对。

Exported by the panel from one investigation. manifest.json holds every
file's SHA-256 and manifest.sig signs the manifest with the panel's audit
key. Upload the package under Audit → Detection & investigations → Verify a
package to check it.

文件 / Files
- investigation.json        调查本身：名称、说明、主机、时间范围、加入的事件 / the investigation
- panel-events.jsonl        时间范围内这些主机上的面板操作 / panel operations in range
- host-events.jsonl         主机审计事件 / host audit events
- attributions.json         主机事件归属到哪个面板操作或会话 / who each host event was by
- findings.json             检测规则命中 / detection findings
- logs/<主机>.jsonl         运行日志片段（有上限）/ operational log lines (capped)
- recordings/<id>.cast      终端录像与说明 / terminal recordings
- chain-verification.json   导出时重新校验的审计链 / chains checked at export
`

// WriteInvestigation streams an investigation's evidence package.
func WriteInvestigation(ctx context.Context, w io.Writer, d Deps, item auditcase.Investigation, by string) error {
	if item.ID == "" {
		return errors.New("investigation is required")
	}
	hostIDs := append([]string{}, item.HostIDs...)
	sort.Strings(hostIDs)
	panel := []audit.Event{}
	if d.Audit != nil {
		if len(hostIDs) == 0 {
			if events, err := d.Audit.List(ctx, audit.Filter{Since: item.From, Until: item.To, Limit: 501, IncludeSystem: true}); err == nil {
				panel = events
			}
		}
		for _, hostID := range hostIDs {
			events, err := d.Audit.List(ctx, audit.Filter{HostID: hostID, Since: item.From, Until: item.To, Limit: 501, IncludeSystem: true})
			if err == nil {
				panel = append(panel, events...)
			}
		}
		// Panel-wide operations (logins, settings) in range, which have no host.
		if events, err := d.Audit.List(ctx, audit.Filter{Category: "account", Since: item.From, Until: item.To, Limit: 501}); err == nil {
			seen := map[string]bool{}
			for _, event := range panel {
				seen[event.ID] = true
			}
			for _, event := range events {
				if !seen[event.ID] {
					panel = append(panel, event)
				}
			}
		}
		sort.SliceStable(panel, func(i, j int) bool { return panel[i].CreatedAt.Before(panel[j].CreatedAt) })
	}
	hostEvents := []logaudit.Event{}
	attributions := map[string]logaudit.Attribution{}
	if d.LogAudit != nil && d.LogAudit.Store != nil && len(hostIDs) > 0 {
		for offset := 0; len(hostEvents) < maxPackageEvents; offset += 500 {
			events, _, err := d.LogAudit.Store.List(ctx, logaudit.Filter{HostIDs: hostIDs, Restricted: true, From: item.From, To: item.To, Limit: 500, Offset: offset})
			if err != nil || len(events) == 0 {
				break
			}
			hostEvents = append(hostEvents, events...)
			if len(events) < 500 {
				break
			}
		}
		for start := 0; start < len(hostEvents); start += 400 {
			end := min(start+400, len(hostEvents))
			ids := make([]string, 0, end-start)
			for _, event := range hostEvents[start:end] {
				ids = append(ids, event.ID)
			}
			found, err := d.LogAudit.Store.Attributions(ctx, ids)
			if err == nil {
				for id, attribution := range found {
					attributions[id] = attribution
				}
			}
		}
	}
	findings := []auditrules.Finding{}
	if d.Rules != nil && len(hostIDs) > 0 {
		list, err := d.Rules.Findings(ctx, auditrules.Filter{Since: item.From, HostIDs: hostIDs, Limit: 1000})
		if err == nil {
			for _, finding := range list {
				if !finding.FirstAt.After(item.To) {
					findings = append(findings, finding)
				}
			}
		}
	}
	parts := []auditcase.Part{
		auditcase.TextPart("README.txt", investigationReadme),
		auditcase.JSONPart("investigation.json", item),
		auditcase.LinesPart("panel-events.jsonl", panel),
		auditcase.LinesPart("host-events.jsonl", hostEvents),
		auditcase.JSONPart("attributions.json", attributions),
		auditcase.JSONPart("findings.json", findings),
	}
	if d.OpLogs != nil {
		for _, hostID := range hostIDs {
			lines := []oplog.Line{}
			before := ""
			for len(lines) < maxPackageLines {
				result, err := d.OpLogs.Search(ctx, oplog.Query{Hosts: []string{hostID}, From: item.From, To: item.To, Limit: 500, Before: before})
				if err != nil || len(result.Lines) == 0 {
					break
				}
				lines = append(lines, result.Lines...)
				if result.Next == "" {
					break
				}
				before = result.Next
			}
			if len(lines) > 0 {
				sort.SliceStable(lines, func(i, j int) bool { return lines[i].At.Before(lines[j].At) })
				parts = append(parts, auditcase.LinesPart("logs/"+safeName(hostID)+".jsonl", lines))
			}
		}
	}
	if d.TermRec != nil {
		count := 0
		var total int64
		for _, hostID := range hostIDs {
			for _, meta := range d.TermRec.List(hostID, 500) {
				end := meta.EndedAt
				if end.IsZero() {
					end = meta.StartedAt
				}
				if meta.StartedAt.After(item.To) || end.Before(item.From) || meta.Kind != "" {
					continue
				}
				if count >= maxPackageRecordings || total+meta.Bytes > maxRecordingBytes {
					break
				}
				_, path, err := d.TermRec.Get(meta.ID)
				if err != nil {
					continue
				}
				count++
				total += meta.Bytes
				parts = append(parts, auditcase.FilePart("recordings/"+safeName(meta.ID)+".cast", path), auditcase.JSONPart("recordings/"+safeName(meta.ID)+".json", meta))
			}
		}
	}
	parts = append(parts, auditcase.JSONPart("chain-verification.json", checkChains(ctx, d, hostIDs)))
	return auditcase.WritePackage(w, "investigation", item.Name, by, d.now(), d.Key, parts)
}

func safeName(value string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		}
		return '_'
	}, value)
}
