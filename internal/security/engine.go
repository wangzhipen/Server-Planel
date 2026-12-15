package security

import (
	"context"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"github.com/dapenginfo/server-panel-v4/internal/hostlimit"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrNoRunner        = errors.New("host command execution is unavailable")
	ErrBusy            = errors.New("a scan of this kind is already running on the host")
	ErrToolAbsent      = errors.New("the tool is not installed on this host; install it from the software market first")
	ErrProtected       = errors.New("this address is whitelisted and will not be banned")
	ErrHostUnavailable = errors.New("host connection temporarily unavailable")
	ErrCheckTimeout    = errors.New("host check timed out")
	ErrCheckFailed     = errors.New("host check failed")
)

// Settings control automatic protection.
type Settings struct {
	AutoScan    bool             `json:"autoScan"`    // daily Lynis and ClamAV runs
	ScanHour    int              `json:"scanHour"`    // local hour for daily runs
	ClamAVScope string           `json:"clamavScope"` // quick | full
	WatchBans   bool             `json:"watchBans"`   // poll fail2ban every 5 minutes
	Fail2ban    Fail2banSettings `json:"fail2ban"`
	// WebAutoBlock bans the sources of serious web attacks (command
	// execution, webshell access, mass injection) on hosts with the guard,
	// for WebBlockHours (0 = until removed).
	WebAutoBlock  bool `json:"webAutoBlock"`
	WebBlockHours int  `json:"webBlockHours"`
	// WeeklyReport sends last week's summary to the notification channels on
	// Monday at 09:00.
	WeeklyReport bool `json:"weeklyReport"`
}

func DefaultSettings() Settings {
	return Settings{AutoScan: true, ScanHour: 3, ClamAVScope: "quick", WatchBans: true, Fail2ban: Fail2banSettings{}.normalized(), WebBlockHours: 24, WeeklyReport: true}
}

func (s Settings) normalized() Settings {
	if s.ScanHour < 0 || s.ScanHour > 23 {
		s.ScanHour = 3
	}
	if s.ClamAVScope != "full" {
		s.ClamAVScope = "quick"
	}
	s.Fail2ban = s.Fail2ban.normalized()
	if s.WebBlockHours < 0 || s.WebBlockHours > 24*365 {
		s.WebBlockHours = 24
	}
	return s
}

const settingsKey = "settings"

func (s *Service) Settings(ctx context.Context) Settings {
	settings := DefaultSettings()
	if err := s.Store.Setting(ctx, settingsKey, &settings); err != nil && !errors.Is(err, ErrNotFound) {
		log.Printf("security: load settings: %v", err)
	}
	return settings.normalized()
}

func (s *Service) SaveSettings(ctx context.Context, settings Settings) (Settings, error) {
	settings = settings.normalized()
	return settings, s.Store.SaveSetting(ctx, settingsKey, settings)
}

// Engine state lives on the Service so one value is wired everywhere.
type engineState struct {
	mu       sync.Mutex
	tools    map[string]ToolStatus
	lastBans time.Time
	// host guard
	lastGuard    time.Time
	lastLogins   time.Time
	lastWebBlock time.Time
	lastDaily    map[string]string // host -> date of last automatic run
	lastRetry    time.Time         // last re-check of hosts whose status check failed
	polling      map[string]bool   // jobs whose result is being collected
	prechecks    map[string]*precheckFlight
}

func (s *Service) state() *engineState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.engine == nil {
		s.engine = &engineState{tools: map[string]ToolStatus{}, lastDaily: map[string]string{}}
	}
	return s.engine
}

func (s *Service) run(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error) {
	if s.Runner == nil {
		return "", -1, ErrNoRunner
	}
	return s.Runner(ctx, hostID, script, timeout)
}

// ToolStatus checks which tools a host has (cached for a minute unless fresh).
func (s *Service) ToolStatus(ctx context.Context, hostID string, fresh bool) (ToolStatus, error) {
	state := s.state()
	state.mu.Lock()
	cached, ok := state.tools[hostID]
	state.mu.Unlock()
	if ok && !fresh && cached.Error == "" {
		if at, err := time.Parse(time.RFC3339, cached.CheckedAt); err == nil && s.now().Sub(at) < time.Minute {
			return cached, nil
		}
	}
	output, _, err := s.run(cmdledger.WithRoutine(ctx, true), hostID, asRoot(toolStatusScript), 40*time.Second)
	status := parseToolStatus(output)
	status.CheckedAt = s.now().Format(time.RFC3339)
	if err != nil {
		status.Error = err.Error()
	}
	state.mu.Lock()
	state.tools[hostID] = status
	state.mu.Unlock()
	return status, err
}

// StartScan launches a Lynis audit or a ClamAV scan in the background.
func (s *Service) StartScan(ctx context.Context, hostID, tool, scope, by string) (Job, error) {
	var body string
	switch tool {
	case "lynis":
		body, scope = lynisJobBody, ""
	case "clamav":
		if scope != "full" {
			scope = "quick"
		}
		body = clamavJobBody(scope == "full")
	case "vuln":
		body, scope = vulnJobBody, ""
	case "patch":
		body, scope = patchJobBody, ""
	case "webshell":
		body, scope = webshellJobBody(), ""
	case "rkhunter":
		body, scope = rkhunterJobBody, ""
	case "container":
		body, scope = containerJobBody, ""
	default:
		return Job{}, ErrInvalid
	}
	running, err := s.Store.Jobs(ctx, hostID, true, 20)
	if err != nil {
		return Job{}, err
	}
	for _, job := range running {
		if job.Tool == tool {
			return Job{}, ErrBusy
		}
	}
	if tool == "lynis" || tool == "clamav" || tool == "rkhunter" {
		status, err := s.ToolStatus(ctx, hostID, true)
		if err != nil {
			return Job{}, err
		}
		if (tool == "lynis" && !status.Lynis) || (tool == "clamav" && !status.ClamAV) || (tool == "rkhunter" && !status.Rkhunter) {
			return Job{}, ErrToolAbsent
		}
	}
	job := Job{ID: "sec-" + newID(), HostID: hostID, Tool: tool, Scope: scope, Status: "running", StartedBy: by, StartedAt: s.now()}
	if err := s.startJob(ctx, hostID, job.ID, body); err != nil {
		return Job{}, err
	}
	return job, s.Store.InsertJob(ctx, job)
}

const jobMaxRuntime = 4 * time.Hour

// PollJobs collects finished scans and turns their results into events.
func (s *Service) PollJobs(ctx context.Context) {
	// All of them: with a short list, offline hosts' jobs would crowd out the rest.
	jobs, err := s.Store.Jobs(ctx, "", true, 100000)
	if err != nil {
		log.Printf("security: list running jobs: %v", err)
		return
	}
	for _, job := range jobs {
		s.pollJob(ctx, job)
	}
}

func (s *Service) pollJob(ctx context.Context, job Job) {
	// The background loop and a waiting batch may poll the same job; only
	// one of them collects its result.
	state := s.state()
	state.mu.Lock()
	if state.polling == nil {
		state.polling = map[string]bool{}
	}
	if state.polling[job.ID] {
		state.mu.Unlock()
		return
	}
	state.polling[job.ID] = true
	state.mu.Unlock()
	defer func() {
		state.mu.Lock()
		delete(state.polling, job.ID)
		state.mu.Unlock()
	}()
	if current, err := s.Store.Job(ctx, job.ID); err == nil && current.Status != "running" {
		return
	}
	now := s.now()
	if job.Tool == agentUpgradeTool {
		s.pollAgentUpgrade(ctx, job, now)
		return
	}
	script, err := pollJobScript(job.ID)
	if err != nil {
		_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, err.Error(), now)
		return
	}
	output, err := "", errHostOffline
	if !s.agentOffline(ctx, job.HostID) {
		output, _, err = s.run(cmdledger.WithRoutine(ctx, true), job.HostID, script, 60*time.Second)
	}
	if err != nil {
		if now.Sub(job.StartedAt) > jobMaxRuntime {
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "the host could not be reached to collect the result", now)
		}
		return
	}
	result := parsePoll(output)
	switch {
	case result.Unknown:
		// An install whose record vanished is judged by what the host has now.
		if tool, ok := strings.CutPrefix(job.Tool, "install-"); ok {
			if status, err := s.ToolStatus(ctx, job.HostID, true); err == nil {
				present := map[string]bool{"lynis": status.Lynis, "clamav": status.ClamAV, "fail2ban": status.Fail2ban, "rkhunter": status.Rkhunter}[tool]
				if present == (job.Scope != "uninstall") {
					_ = s.Store.FinishJob(ctx, job.ID, "done", nil, "", now)
					return
				}
			}
		}
		message := "the scan was lost on the host (restarted or cleaned up)"
		if result.Output != "" {
			message += "; work directory: " + clip(strings.ReplaceAll(result.Output, "\n", " | "), 500)
		}
		log.Printf("security: job %s (%s) on %s lost: %s", job.ID, job.Tool, job.HostID, clip(result.Output, 800))
		_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, message, now)
		return
	case !result.Done:
		if now.Sub(job.StartedAt) > jobMaxRuntime {
			// Stop it on the host too, or tomorrow's scan runs next to it.
			if cancel, cancelErr := cancelJobScript(job.ID); cancelErr == nil {
				_, _, _ = s.run(ctx, job.HostID, cancel, 30*time.Second)
			}
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "the scan took longer than 4 hours and was stopped", now)
		}
		return
	}
	if result.ExitCode == 130 {
		_ = s.Store.FinishJob(ctx, job.ID, "cancelled", nil, "cancelled", now)
		return
	}
	if message := hostlimit.Message(result.Output); message != "" {
		_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, message, now)
		return
	}
	if strings.HasPrefix(job.Tool, "install-") {
		s.finishInstall(ctx, job, result)
		return
	}
	if strings.Contains(result.Output, "__MISSING__") {
		_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, ErrToolAbsent.Error(), now)
		return
	}
	switch job.Tool {
	case "lynis":
		report, ok := parseLynisReport(result.Output)
		if !ok {
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "Lynis produced no report: "+clip(result.Output, 300), now)
			return
		}
		_ = s.Store.SaveReport(ctx, job.HostID, "lynis", report, now)
		s.recordAll(ctx, lynisEvents(job.HostID, report), "lynis|"+job.HostID+"|")
		_ = s.Store.FinishJob(ctx, job.ID, "done", map[string]int{"hardeningIndex": report.HardeningIndex, "warnings": len(report.Warnings), "suggestions": len(report.Suggestions)}, "", now)
	case "clamav":
		scan, ok := parseClamAV(result.Output, job.Scope)
		if !ok {
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "ClamAV produced no result: "+clip(result.Output, 300), now)
			return
		}
		_ = s.Store.SaveReport(ctx, job.HostID, "clamav", scan, now)
		s.recordAll(ctx, clamavEvents(job.HostID, scan), "")
		s.resolveGoneDetections(ctx, job.HostID)
		status, message := "done", ""
		if scan.Error != "" {
			status, message = "failed", "ClamAV: "+scan.Error
		}
		_ = s.Store.FinishJob(ctx, job.ID, status, map[string]int{"detections": len(scan.Detections)}, message, now)
	case "vuln":
		report, ok := parseVulnReport(result.Output)
		if !ok {
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "the check produced no result: "+clip(result.Output, 300), now)
			return
		}
		_ = s.Store.SaveReport(ctx, job.HostID, "vuln", report, now)
		prefix := "vuln|" + job.HostID + "|"
		if report.Incomplete {
			prefix = "" // a failed check must not close open findings
		}
		s.recordAll(ctx, vulnEvents(job.HostID, report), prefix)
		_ = s.Store.FinishJob(ctx, job.ID, "done", vulnSummary(report), "", now)
	case "webshell":
		report, ok := parseWebshell(result.Output)
		if !ok {
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "the scan produced no result: "+clip(result.Output, 300), now)
			return
		}
		if err := s.Store.SaveReport(ctx, job.HostID, "webshell", report, now); err != nil {
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "保存扫描报告失败", now)
			return
		}
		prefix := "webshell|" + job.HostID + "|"
		status, message := "done", ""
		if report.Incomplete {
			prefix = ""
			status, message = "failed", "扫描未完整覆盖，请查看报告中的范围与跳过原因"
		}
		s.recordAll(ctx, webshellEvents(job.HostID, report), prefix)
		_ = s.Store.FinishJob(ctx, job.ID, status, map[string]int{"roots": len(report.Roots), "files": report.Files, "findings": len(report.Findings)}, message, now)
	case "rkhunter":
		report, ok := parseRkhunter(result.Output)
		if !ok {
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "Rootkit Hunter produced no result: "+clip(result.Output, 300), now)
			return
		}
		_ = s.Store.SaveReport(ctx, job.HostID, "rkhunter", report, now)
		s.recordAll(ctx, rkhunterEvents(job.HostID, report), "rkhunter|"+job.HostID+"|")
		_ = s.Store.FinishJob(ctx, job.ID, "done", map[string]int{"warnings": len(report.Warnings), "ignored": report.Ignored}, "", now)
	case "container":
		report, ok := parseContainers(result.Output)
		if !ok {
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "the check produced no result: "+clip(result.Output, 300), now)
			return
		}
		if err := s.Store.SaveReport(ctx, job.HostID, "container", report, now); err != nil {
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "保存容器检查报告失败", now)
			return
		}
		if err := s.recordContainerResults(ctx, job.HostID, report); err != nil {
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "保存容器风险事件失败", now)
			return
		}
		status, message := "done", ""
		if report.Incomplete {
			status, message = "failed", "镜像漏洞扫描未完整完成，请查看报告"
		}
		_ = s.Store.FinishJob(ctx, job.ID, status, containerSummary(report), message, now)
	case "patch":
		if result.ExitCode != 0 {
			_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, "安装安全更新失败（退出码 "+strconv.Itoa(result.ExitCode)+"）："+clip(lastLines(result.Output, 6), 600), now)
			return
		}
		_ = s.Store.FinishJob(ctx, job.ID, "done", nil, clip(lastLines(result.Output, 4), 600), now)
	}
}

func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// recordAll records events; with a prefix it also resolves earlier open
// events under that prefix which this run no longer reports.
func (s *Service) recordAll(ctx context.Context, events []Event, prefix string) {
	still := map[string]bool{}
	for _, event := range events {
		still[event.Fingerprint] = true
		if _, _, err := s.Record(ctx, event); err != nil {
			log.Printf("security: record %s: %v", event.Rule, err)
		}
	}
	if prefix != "" {
		if _, err := s.Store.ResolveMissing(ctx, prefix, still, s.now()); err != nil {
			log.Printf("security: resolve %s: %v", prefix, err)
		}
	}
}

func (s *Service) Jobs(ctx context.Context, hostID string, limit int) ([]Job, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	return s.Store.Jobs(ctx, hostID, false, limit)
}

func (s *Service) Job(ctx context.Context, id string) (Job, error) { return s.Store.Job(ctx, id) }

func (s *Service) Report(ctx context.Context, hostID, tool string) (any, time.Time, error) {
	siteTool := (strings.HasPrefix(tool, "speed:") || strings.HasPrefix(tool, "optimize:")) && siteSlugPattern.MatchString(tool[strings.Index(tool, ":")+1:])
	if !siteTool && tool != "lynis" && tool != "clamav" && tool != "fail2ban" && tool != "ssh" && tool != "firewall" && tool != "vuln" && tool != "integrity" && tool != "hardening" && tool != "scan" && tool != "weblog" && tool != "webshell" && tool != "rkhunter" && tool != "container" && tool != "windows" {
		return nil, time.Time{}, ErrInvalid
	}
	return s.Store.Report(ctx, hostID, tool)
}

// RefreshBans reads fail2ban's jails and records the currently banned IPs.
func (s *Service) RefreshBans(ctx context.Context, hostID string) (Fail2banStatus, error) {
	output, _, err := s.run(cmdledger.WithRoutine(ctx, true), hostID, asRoot(fail2banStatusScript), 60*time.Second)
	if err != nil {
		return Fail2banStatus{}, err
	}
	status := parseFail2banStatus(output)
	if !status.Installed {
		return status, nil
	}
	_ = s.Store.SaveReport(ctx, hostID, "fail2ban", status, s.now())
	if status.Running {
		s.recordAll(ctx, fail2banEvents(hostID, status), "fail2ban|"+hostID+"|")
	}
	return status, nil
}

// whitelistIPs returns the IP entries covering a host.
func (s *Service) whitelistIPs(ctx context.Context, hostID string) []string {
	ips := []string{}
	for _, entry := range s.loadWhitelist(ctx) {
		if entry.Kind == WhitelistIP && (entry.HostID == "" || entry.HostID == hostID) {
			ips = append(ips, entry.Value)
		}
	}
	return ips
}

// lastWord is the last word a script printed, its answer.
func lastWord(output string) string {
	fields := strings.Fields(output)
	if len(fields) == 0 {
		return ""
	}
	return fields[len(fields)-1]
}

// SetupFail2ban installs the panel's sshd jail with the whitelist as ignoreip.
func (s *Service) SetupFail2ban(ctx context.Context, hostID string) error {
	ignore := s.whitelistIPs(ctx, hostID)
	if operator := operatorAddress(ctx); net.ParseIP(operator) != nil {
		ignore = append(ignore, operator)
	}
	// Where sshd's log comes from is settled first: on a host without log
	// files this may add a package or a small service, and it keeps the jail
	// script within one terminal line.
	logs, _, err := s.run(cmdledger.WithRoutine(ctx, true), hostID, asRoot(fail2banLogScript), 120*time.Second)
	if err != nil {
		return err
	}
	script, err := fail2banSetupScript(s.Settings(ctx).Fail2ban, ignore, lastWord(logs))
	if err != nil {
		return err
	}
	output, _, err := s.run(ctx, hostID, script, 90*time.Second)
	if err != nil {
		return err
	}
	if strings.Contains(output, "__MISSING__") {
		return ErrToolAbsent
	}
	if !strings.Contains(output, "__OK__") {
		detail := output
		if at := strings.Index(output, "__FAILED__"); at >= 0 {
			detail = output[at+len("__FAILED__"):]
		}
		return fmt.Errorf("fail2ban could not start the SSH jail, so the previous settings were put back: %s", clip(strings.TrimSpace(detail), 700))
	}
	_, _ = s.ToolStatus(ctx, hostID, true)
	_, _ = s.RefreshBans(ctx, hostID)
	return nil
}

// SetBan bans or unbans an address through fail2ban. A whitelisted address
// is never banned.
func (s *Service) SetBan(ctx context.Context, hostID, jail, ip string, ban bool) error {
	if ban && s.addressProtected(ctx, hostID, ip) {
		return ErrProtected
	}
	if jail == "" {
		jail = "sshd"
	}
	script, err := fail2banBanScript(jail, ip, ban)
	if err != nil {
		return err
	}
	output, _, err := s.run(ctx, hostID, script, 60*time.Second)
	if err != nil {
		return err
	}
	if !strings.Contains(output, "__OK__") {
		return fmt.Errorf("fail2ban did not accept the request: %s", clip(output, 200))
	}
	_, _ = s.RefreshBans(ctx, hostID)
	return nil
}

// FileAction quarantines, restores or permanently deletes the file behind a
// ClamAV detection event.
func (s *Service) FileAction(ctx context.Context, eventID, action, by string) (Event, error) {
	event, err := s.Store.Get(ctx, eventID)
	if err != nil {
		return Event{}, err
	}
	if action == "kill" {
		return s.killEventProcess(ctx, event, by)
	}
	if (event.Rule != "clamav.detection" && event.Rule != "webshell.file") || event.HostID == "" || event.Evidence["path"] == "" {
		return Event{}, ErrInvalid
	}
	var script, note string
	switch action {
	case "quarantine":
		script, err = quarantineScript(event.ID, event.Evidence["path"])
		note = "已隔离 / quarantined"
	case "restore":
		script, err = restoreScript(event.ID)
		note = "已从隔离区恢复 / restored"
	case "purge":
		script, err = purgeQuarantineScript(event.ID)
		note = "隔离文件已永久删除 / deleted"
	default:
		return Event{}, ErrInvalid
	}
	if err != nil {
		return Event{}, err
	}
	output, _, err := s.run(ctx, event.HostID, script, 60*time.Second)
	if err != nil {
		return Event{}, err
	}
	switch {
	case strings.Contains(output, "__GONE__"):
		return Event{}, fmt.Errorf("%w: the file is no longer there", ErrNotFound)
	case strings.Contains(output, "__EXISTS__"):
		return Event{}, fmt.Errorf("%w: a file already exists at the original path", ErrInvalid)
	case !strings.Contains(output, "__OK__"):
		return Event{}, fmt.Errorf("the host did not complete the action: %s", clip(output, 200))
	}
	evidence := map[string]string{}
	for key, value := range event.Evidence {
		evidence[key] = value
	}
	evidence["quarantine"] = action
	event.Evidence = evidence
	if err := s.Store.Touch(ctx, event); err != nil {
		return Event{}, err
	}
	status := Resolved
	if action == "restore" {
		status = Open
	}
	return s.SetStatus(ctx, event.ID, status, by, note, 0)
}

// killEventProcess ends the process a suspicious-process event points at
// (miner, program in a temporary directory, reverse shell) and resolves it.
func (s *Service) killEventProcess(ctx context.Context, event Event, by string) (Event, error) {
	switch event.Rule {
	case "int.miner", "int.tmpexe", "int.revshell":
	default:
		return Event{}, ErrInvalid
	}
	if event.HostID == "" || event.Evidence["pid"] == "" || event.Evidence["killed"] != "" {
		return Event{}, ErrInvalid
	}
	script, err := killScript(event.Evidence["pid"], event.Evidence["path"])
	if err != nil {
		return Event{}, err
	}
	output, _, err := s.run(ctx, event.HostID, script, 30*time.Second)
	if err != nil {
		return Event{}, err
	}
	switch {
	case strings.Contains(output, "__GONE__"):
		return Event{}, fmt.Errorf("%w: the process has already exited", ErrNotFound)
	case strings.Contains(output, "__MISMATCH__"):
		return Event{}, fmt.Errorf("%w: the PID now belongs to another program; run the integrity check again", ErrInvalid)
	case !strings.Contains(output, "__OK__"):
		return Event{}, fmt.Errorf("the host did not end the process: %s", clip(output, 200))
	}
	evidence := map[string]string{}
	for key, value := range event.Evidence {
		evidence[key] = value
	}
	evidence["killed"] = s.now().Format(time.RFC3339)
	event.Evidence = evidence
	if err := s.Store.Touch(ctx, event); err != nil {
		return Event{}, err
	}
	return s.SetStatus(ctx, event.ID, Resolved, by, "已结束进程 PID "+event.Evidence["pid"]+"；请继续排查它的启动方式 / process ended", 0)
}

// Start runs the background loop: collect finished scans, watch fail2ban
// bans every five minutes and run the daily scans.
func (s *Service) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			s.tick(ctx)
		}
	}()
	// Agent upgrades take seconds on the host; following them every five
	// seconds shows "done" right away instead of up to half a minute later.
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if s.Runner == nil {
				continue
			}
			jobs, err := s.Store.Jobs(ctx, "", true, 50)
			if err != nil {
				continue
			}
			for _, job := range jobs {
				if job.Tool == agentUpgradeTool {
					s.pollJob(ctx, job)
				}
			}
		}
	}()
}

// retryUnreachable re-checks, once a minute, hosts whose last status check
// failed (an agent still reconnecting after a restart, a network blip), so
// "unreachable" clears by itself instead of waiting for the next scheduled
// check or a visit to the host page.
func (s *Service) retryUnreachable(ctx context.Context) {
	state := s.state()
	now := s.now()
	state.mu.Lock()
	if now.Sub(state.lastRetry) < time.Minute {
		state.mu.Unlock()
		return
	}
	state.lastRetry = now
	failed := []string{}
	for hostID, tools := range state.tools {
		if tools.Error != "" {
			failed = append(failed, hostID)
		}
	}
	state.mu.Unlock()
	if len(failed) == 0 || !retryPolling.TryLock() {
		return
	}
	// In the background: a host that stays down must not hold up the loop.
	go func() {
		defer retryPolling.Unlock()
		for _, hostID := range failed {
			if s.agentOffline(ctx, hostID) {
				continue
			}
			checkCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			_, _ = s.ToolStatus(checkCtx, hostID, true)
			cancel()
		}
	}()
}

var retryPolling sync.Mutex

func (s *Service) tick(ctx context.Context) {
	if s.Runner == nil || s.Hosts == nil {
		return
	}
	s.PollJobs(ctx)
	s.pollAllTamper(ctx)
	settings := s.Settings(ctx)
	s.pollAllGuard(ctx, settings)
	s.retryUnreachable(ctx)
	state := s.state()
	now := s.now()
	state.mu.Lock()
	watch := settings.WatchBans && now.Sub(state.lastBans) >= 5*time.Minute
	if watch {
		state.lastBans = now
	}
	state.mu.Unlock()
	local := now.Local()
	s.sendWeeklyReport(ctx, settings, local)
	daily := settings.AutoScan && local.Hour() == settings.ScanHour
	if !watch && !daily {
		return
	}
	for _, host := range s.Hosts(ctx) {
		if !host.Enabled || s.agentOffline(ctx, host.ID) || strings.Contains(strings.ToLower(host.OS), "windows") {
			continue
		}
		tools, err := s.ToolStatus(ctx, host.ID, false)
		if err != nil {
			continue
		}
		if watch && tools.Fail2ban && tools.Fail2banActive {
			if _, err := s.RefreshBans(ctx, host.ID); err != nil {
				log.Printf("security: fail2ban status on %s: %v", host.ID, err)
			}
		}
		if daily {
			today := local.Format("2006-01-02")
			state.mu.Lock()
			done := state.lastDaily[host.ID] == today
			state.lastDaily[host.ID] = today
			state.mu.Unlock()
			if done || s.ranRecently(ctx, host.ID) {
				continue
			}
			if tools.Lynis {
				if _, err := s.StartScan(ctx, host.ID, "lynis", "", "auto"); err != nil && !errors.Is(err, ErrBusy) {
					log.Printf("security: daily Lynis on %s: %v", host.ID, err)
				}
			}
			if tools.ClamAV {
				if _, err := s.StartScan(ctx, host.ID, "clamav", settings.ClamAVScope, "auto"); err != nil && !errors.Is(err, ErrBusy) {
					log.Printf("security: daily ClamAV on %s: %v", host.ID, err)
				}
			}
			if _, err := s.StartScan(ctx, host.ID, "vuln", "", "auto"); err != nil && !errors.Is(err, ErrBusy) {
				log.Printf("security: daily vulnerability check on %s: %v", host.ID, err)
			}
			for _, extra := range []string{"webshell", "container"} {
				if _, err := s.StartScan(ctx, host.ID, extra, "", "auto"); err != nil && !errors.Is(err, ErrBusy) {
					log.Printf("security: daily %s check on %s: %v", extra, host.ID, err)
				}
			}
			if tools.Rkhunter {
				if _, err := s.StartScan(ctx, host.ID, "rkhunter", "", "auto"); err != nil && !errors.Is(err, ErrBusy) {
					log.Printf("security: daily rkhunter on %s: %v", host.ID, err)
				}
			}
			// The quick read-only checks run in the background, one host at a time.
			go func(hostID string) {
				checkCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
				defer cancel()
				if _, err := s.CollectSSH(checkCtx, hostID); err != nil {
					log.Printf("security: daily SSH check on %s: %v", hostID, err)
				}
				if _, err := s.CollectFirewall(checkCtx, hostID); err != nil {
					log.Printf("security: daily firewall check on %s: %v", hostID, err)
				}
				if _, err := s.CollectIntegrity(checkCtx, hostID); err != nil {
					log.Printf("security: daily integrity check on %s: %v", hostID, err)
				}
				if _, err := s.CheckHardening(checkCtx, hostID); err != nil {
					log.Printf("security: daily hardening check on %s: %v", hostID, err)
				}
				if _, err := s.ScanWebLogs(checkCtx, hostID); err != nil {
					log.Printf("security: daily web log check on %s: %v", hostID, err)
				}
			}(host.ID)
		}
	}
}

// ranRecently keeps a panel restart inside the scan hour from running the
// daily scans twice.
func (s *Service) ranRecently(ctx context.Context, hostID string) bool {
	jobs, err := s.Store.Jobs(ctx, hostID, false, 5)
	if err != nil {
		return false
	}
	for _, job := range jobs {
		if job.StartedBy == "auto" && s.now().Sub(job.StartedAt) < 20*time.Hour {
			return true
		}
	}
	return false
}
