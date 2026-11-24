package duty

import "strings"

// Kinds of items. The page words each from its dictionary with Params; the
// templates here give the plain-text title the handover message uses.
const (
	// Needs your decision.
	KindAIWaiting           = "ai_waiting"
	KindAlertCritical       = "alert_critical"
	KindAutoFixProblem      = "auto_fix_problem"
	KindLadderDemoted       = "ladder_demoted"
	KindLadderSuggest       = "ladder_suggest"
	KindBackupFailed        = "backup_failed"
	KindBackupOverdue       = "backup_overdue"
	KindCertExpiring        = "cert_expiring"
	KindCertFailed          = "cert_failed"
	KindCertExpired         = "cert_expired"
	KindHostExpired         = "host_expired"
	KindHostExpiring        = "host_expiring"
	KindTrafficHigh         = "traffic_high"
	KindChannelFailing      = "channel_failing"
	KindProbeDown           = "probe_down"
	KindSecurityHigh        = "security_high"
	KindChangeSensitive     = "change_sensitive"
	KindDrillFailed         = "drill_failed"
	KindDrillCleanup        = "drill_cleanup"
	KindDrillSkipped        = "drill_skipped"
	KindBlueprintStuck      = "blueprint_stuck"
	KindTrialReverted       = "trial_reverted"
	KindTrialUndecided      = "trial_undecided"
	KindTrialRevertFailed   = "trial_revert_failed"
	KindK8sBuildFailed      = "k8s_build_failed"
	KindK8sReleaseReverted  = "k8s_release_reverted"
	KindK8sReleaseUndecided = "k8s_release_undecided"
	KindK8sReleaseFailed    = "k8s_release_failed"
	KindK8sCertExpiring     = "k8s_cert_expiring"
	// Detection rules (log audit LA4).
	KindAuditFailSuccess    = "audit_fail_success"
	KindAuditOutsideAccount = "audit_outside_account"
	KindAuditIntegrity      = "audit_integrity"
	KindAuditK8sOutside     = "audit_k8s_outside"
	KindAuditBulkDelete     = "audit_bulk_delete"
	KindAuditDBDelete       = "audit_db_delete"
	// Handled for you (last 24 hours).
	KindAutoFixVerified    = "auto_fix_verified"
	KindAIChange           = "ai_change"
	KindCertRenewed        = "cert_renewed"
	KindBackupRecovered    = "backup_recovered"
	KindAlertRecovered     = "alert_recovered"
	KindDrillPassed        = "drill_passed"
	KindBlueprintDone      = "blueprint_done"
	KindCertCompleted      = "cert_completed"
	KindTrialKept          = "trial_kept"
	KindK8sReleasePromoted = "k8s_release_promoted"
	// Watching.
	KindFixVerifying       = "fix_verifying"
	KindAlertEscalated     = "alert_escalated"
	KindDryRun             = "dry_run"
	KindTaskRunning        = "task_running"
	KindDiskForecast       = "disk_forecast"
	KindProbeSlow          = "probe_slow"
	KindCronMissed         = "cron_missed"
	KindChangeOutside      = "change_outside"
	KindTrialWatching      = "trial_watching"
	KindK8sReleaseWatching = "k8s_release_watching"
	KindAuditNewOrigin     = "audit_new_origin"
	KindAuditRootLogin     = "audit_root_login"
	KindAuditClock         = "audit_clock"
	KindAuditContainerExec = "audit_container_exec"
	KindGroupDrift         = "group_drift"
)

var kindTitles = map[string][2]string{
	KindAIWaiting:           {"AI 等你确认：{summary}", "AI waits for you: {summary}"},
	KindAlertCritical:       {"严重告警未确认：{title}", "Critical alert not acknowledged: {title}"},
	KindAutoFixProblem:      {"自动处置{outcome}：{runbook}", "Automatic fix {outcome}: {runbook}"},
	KindLadderDemoted:       {"自动处置已降为只建议：{category}", "Automatic fixes stepped down: {category}"},
	KindLadderSuggest:       {"可以升级自动处置：{category}", "Automatic fixes can step up: {category}"},
	KindBackupFailed:        {"备份失败且重试无效：{name}", "Backup failed and retries did not help: {name}"},
	KindBackupOverdue:       {"备份超期 {days} 天：{name}", "Backup {days} days overdue: {name}"},
	KindCertExpiring:        {"证书 {days} 天后到期且无法自动续：{domain}", "Certificate expires in {days} days and cannot renew itself: {domain}"},
	KindCertFailed:          {"证书申请失败：{domain}", "Certificate request failed: {domain}"},
	KindCertExpired:         {"证书已过期：{domain}", "Certificate expired: {domain}"},
	KindHostExpired:         {"服务器已过期：{name}", "Server expired: {name}"},
	KindHostExpiring:        {"服务器 {days} 天后到期：{name}", "Server expires in {days} days: {name}"},
	KindTrafficHigh:         {"{name} 本期流量已用 {percent}%", "{name} has used {percent}% of its traffic"},
	KindChannelFailing:      {"通知渠道连续失败 {count} 次：{name}", "Notification channel failed {count} times in a row: {name}"},
	KindProbeDown:           {"拨测故障：{name}", "Probe down: {name}"},
	KindSecurityHigh:        {"{count} 个高危安全事件待处理", "{count} high-risk security events open"},
	KindChangeSensitive:     {"面板外的改动待确认：{what}（{host}）", "Change made outside the panel to confirm: {what} ({host})"},
	KindDrillFailed:         {"真还原验证失败：{name}", "Restore drill failed: {name}"},
	KindDrillCleanup:        {"演练清理失败：{name}", "Drill clean-up failed: {name}"},
	KindDrillSkipped:        {"真还原验证连续 3 次被跳过：{name}", "Restore drill skipped 3 times in a row: {name}"},
	KindBlueprintStuck:      {"一句话上线停在需要你处理的步骤：{name}", "Launch waits for you: {name}"},
	KindAutoFixVerified:     {"自动处置已恢复：{runbook}", "Fixed automatically: {runbook}"},
	KindAIChange:            {"AI 已执行：{summary}", "AI made a change: {summary}"},
	KindCertRenewed:         {"证书已续期：{domain}", "Certificate renewed: {domain}"},
	KindBackupRecovered:     {"备份失败后重跑成功：{name}", "Backup succeeded after a failure: {name}"},
	KindAlertRecovered:      {"告警已自动恢复：{title}", "Alert cleared by itself: {title}"},
	KindDrillPassed:         {"真还原验证通过：{name}", "Restore drill passed: {name}"},
	KindBlueprintDone:       {"一句话上线完成：{name}", "Launch finished: {name}"},
	KindCertCompleted:       {"证书已补签：{domain}", "Certificate issued after all: {domain}"},
	KindFixVerifying:        {"处置后等待告警恢复：{title}", "Waiting for the alert to clear after a fix: {title}"},
	KindAlertEscalated:      {"已升级但未确认：{title}", "Escalated, not acknowledged: {title}"},
	KindDryRun:              {"演练记录：{runbook}", "Dry run recorded: {runbook}"},
	KindTaskRunning:         {"进行中：{name}", "Running: {name}"},
	KindDiskForecast:        {"{name} 的磁盘预计 {days} 天内写满", "{name}'s disk is expected to fill within {days} days"},
	KindProbeSlow:           {"响应变慢：{name}", "Slow: {name}"},
	KindCronMissed:          {"定时任务漏跑一次：{name}", "Scheduled job missed a run: {name}"},
	KindChangeOutside:       {"面板外的改动：{what}（{host}）", "Change made outside the panel: {what} ({host})"},
	KindTrialWatching:       {"试用期观察中：{object}（{host}），{minutes} 分钟后判定", "On trial: {object} ({host}), judged in {minutes} min"},
	KindTrialReverted:       {"变差已自动退回：{object}（{host}）", "Got worse and was reverted: {object} ({host})"},
	KindTrialKept:           {"试用期通过已转正：{object}（{host}）", "Trial passed and the change was kept: {object} ({host})"},
	KindTrialUndecided:      {"试用期无法判定，等你决定：{object}（{host}）", "Trial could not be judged, your call: {object} ({host})"},
	KindTrialRevertFailed:   {"自动退回失败：{object}（{host}）", "Revert failed: {object} ({host})"},
	KindK8sBuildFailed:      {"镜像构建失败：{repo}（{cluster}）", "Image build failed: {repo} ({cluster})"},
	KindK8sReleaseWatching:  {"发布观察中：{workload}（{cluster}），新版本 {weight}% 流量", "Release being watched: {workload} ({cluster}), new version on {weight}% of traffic"},
	KindK8sReleaseReverted:  {"新版本变差已切回：{workload}（{cluster}）", "New version got worse and was switched back: {workload} ({cluster})"},
	KindK8sReleaseUndecided: {"发布无法判定，等你决定：{workload}（{cluster}）", "Release could not be judged, your call: {workload} ({cluster})"},
	KindK8sReleaseFailed:    {"发布失败：{workload}（{cluster}）", "Release failed: {workload} ({cluster})"},
	KindK8sReleasePromoted:  {"发布已转正：{workload}（{cluster}）", "Release promoted: {workload} ({cluster})"},
	KindK8sCertExpiring:     {"{what} {days} 天后到期：{cluster}", "{whatEn} expires in {days} days: {cluster}"},
	KindAuditFailSuccess:    {"{origin} 多次失败后登录成功（{host}，{actor}）", "Login after repeated failures from {origin} ({host}, {actor})"},
	KindAuditOutsideAccount: {"面板外的账号变更：{target}（{host}）", "Account change outside the panel: {target} ({host})"},
	KindAuditIntegrity:      {"关键文件在面板外被改：{item}（{host}）", "Key file changed outside the panel: {item} ({host})"},
	KindAuditK8sOutside:     {"面板外的 K8s 敏感操作：{actor} {verb} {target}（{host}）", "Sensitive K8s change outside the panel: {actor} {verb} {target} ({host})"},
	KindAuditDBDelete:       {"数据库删除：{database}.{table}（{host}）", "Database delete: {database}.{table} ({host})"},
	KindAuditBulkDelete:     {"受保护目录被批量删除：{path} 少了 {files} 个文件（{host}）", "Bulk delete in a guarded directory: {files} files gone from {path} ({host})"},
	KindAuditNewOrigin:      {"{actor} 从新来源 {origin} 登录（{host}）", "{actor} logged in from a new place, {origin} ({host})"},
	KindAuditRootLogin:      {"root 直接登录（{host}，来自 {origin}）", "Direct root login ({host}, from {origin})"},
	KindAuditClock:          {"主机时钟跳变 {offset}（{host}）", "Host clock jumped {offset} ({host})"},
	KindAuditContainerExec:  {"面板外进入容器：{target}（{host}）", "Container shell outside the panel: {target} ({host})"},
	KindGroupDrift:          {"{host} 与分组 {group} 的其他主机有 {count} 项不同", "{host} differs from the rest of group {group} in {count} entries"},
}

// KindTitle is the plain-text title of an item, Chinese then English.
func KindTitle(kind string, params map[string]string) string {
	template, ok := kindTitles[kind]
	if !ok {
		return kind
	}
	fill := func(text string) string {
		for key, value := range params {
			text = strings.ReplaceAll(text, "{"+key+"}", value)
		}
		return text
	}
	return fill(template[0]) + " / " + fill(template[1])
}

// New makes an item with its title filled in.
func New(group, kind, key string, params map[string]string) Item {
	if params == nil {
		params = map[string]string{}
	}
	return Item{Group: group, Kind: kind, Key: key, Params: params, Title: KindTitle(kind, params)}
}
