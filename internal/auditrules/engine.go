package auditrules

import (
	"context"
	"database/sql"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/dapenginfo/server-panel-v4/internal/oplog"
)

// SilentHost is a host whose Agent is connected but has not shipped audit
// events for a while.
type SilentHost struct {
	HostID string
	Since  time.Time
}

// Engine runs the rules. Host events come from the log audit store as they
// are saved, access log lines from the operational log store; the periodic
// rules (silent Agents, error surges) run from Run.
type Engine struct {
	DB  *sql.DB
	Now func() time.Time
	// Alert sends a finding routed to the alert hub (resolved: it cleared).
	Alert func(ctx context.Context, finding Finding, resolved bool)
	// Silent lists hosts whose Agent is up but quiet for longer than d.
	Silent func(ctx context.Context, d time.Duration) ([]SilentHost, error)
	// Surges lists operational log sources with an error surge in an hour.
	Surges func(ctx context.Context, hour time.Time, factor float64, minimum int64) ([]oplog.ErrorSurge, error)

	mu     sync.Mutex
	ready  bool
	config *Config
	// failures are recent login failure times per host|origin.
	failures map[string][]time.Time
	// web keeps recent 404s and attack hits per host|client.
	web       map[string]*webWindow
	lastHour  time.Time
	silentNow map[string]bool
}

type webWindow struct {
	notFound []time.Time
	hits     []time.Time
	paths    []string
}

const (
	maxTracked = 20000
	hitWindow  = time.Hour
)

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now().UTC()
	}
	return time.Now().UTC()
}

func itoa(value int) string { return strconv.Itoa(value) }

// hit records a finding and sends it on when it is new, or when an alert
// repeats (the hub paces its own repeats).
func (e *Engine) hitLocked(ctx context.Context, rule Rule, hostID, subject string, at time.Time, params map[string]string, eventIDs ...string) {
	finding, created, err := e.recordLocked(ctx, Finding{Rule: rule.ID, HostID: hostID, Subject: subject, Route: rule.Route, Level: rule.Level, Params: params, EventIDs: eventIDs, LastAt: at})
	if err != nil {
		log.Printf("detection rule %s: %v", rule.ID, err)
		return
	}
	if rule.Route == RouteAlert && e.Alert != nil && (created || finding.Count%10 == 0) {
		e.Alert(ctx, finding, false)
	}
}

func prune(times []time.Time, after time.Time) []time.Time {
	keep := times[:0]
	for _, at := range times {
		if at.After(after) {
			keep = append(keep, at)
		}
	}
	return keep
}

func within(times []time.Time, after time.Time) int {
	count := 0
	for _, at := range times {
		if at.After(after) {
			count++
		}
	}
	return count
}

// network is the place a login came from: the address for IPv4, its /64 for
// IPv6, and the text itself for a hostname.
func network(origin string) string {
	ip := net.ParseIP(strings.TrimSpace(origin))
	if ip == nil {
		return strings.ToLower(strings.TrimSpace(origin))
	}
	if ip.To4() != nil {
		return ip.String()
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

func localOrigin(origin string) bool {
	ip := net.ParseIP(strings.TrimSpace(origin))
	return origin == "" || ip != nil && ip.IsLoopback()
}

var accountKinds = map[string]bool{logaudit.KindAccountCreated: true, logaudit.KindAccountDeleted: true, logaudit.KindAccountChanged: true, logaudit.KindGroupChanged: true}

// OnHostEvents runs the rules over host events just stored.
func (e *Engine) OnHostEvents(ctx context.Context, hostID string, events []logaudit.Event, attributions map[string]logaudit.Attribution) {
	if e == nil || len(events) == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.ensureLocked(ctx); err != nil {
		return
	}
	config, err := e.configLocked(ctx)
	if err != nil {
		return
	}
	on := func(id string) (Rule, Setting, bool) {
		rule, _ := ruleByID(id)
		setting := config.Rules[id]
		return rule, setting, setting.Enabled
	}
	if e.failures == nil {
		e.failures = map[string][]time.Time{}
	}
	outside := func(event logaudit.Event) bool {
		attribution, ok := attributions[event.ID]
		return ok && attribution.Kind == logaudit.AttrOutside
	}
	for _, event := range events {
		base := map[string]string{"actor": event.Actor, "origin": event.Origin, "target": event.Target, "kind": event.Kind}
		switch event.Kind {
		case logaudit.KindLoginFailure:
			if event.Origin == "" {
				continue
			}
			key := hostID + "|" + event.Origin
			times := append(e.failures[key], event.At)
			if len(times) > 1000 {
				times = times[len(times)-1000:]
			}
			e.failures[key] = times
			if rule, setting, ok := on(RuleBruteForce); ok {
				count := within(times, event.At.Add(-time.Duration(setting.Window)*time.Minute))
				if count >= setting.Threshold {
					e.hitLocked(ctx, rule, hostID, event.Origin, event.At, map[string]string{"origin": event.Origin, "count": itoa(count), "window": itoa(setting.Window), "actor": event.Actor}, event.ID)
				}
			}
		case logaudit.KindLoginSuccess:
			if rule, setting, ok := on(RuleFailThenSuccess); ok && event.Origin != "" {
				count := within(e.failures[hostID+"|"+event.Origin], event.At.Add(-time.Duration(setting.Window)*time.Minute))
				if count >= setting.Threshold {
					params := base
					params["failures"] = itoa(count)
					e.hitLocked(ctx, rule, hostID, event.Origin+"|"+event.Actor, event.At, params, event.ID)
				}
			}
			if rule, _, ok := on(RuleRootLogin); ok && (event.Actor == "root" || event.Fields["root"] == "true") {
				e.hitLocked(ctx, rule, hostID, "root|"+network(event.Origin), event.At, base, event.ID)
			}
			if !localOrigin(event.Origin) && event.Actor != "" {
				known, learning, err := e.knownOriginLocked(ctx, hostID, event.Actor, network(event.Origin), event.At)
				if err != nil {
					log.Printf("detection rule %s: %v", RuleNewOrigin, err)
				} else if rule, _, ok := on(RuleNewOrigin); ok && !known && !learning {
					e.hitLocked(ctx, rule, hostID, event.Actor+"|"+network(event.Origin), event.At, base, event.ID)
				}
			}
		case logaudit.KindLogCleared:
			if rule, _, ok := on(RuleLogCleared); ok {
				e.hitLocked(ctx, rule, hostID, event.Target, event.At, base, event.ID)
			}
		case logaudit.KindLogGap:
			if rule, _, ok := on(RuleLogGap); ok {
				params := map[string]string{"source": event.Source, "count": event.Fields["count"]}
				e.hitLocked(ctx, rule, hostID, event.Source, event.At, params, event.ID)
			}
		case logaudit.KindLedgerCheck:
			reason := event.Fields["reason"]
			if rule, _, ok := on(RuleLedger); ok && (reason == logaudit.LedgerAgentOnly || reason == logaudit.LedgerChain) {
				params := map[string]string{"reason": reason, "commandId": event.Fields["commandId"]}
				e.hitLocked(ctx, rule, hostID, reason, event.At, params, event.ID)
			}
		case logaudit.KindClockJump:
			if rule, _, ok := on(RuleClockJump); ok {
				e.hitLocked(ctx, rule, hostID, "", event.At, map[string]string{"offset": event.Fields["offset"]}, event.ID)
			}
		case logaudit.KindContainerExec:
			if rule, _, ok := on(RuleContainerExec); ok && outside(event) {
				e.hitLocked(ctx, rule, hostID, event.Target, event.At, base, event.ID)
			}
		case logaudit.KindIntegrity:
			if rule, _, ok := on(RuleIntegrity); ok && event.Fields["outside"] == "true" {
				params := map[string]string{"item": event.Target, "change": event.Fields["change"], "category": event.Fields["category"]}
				e.hitLocked(ctx, rule, hostID, event.Target, event.At, params, event.ID)
			}
		case logaudit.KindBulkDelete:
			if rule, _, ok := on(RuleBulkDelete); ok {
				params := map[string]string{"path": event.Target, "files": event.Fields["files"], "size": event.Fields["size"], "actor": event.Actor, "event": event.ID}
				e.hitLocked(ctx, rule, hostID, event.Target+"|"+event.At.UTC().Format("20060102T1504"), event.At, params, event.ID)
			}
		case logaudit.KindDBDrop, logaudit.KindDBBulkDelete:
			if rule, _, ok := on(RuleDBDelete); ok {
				params := map[string]string{"database": event.Fields["database"], "table": event.Fields["table"], "statement": event.Fields["statement"], "rows": event.Fields["rows"], "engine": event.Fields["engine"], "actor": event.Actor, "kind": event.Kind, "event": event.ID}
				e.hitLocked(ctx, rule, hostID, event.Kind+"|"+event.Target+"|"+event.At.UTC().Format("20060102T150405"), event.At, params, event.ID)
			}
		case logaudit.KindK8sWrite, logaudit.KindK8sDelete, logaudit.KindK8sSecretRead, logaudit.KindK8sRBAC, logaudit.KindK8sExec:
			if rule, _, ok := on(RuleK8sOutside); ok && k8sSensitive(event) {
				params := map[string]string{"actor": event.Actor, "target": event.Target, "verb": event.Fields["verb"], "resource": event.Fields["resource"], "kind": event.Kind}
				e.hitLocked(ctx, rule, hostID, event.Kind+"|"+event.Target, event.At, params, event.ID)
			}
		default:
			if accountKinds[event.Kind] {
				if rule, _, ok := on(RuleOutsideAccount); ok && outside(event) && !panelServiceAccount(event.Target) {
					e.hitLocked(ctx, rule, hostID, event.Kind+"|"+event.Target, event.At, base, event.ID)
				}
			}
		}
	}
	if len(e.failures) > maxTracked {
		cutoff := e.now().Add(-24 * time.Hour)
		for key, times := range e.failures {
			if times = prune(times, cutoff); len(times) == 0 {
				delete(e.failures, key)
			} else {
				e.failures[key] = times
			}
		}
	}
}

// OnAccess runs the website attack rule over access log lines just stored.
func (e *Engine) OnAccess(ctx context.Context, hostID string, records []oplog.AccessRecord) {
	if e == nil || len(records) == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.ensureLocked(ctx); err != nil {
		return
	}
	config, err := e.configLocked(ctx)
	if err != nil {
		return
	}
	setting := config.Rules[RuleWebAttack]
	if !setting.Enabled {
		return
	}
	rule, _ := ruleByID(RuleWebAttack)
	if e.web == nil {
		e.web = map[string]*webWindow{}
	}
	window := time.Duration(setting.Window) * time.Minute
	touched := map[string]time.Time{}
	for _, record := range records {
		if record.Client == "" {
			continue
		}
		key := hostID + "|" + record.Client
		item := e.web[key]
		if item == nil {
			item = &webWindow{}
			e.web[key] = item
		}
		if record.Status == 404 {
			item.notFound = append(prune(item.notFound, record.At.Add(-window)), record.At)
		}
		if len(record.Signatures) > 0 {
			item.hits = append(prune(item.hits, record.At.Add(-hitWindow)), record.At)
			if len(item.paths) < 5 {
				item.paths = append(item.paths, clip(record.Method+" "+record.Target, 200))
			}
		}
		if record.At.After(touched[key]) {
			touched[key] = record.At
		}
	}
	for key, at := range touched {
		item := e.web[key]
		client := strings.TrimPrefix(key, hostID+"|")
		notFound := within(item.notFound, at.Add(-window))
		hits := within(item.hits, at.Add(-hitWindow))
		if notFound >= setting.Threshold || hits >= setting.Factor {
			params := map[string]string{"client": client, "notFound": itoa(notFound), "hits": itoa(hits), "window": itoa(setting.Window), "paths": strings.Join(item.paths, "\n")}
			e.hitLocked(ctx, rule, hostID, client, at, params)
			// Count again from here, so a long scan is one finding that
			// grows rather than one per line.
			item.notFound, item.hits = nil, nil
		}
	}
	if len(e.web) > maxTracked {
		cutoff := e.now().Add(-hitWindow)
		for key, item := range e.web {
			if item.notFound, item.hits = prune(item.notFound, cutoff), prune(item.hits, cutoff); len(item.notFound) == 0 && len(item.hits) == 0 {
				delete(e.web, key)
			}
		}
	}
}

func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "")
}

// Periodic runs the rules that look at time passing: Agents that went quiet
// and error surges in the hour that just ended.
func (e *Engine) Periodic(ctx context.Context) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.ensureLocked(ctx); err != nil {
		return
	}
	config, err := e.configLocked(ctx)
	if err != nil {
		return
	}
	now := e.now()
	if setting := config.Rules[RuleAgentSilent]; e.Silent != nil {
		rule, _ := ruleByID(RuleAgentSilent)
		quiet := map[string]bool{}
		if setting.Enabled {
			list, err := e.Silent(ctx, time.Duration(setting.Threshold)*time.Minute)
			if err != nil {
				log.Printf("detection rule %s: %v", rule.ID, err)
				list = nil
			}
			for _, host := range list {
				quiet[host.HostID] = true
				if !e.silentNow[host.HostID] {
					e.hitLocked(ctx, rule, host.HostID, "", now, map[string]string{"since": host.Since.UTC().Format(time.RFC3339), "minutes": itoa(setting.Threshold)})
				}
			}
		}
		for hostID := range e.silentNow {
			if quiet[hostID] {
				continue
			}
			resolved, err := e.resolveLocked(ctx, rule.ID, hostID, "")
			if err == nil && e.Alert != nil {
				for _, finding := range resolved {
					e.Alert(ctx, finding, true)
				}
			}
		}
		e.silentNow = quiet
	}
	setting := config.Rules[RuleErrorSurge]
	hour := now.Truncate(time.Hour).Add(-time.Hour)
	if setting.Enabled && e.Surges != nil && now.Sub(hour) >= time.Hour+2*time.Minute && hour.After(e.lastHour) {
		e.lastHour = hour
		rule, _ := ruleByID(RuleErrorSurge)
		surges, err := e.Surges(ctx, hour, float64(setting.Factor), int64(setting.Threshold))
		if err != nil {
			log.Printf("detection rule %s: %v", rule.ID, err)
		}
		for _, surge := range surges {
			params := map[string]string{"source": surge.Source, "errors": strconv.FormatInt(surge.Errors, 10), "baseline": strconv.FormatFloat(surge.Baseline, 'f', 1, 64), "hour": hour.Format(time.RFC3339), "pattern": surge.Pattern, "sample": surge.Sample}
			e.hitLocked(ctx, rule, surge.HostID, surge.Source+"|"+surge.Hour, hour.Add(time.Hour), params)
		}
	}
}

// Run runs the periodic rules every minute and purges old findings daily.
func (e *Engine) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	lastPurge := time.Time{}
	for {
		e.Periodic(ctx)
		if time.Since(lastPurge) > 24*time.Hour {
			lastPurge = time.Now()
			if err := e.Purge(ctx, 400); err != nil && ctx.Err() == nil {
				log.Printf("detection rules purge: %v", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// k8sSensitiveResources are the objects whose change outside the panel
// needs a look even when it succeeded.
var k8sSensitiveResources = map[string]bool{"secrets": true, "ingresses": true, "networkpolicies": true, "serviceaccounts": true, "mutatingwebhookconfigurations": true, "validatingwebhookconfigurations": true}

// k8sSensitive: a successful API request made outside the panel that
// touched RBAC, read a Secret, opened exec/attach, or changed a sensitive
// object.
func k8sSensitive(event logaudit.Event) bool {
	if !logaudit.K8sOutside(event.Kind, event.Fields) || event.Outcome == "failure" {
		return false
	}
	switch event.Kind {
	case logaudit.KindK8sRBAC, logaudit.KindK8sSecretRead, logaudit.KindK8sExec:
		return true
	}
	return k8sSensitiveResources[event.Fields["resource"]]
}

// panelServiceAccount names the accounts the Agent installer creates for its
// own helpers (S-01): installing or upgrading the Agent made them show up as
// "account change outside the panel" for the user to decide on.
func panelServiceAccount(target string) bool {
	switch strings.TrimSpace(target) {
	case "server-panel-v8-agent", "server-panel-agent", "panel-agent", "panel-docker-broker", "panel-software-broker", "server-panel-docker-broker", "server-panel-software-broker":
		return true
	}
	return false
}
