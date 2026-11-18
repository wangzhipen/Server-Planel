package web

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auditexport"
	"github.com/dapenginfo/server-panel-v4/internal/auditholds"
	"github.com/dapenginfo/server-panel-v4/internal/auditseal"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	"github.com/dapenginfo/server-panel-v4/internal/oplog"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/sysmail"
	"github.com/dapenginfo/server-panel-v4/internal/termrec"
)

// wireAuditKeep builds what protects the audit records themselves (log
// audit design LA5): legal holds and their hooks into every retention,
// daily seals copied offsite, the archive of expiring log segments and the
// export to syslog and webhooks.
func wireAuditKeep(services *Services) {
	if services.AuditHolds != nil || services.Database == nil {
		return
	}
	holds := &auditholds.Store{DB: services.Database}
	if cases := services.AuditCases; cases != nil {
		holds.Cases = func(ctx context.Context) ([]auditholds.Hold, error) {
			list, err := cases.List(ctx)
			if err != nil {
				return nil, err
			}
			out := []auditholds.Hold{}
			for _, item := range list {
				if item.ClosedAt != nil {
					continue
				}
				out = append(out, auditholds.Hold{ID: "case:" + item.ID, Name: item.Name, HostIDs: item.HostIDs, From: item.From, To: item.To, CreatedBy: item.CreatedBy, CreatedAt: item.CreatedAt, Investigation: item.ID})
			}
			return out, nil
		}
	}
	services.AuditHolds = holds
	snapshot := func() *auditholds.Set {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return holds.Snapshot(ctx)
	}
	if service := services.Audit; service != nil {
		service.HoldFrom = func() time.Time { return snapshot().Earliest() }
	}
	if logs := services.LogAudit; logs != nil {
		logs.HoldFrom = func(hostID string) time.Time { return snapshot().EarliestFor(hostID) }
	}
	if store := services.OpLogs; store != nil {
		store.Held = func(row oplog.Segment) bool { return snapshot().Covers(row.HostID, row.FromAt, row.ToAt) }
	}
	if recordings := services.TermRec; recordings != nil {
		recordings.Held = func(meta termrec.Meta) bool {
			end := meta.EndedAt
			if end.IsZero() {
				end = meta.StartedAt
			}
			return snapshot().Covers(meta.HostID, meta.StartedAt, end)
		}
	}
	if points := services.Recovery; points != nil {
		points.Held = func(point recovery.Point) bool {
			if point.HostID == "" {
				return snapshot().Covers("", point.CreatedAt, point.CreatedAt)
			}
			return snapshot().Covers(point.HostID, point.CreatedAt, point.CreatedAt)
		}
	}

	key := audit.ChainKey(os.Getenv("PANEL_CREDENTIAL_ENCRYPTION_KEY"))
	var remote auditseal.Remote
	if services.BackupCenter != nil && services.BackupCenter.Offsite != nil {
		remote = offsiteRemote{services.BackupCenter.Offsite}
	}
	exporter := &auditexport.Exporter{DB: services.Database, HostName: func(id string) string { return serviceHostName(services, id) }}
	if services.Credentials != nil {
		exporter.Sealer = services.Credentials
	}
	if service := services.Audit; service != nil {
		exporter.Panel = service.After
		exporter.PanelHead = func(ctx context.Context) (int64, error) {
			seq, _, err := service.ChainHead(ctx)
			return seq, err
		}
	}
	if logs := services.LogAudit; logs != nil && logs.Store != nil {
		exporter.Hosts = logs.Store.EventsAfter
	}
	if services.TermRec != nil && services.TermRec.Dir != "" {
		exporter.SpoolDir = filepath.Join(filepath.Dir(services.TermRec.Dir), "audit-export")
	}
	if store := services.OpLogs; store != nil {
		store.Shipped = exporter.Shipped
	}
	services.AuditExport = exporter

	sealer := &auditseal.Sealer{DB: services.Database, Key: key, Remote: remote}
	if service := services.Audit; service != nil {
		sealer.PanelHead = service.ChainHead
		sealer.PanelHashAt = service.ChainHashAt
	}
	if logs := services.LogAudit; logs != nil && logs.Store != nil {
		sealer.Hosts = logs.Store.Hosts
		sealer.HostHead = logs.Store.Head
		sealer.HostHashAt = logs.Store.HashAt
	}
	if store := services.OpLogs; store != nil {
		sealer.Digests = store.Digests
		sealer.Digest = store.Digest
	}
	sealer.Events = func(ctx context.Context, from, to time.Time, w io.Writer) error {
		return dayEvents(ctx, services, exporter, from, to, w)
	}
	sealer.PushEvents = func(ctx context.Context) bool {
		settings, err := exporter.Settings(ctx)
		return err == nil && settings.PushEvents
	}
	if hub := services.AlertHub; hub != nil {
		sealer.Failed = func(ctx context.Context, title, text string) {
			hub.Fire(ctx, alerthub.Signal{Source: "audit", Key: "audit-seal-offsite", Kind: notification.EventSecurity, Level: "warning", Title: title, Text: stamped(text), NoAI: true})
		}
	}
	services.AuditSeals = sealer

	if store := services.OpLogs; store != nil {
		archiver := &auditseal.Archiver{DB: services.Database, Key: key, Logs: store, Remote: remote, Settings: func(ctx context.Context) auditseal.ArchiveSettings {
			settings, err := exporter.Settings(ctx)
			if err != nil {
				return auditseal.ArchiveSettings{}
			}
			return settings.Archive
		}}
		store.Keep = archiver.Keep
		services.AuditArchive = archiver
	}
}

// offsiteRemote reaches the backup center's offsite targets.
type offsiteRemote struct{ offsite *backupcenter.Offsite }

func (r offsiteRemote) Targets(ctx context.Context) ([]auditseal.Target, error) {
	targets, err := r.offsite.EnabledTargets(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]auditseal.Target, 0, len(targets))
	for _, target := range targets {
		out = append(out, auditseal.Target{ID: target.ID, Name: target.Name})
	}
	return out, nil
}

func (r offsiteRemote) Put(ctx context.Context, targetID, name string, data io.Reader) error {
	return r.offsite.PutObject(ctx, targetID, name, data)
}

func (r offsiteRemote) Get(ctx context.Context, targetID, name string) (io.ReadCloser, error) {
	return r.offsite.GetObject(ctx, targetID, name)
}

// dayEvents writes a day's audit events (panel and hosts) as JSON lines.
func dayEvents(ctx context.Context, services *Services, exporter *auditexport.Exporter, from, to time.Time, w io.Writer) error {
	encoder := json.NewEncoder(w)
	if service := services.Audit; service != nil {
		for offset := 0; offset < 200000; offset += 500 {
			items, err := service.List(ctx, audit.Filter{Since: from, Until: to, IncludeSystem: true, Limit: 500, Offset: offset})
			if err != nil {
				return err
			}
			for _, item := range items {
				if err := encoder.Encode(auditexport.FromPanel(audit.SeqEvent{Event: item})); err != nil {
					return err
				}
			}
			if len(items) < 500 {
				break
			}
		}
	}
	if logs := services.LogAudit; logs != nil && logs.Store != nil {
		for offset := 0; offset < 200000; offset += 500 {
			items, _, err := logs.Store.List(ctx, logaudit.Filter{From: from, To: to, Limit: 500, Offset: offset})
			if err != nil {
				return err
			}
			for _, item := range items {
				if err := encoder.Encode(exporter.FromHost(item)); err != nil {
					return err
				}
			}
			if len(items) < 500 {
				break
			}
		}
	}
	return nil
}

// notifyAdmins tells every administrator about a change to what the audit
// keeps: through the alert channels and a security mail to each.
func notifyAdmins(ctx context.Context, services *Services, event, key, title, text string) {
	if hub := services.AlertHub; hub != nil {
		hub.Fire(ctx, alerthub.Signal{Source: "audit", Key: key, Kind: notification.EventSecurity, Level: "warning", Title: title, Text: stamped(text), NoAI: true})
	}
	if notices := services.SecurityNotices; notices != nil && services.Auth != nil {
		users, err := services.Auth.ListUsers(ctx)
		if err != nil {
			return
		}
		for _, user := range users {
			if user.Role == "admin" && user.Status != "disabled" {
				notices.Notify(ctx, user.ID, user.Username, event, "", clipText(text, 300))
			}
		}
	}
}

func clipText(text string, limit int) string {
	runes := []rune(text)
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return text
}

func retentionName(what string) string {
	switch what {
	case "panel-audit":
		return "面板操作审计 / panel audit records"
	case "operational-logs":
		return "运行日志 / operational logs"
	}
	return what
}

func retentionShortened(services *Services) func(ctx context.Context, who server.Principal, what string, from, to int) {
	return func(ctx context.Context, who server.Principal, what string, from, to int) {
		before := strconv.Itoa(from) + " 天"
		beforeEn := strconv.Itoa(from) + " days"
		if from <= 0 {
			before, beforeEn = "永久", "forever"
		}
		text := who.Username + " 把" + retentionName(what) + "的保留期从 " + before + " 缩短为 " + strconv.Itoa(to) + " 天，更早的记录将被清理（冻结的除外）。 " +
			who.Username + " shortened the retention of " + retentionName(what) + " from " + beforeEn + " to " + strconv.Itoa(to) + " days; older records will be removed unless held."
		notifyAdmins(context.WithoutCancel(ctx), services, sysmail.EventAuditRetention, "audit-retention:"+what+":"+strconv.FormatInt(time.Now().Unix(), 10), "审计保留期被缩短 / Audit retention shortened", text)
	}
}

// ---- health ----

type hostRef struct {
	HostID string `json:"hostId"`
	Name   string `json:"name"`
}

type hostCount struct {
	HostID string `json:"hostId"`
	Name   string `json:"name"`
	Count  int    `json:"count"`
}

type hostChain struct {
	HostID    string    `json:"hostId"`
	Name      string    `json:"name"`
	Intact    bool      `json:"intact"`
	Checked   int       `json:"checked"`
	BrokenAt  int64     `json:"brokenAt,omitempty"`
	Problem   string    `json:"problem,omitempty"`
	CheckedAt time.Time `json:"checkedAt,omitempty"`
}

type sealHealth struct {
	Last          *auditseal.Seal  `json:"last,omitempty"`
	LastOffsiteAt *time.Time       `json:"lastOffsiteAt,omitempty"`
	Targets       int              `json:"targets"`
	Missing       []string         `json:"missing"`
	Check         *auditseal.Check `json:"check,omitempty"`
}

type retentionHealth struct {
	AuditDays int  `json:"auditDays"`
	PanelDays int  `json:"panelDays"`
	OpsDays   int  `json:"opsDays"`
	Required  int  `json:"required"`
	Meets     bool `json:"meets"`
}

type archiveHealth struct {
	Enabled   bool   `json:"enabled"`
	Failures  int    `json:"failures"`
	LastError string `json:"lastError,omitempty"`
}

// auditHealth is the security center's 审计健康 card.
type auditHealth struct {
	CheckedAt     time.Time                     `json:"checkedAt"`
	Intact        bool                          `json:"intact"`
	Problems      []string                      `json:"problems"`
	Panel         *audit.Verification           `json:"panel,omitempty"`
	Hosts         []hostChain                   `json:"hosts"`
	Seals         sealHealth                    `json:"seals"`
	Gaps          []hostCount                   `json:"gaps"`
	Ledger        []hostCount                   `json:"ledger"`
	Retention     retentionHealth               `json:"retention"`
	NotCollecting []hostRef                     `json:"notCollecting"`
	Holds         int                           `json:"holds"`
	Export        map[string]auditexport.Status `json:"export"`
	Archive       archiveHealth                 `json:"archive"`
}

const healthState = 1

var healthMu sync.Mutex

// buildAuditHealth checks everything (full: walk every chain and compare the
// seals with their offsite copies) or refreshes the cheap parts of the last
// full check.
func buildAuditHealth(ctx context.Context, services *Services, full bool) (auditHealth, error) {
	healthMu.Lock()
	defer healthMu.Unlock()
	out := auditHealth{CheckedAt: time.Now().UTC(), Problems: []string{}, Hosts: []hostChain{}, Gaps: []hostCount{}, Ledger: []hostCount{}, NotCollecting: []hostRef{}, Seals: sealHealth{Missing: []string{}}}
	sealer := services.AuditSeals
	var saved auditHealth
	if sealer != nil && !full {
		if found, err := sealer.LoadState(ctx, healthState, &saved); err != nil || !found {
			full = true
		}
	}
	name := func(id string) string { return serviceHostName(services, id) }
	if full {
		if service := services.Audit; service != nil {
			if result, err := service.Verify(ctx); err == nil {
				out.Panel = &result
			}
		}
		if logs := services.LogAudit; logs != nil && logs.Store != nil {
			if ids, err := logs.Store.Hosts(ctx); err == nil {
				for _, id := range ids {
					result, err := logs.Verify(ctx, id)
					if err != nil {
						continue
					}
					out.Hosts = append(out.Hosts, hostChain{HostID: id, Name: name(id), Intact: result.Intact, Checked: result.Checked, BrokenAt: result.BrokenAt, Problem: result.Problem, CheckedAt: out.CheckedAt})
				}
			}
		}
		if sealer != nil {
			if check, err := sealer.Verify(ctx, 14); err == nil {
				out.Seals.Check = &check
			}
		}
	} else {
		out.CheckedAt, out.Panel, out.Hosts, out.Seals.Check = saved.CheckedAt, saved.Panel, saved.Hosts, saved.Seals.Check
	}
	// The cheap parts are always current.
	if sealer != nil {
		if seals, err := sealer.List(ctx, 14); err == nil {
			if len(seals) > 0 {
				last := seals[0]
				out.Seals.Last = &last
			}
			for _, item := range seals {
				for _, c := range item.Copies {
					if c.Error == "" && !c.At.IsZero() && (out.Seals.LastOffsiteAt == nil || c.At.After(*out.Seals.LastOffsiteAt)) {
						at := c.At
						out.Seals.LastOffsiteAt = &at
					}
				}
			}
			sealed := map[string]bool{}
			first := ""
			for _, item := range seals {
				sealed[item.Day] = true
				if first == "" || item.Day < first {
					first = item.Day
				}
			}
			now := time.Now()
			for back := 7; back >= 2; back-- {
				day := now.AddDate(0, 0, -back).Format("2006-01-02")
				if first != "" && day >= first && !sealed[day] {
					out.Seals.Missing = append(out.Seals.Missing, day)
				}
			}
		}
		if sealer.Remote != nil {
			if targets, err := sealer.Remote.Targets(ctx); err == nil {
				out.Seals.Targets = len(targets)
			}
		}
	}
	since := time.Now().Add(-7 * 24 * time.Hour)
	if logs := services.LogAudit; logs != nil && logs.Store != nil {
		if counts, err := logs.Store.CountKindsByHost(ctx, since, logaudit.KindLogGap, logaudit.KindLogCleared, logaudit.KindAgentStop); err == nil {
			out.Gaps = hostCounts(counts, name)
		}
		if counts, err := logs.Store.CountKindsByHost(ctx, since, logaudit.KindLedgerCheck); err == nil {
			out.Ledger = hostCounts(counts, name)
		}
		out.Retention.AuditDays = logs.Retention()
		if sources, err := logs.Store.Sources(ctx, ""); err == nil && services.Hosts != nil {
			fresh := map[string]bool{}
			for _, source := range sources {
				if time.Since(source.ReceivedAt) < 24*time.Hour {
					fresh[source.HostID] = true
				}
			}
			if list, err := services.Hosts.AccessibleHosts(alertHubUser); err == nil {
				for _, host := range list {
					if !fresh[host.ID] {
						out.NotCollecting = append(out.NotCollecting, hostRef{HostID: host.ID, Name: host.Name})
					}
				}
			}
		}
	}
	if settings := services.Settings; settings != nil {
		if panel, err := settings.Panel(ctx); err == nil {
			out.Retention.PanelDays = panel.AuditHistoryRetentionDays
		}
	}
	if store := services.OpLogs; store != nil {
		if settings, err := store.Settings(ctx); err == nil {
			out.Retention.OpsDays = settings.RetentionDays
		}
	}
	out.Retention.Required = logaudit.MinRetentionDays
	out.Retention.Meets = out.Retention.AuditDays >= logaudit.MinRetentionDays && (out.Retention.PanelDays <= 0 || out.Retention.PanelDays >= logaudit.MinRetentionDays)
	if holds := services.AuditHolds; holds != nil {
		if list, err := holds.List(ctx, false); err == nil {
			out.Holds = len(list)
		}
	}
	if exporter := services.AuditExport; exporter != nil {
		out.Export = exporter.Statuses(ctx)
		if settings, err := exporter.Settings(ctx); err == nil {
			out.Archive.Enabled = settings.Archive.Enabled
		}
	}
	if archive := services.AuditArchive; archive != nil {
		out.Archive.Failures, out.Archive.LastError = archive.Failures(ctx)
	}
	// What counts as a problem.
	if out.Panel != nil && !out.Panel.Intact {
		out.Problems = append(out.Problems, "panel_chain")
	}
	for _, host := range out.Hosts {
		if !host.Intact {
			out.Problems = append(out.Problems, "host_chain:"+host.HostID)
		}
	}
	if out.Seals.Check != nil && !out.Seals.Check.Intact() {
		out.Problems = append(out.Problems, "seals")
	}
	if len(out.Seals.Missing) > 0 {
		out.Problems = append(out.Problems, "seals_missing")
	}
	if out.Seals.Last != nil && out.Seals.Targets > 0 && !out.Seals.Last.Copied() {
		out.Problems = append(out.Problems, "seal_offsite")
	}
	if !out.Retention.Meets {
		out.Problems = append(out.Problems, "retention")
	}
	for name, status := range out.Export {
		if status.Enabled && status.LastError != "" {
			out.Problems = append(out.Problems, "export:"+name)
		}
	}
	out.Intact = len(out.Problems) == 0
	if full && sealer != nil {
		if err := sealer.SaveState(ctx, healthState, out); err != nil {
			log.Printf("audit health: %v", err)
		}
	}
	return out, nil
}

func hostCounts(counts map[string]int, name func(string) string) []hostCount {
	out := []hostCount{}
	for id, count := range counts {
		out = append(out, hostCount{HostID: id, Name: name(id), Count: count})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	return out
}

// healthText says what a failed check found.
func healthText(health auditHealth) string {
	parts := []string{}
	for _, problem := range health.Problems {
		switch {
		case problem == "panel_chain":
			parts = append(parts, "面板审计链断裂 / panel audit chain broken")
		case strings.HasPrefix(problem, "host_chain:"):
			parts = append(parts, "主机审计链断裂 / host audit chain broken: "+strings.TrimPrefix(problem, "host_chain:"))
		case problem == "seals":
			parts = append(parts, "封存与当前记录或异地副本不一致 / seals do not match the records or their offsite copy")
		case problem == "seals_missing":
			parts = append(parts, "有日期没有封存 / days without a seal")
		case problem == "seal_offsite":
			parts = append(parts, "最近的封存没有异地副本 / the last seal has no offsite copy")
		case problem == "retention":
			parts = append(parts, "保留期不足 180 天 / retention under 180 days")
		case strings.HasPrefix(problem, "export:"):
			parts = append(parts, "外发失败 / export failing: "+strings.TrimPrefix(problem, "export:"))
		}
	}
	return strings.Join(parts, "；")
}

func (s *Server) startAuditKeep() {
	services := &s.services
	if services.AuditSeals == nil {
		return
	}
	if exporter := services.AuditExport; exporter != nil {
		go exporter.Run(context.Background())
	}
	if archive := services.AuditArchive; archive != nil {
		go archive.Run(context.Background())
	}
	go func() {
		ctx := context.Background()
		timer := time.NewTimer(2 * time.Minute)
		defer timer.Stop()
		lastHealth := ""
		for range timer.C {
			services.AuditSeals.Pass(ctx)
			now := time.Now()
			if day := now.Format("2006-01-02"); day != lastHealth && (now.Hour() > 0 || now.Minute() >= 20) {
				lastHealth = day
				health, err := buildAuditHealth(ctx, services, true)
				if err == nil && services.AlertHub != nil {
					services.AlertHub.Fire(ctx, alerthub.Signal{Source: "audit", Key: "audit-health", Kind: notification.EventSecurity, Level: "warning", Title: "审计健康检查发现问题 / The audit health check found problems", Text: stamped(healthText(health)), Resolved: health.Intact, NoAI: true})
				}
			}
			timer.Reset(10 * time.Minute)
		}
	}()
}

func (s *Server) auditKeepHandler() *v8api.AuditKeepHandler {
	services := &s.services
	handler := &v8api.AuditKeepHandler{Holds: services.AuditHolds, Seals: services.AuditSeals, Archive: services.AuditArchive, Export: services.AuditExport, Audit: services.Audit, Key: audit.ChainKey(os.Getenv("PANEL_CREDENTIAL_ENCRYPTION_KEY"))}
	handler.Health = func(ctx context.Context, full bool) (any, error) { return buildAuditHealth(ctx, services, full) }
	handler.HoldChanged = func(ctx context.Context, who server.Principal, hold auditholds.Hold, released bool) {
		scope := "所有主机 / every host"
		if len(hold.HostIDs) > 0 {
			names := []string{}
			for _, id := range hold.HostIDs {
				names = append(names, serviceHostName(services, id))
			}
			scope = strings.Join(names, ", ")
		}
		span := hold.From.Local().Format("2006-01-02 15:04") + " – "
		if hold.To.IsZero() {
			span += "∞"
		} else {
			span += hold.To.Local().Format("2006-01-02 15:04")
		}
		title, text := "审计数据已冻结 / Audit data held", who.Username+" 冻结了「"+hold.Name+"」："+scope+"，"+span+"。保留期到了也不会清理。 "+who.Username+" placed a legal hold \""+hold.Name+"\": "+scope+", "+span+". Retention will not remove it."
		if released {
			title, text = "审计数据已解冻 / Audit hold released", who.Username+" 解冻了「"+hold.Name+"」，其中的记录将按保留期清理。 "+who.Username+" released the legal hold \""+hold.Name+"\"; its records follow the retention again."
		}
		notifyAdmins(context.WithoutCancel(ctx), services, sysmail.EventAuditHold, "audit-hold:"+hold.ID+":"+strconv.FormatBool(released), title, text)
	}
	if remote := services.AuditSeals.Remote; remote != nil {
		handler.Targets = remote.Targets
	}
	handler.HostName = func(id string) string { return serviceHostName(services, id) }
	return handler
}
