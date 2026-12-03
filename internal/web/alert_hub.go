package web

import (
	"context"
	"encoding/hex"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/batchexec"
	"github.com/dapenginfo/server-panel-v4/internal/cronlog"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/insight"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	"github.com/dapenginfo/server-panel-v4/internal/probe"
	"github.com/dapenginfo/server-panel-v4/internal/remedy"
	"github.com/dapenginfo/server-panel-v4/internal/security"
)

var alertHubUser = hosts.User{ID: "alert-hub", Role: "admin"}

// newAlertHub builds the hub every alert source reports to: it sends to the
// notification channels, starts the AI analysis and knows which hosts are
// offline (their other alerts are held back).
func newAlertHub(services Services) *alerthub.Hub {
	store := alerthub.NewMemoryStore()
	if services.Database != nil {
		store = alerthub.NewPostgresStore(services.Database)
	}
	var policyStore alerthub.PolicyKV
	if services.NotifyChannels != nil {
		policyStore = services.NotifyChannels.Store
	}
	hub := &alerthub.Hub{Store: store, PolicyStore: policyStore}
	if channels := services.NotifyChannels; channels != nil {
		hub.Send = func(message alerthub.Message) int {
			return channels.Notify(notification.Message{Kind: message.Kind, Level: message.Level, Title: message.Title, Text: message.Text, Channels: message.Channels, Done: message.Done, Source: message.Source, Link: message.Link, EventID: message.EventID})
		}
	}
	if automation := services.AIAutomation; automation != nil {
		hub.Analyze = func(signal alerthub.Signal) {
			source := signal.Source
			if source == alerthub.SourceIncident {
				// Incidents are made of host alerts: the host-alert setting
				// decides whether they are analysed.
				source = "monitor"
			}
			automation.OnAlert(aiauto.Alert{Source: source, Key: signal.Key, Level: signal.Level, Title: signal.Title, Text: signal.Text, HostID: signal.HostID})
			if !signal.Resolved {
				automation.OnEvent(aiauto.Event{Kind: aiauto.TriggerAlert, Title: signal.Title, Text: signal.Text, HostID: signal.HostID})
			}
		}
	}
	if services.Alerts != nil {
		hub.HostDown = offlineHosts(services.Alerts)
	}
	hub.Ignore = drillHosts.has
	if resolver := services.Hosts; resolver != nil {
		hub.HostLabel = func(hostID string) (string, string) {
			host, err := resolver.AuthorizeHost(alertHubUser, hostID)
			if err != nil {
				return "", ""
			}
			return host.Name, host.Address
		}
	}
	if services.Database != nil {
		hub.Start(context.Background())
		if channels := services.NotifyChannels; channels != nil {
			// Telegram "acknowledge" buttons (channels with AckButton).
			go channels.RunTelegramAck(nil, func(ctx context.Context, eventID, user string) error {
				_, err := hub.Acknowledge(ctx, eventID, user)
				return err
			})
		}
		go reconcileAlertHub(hub, services.Alerts, services.K8s, services.Security, services.Probe, knownHosts(services.Hosts))
		go reportRolledBackUpgrade(context.Background(), hub, os.Getenv("PANEL_DATA_DIR"))
		go watchPanelBackups(hub, panelBackupStore())
		go watchPanelCopies(hub, panelCopies(services))
	}
	return hub
}

// reconcileAlertHub closes alerts whose recovery was lost (a restart, a
// store that could not be read): duplicates, host-rule alerts the rule
// engine no longer has firing, cluster alerts the K8s module has resolved
// and clock alerts of hosts back in sync. It first runs once the engine has
// evaluated after start-up, then every hour.
func reconcileAlertHub(hub *alerthub.Hub, service *alerts.Service, clusters *k8s.Service, securityCenter *security.Service, probes *probe.Service, hostIDs func() (map[string]bool, error)) {
	time.Sleep(3 * time.Minute)
	for {
		reconcileAlertHubOnce(hub, service, clusters, securityCenter, probes)
		refreshMonitorAlerts(hub, service)
		closeDeletedHostAlerts(hub, hostIDs)
		time.Sleep(time.Hour)
	}
}

func reconcileAlertHubOnce(hub *alerthub.Hub, service *alerts.Service, clusters *k8s.Service, securityCenter *security.Service, probes *probe.Service) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	snapshot := time.Now()
	checks := map[string]func(string) bool{"clock": agentClocks.stillOff}
	if service != nil {
		items, _, err := service.List(ctx, alertHubUser, alerts.Filter{State: string(alerts.Firing), Limit: 500})
		if err != nil {
			log.Printf("alert hub reconcile: %v", err)
			return
		}
		firing := map[string]bool{}
		for _, item := range items {
			firing[monitorAlertKey(item)] = true
		}
		// Host checks (host_watch.go) close their own alerts.
		checks["monitor"] = func(key string) bool { return firing[key] || strings.HasPrefix(key, "watch:") }
	}
	if clusters != nil {
		if firing, err := clusters.FiringAlertKeys(ctx); err != nil {
			log.Printf("alert hub reconcile: %v", err)
		} else {
			// Cluster-wide notices are keyed by their title, not by a
			// rule's alert ID, and are left alone.
			checks["k8s"] = func(key string) bool { return firing[key] || !k8sAlertKey(key) }
		}
	}
	if securityCenter != nil && securityCenter.Store != nil {
		// Security alerts close with their event, or after a quiet day; the
		// old ones keyed by title (before r411) all close (inspection B5-01).
		if firing, err := securityCenter.AlertStillFiring(ctx); err != nil {
			log.Printf("alert hub reconcile: %v", err)
		} else {
			checks["security"] = firing
		}
	}
	if probes != nil && probes.Store != nil {
		// A probe that was deleted or paused will never report a recovery.
		if list, err := probes.Store.Checks(ctx); err != nil {
			log.Printf("alert hub reconcile: %v", err)
		} else {
			checks["probe"] = probeAlertFiring(list)
		}
	}
	if closed, err := hub.CloseQuiet(ctx, snapshot.Add(-oneOffQuiet), "audit", "site"); err != nil {
		log.Printf("alert hub reconcile: %v", err)
	} else if closed > 0 {
		log.Printf("alert hub reconcile: closed %d one-off alerts that did not repeat", closed)
	}
	if resolved, err := hub.Reconcile(ctx, snapshot, checks); err != nil {
		log.Printf("alert hub reconcile: %v", err)
	} else if resolved > 0 {
		log.Printf("alert hub reconcile: closed %d stale alerts", resolved)
	}
}

// oneOffQuiet is how long a one-off event (a web attack, a site notice) stays
// open in the alert center without happening again.
const oneOffQuiet = 3 * 24 * time.Hour

// probeAlertFiring tells which probe alerts ("<check id>:<condition>") belong
// to a probe that still runs.
func probeAlertFiring(list []probe.Check) func(string) bool {
	running := map[string]bool{}
	for _, check := range list {
		running[check.ID] = check.Enabled
	}
	return func(key string) bool {
		id, _, found := strings.Cut(key, ":")
		return !found || running[id]
	}
}

// newRemedies suggests fixes for alerts (AI analysis, knowledge base,
// runbooks) and runs the runbook an administrator picks.
func newRemedies(services Services) *remedy.Service {
	service := &remedy.Service{Hub: services.AlertHub, Knowledge: services.AIKnowledge}
	if services.AI != nil {
		service.Runbooks, service.Reports = services.AI.Runbooks, services.AI.Reports
	}
	if services.Runbooks != nil && services.TaskCenter != nil {
		service.Runner, service.Tasks = services.Runbooks, services.TaskCenter
	}
	if services.K8s != nil && services.TaskCenter != nil {
		service.K8s, service.Tasks = k8sFixer{clusters: services.K8s, tasks: services.TaskCenter}, services.TaskCenter
	}
	if services.Database != nil {
		service.Record = remedy.NewSQLTrackStore(services.Database)
	}
	if recorder := services.Audit; recorder != nil {
		service.Audit = func(ctx context.Context, userID, action, target, hostID, message string) {
			audit.RecordBestEffort(ctx, recorder, audit.Event{UserID: userID, Role: "system", Action: action, Target: target, HostID: hostID, Outcome: "success", Message: message})
		}
	}
	// Automatic fixes leave alone a host the AI may not change and a host
	// that is isolated (plan A3).
	aiService, securityService := services.AI, services.Security
	service.Hold = func(ctx context.Context, hostID string) string {
		if aiService != nil {
			if access := aiService.HostAIAccess(ctx, hostID); access != ai.HostAIFull {
				return "这台主机的 AI 访问不是「完全」/ AI access to this host is not full"
			}
		}
		if securityService != nil {
			for _, item := range securityService.Isolations(ctx) {
				if item.HostID == hostID && item.Active {
					return "主机处于隔离状态 / The host is isolated"
				}
			}
		}
		return ""
	}
	return service
}

// refreshMonitorAlerts brings host-rule alerts that are still firing up to
// date in the alert center (inspection A-04). Its record keeps the hold and
// the title of the moment it fired: one held because the host was offline
// stayed "held: host offline" after the host came back, unless the rule had
// reminders, and kept a renamed host's old name ("lab-1"). Firing it again
// lifts the hold (and tells the user, who never heard of it) and takes the
// current title; one already sent is only updated.
func refreshMonitorAlerts(hub *alerthub.Hub, service *alerts.Service) {
	if hub == nil || hub.Store == nil || service == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	items, _, err := service.List(ctx, alertHubUser, alerts.Filter{State: string(alerts.Firing), Limit: 500})
	if err != nil {
		log.Printf("alert hub refresh: %v", err)
		return
	}
	channelOf := func(ruleID string) []string {
		if service.Store == nil || ruleID == "" {
			return nil
		}
		if rule, err := service.Store.GetRule(ctx, ruleID); err == nil && strings.TrimSpace(rule.ChannelID) != "" {
			return []string{strings.TrimSpace(rule.ChannelID)}
		}
		return nil
	}
	if refreshed := refreshMonitorAlertItems(ctx, hub, items, channelOf); refreshed > 0 {
		log.Printf("alert hub refresh: updated %d host-rule alerts", refreshed)
	}
}

func refreshMonitorAlertItems(ctx context.Context, hub *alerthub.Hub, items []alerts.Instance, channelOf func(string) []string) int {
	refreshed := 0
	for _, item := range items {
		key := monitorAlertKey(item)
		event, found, err := hub.Store.Active(ctx, "monitor", key)
		if err != nil || !found {
			continue
		}
		message := alertMessage(item, alerts.Firing)
		held := event.Suppressed == "host_offline" && item.HostID != "" && hub.HostDown != nil && !hub.HostDown(item.HostID)
		if !held && event.Title == message.Title {
			continue
		}
		signal := alerthub.Signal{Source: "monitor", Key: key, Kind: message.Kind, Level: message.Level, Title: message.Title, Text: message.Text, HostID: item.HostID, HostDown: item.Metric == "agent_offline", Channels: channelOf(item.RuleID)}
		if signal.HostDown {
			signal.Group = alerthub.GroupHostDown
		}
		hub.Fire(ctx, signal)
		refreshed++
	}
	return refreshed
}

// closeDeletedHostAlerts resolves open alerts of hosts that were deleted: no
// check of theirs runs again, so nothing else would ever close them (a
// deleted test host's clock alert stayed firing for a week).
func closeDeletedHostAlerts(hub *alerthub.Hub, hostIDs func() (map[string]bool, error)) {
	if hub == nil || hub.Store == nil || hostIDs == nil {
		return
	}
	known, err := hostIDs()
	if err != nil || len(known) == 0 {
		// Without the host list every alert would look orphaned.
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	closed := 0
	events, _, err := hub.List(ctx, alerthub.Filter{State: alerthub.Firing, Limit: 500})
	if err != nil {
		log.Printf("alert hub deleted hosts: %v", err)
		return
	}
	for _, event := range events {
		if event.HostID == "" || known[event.HostID] {
			continue
		}
		hub.Fire(ctx, alerthub.Signal{Source: event.Source, Key: event.Key, Level: event.Level, HostID: event.HostID, Resolved: true, NoAI: true})
		closed++
	}
	if closed > 0 {
		log.Printf("alert hub: closed %d alerts of deleted hosts", closed)
	}
}

// knownHosts lists the IDs of every host, deleted ones excluded.
func knownHosts(resolver *hosts.AccessResolver) func() (map[string]bool, error) {
	if resolver == nil {
		return nil
	}
	return func() (map[string]bool, error) {
		items, err := resolver.AccessibleHosts(alertHubUser)
		if err != nil {
			return nil, err
		}
		ids := make(map[string]bool, len(items))
		for _, host := range items {
			ids[host.ID] = true
		}
		return ids, nil
	}
}

func k8sAlertKey(key string) bool {
	if len(key) != 24 {
		return false
	}
	_, err := hex.DecodeString(key)
	return err == nil
}

// offlineHosts reads the firing "Agent offline" alerts, cached for 30
// seconds so a burst of alerts does not query the database for each one.
func offlineHosts(service *alerts.Service) func(string) bool {
	var mu sync.Mutex
	var down map[string]bool
	var at time.Time
	return func(hostID string) bool {
		mu.Lock()
		defer mu.Unlock()
		if down == nil || time.Since(at) > 30*time.Second {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			items, _, err := service.List(ctx, alertHubUser, alerts.Filter{State: string(alerts.Firing), Limit: 500})
			cancel()
			if err != nil {
				return false
			}
			down, at = map[string]bool{}, time.Now()
			for _, item := range items {
				if item.Metric == "agent_offline" {
					down[item.HostID] = true
				}
			}
		}
		return down[hostID]
	}
}

func monitorAlertKey(item alerts.Instance) string {
	return item.RuleID + ":" + item.HostID + ":" + item.MountPoint
}

func stamped(text string) string {
	return text + "\n时间 Time: " + time.Now().Format("2006-01-02 15:04:05")
}

// startCronWatcher raises an alert for each failed run of a panel-created
// cron task that keeps a run log, on every enabled Linux host.
func startCronWatcher(services Services, hub *alerthub.Hub) {
	if services.CronLogs == nil || services.Hosts == nil || hub == nil || services.Database == nil {
		return
	}
	watcher := &cronlog.Watcher{
		Service: services.CronLogs,
		Hosts: func(context.Context) []string {
			items, err := services.Hosts.AccessibleHosts(alertHubUser)
			if err != nil {
				return nil
			}
			ids := []string{}
			for _, host := range items {
				if !host.Enabled || strings.Contains(strings.ToLower(host.OS), "windows") {
					continue
				}
				if hub.HostDown != nil && hub.HostDown(host.ID) {
					continue
				}
				ids = append(ids, host.ID)
			}
			return ids
		},
		Fire: func(ctx context.Context, hostID, key, title, text string, resolved bool) {
			hub.Fire(ctx, alerthub.Signal{Source: "cron", Key: key, Level: "warning", Title: title, Text: stamped(text), HostID: hostID, Resolved: resolved})
		},
	}
	watcher.Start(context.Background())
}

// startInsight forecasts disk exhaustion and spots CPU, memory and load far
// above each host's normal, from the stored monitoring history.
func startInsight(services Services, hub *alerthub.Hub) *insight.Analyzer {
	service, ok := services.Monitor.(*monitoring.Service)
	if !ok || service == nil || service.HistoryDB == nil || services.Hosts == nil || hub == nil {
		return nil
	}
	analyzer := &insight.Analyzer{
		History: service.HistoryDB.History,
		Hosts: func(context.Context) []insight.Host {
			items, err := services.Hosts.AccessibleHosts(alertHubUser)
			if err != nil {
				return nil
			}
			out := []insight.Host{}
			for _, host := range items {
				if host.Enabled && (hub.HostDown == nil || !hub.HostDown(host.ID)) {
					out = append(out, insight.Host{ID: host.ID, Name: host.Name, Cores: float64(service.Cores(host.ID))})
				}
			}
			return out
		},
		Fire: func(ctx context.Context, signal insight.Signal) {
			hub.Fire(ctx, alerthub.Signal{Source: "insight", Key: signal.Key, Level: signal.Level, Title: signal.Title, Text: stamped(signal.Text), HostID: signal.HostID, Resolved: signal.Resolved})
		},
		OpenKeys: func(ctx context.Context) []string {
			events, _, err := hub.List(ctx, alerthub.Filter{Source: "insight", State: alerthub.Firing, Limit: 500})
			if err != nil {
				return nil
			}
			keys := make([]string, 0, len(events))
			for _, event := range events {
				keys = append(keys, event.Key)
			}
			return keys
		},
	}
	analyzer.Start(context.Background())
	return analyzer
}

// hostExec is the shared command channel, or nil when it is not wired.
func (s *Server) hostExec() func(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (hostexec.Result, error) {
	if s.services.HostExec == nil {
		return nil
	}
	return s.services.HostExec.Run
}

// termRecSettingKey turns terminal recording off ("off"); it is on otherwise.
const termRecSettingKey = "terminal.recording"

// desktopRecSettingKey turns remote desktop recording on ("on"); it is off otherwise.
const desktopRecSettingKey = "desktop.recording"

// newBatchExec runs one command on several hosts as a task; each host's
// run is audited.
func newBatchExec(services Services) *batchexec.Service {
	return &batchexec.Service{Exec: services.HostExec.Run, ExecRoot: services.HostExec.RunRoot, Hosts: services.Hosts, Tasks: services.TaskCenter, Record: func(user hosts.User, hostID, command string, root bool, result hostexec.Result, err error) {
		outcome := "success"
		if err != nil || result.ExitCode != 0 {
			outcome = "failed"
		}
		action := "terminal.batch_exec"
		if root {
			action = "terminal.batch_exec_root"
		}
		audit.RecordBestEffort(context.Background(), services.Audit, audit.Event{UserID: user.ID, Role: user.Role, Action: action, HostID: hostID, Target: command, Outcome: outcome, Message: hostexec.Describe(result)})
	}}
}

// metricP95 reads a rule metric's 95th percentile on a host over the last
// seven days at five-minute steps, for the noisiest-rules check.
func metricP95(manager *monitoring.PrometheusManager) v8api.P95 {
	if manager == nil || manager.Client == nil {
		return nil
	}
	names := map[string]monitoring.MetricName{"cpu_percent": monitoring.MetricCPU, "memory_percent": monitoring.MetricMemory, "load_1": monitoring.MetricLoad}
	return func(ctx context.Context, metric, hostID string) (float64, bool) {
		name, ok := names[metric]
		if !ok {
			return 0, false
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		series, err := manager.Client.QueryWindow(ctx, name, hostID, monitoring.HistoryRange{Name: "7d", Duration: 7 * 24 * time.Hour, Bucket: 5 * time.Minute})
		if err != nil || len(series.Points) < 100 {
			return 0, false
		}
		values := make([]float64, 0, len(series.Points))
		for _, point := range series.Points {
			values = append(values, point.Value)
		}
		return alerts.Percentile(values, 0.95)
	}
}
