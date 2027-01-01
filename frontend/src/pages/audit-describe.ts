import { localize, translate } from "@/i18n";
import "@/i18n/pages/audit-messages";
import { auditActionLabel } from "@/pages/audit-format";
import "@/i18n/pages/audit-describe";

type Pair = [string, string];

export type AuditCategory = "account" | "host" | "terminal" | "files" | "website" | "software" | "security" | "backup" | "ai" | "system" | "other";

export const auditCategories: Array<{ key: AuditCategory; label: Pair }> = [
  { key: "account", label: ["登录与账号", "Sign-in & accounts"] },
  { key: "host", label: ["主机与服务", "Hosts & services"] },
  { key: "terminal", label: ["终端与远程桌面", "Terminal & desktop"] },
  { key: "files", label: ["文件", "Files"] },
  { key: "website", label: ["网站", "Websites"] },
  { key: "software", label: ["软件与容器", "Software & containers"] },
  { key: "security", label: ["安全", "Security"] },
  { key: "backup", label: ["备份恢复", "Backup & restore"] },
  { key: "ai", label: ["AI 与 MCP", "AI & MCP"] },
  { key: "system", label: ["系统设置", "Settings"] },
];

/** The category an action code belongs to (same prefixes as the server). */
export function auditCategory(action: string): AuditCategory {
  const code = action.toLowerCase();
  if (/^(auth|user|session|mfa|account)\./.test(code)) return "account";
  if (/^(terminal|remote_desktop|desktop)\./.test(code)) return "terminal";
  if (/^(file|transfer|ide)\./.test(code)) return "files";
  if (/^(website\.|host_operation\.website\.)/.test(code)) return "website";
  if (/^(software|docker|compose|app|market)\.|^host_operation\.market\./.test(code)) return "software";
  if (/^(security|firewall)\./.test(code)) return "security";
  if (/^(backup|restore)\./.test(code)) return "backup";
  if (/^(ai|mcp|provider)\./.test(code)) return "ai";
  if (/^(settings|panel|audit|notification|license|plugin)\./.test(code)) return "system";
  if (/^(host|host_operation|agent|service|process|cron|probe|portmap)\./.test(code)) return "host";
  return "other";
}

// What a person did, as a short phrase; {t} is the target.
const phrases: Record<string, Pair> = {
  "auth.login": ["登录面板", "Signed in"],
  "auth.logout": ["退出登录", "Signed out"],
  "user.create": ["创建用户 {t}", "Created user {t}"],
  // Log audit (LA4/LA5): investigations, reports, protection, and the
  // audit of reading the audit itself.
  "audit.view": ["查看审计 {t}", "Viewed audit {t}"],
  "audit.search": ["搜索审计", "Searched the audit"],
  "audit.export": ["导出审计 {t}", "Exported audit {t}"],
  "audit.export.settings": ["修改审计外发设置", "Changed audit export settings"],
  "audit.export.test": ["测试审计外发 {t}", "Tested audit export {t}"],
  "audit.hold.create": ["冻结审计记录", "Placed an audit hold"],
  "audit.hold.release": ["解除审计冻结", "Released an audit hold"],
  "audit.seal.run": ["手动封存审计", "Sealed the audit now"],
  "audit.archive.import": ["导回归档日志", "Imported an archived log"],
  "audit.retention.shorten": ["缩短审计保留期 {t}", "Shortened audit retention {t}"],
  "audit.retention.prune": ["清理过期审计记录", "Removed expired audit records"],
  "audit.investigation.create": ["新建调查 {t}", "Opened investigation {t}"],
  "audit.investigation.update": ["更新调查 {t}", "Updated investigation {t}"],
  "audit.investigation.items": ["调整调查内容 {t}", "Changed investigation items {t}"],
  "audit.report.send": ["发送审计周报", "Sent the weekly audit report"],
  "audit.rules": ["修改检测规则", "Changed detection rules"],
  "user.update": ["修改用户 {t}", "Updated user {t}"],
  "user.delete": ["删除用户 {t}", "Deleted user {t}"],
  "user.host.grant": ["给用户分配主机权限", "Granted host access"],
  "service.start": ["启动服务 {t}", "Started service {t}"],
  "service.stop": ["停止服务 {t}", "Stopped service {t}"],
  "service.restart": ["重启服务 {t}", "Restarted service {t}"],
  "service.reload": ["重新加载服务 {t}", "Reloaded service {t}"],
  "service.enable": ["设置服务 {t} 开机自启", "Enabled {t} at boot"],
  "service.disable": ["取消服务 {t} 开机自启", "Disabled {t} at boot"],
  "host_operation.services.start": ["启动服务 {t}", "Started service {t}"],
  "host_operation.services.stop": ["停止服务 {t}", "Stopped service {t}"],
  "host_operation.services.restart": ["重启服务 {t}", "Restarted service {t}"],
  "host_operation.services.reload": ["重新加载服务 {t}", "Reloaded service {t}"],
  "host_operation.exec.powershell": ["执行 PowerShell 命令", "Ran a PowerShell command"],
  "host_operation.cron.create": ["新建定时任务 {t}", "Created scheduled task {t}"],
  "host_operation.cron.delete": ["删除定时任务 {t}", "Deleted scheduled task {t}"],
  "host_operation.cron.run": ["立即运行定时任务 {t}", "Ran scheduled task {t}"],
  "host_operation.agent.upgrade": ["升级 Agent", "Upgraded the Agent"],
  "host.delete": ["删除主机 {t}", "Deleted host {t}"],
  "host.inventory.discover": ["首次发现主机资产", "Discovered host inventory"],
  "host.agent.ssh_install": ["通过 SSH 安装 Agent", "Installed the Agent over SSH"],
  "host.align.plan": ["生成与另一台主机对齐的计划", "Planned aligning with another host"],
  "host_group.consistency": ["设置分组 {t} 的一致性检查", "Set the consistency check of group {t}"],
  "host.ssh_host_key.trust": ["信任主机 {t} 的 SSH 主机密钥", "Trusted the SSH host key of host {t}"],
  "host.ssh_host_key.reset": ["清除主机 {t} 已信任的 SSH 主机密钥", "Forgot the trusted SSH host key of host {t}"],
  "host.inventory.refresh": ["刷新主机资产清单", "Refreshed host inventory"],
  "agent.enrollment_issued": ["生成 Agent 接入命令", "Issued an Agent enrolment"],
  "terminal.agent.shell.session.open": ["打开终端", "Opened a terminal"],
  "terminal.agent.shell.session.close": ["关闭终端", "Closed a terminal"],
  "remote_desktop.session.open": ["打开远程桌面", "Opened a remote desktop"],
  "remote_desktop.session.close": ["关闭远程桌面", "Closed a remote desktop"],
  "file.agent.write": ["保存文件 {t}", "Saved file {t}"],
  "file.agent.delete": ["删除 {t}", "Deleted {t}"],
  "file.agent.delete_tree": ["删除目录 {t}", "Deleted folder {t}"],
  "file.agent.copy": ["复制 {t}", "Copied {t}"],
  "file.agent.archive.create": ["压缩 {t}", "Compressed {t}"],
  "file.agent.archive.extract": ["解压 {t}", "Extracted {t}"],
  "file.agent.search": ["搜索文件", "Searched files"],
  "transfer.create": ["新建文件传输", "Created a transfer"],
  "transfer.start": ["开始文件传输", "Started a transfer"],
  "transfer.resume": ["继续文件传输", "Resumed a transfer"],
  "website.settings.save": ["修改网站 {t} 的设置", "Changed settings of {t}"],
  "website.ssl.upload": ["给网站 {t} 上传证书", "Uploaded a certificate for {t}"],
  "website.ssl.remove": ["移除网站 {t} 的证书", "Removed the certificate of {t}"],
  "host_operation.website.create": ["创建网站 {t}", "Created website {t}"],
  "host_operation.website.delete": ["删除网站 {t}", "Deleted website {t}"],
  "host_operation.website.enable": ["启用网站 {t}", "Enabled website {t}"],
  "host_operation.website.disable": ["停用网站 {t}", "Disabled website {t}"],
  "software.install": ["安装软件 {t}", "Installed {t}"],
  "software.uninstall": ["卸载软件 {t}", "Uninstalled {t}"],
  "host_operation.market.install": ["从应用市场安装 {t}", "Installed {t} from the market"],
  "host_operation.market.uninstall": ["卸载应用 {t}", "Uninstalled app {t}"],
  "docker.create": ["创建容器 {t}", "Created container {t}"],
  "docker.start": ["启动容器 {t}", "Started container {t}"],
  "docker.stop": ["停止容器 {t}", "Stopped container {t}"],
  "docker.remove": ["删除容器 {t}", "Removed container {t}"],
  "docker.image_pull": ["拉取镜像 {t}", "Pulled image {t}"],
  "backup.success": ["完成备份 {t}", "Backup {t} finished"],
  "restore.success": ["完成恢复 {t}", "Restore {t} finished"],
  "ai.host_exec": ["AI 助手在主机上执行命令", "The AI ran a command"],
  "ai.action.confirm": ["确认 AI 的操作计划", "Approved an AI action"],
  "ai.action.retry": ["为已跳过的 AI 操作创建重试预览", "Prepared a retry for skipped AI actions"],
  "ai.action.reject": ["拒绝 AI 的操作计划", "Declined an AI action"],
  "ai.action.expired": ["AI 的操作计划超时未确认，已取消", "An AI action expired unconfirmed"],
  "ai.config_edit": ["AI 修改配置文件 {t}", "The AI edited {t}"],
  "ai.mcp.approve": ["启用 MCP 服务器 {t}", "Enabled the MCP server {t}"],
  "ai.mcp.revoke": ["停用 MCP 服务器 {t}", "Disabled the MCP server {t}"],
  "ai.git_token.save": ["保存 Git 平台访问令牌 {t}", "Saved a git platform token for {t}"],
  "ai.git_token.delete": ["删除 Git 平台访问令牌 {t}", "Removed the git platform token for {t}"],
  "ai.worktree.merge": ["合并 AI 的 worktree", "Merged an AI worktree"],
  "ide.file.delete": ["在代码编辑器里删除 {t}", "Deleted {t} in the code editor"],
  "ide.file.move": ["在代码编辑器里移动 {t}", "Moved {t} in the code editor"],
  "ide.settings.save": ["保存代码编辑器的运行配置", "Saved the code editor's run settings"],
  "ide.run": ["在代码编辑器里运行 {t}", "Ran {t} in the code editor"],
  "ide.terminal.open": ["在代码编辑器里打开终端 {t}", "Opened a terminal in the code editor at {t}"],
  "ai.worktree.discard": ["丢弃 AI 的 worktree", "Discarded an AI worktree"],
  "ai.workspace.sandbox": ["修改 AI 工作区的命令沙箱 {t}", "Changed the command sandbox of AI workspace {t}"],
  "ai.run.headless": ["运行无界面 AI 任务 {t}", "Ran a headless AI task {t}"],
  "ai.run.denied": ["拒绝了无界面 AI 任务 {t}", "Refused a headless AI task {t}"],
  "ai.config_restore": ["AI 恢复配置文件 {t}", "The AI restored {t}"],
  "ai.host_job_start": ["AI 启动后台任务", "The AI started a job"],
  "ai.models.update": ["修改 AI 模型列表", "Updated the model list"],
  "ai.budget.update": ["修改 AI 用量预算", "Updated the AI budget"],
  "provider.create": ["添加 AI 模型服务 {t}", "Added AI provider {t}"],
  "provider.update": ["修改 AI 模型服务 {t}", "Updated AI provider {t}"],
  "provider.test": ["测试 AI 模型服务 {t}", "Tested AI provider {t}"],
  "mcp.token.create": ["创建 MCP 令牌 {t}", "Created MCP token {t}"],
  "mcp.token.delete": ["删除 MCP 令牌 {t}", "Deleted MCP token {t}"],
  "settings.ai.update": ["修改 AI 助手设置", "Updated assistant settings"],
  "ai.prompt.save": ["保存共享提示词 {t}", "Saved shared prompt {t}"],
  "portmap.create": ["新建端口映射", "Created a port mapping"],
  "portmap.update": ["修改端口映射", "Changed a port mapping"],
  "portmap.delete": ["删除端口映射", "Deleted a port mapping"],
  "portmap.test": ["检测端口映射", "Checked a port mapping"],
  "terminal.batch_exec": ["在多台主机上执行命令", "Ran a command on hosts"],
  "terminal.batch_exec_root": ["以 root 在多台主机上执行命令", "Ran a command on hosts as root"],
  "docker.restart": ["重启容器 {t}", "Restarted container {t}"],
  "docker.container_update": ["修改容器 {t} 的资源限制", "Changed the limits of container {t}"],
  "docker.image_remove": ["删除镜像 {t}", "Removed image {t}"],
  "docker.network_create": ["创建 Docker 网络 {t}", "Created Docker network {t}"],
  "docker.network_remove": ["删除 Docker 网络 {t}", "Removed Docker network {t}"],
  "docker.project_save": ["保存 Compose 项目 {t}", "Saved Compose project {t}"],
  "docker.project_up": ["启动 Compose 项目 {t}", "Started Compose project {t}"],
  "docker.project_stop": ["停止 Compose 项目 {t}", "Stopped Compose project {t}"],
  "docker.project_restart": ["重启 Compose 项目 {t}", "Restarted Compose project {t}"],
  "docker.project_down": ["关闭 Compose 项目 {t}", "Took down Compose project {t}"],
  "docker.project_delete": ["删除 Compose 项目 {t}", "Deleted Compose project {t}"],
  "docker.project_uninstall": ["卸载 Compose 项目 {t}", "Uninstalled Compose project {t}"],
  "app.install": ["安装应用 {t}", "Installed app {t}"],
  "app.update_config": ["修改应用 {t} 的配置", "Changed the configuration of app {t}"],
  "app.rollback": ["回滚应用 {t}", "Rolled back app {t}"],
  "app.health.verify": ["检查应用 {t} 的健康状态", "Checked the health of app {t}"],
  "app.start.task_sync": ["应用 {t} 已启动", "App {t} started"],
  "app.stop.task_sync": ["应用 {t} 已停止", "App {t} stopped"],
  "app.restart.task_sync": ["应用 {t} 已重启", "App {t} restarted"],
  "app.uninstall.task_sync": ["应用 {t} 已卸载", "App {t} uninstalled"],
  "app.uninstall_delete_data.task_sync": ["应用 {t} 已卸载并删除数据", "App {t} uninstalled with its data"],
  "deployment.plan": ["生成部署计划 {t}", "Planned deployment {t}"],
  "deployment.create": ["创建部署 {t}", "Created deployment {t}"],
  "deployment.start": ["开始部署 {t}", "Started deployment {t}"],
  "deployment.completed": ["部署完成 {t}", "Deployment {t} finished"],
  "host_operation.cron.update": ["修改定时任务 {t}", "Changed scheduled task {t}"],
  "host_operation.cron.enable": ["启用定时任务 {t}", "Enabled scheduled task {t}"],
  "host_operation.cron.disable": ["停用定时任务 {t}", "Disabled scheduled task {t}"],
  "host_operation.firewall.open": ["在防火墙放行 {t}", "Opened {t} in the firewall"],
  "host_operation.firewall.close": ["在防火墙关闭 {t}", "Closed {t} in the firewall"],
  "host_operation.processes.terminate": ["结束进程 {t}", "Ended process {t}"],
  "host_operation.services.enable": ["设置服务 {t} 开机自启", "Enabled {t} at boot"],
  "host_operation.services.disable": ["取消服务 {t} 开机自启", "Disabled {t} at boot"],
  "file.agent.read": ["读取文件 {t}", "Read file {t}"],
  "file.agent.download": ["下载 {t}", "Downloaded {t}"],
  "file.agent.mkdir": ["新建目录 {t}", "Created folder {t}"],
  "file.agent.move": ["移动 {t}", "Moved {t}"],
  "file.agent.rename": ["重命名 {t}", "Renamed {t}"],
  "file.agent.chmod": ["修改权限 {t}", "Changed permissions of {t}"],
  "file.agent.upload.finalize": ["上传文件 {t}", "Uploaded {t}"],
  "ws.v8.connect": ["建立实时连接", "Opened a live connection"],
  "api.v8.request": ["接口请求 {t}", "API request {t}"],
};

/** Messages that only restate the action are not worth showing. */
const routineMessage = /^(agent (file operation|session) \w+|[\w\s]+ completed|Docker state verified|AI provider registry updated|AI provider connection test|AI action confirmed by user|login succeeded|settings exported|logout succeeded|V8 WebSocket admitted|inventory (refreshed|discovered)|host deleted|service lifecycle action requested.*|assistant settings saved|transfer relay completed|AI diagnostic workflow completed.*)$/i;

export type AuditEvent = { id: string; userId: string; username: string; role: string; action: string; hostId?: string; target?: string; outcome: string; message?: string; providerId?: string; model?: string; startedAt?: string; completedAt?: string; createdAt: string };

export function auditTitle(event: AuditEvent) {
  // A bare ID (a provider's UUID) says nothing in a title; the detail shows it.
  const raw = (event.target || "").trim();
  const target = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(raw) ? "" : raw;
  const phrase = phrases[event.action];
  if (phrase) {
    const text = localize(phrase[0], phrase[1]);
    // Commands are long; the title names the action and the detail shows the command.
    return text.includes("{t}") ? text.replace(" {t}", target && target.length <= 60 ? ` ${target}` : "").replace("{t}", target && target.length <= 60 ? target : "") : text;
  }
  if (event.action.startsWith("security.batch.")) return auditActionLabel(event.action).replace(/^[^·]*·\s*/, "");
  return auditActionLabel(event.action);
}

/** True when the target is a shell command rather than a name. */
export function isCommand(event: AuditEvent) {
  // A search filter (from=…&hosts=…) is not a command.
  if (!/^(ai\.host_exec|host_operation\.exec\.|mcp\.tool\.host)/.test(event.action) && /^[\w.-]+=[^\s&]*(&[\w.-]+=[^\s&]*)*$/.test(event.target || "")) return false;
  return /^(ai\.host_exec|host_operation\.exec\.|mcp\.tool\.host)/.test(event.action) || (event.target || "").length > 80 || /[;|&]|\becho\b/.test(event.target || "");
}

export function usefulMessage(event: AuditEvent) {
  return readableAuditMessage(event.message || "", event.outcome);
}

/** An audit message worth showing, in the interface language; "" when it
 * only repeats what the title and the outcome already say. */
export function readableAuditMessage(raw: string, outcome: string) {
  const message = raw.trim();
  if (!message || routineMessage.test(message) || /^exit=-?\d+/.test(message)) return "";
  // "website create failed" only repeats the title and the Failed badge.
  if (/^[a-z_]+ [a-z_]+ failed$/i.test(message) && outcome !== "success") return "";
  const device = /^sign-in from a new device: (.+), ([0-9a-f.:/]+)$/i.exec(message);
  if (device) return translate("auditMessages.newDevice", { device: device[1], network: device[2] });
  if (message === "addresses masked") return translate("auditMessages.addressesMasked");
  return message;
}

/** "exit=0 transport=agent-shell duration=336ms" → its fields. */
export function messageFields(message: string) {
  const fields: Record<string, string> = {};
  for (const part of message.split(/\s+/)) {
    const match = /^([a-z_]+)=(\S+)$/i.exec(part);
    if (match) fields[match[1]] = match[2];
  }
  return fields;
}

/** Failures are failed, denied and unverified; planned, started and cancelled are not. */
export function failed(event: { outcome: string }) {
  return event.outcome === "failed" || event.outcome === "denied" || event.outcome === "unverified";
}

const outcomeLabels: Record<string, [string, string]> = {
  success: ["成功", "Succeeded"],
  failed: ["失败", "Failed"],
  denied: ["被拒绝", "Denied"],
  planned: ["待确认", "Awaiting approval"],
  started: ["已开始", "Started"],
  cancelled: ["已取消", "Cancelled"],
  unverified: ["结果未确认", "Result not confirmed"],
};

export function outcomeLabel(outcome: string) {
  const [zh, en] = outcomeLabels[outcome] ?? outcomeLabels.failed;
  return localize(zh, en);
}

/** How the action reached the host, from the code and its message. */
export function auditChannel(event: AuditEvent) {
  const fields = messageFields(event.message || "");
  if (event.action.startsWith("mcp.")) return translate("auditDescribe.externalAiMcp");
  if (event.action.startsWith("ai.")) return translate("auditDescribe.aiAssistant");
  if (fields.transport) return fields.transport === "agent-shell" ? translate("auditDescribe.agentShell") : fields.transport;
  if (event.action.startsWith("security.")) return translate("auditDescribe.securityCenter");
  if (event.action.startsWith("api.") || event.action.startsWith("ws.")) return translate("auditDescribe.panelApi");
  return translate("auditDescribe.panel");
}

/** An action code as words, without a target ("user.delete" → "删除用户"). */
export function auditActionName(action: string) {
  return auditTitle({ id: "", userId: "", username: "", role: "", action, outcome: "success", createdAt: "" });
}
