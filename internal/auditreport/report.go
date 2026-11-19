// Package auditreport builds the log audit's documents (design 7.3 and 7.4,
// LA4): the weekly audit report, the 等保 (MLPS) evidence pack and an
// investigation's evidence package. Each reads the panel's audit trail, the
// host events, the detection findings and the chain checks; none of them
// changes anything.
package auditreport

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auditrules"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/docgen"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/dapenginfo/server-panel-v4/internal/oplog"
	"github.com/dapenginfo/server-panel-v4/internal/termrec"
)

// Deps is what the documents read. Any of them may be nil; the documents
// then say that part is unavailable.
type Deps struct {
	Audit    *audit.Service
	LogAudit *logaudit.Service
	Rules    *auditrules.Engine
	OpLogs   *oplog.Store
	TermRec  *termrec.Store
	HostName func(ctx context.Context, hostID string) string
	Users    func(ctx context.Context) ([]auth.ManagedUser, error)
	// PanelRetention is the panel audit trail's retention in days (0: kept
	// for ever).
	PanelRetention func(ctx context.Context) int
	// Key signs evidence manifests (the audit chain key).
	Key []byte
	Now func() time.Time
}

func (d Deps) now() time.Time {
	if d.Now != nil {
		return d.Now().UTC()
	}
	return time.Now().UTC()
}

func (d Deps) hostName(ctx context.Context, id string) string {
	if d.HostName != nil {
		if name := d.HostName(ctx, id); name != "" {
			return name
		}
	}
	return id
}

// HostLine is one host's week.
type HostLine struct {
	HostID         string    `json:"hostId"`
	Name           string    `json:"name"`
	LoginSuccess   int       `json:"loginSuccess"`
	LoginFailure   int       `json:"loginFailure"`
	Privilege      int       `json:"privilege"`
	AccountChanges int       `json:"accountChanges"`
	Outside        int       `json:"outside"`
	Chain          string    `json:"chain"` // intact, broken, unchecked
	CheckedAt      time.Time `json:"checkedAt,omitempty"`
}

// OriginLine is where failed logins came from.
type OriginLine struct {
	Origin string `json:"origin"`
	Hosts  string `json:"hosts"`
	Count  int    `json:"count"`
}

// ChangeLine is one account, group or privilege change.
type ChangeLine struct {
	At      time.Time `json:"at"`
	HostID  string    `json:"hostId"`
	Host    string    `json:"host"`
	Kind    string    `json:"kind"`
	Actor   string    `json:"actor,omitempty"`
	Target  string    `json:"target,omitempty"`
	By      string    `json:"by"` // panel, outside, unknown
	Message string    `json:"message,omitempty"`
}

// RuleLine counts one rule's findings.
type RuleLine struct {
	Rule  string `json:"rule"`
	Route string `json:"route"`
	Level string `json:"level"`
	Count int    `json:"count"`
	Open  int    `json:"open"`
}

// Weekly is the weekly audit report.
type Weekly struct {
	From          time.Time            `json:"from"`
	To            time.Time            `json:"to"`
	Hosts         []HostLine           `json:"hosts"`
	FailedOrigins []OriginLine         `json:"failedOrigins"`
	Changes       []ChangeLine         `json:"changes"`
	ChangesMore   int                  `json:"changesMore"`
	Rules         []RuleLine           `json:"rules"`
	OpenDecide    []auditrules.Finding `json:"openDecide"`
	PanelChain    *audit.Verification  `json:"panelChain,omitempty"`
	PanelEvents   int                  `json:"panelEvents"`
	PanelLogins   int                  `json:"panelLogins"`
	PanelFailed   int                  `json:"panelFailed"`
	Problems      []string             `json:"problems"`
}

var changeKinds = []string{logaudit.KindPrivilege, logaudit.KindAccountCreated, logaudit.KindAccountDeleted, logaudit.KindAccountChanged, logaudit.KindGroupChanged}

const maxChanges = 100

// BuildWeekly covers the days before now (1–31).
func BuildWeekly(ctx context.Context, d Deps, days int) (Weekly, error) {
	if days < 1 || days > 31 {
		days = 7
	}
	to := d.now()
	from := to.Add(-time.Duration(days) * 24 * time.Hour)
	report := Weekly{From: from, To: to, Hosts: []HostLine{}, FailedOrigins: []OriginLine{}, Changes: []ChangeLine{}, Rules: []RuleLine{}, OpenDecide: []auditrules.Finding{}, Problems: []string{}}
	if d.LogAudit != nil && d.LogAudit.Store != nil {
		store := d.LogAudit.Store
		hosts, err := store.Hosts(ctx)
		if err != nil {
			return report, err
		}
		origins := map[string]*OriginLine{}
		originHosts := map[string]map[string]bool{}
		for _, hostID := range hosts {
			line := HostLine{HostID: hostID, Name: d.hostName(ctx, hostID), Chain: "unchecked"}
			counts, err := store.CountKinds(ctx, hostID, from)
			if err != nil {
				return report, err
			}
			line.LoginSuccess, line.LoginFailure, line.Privilege = counts[logaudit.KindLoginSuccess], counts[logaudit.KindLoginFailure], counts[logaudit.KindPrivilege]
			line.AccountChanges = counts[logaudit.KindAccountCreated] + counts[logaudit.KindAccountDeleted] + counts[logaudit.KindAccountChanged] + counts[logaudit.KindGroupChanged]
			if check, at, ok, err := store.LastCheck(ctx, hostID); err == nil && ok {
				line.CheckedAt = at
				line.Chain = "broken"
				if check.Intact {
					line.Chain = "intact"
				}
			}
			top, err := store.TopOrigins(ctx, hostID, logaudit.KindLoginFailure, from, 10)
			if err != nil {
				return report, err
			}
			for _, item := range top {
				entry := origins[item.Value]
				if entry == nil {
					entry = &OriginLine{Origin: item.Value}
					origins[item.Value] = entry
					originHosts[item.Value] = map[string]bool{}
				}
				entry.Count += item.Count
				originHosts[item.Value][line.Name] = true
			}
			events, _, err := store.List(ctx, logaudit.Filter{HostID: hostID, Kinds: changeKinds, From: from, To: to, Limit: 500})
			if err != nil {
				return report, err
			}
			ids := make([]string, 0, len(events))
			for _, event := range events {
				ids = append(ids, event.ID)
			}
			attributions, err := store.Attributions(ctx, ids)
			if err != nil {
				return report, err
			}
			for _, event := range events {
				by := "unknown"
				if attribution, ok := attributions[event.ID]; ok {
					by = attribution.Kind
				}
				if by == logaudit.AttrOutside {
					line.Outside++
				}
				if len(report.Changes) < maxChanges {
					report.Changes = append(report.Changes, ChangeLine{At: event.At, HostID: hostID, Host: line.Name, Kind: event.Kind, Actor: event.Actor, Target: event.Target, By: by, Message: event.Message})
				} else {
					report.ChangesMore++
				}
			}
			report.Hosts = append(report.Hosts, line)
		}
		for origin, entry := range origins {
			names := []string{}
			for name := range originHosts[origin] {
				names = append(names, name)
			}
			sort.Strings(names)
			entry.Hosts = strings.Join(names, ", ")
			report.FailedOrigins = append(report.FailedOrigins, *entry)
		}
		sort.Slice(report.FailedOrigins, func(i, j int) bool {
			if report.FailedOrigins[i].Count != report.FailedOrigins[j].Count {
				return report.FailedOrigins[i].Count > report.FailedOrigins[j].Count
			}
			return report.FailedOrigins[i].Origin < report.FailedOrigins[j].Origin
		})
		if len(report.FailedOrigins) > 10 {
			report.FailedOrigins = report.FailedOrigins[:10]
		}
		sort.SliceStable(report.Changes, func(i, j int) bool { return report.Changes[i].At.After(report.Changes[j].At) })
		for _, line := range report.Hosts {
			if line.Chain == "broken" {
				report.Problems = append(report.Problems, "host-chain:"+line.HostID)
			}
		}
	}
	if d.Rules != nil {
		findings, err := d.Rules.Findings(ctx, auditrules.Filter{Since: from, Limit: 1000})
		if err != nil {
			return report, err
		}
		counts := map[string]*RuleLine{}
		for _, finding := range findings {
			line := counts[finding.Rule]
			if line == nil {
				line = &RuleLine{Rule: finding.Rule, Route: finding.Route, Level: finding.Level}
				counts[finding.Rule] = line
			}
			line.Count += finding.Count
			if finding.State == auditrules.StateOpen {
				line.Open++
				if finding.Route == auditrules.RouteDecide && len(report.OpenDecide) < 20 {
					report.OpenDecide = append(report.OpenDecide, finding)
				}
			}
		}
		for _, rule := range auditrules.Rules {
			if line := counts[rule.ID]; line != nil {
				report.Rules = append(report.Rules, *line)
			}
		}
	}
	if d.Audit != nil {
		if verification, err := d.Audit.Verify(ctx); err == nil {
			report.PanelChain = &verification
			if !verification.Intact {
				report.Problems = append(report.Problems, "panel-chain")
			}
		}
		events, err := d.Audit.List(ctx, audit.Filter{Since: from, Until: to, Limit: 501})
		if err == nil {
			report.PanelEvents = len(events)
		}
		logins, err := d.Audit.List(ctx, audit.Filter{Action: "auth.login", Since: from, Until: to, Limit: 501})
		if err == nil {
			for _, event := range logins {
				if event.Outcome == "failed" {
					report.PanelFailed++
				} else {
					report.PanelLogins++
				}
			}
		}
	}
	return report, nil
}

// Words in both languages for the report.
var kindWords = map[string][2]string{
	logaudit.KindPrivilege:      {"提权", "Privilege use"},
	logaudit.KindAccountCreated: {"新建账号", "Account created"},
	logaudit.KindAccountDeleted: {"删除账号", "Account deleted"},
	logaudit.KindAccountChanged: {"账号变更", "Account changed"},
	logaudit.KindGroupChanged:   {"用户组变更", "Group changed"},
}

var ruleWords = map[string][2]string{
	auditrules.RuleBruteForce:      {"SSH 暴力破解", "SSH brute force"},
	auditrules.RuleFailThenSuccess: {"多次失败后登录成功", "Login after repeated failures"},
	auditrules.RuleNewOrigin:       {"新来源登录", "Login from a new place"},
	auditrules.RuleRootLogin:       {"root 直接登录", "Direct root login"},
	auditrules.RuleOutsideAccount:  {"面板外的账号 / 提权变更", "Account change outside the panel"},
	auditrules.RuleLogCleared:      {"日志被清空", "Log cleared"},
	auditrules.RuleLogGap:          {"日志断档", "Log gap"},
	auditrules.RuleAgentSilent:     {"Agent 不上报", "Agent not reporting"},
	auditrules.RuleLedger:          {"命令台账对不上", "Command ledger mismatch"},
	auditrules.RuleClockJump:       {"时钟跳变", "Clock jump"},
	auditrules.RuleErrorSurge:      {"运行错误激增", "Error surge"},
	auditrules.RuleWebAttack:       {"网站攻击", "Website attack"},
	auditrules.RuleContainerExec:   {"面板外进入容器", "Container shell outside the panel"},
	auditrules.RuleIntegrity:       {"关键文件在面板外被改", "Key file changed outside the panel"},
	auditrules.RuleK8sOutside:      {"面板外的 K8s 敏感操作", "Sensitive K8s change outside the panel"},
	auditrules.RuleBulkDelete:      {"受保护目录被批量删除", "Bulk delete in a guarded directory"},
	auditrules.RuleDBDelete:        {"数据库里的删表或大量删除", "Dropped tables or mass deletes in a database"},
}

// RuleName names a rule in a language.
func RuleName(rule, language string) string {
	words, ok := ruleWords[rule]
	if !ok {
		return rule
	}
	if language == docgen.English {
		return words[1]
	}
	return words[0]
}

func pick(language string, words [2]string) string {
	if language == docgen.English {
		return words[1]
	}
	return words[0]
}

func byWords(by, language string) string {
	switch by {
	case logaudit.AttrOutside:
		return pick(language, [2]string{"面板外", "Outside the panel"})
	case "unknown", "":
		return pick(language, [2]string{"未归属", "Not attributed"})
	}
	return pick(language, [2]string{"面板", "Panel"})
}

func chainWords(state, language string) string {
	switch state {
	case "intact":
		return pick(language, [2]string{"完整", "Intact"})
	case "broken":
		return pick(language, [2]string{"异常", "Broken"})
	}
	return pick(language, [2]string{"未校验", "Not checked"})
}

func stampText(at time.Time) string {
	if at.IsZero() {
		return "—"
	}
	return at.Local().Format("2006-01-02 15:04")
}

// WeeklyDocument renders the report as a document (HTML or Markdown).
func WeeklyDocument(report Weekly, language string) docgen.Document {
	w := func(zh, en string) string { return pick(language, [2]string{zh, en}) }
	doc := docgen.Document{
		Title:       w("审计周报", "Weekly audit report"),
		Subtitle:    stampText(report.From) + " — " + stampText(report.To),
		Language:    language,
		GeneratedAt: report.To,
	}
	overview := []docgen.Fact{
		{Name: w("主机", "Hosts"), Value: strconv.Itoa(len(report.Hosts))},
		{Name: w("面板操作", "Panel operations"), Value: countText(report.PanelEvents, 501)},
		{Name: w("面板登录（成功 / 失败）", "Panel logins (ok / failed)"), Value: fmt.Sprintf("%s / %d", countText(report.PanelLogins, 501), report.PanelFailed)},
	}
	if report.PanelChain != nil {
		state := w("完整", "Intact")
		if !report.PanelChain.Intact {
			state = w("异常：", "Broken: ") + report.PanelChain.Reason
		}
		overview = append(overview, docgen.Fact{Name: w("面板审计链", "Panel audit chain"), Value: fmt.Sprintf("%s（%d）", state, report.PanelChain.Checked)})
	}
	summary := docgen.Section{ID: "overview", Title: w("概况", "Overview"), Blocks: []docgen.Block{docgen.Facts(overview...)}}
	if len(report.Problems) > 0 {
		summary.Note = w("有审计链校验异常，请到审计页查看。", "An audit chain check failed; see the audit page.")
	}
	doc.Sections = append(doc.Sections, summary)

	rows := [][]string{}
	for _, host := range report.Hosts {
		rows = append(rows, []string{host.Name, strconv.Itoa(host.LoginSuccess), strconv.Itoa(host.LoginFailure), strconv.Itoa(host.Privilege), strconv.Itoa(host.AccountChanges), strconv.Itoa(host.Outside), chainWords(host.Chain, language)})
	}
	hosts := docgen.Section{ID: "hosts", Title: w("登录与变更统计", "Logins and changes")}
	if len(rows) == 0 {
		hosts.Note = w("还没有主机上报审计事件。", "No host has shipped audit events yet.")
	} else {
		hosts.Blocks = []docgen.Block{docgen.Table([]string{w("主机", "Host"), w("登录成功", "Logins"), w("登录失败", "Failed"), w("提权", "Privilege"), w("账号变更", "Account changes"), w("面板外", "Outside"), w("事件链", "Chain")}, rows)}
	}
	doc.Sections = append(doc.Sections, hosts)

	origins := docgen.Section{ID: "origins", Title: w("失败登录来源 Top 10", "Top failed-login origins")}
	if len(report.FailedOrigins) == 0 {
		origins.Note = w("本期没有失败登录。", "No failed logins this period.")
	} else {
		rows = [][]string{}
		for _, item := range report.FailedOrigins {
			rows = append(rows, []string{item.Origin, strconv.Itoa(item.Count), item.Hosts})
		}
		origins.Blocks = []docgen.Block{docgen.Table([]string{w("来源", "Origin"), w("次数", "Count"), w("主机", "Hosts")}, rows)}
	}
	doc.Sections = append(doc.Sections, origins)

	changes := docgen.Section{ID: "changes", Title: w("提权与账号变更", "Privilege and account changes")}
	if len(report.Changes) == 0 {
		changes.Note = w("本期没有提权或账号变更。", "No privilege or account changes this period.")
	} else {
		rows = [][]string{}
		for _, item := range report.Changes {
			rows = append(rows, []string{stampText(item.At), item.Host, pick(language, kindWords[item.Kind]), item.Actor, item.Target, byWords(item.By, language)})
		}
		changes.Blocks = []docgen.Block{docgen.Table([]string{w("时间", "Time"), w("主机", "Host"), w("类型", "Kind"), w("操作者", "Actor"), w("对象", "Target"), w("来自", "By")}, rows)}
		if report.ChangesMore > 0 {
			changes.Note = fmt.Sprintf(w("另有 %d 条未列出。", "%d more not listed."), report.ChangesMore)
		}
	}
	doc.Sections = append(doc.Sections, changes)

	rules := docgen.Section{ID: "rules", Title: w("检测规则命中", "Detection rule hits")}
	if len(report.Rules) == 0 {
		rules.Note = w("本期没有规则命中。", "No rule hits this period.")
	} else {
		rows = [][]string{}
		for _, item := range report.Rules {
			rows = append(rows, []string{RuleName(item.Rule, language), strconv.Itoa(item.Count), strconv.Itoa(item.Open)})
		}
		rules.Blocks = []docgen.Block{docgen.Table([]string{w("规则", "Rule"), w("次数", "Hits"), w("未处理", "Open")}, rows)}
	}
	if len(report.OpenDecide) > 0 {
		items := []string{}
		for _, finding := range report.OpenDecide {
			items = append(items, fmt.Sprintf("%s · %s · %s", RuleName(finding.Rule, language), firstNonEmpty(finding.HostID, "—"), firstNonEmpty(finding.Subject, "—")))
		}
		block := docgen.List(items...)
		block.Heading = w("需要你判断", "Needs your decision")
		rules.Blocks = append(rules.Blocks, block)
	}
	doc.Sections = append(doc.Sections, rules)
	return doc
}

func countText(count, cap int) string {
	if count >= cap {
		return strconv.Itoa(cap-1) + "+"
	}
	return strconv.Itoa(count)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// WeeklyText is the notification text (Chinese first, as the other
// weekly notifications).
func WeeklyText(report Weekly) string {
	logins, failed, privilege, changes, outside := 0, 0, 0, 0, 0
	broken := 0
	for _, host := range report.Hosts {
		logins += host.LoginSuccess
		failed += host.LoginFailure
		privilege += host.Privilege
		changes += host.AccountChanges
		outside += host.Outside
		if host.Chain == "broken" {
			broken++
		}
	}
	lines := []string{
		fmt.Sprintf("%d 台主机：登录 %d 次，失败 %d 次，提权 %d 次，账号变更 %d 次（面板外 %d 次）", len(report.Hosts), logins, failed, privilege, changes, outside),
	}
	if len(report.FailedOrigins) > 0 {
		top := []string{}
		for index, item := range report.FailedOrigins {
			if index >= 3 {
				break
			}
			top = append(top, fmt.Sprintf("%s（%d）", item.Origin, item.Count))
		}
		lines = append(lines, "失败登录最多的来源："+strings.Join(top, "、"))
	}
	hits, open := 0, 0
	for _, rule := range report.Rules {
		hits += rule.Count
		open += rule.Open
	}
	lines = append(lines, fmt.Sprintf("检测规则命中 %d 次，未处理 %d 条", hits, open))
	switch {
	case report.PanelChain != nil && !report.PanelChain.Intact:
		lines = append(lines, "面板审计链校验异常，请尽快查看")
	case broken > 0:
		lines = append(lines, fmt.Sprintf("%d 台主机的事件链校验异常，请尽快查看", broken))
	default:
		lines = append(lines, "审计链校验正常")
	}
	return strings.Join(lines, "\n")
}
