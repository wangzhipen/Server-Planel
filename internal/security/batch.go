package security

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

// Every Security Center operation — on one host or many — runs as a batch:
// one Task Center task (source "security") with a stage per host, logs, and
// progress. Hosts run at most batchConcurrency at a time; one host failing
// never stops the others. Cancel stops running host jobs; retry re-runs only
// the hosts that did not succeed.

const batchConcurrency = 3

var ErrCancelled = errors.New("cancelled")

// Batch is the stored definition of a batch, kept for retry.
type Batch struct {
	ID      string   `json:"id"`
	TaskID  string   `json:"taskId"`
	Action  string   `json:"action"`
	Param   string   `json:"param,omitempty"`
	HostIDs []string `json:"hostIds"`
	UserID  string   `json:"userId"`
	By      string   `json:"by"`
}

// BatchActions lists every action a batch can run, with its label.
var BatchActions = map[string]string{
	"tools":              "检测组件状态",
	"lynis":              "安全基线检查（Lynis）",
	"clamav-quick":       "病毒快速扫描（ClamAV）",
	"clamav-full":        "病毒全盘扫描（ClamAV）",
	"install-lynis":      "安装 Lynis",
	"install-clamav":     "安装 ClamAV",
	"install-fail2ban":   "安装 fail2ban",
	"install-rkhunter":   "安装 Rootkit Hunter",
	"fail2ban-setup":     "应用防爆破策略（fail2ban）",
	"fail2ban-refresh":   "读取封禁状态（fail2ban）",
	"precheck":           "安装前预检",
	"ssh":                "SSH 与登录安全检查",
	"policy-ssh":         "下发 SSH 策略",
	"firewall":           "防火墙与端口暴露检查",
	"policy-firewall":    "下发防火墙策略",
	"fw-rollback":        "恢复防火墙到上次变更前",
	"vuln":               "漏洞与安全更新检查",
	"patch":              "安装安全更新（完成后复测）",
	"integrity":          "文件完整性与进程检查",
	"integrity-accept":   "确认当前状态为完整性基线",
	"fullscan":           "服务器安全扫描（全部检查）",
	"hardening":          "系统加固检查",
	"policy-hardening":   "下发系统加固",
	"hardening-rollback": "回滚系统加固",
	"weblog":             "网站访问日志入侵检测",
	"webshell":           "网站目录 Webshell 扫描",
	"rkhunter":           "Rootkit 检查（Rootkit Hunter）",
	"container":          "容器安全检查",
	"agent-upgrade":      "升级 Agent 到面板版本",
	"windows":            "Windows 安全检查",
	"windows-fix":        "Windows 一键修复（完成后复查）",
}

func init() {
	names := map[string]string{"lynis": "Lynis", "clamav": "ClamAV", "fail2ban": "fail2ban", "rkhunter": "Rootkit Hunter"}
	for tool, name := range names {
		BatchActions["upgrade-"+tool] = "升级 " + name
		BatchActions["repair-"+tool] = "修复（重装）" + name
		BatchActions["uninstall-"+tool] = "卸载 " + name
	}
	for _, action := range []string{"start", "stop", "restart"} {
		BatchActions[action+"-fail2ban"] = map[string]string{"start": "启动", "stop": "停止", "restart": "重启"}[action] + " fail2ban 服务"
	}
}

func ensureBatchSchema(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS security_batches (id TEXT PRIMARY KEY, task_id TEXT NOT NULL, data TEXT NOT NULL, created_at TEXT NOT NULL)`)
	return err
}

func (s *Store) SaveBatch(ctx context.Context, batch Batch, at time.Time) error {
	data, _ := json.Marshal(batch)
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM security_batches WHERE id=?`, batch.ID); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO security_batches (id,task_id,data,created_at) VALUES (?,?,?,?)`, batch.ID, batch.TaskID, string(data), formatTime(at))
	return err
}

func (s *Store) BatchByTask(ctx context.Context, taskID string) (Batch, error) {
	var data string
	err := s.DB.QueryRowContext(ctx, `SELECT data FROM security_batches WHERE task_id=?`, taskID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return Batch{}, ErrNotFound
	}
	if err != nil {
		return Batch{}, err
	}
	var batch Batch
	return batch, json.Unmarshal([]byte(data), &batch)
}

type batchRuntime struct {
	mu      sync.Mutex
	cancels map[string]context.CancelFunc // task id -> cancel
}

func (s *Service) batches() *batchRuntime {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.batchState == nil {
		s.batchState = &batchRuntime{cancels: map[string]context.CancelFunc{}}
	}
	return s.batchState
}

func (s *Service) hostName(ctx context.Context, hostID string) string {
	if s.Hosts != nil {
		for _, host := range s.Hosts(ctx) {
			if host.ID == hostID {
				return host.Name
			}
		}
	}
	return hostID
}

// StartBatch creates the Task Center task and runs the action on each host
// in the background. actor must be a real panel user (the task owner).
func (s *Service) StartBatch(ctx context.Context, actor hosts.User, by, action, param string, hostIDs []string) (taskcenter.Task, error) {
	return s.startBatch(ctx, actor, by, Batch{ID: "batch-" + newID(), Action: action, Param: param, HostIDs: hostIDs}, taskcenter.Task{})
}

func (s *Service) startBatch(ctx context.Context, actor hosts.User, by string, batch Batch, reserved taskcenter.Task) (taskcenter.Task, error) {
	if s.Tasks == nil {
		return taskcenter.Task{}, errors.New("task center is unavailable")
	}
	label, ok := BatchActions[batch.Action]
	if !ok {
		return taskcenter.Task{}, ErrInvalid
	}
	// A policy action needs its version up front (S-03): without one the
	// batch used to start and then fail on every host with no clear reason.
	if strings.HasPrefix(batch.Action, "policy-") {
		if version, err := strconv.Atoi(strings.TrimSpace(batch.Param)); err != nil || version < 1 {
			return taskcenter.Task{}, fmt.Errorf("%w: %s needs the policy version in param", ErrInvalid, batch.Action)
		}
	}
	if batch.Action == agentUpgradeTool {
		if _, err := ParseAgentRollout(batch.Param); err != nil {
			return taskcenter.Task{}, err
		}
	}
	seen := map[string]bool{}
	unique := []string{}
	for _, id := range batch.HostIDs {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	if len(unique) == 0 || len(unique) > 200 {
		return taskcenter.Task{}, ErrInvalid
	}
	known := map[string]bool{}
	if s.Hosts != nil {
		for _, host := range s.Hosts(ctx) {
			known[host.ID] = true
		}
	}
	for _, id := range unique {
		if !known[id] {
			return taskcenter.Task{}, fmt.Errorf("%w: unknown host %s", ErrInvalid, id)
		}
	}
	batch.HostIDs, batch.UserID, batch.By = unique, actor.ID, by
	name := "安全中心 · " + label
	if len(unique) > 1 {
		name += fmt.Sprintf("（%d 台主机）", len(unique))
	} else {
		name += " · " + s.hostName(ctx, unique[0])
	}
	task := reserved
	var err error
	if task.ID == "" {
		hostID := ""
		if len(unique) == 1 {
			hostID = unique[0]
		}
		task, err = s.Tasks.Create(ctx, taskcenter.Task{UserID: actor.ID, Source: taskcenter.SourceSecurity, SourceID: batch.ID, HostID: hostID, Name: name})
		if err != nil {
			return taskcenter.Task{}, err
		}
	}
	batch.TaskID = task.ID
	if err := s.Store.SaveBatch(ctx, batch, s.now()); err != nil {
		return taskcenter.Task{}, err
	}
	for index, hostID := range unique {
		_, _ = s.Tasks.SetStage(ctx, actor.ID, "admin", taskcenter.Stage{TaskID: task.ID, Sequence: index, Name: clip(s.hostName(ctx, hostID), 120), Status: "queued"})
	}
	runCtx, cancel := context.WithCancel(context.Background())
	runtime := s.batches()
	runtime.mu.Lock()
	runtime.cancels[task.ID] = cancel
	runtime.mu.Unlock()
	go s.runBatch(runCtx, actor, batch, task)
	return task, nil
}

func (s *Service) runBatch(ctx context.Context, actor hosts.User, batch Batch, task taskcenter.Task) {
	defer func() {
		runtime := s.batches()
		runtime.mu.Lock()
		if cancel := runtime.cancels[task.ID]; cancel != nil {
			cancel()
		}
		delete(runtime.cancels, task.ID)
		runtime.mu.Unlock()
	}()
	if batch.Action == agentUpgradeTool {
		s.runAgentRollout(ctx, actor, batch, task)
		return
	}
	background := context.Background()
	_, _ = s.Tasks.Transition(background, actor.ID, "admin", task.ID, taskcenter.Running, "开始执行")
	var mu sync.Mutex
	succeeded, failed, cancelled := 0, 0, 0
	firstFailure := ""
	total := len(batch.HostIDs)
	report := func() {
		mu.Lock()
		message := fmt.Sprintf("成功 %d · 失败 %d · 剩余 %d", succeeded, failed, total-succeeded-failed-cancelled)
		progress := (succeeded + failed + cancelled) * 100 / total
		mu.Unlock()
		_, _ = s.Tasks.UpdateFields(background, actor.ID, "admin", task.ID, taskcenter.Running, progress, message, "")
	}
	// Agent upgrades run in waves instead (runAgentRollout).
	slots := make(chan struct{}, batchConcurrency)
	var wait sync.WaitGroup
	for index, hostID := range batch.HostIDs {
		index, hostID := index, hostID
		select {
		case <-ctx.Done():
			mu.Lock()
			cancelled++
			mu.Unlock()
			_, _ = s.Tasks.SetStage(background, actor.ID, "admin", taskcenter.Stage{TaskID: task.ID, Sequence: index, Name: clip(s.hostName(background, hostID), 120), Status: "cancelled", Message: "已取消"})
			continue
		case slots <- struct{}{}:
		}
		wait.Add(1)
		go func() {
			defer wait.Done()
			defer func() { <-slots }()
			name := clip(s.hostName(background, hostID), 120)
			_, _ = s.Tasks.SetStage(background, actor.ID, "admin", taskcenter.Stage{TaskID: task.ID, Sequence: index, Name: name, Status: "running", StartedAt: s.now()})
			summary, err := s.runHostAction(ctx, hostID, batch.Action, batch.Param, batch.By)
			status, message := "success", summary
			mu.Lock()
			switch {
			case errors.Is(err, ErrCancelled) || ctx.Err() != nil && err != nil:
				status, message = "cancelled", "已取消"
				cancelled++
			case err != nil:
				status, message = "failed", err.Error()
				if firstFailure == "" {
					firstFailure = name + "：" + clip(message, 300)
				}
				failed++
			default:
				succeeded++
			}
			mu.Unlock()
			_, _ = s.Tasks.SetStage(background, actor.ID, "admin", taskcenter.Stage{TaskID: task.ID, Sequence: index, Name: name, Status: status, Progress: 100, Message: clip(message, 2000), FinishedAt: s.now()})
			_ = s.Tasks.AddLog(background, actor.ID, "admin", task.ID, map[bool]string{true: "stderr", false: "stdout"}[status == "failed"], name+"："+clip(message, 1000))
			report()
		}()
	}
	wait.Wait()
	s.finishBatch(actor, task, succeeded, failed, cancelled, firstFailure, ctx.Err() != nil)
}

// finishBatch writes a batch's summary and moves its task to its end state.
func (s *Service) finishBatch(actor hosts.User, task taskcenter.Task, succeeded, failed, cancelled int, firstFailure string, interrupted bool) {
	background := context.Background()
	summary := fmt.Sprintf("成功 %d · 失败 %d", succeeded, failed)
	if cancelled > 0 {
		summary += fmt.Sprintf(" · 取消 %d", cancelled)
	}
	final := taskcenter.Success
	switch {
	case cancelled > 0 && interrupted:
		final = taskcenter.Cancelled
	case failed > 0:
		final = taskcenter.Failed
	}
	failure := ""
	if failed > 0 {
		// Say why, not only how many: the first failure and where the rest is.
		failure = summary + "。" + firstFailure
		if failed > 1 {
			failure += fmt.Sprintf("（另有 %d 台失败，见任务日志）", failed-1)
		}
	}
	_, _ = s.Tasks.UpdateFields(background, actor.ID, "admin", task.ID, taskcenter.Running, 100, summary, failure)
	if failure != "" {
		summary = failure
	}
	// A cancel can move the task to Cancelling between our read and write
	// (the store only writes over the state it read); read it again then.
	for attempt := 0; ; attempt++ {
		_, err := s.Tasks.Transition(background, actor.ID, "admin", task.ID, final, summary)
		if err == nil {
			return
		}
		latest, getErr := s.Tasks.Get(background, actor.ID, "admin", task.ID)
		if !errors.Is(err, taskcenter.ErrInvalidTransition) || getErr != nil || latest.Terminal() || attempt >= 4 {
			log.Printf("security: finish batch %s: %v", task.ID, err)
			return
		}
		time.Sleep(time.Duration(attempt+1) * 20 * time.Millisecond)
	}
}

// runHostAction performs one action on one host and waits for its result.
func (s *Service) runHostAction(ctx context.Context, hostID, action, param, by string) (string, error) {
	switch action {
	case "windows":
		if !s.hostIsWindows(ctx, hostID) {
			return "", ErrNotWindows
		}
		report, err := s.CollectWindows(ctx, hostID)
		if err != nil {
			return "", err
		}
		return windowsSummary(report), nil
	case "windows-fix":
		if !s.hostIsWindows(ctx, hostID) {
			return "", ErrNotWindows
		}
		code := strings.TrimSpace(param)
		if code == "" {
			code = "all"
		}
		return s.FixWindows(ctx, hostID, code)
	case "tools":
		status, err := s.ToolStatus(ctx, hostID, true)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Lynis %s · ClamAV %s · fail2ban %s · Rootkit Hunter %s", presence(status.Lynis), presence(status.ClamAV), presence(status.Fail2ban), presence(status.Rkhunter)), nil
	case "webshell", "rkhunter", "container":
		job, err := s.StartScan(ctx, hostID, action, "", by)
		if err != nil {
			return "", err
		}
		return s.waitJob(ctx, job, time.Hour)
	case "lynis", "clamav-quick", "clamav-full":
		tool, scope := action, ""
		if strings.HasPrefix(action, "clamav") {
			tool, scope = "clamav", strings.TrimPrefix(action, "clamav-")
		}
		job, err := s.StartScan(ctx, hostID, tool, scope, by)
		if err != nil {
			return "", err
		}
		return s.waitJob(ctx, job, jobMaxRuntime)
	case "upgrade-lynis", "upgrade-clamav", "upgrade-fail2ban", "upgrade-rkhunter", "repair-lynis", "repair-clamav", "repair-fail2ban", "repair-rkhunter", "uninstall-lynis", "uninstall-clamav", "uninstall-fail2ban", "uninstall-rkhunter":
		verb, tool, _ := strings.Cut(action, "-")
		job, err := s.ComponentAction(ctx, hostID, tool, verb, by)
		if err != nil {
			return "", err
		}
		return s.waitJob(ctx, job, 30*time.Minute)
	case "install-lynis", "install-clamav", "install-fail2ban", "install-rkhunter":
		job, err := s.InstallTool(ctx, hostID, strings.TrimPrefix(action, "install-"), by)
		if err != nil {
			return "", err
		}
		return s.waitJob(ctx, job, 30*time.Minute)
	case "policy-ssh":
		version, err := strconv.Atoi(param)
		if err != nil || version < 1 {
			return "", ErrInvalid
		}
		return s.ApplySSHPolicy(ctx, hostID, version)
	case "policy-firewall":
		version, err := strconv.Atoi(param)
		if err != nil || version < 1 {
			return "", ErrInvalid
		}
		return s.ApplyFirewallPolicy(ctx, hostID, version)
	case "firewall":
		report, err := s.CollectFirewall(ctx, hostID)
		if err != nil {
			return "", err
		}
		return firewallSummary(report), nil
	case "fw-rollback":
		return s.RollbackFirewall(ctx, hostID)
	case "integrity":
		report, err := s.CollectIntegrity(ctx, hostID)
		if err != nil {
			return "", err
		}
		return integritySummary(report), nil
	case "integrity-accept":
		return s.AcceptIntegrityBaseline(ctx, hostID)
	case "fullscan":
		report, err := s.FullScan(ctx, hostID, by)
		if err != nil {
			return "", err
		}
		return scanSummary(report), nil
	case "hardening":
		report, err := s.CheckHardening(ctx, hostID)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("通过 %d 项 · 未满足 %d 项", report.Passed, report.Failed), nil
	case "policy-hardening":
		version, err := strconv.Atoi(param)
		if err != nil || version < 1 {
			return "", ErrInvalid
		}
		summary, err := s.ApplyHardeningPolicy(ctx, hostID, version)
		if err != nil {
			return "", err
		}
		// The fix list sends Lynis findings here too; they only close when
		// Lynis looks again, so re-audit instead of leaving them open.
		if !s.hasOpenEvents(ctx, hostID, "lynis.") {
			return summary, nil
		}
		job, err := s.StartScan(ctx, hostID, "lynis", "", by)
		if err != nil {
			return summary + "；Lynis 复查未能开始：" + err.Error(), nil
		}
		retest, err := s.waitJob(ctx, job, jobMaxRuntime)
		if err != nil {
			return summary + "；Lynis 复查失败：" + err.Error(), nil
		}
		return summary + "；Lynis 复查：" + retest, nil
	case "hardening-rollback":
		return s.RollbackHardening(ctx, hostID)
	case "weblog":
		return s.scanSiteLogs(ctx, hostID)
	case "agent-upgrade":
		job, err := s.StartAgentUpgrade(ctx, hostID, by)
		if errors.Is(err, ErrAgentCurrent) {
			return "已是最新版本，无需升级", nil
		}
		if err != nil {
			s.recordUpgradeRefused(ctx, hostID, by, err)
			return "", upgradeUnchanged{err}
		}
		return s.waitAgentUpgrade(job)
	case "vuln":
		job, err := s.StartScan(ctx, hostID, "vuln", "", by)
		if err != nil {
			return "", err
		}
		return s.waitJob(ctx, job, time.Hour)
	case "patch":
		job, err := s.StartScan(ctx, hostID, "patch", "", by)
		if err != nil {
			return "", err
		}
		output, err := s.waitJob(ctx, job, 2*time.Hour)
		if err != nil {
			return "", err
		}
		// Re-test so the result reflects what is still missing.
		check, err := s.StartScan(ctx, hostID, "vuln", "", by)
		if err != nil {
			return "", fmt.Errorf("updates installed (%s), but the re-test could not start: %w", output, err)
		}
		retest, err := s.waitJob(ctx, check, time.Hour)
		if err != nil {
			return "", fmt.Errorf("updates installed (%s), but the re-test failed: %w", output, err)
		}
		return "已安装安全更新 · 复测：" + retest, nil
	case "ssh":
		report, err := s.CollectSSH(ctx, hostID)
		if err != nil {
			return "", err
		}
		failed := 0
		for _, item := range report.Failures {
			failed += item.Count
		}
		return fmt.Sprintf("风险配置 %d 项 · 24 小时失败登录 %d 次（%d 个来源）· 成功登录 %d 次", len(report.Findings), failed, len(report.Failures), len(report.Logins)), nil
	case "precheck":
		result, err := s.Precheck(ctx, hostID)
		if err != nil {
			return "", err
		}
		summary := result.OS + " · " + result.PackageManager
		if len(result.Problems) > 0 {
			summary += " · 问题：" + strings.Join(result.Problems, "；")
			if !result.Compatible {
				return "", errors.New(summary)
			}
		}
		return summary, nil
	case "start-fail2ban", "stop-fail2ban", "restart-fail2ban":
		if err := s.ServiceControl(ctx, hostID, "fail2ban", strings.TrimSuffix(action, "-fail2ban")); err != nil {
			return "", err
		}
		return "完成", nil
	case "fail2ban-setup":
		if err := s.SetupFail2ban(ctx, hostID); err != nil {
			return "", err
		}
		return "SSH 防爆破策略已生效", nil
	case "fail2ban-refresh":
		status, err := s.RefreshBans(ctx, hostID)
		if err != nil {
			return "", err
		}
		if !status.Installed {
			return "", ErrToolAbsent
		}
		banned := 0
		for _, jail := range status.Jails {
			banned += len(jail.Banned)
		}
		return fmt.Sprintf("当前封禁 %d 个 IP", banned), nil
	}
	return "", ErrInvalid
}

func (s *Service) hasOpenEvents(ctx context.Context, hostID, rulePrefix string) bool {
	events, err := s.Store.OpenEvents(ctx)
	if err != nil {
		return false
	}
	for _, event := range events {
		if event.HostID == hostID && strings.HasPrefix(event.Rule, rulePrefix) {
			return true
		}
	}
	return false
}

func presence(ok bool) string {
	if ok {
		return "已安装"
	}
	return "未安装"
}

// waitJob polls a host job until it finishes, the timeout passes or the
// batch is cancelled (which stops the job on the host).
func (s *Service) waitJob(ctx context.Context, job Job, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			s.cancelJob(job)
			return "", ErrCancelled
		case <-ticker.C:
		}
		s.pollJob(context.Background(), job)
		current, err := s.Store.Job(context.Background(), job.ID)
		if err != nil {
			return "", err
		}
		switch current.Status {
		case "done":
			return jobSummaryText(current), nil
		case "failed":
			return "", errors.New(current.Error)
		case "cancelled":
			return "", ErrCancelled
		}
		if time.Now().After(deadline) {
			s.cancelJob(job)
			return "", fmt.Errorf("timed out after %s", timeout)
		}
	}
}

func (s *Service) cancelJob(job Job) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if script, err := cancelJobScript(job.ID); err == nil {
		_, _, _ = s.run(ctx, job.HostID, script, 40*time.Second)
	}
	_ = s.Store.FinishJob(ctx, job.ID, "cancelled", nil, "cancelled", s.now())
}

func jobSummaryText(job Job) string {
	var summary map[string]int
	_ = json.Unmarshal(job.Summary, &summary)
	switch {
	case job.Tool == "lynis":
		return fmt.Sprintf("加固指数 %d，警告 %d，建议 %d", summary["hardeningIndex"], summary["warnings"], summary["suggestions"])
	case job.Tool == "clamav":
		return fmt.Sprintf("发现 %d 个恶意文件", summary["detections"])
	case job.Tool == "vuln":
		return fmt.Sprintf("安全公告 %d 条 · 安全更新 %d 个 · 可用更新 %d 个 · 其他风险 %d 项", summary["advisories"], summary["securityUpdates"], summary["updates"], summary["findings"])
	case job.Tool == "webshell":
		return fmt.Sprintf("脚本 %d 个 · 可疑文件 %d 个", summary["files"], summary["findings"])
	case job.Tool == "rkhunter":
		return fmt.Sprintf("告警 %d 条", summary["warnings"])
	case job.Tool == "container":
		return fmt.Sprintf("问题 %d 个", summary["findings"])
	case job.Tool == "patch":
		return "完成"
	case job.Tool == agentUpgradeTool:
		return "已升级到 " + job.Scope
	case strings.HasPrefix(job.Tool, "install-") && job.Scope != "":
		return map[string]string{"upgrade": "升级完成", "repair": "修复完成", "uninstall": "卸载完成"}[job.Scope]
	case strings.HasPrefix(job.Tool, "install-"):
		return "安装完成"
	}
	return "完成"
}

// TaskAdapter connects Security Center batches to Task Center cancel, retry
// and restart recovery.
type TaskAdapter struct{ Service *Service }

func (a TaskAdapter) Cancel(ctx context.Context, task taskcenter.Task) (taskcenter.Task, error) {
	runtime := a.Service.batches()
	runtime.mu.Lock()
	cancel := runtime.cancels[task.ID]
	runtime.mu.Unlock()
	if cancel != nil {
		cancel()
		updated, err := a.Service.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Cancelling, "正在取消")
		if errors.Is(err, taskcenter.ErrInvalidTransition) {
			// The batch stopped on its own in the meantime.
			if latest, getErr := a.Service.Tasks.Get(ctx, task.UserID, "admin", task.ID); getErr == nil && latest.Terminal() {
				return latest, nil
			}
		}
		return updated, err
	}
	return a.Service.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Cancelled, "已取消")
}

// Retry re-runs the hosts whose stage did not succeed.
func (a TaskAdapter) Retry(ctx context.Context, actor hosts.User, previous, reserved taskcenter.Task) (taskcenter.Task, error) {
	batch, err := a.Service.Store.BatchByTask(ctx, previous.ID)
	if err != nil {
		return taskcenter.Task{}, err
	}
	stages, err := a.Service.Tasks.Stages(ctx, previous.UserID, "admin", previous.ID)
	if err == nil && len(stages) == len(batch.HostIDs) {
		retry := []string{}
		for _, stage := range stages {
			if stage.Status != "success" && stage.Sequence < len(batch.HostIDs) {
				retry = append(retry, batch.HostIDs[stage.Sequence])
			}
		}
		if len(retry) > 0 {
			batch.HostIDs = retry
		}
	}
	batch.ID = "batch-" + newID()
	return a.Service.startBatch(ctx, hosts.User{ID: previous.UserID, Role: "admin"}, batch.By, batch, reserved)
}

func (a TaskAdapter) RecoverInterrupted(ctx context.Context, actor hosts.User, task taskcenter.Task) (taskcenter.Task, error) {
	return a.Service.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Interrupted, "面板重启，任务中断，可重试")
}

// waitAgentUpgrade follows an upgrade to its end. Cancelling the batch does
// not interrupt an upgrade in progress (the host restores on its own when
// the new version fails); it only skips the hosts that have not started.
func (s *Service) waitAgentUpgrade(job Job) (string, error) {
	deadline := time.Now().Add(agentUpgradeMax + time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(agentUpgradePollEvery)
		s.pollJob(context.Background(), job)
		current, err := s.Store.Job(context.Background(), job.ID)
		if err != nil {
			return "", err
		}
		switch current.Status {
		case "done":
			return jobSummaryText(current), nil
		case "failed", "cancelled":
			if strings.Contains(current.Error, "未做任何改动") {
				return "", upgradeUnchanged{errors.New(current.Error)}
			}
			return "", errors.New(current.Error)
		}
	}
	return "", errors.New("升级超时")
}

// recordUpgradeRefused keeps an upgrade that could not start as a failed
// job, so the host's row says why it is still behind.
func (s *Service) recordUpgradeRefused(ctx context.Context, hostID, by string, cause error) {
	if errors.Is(cause, ErrBusy) {
		return
	}
	now := s.now()
	job := Job{ID: "sec-" + newID(), HostID: hostID, Tool: agentUpgradeTool, Status: "running", StartedBy: by, StartedAt: now}
	if s.Store.InsertJob(ctx, job) == nil {
		_ = s.Store.FinishJob(ctx, job.ID, "failed", nil, clip("无法开始升级："+cause.Error(), 400)+upgradeUnchangedNote, now)
	}
}

// upgradeUnchanged is an Agent upgrade that failed before the host's Agent
// was touched.
type upgradeUnchanged struct{ error }

func (e upgradeUnchanged) Unwrap() error { return e.error }
