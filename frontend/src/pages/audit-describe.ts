import { localize } from "@/i18n";
import { auditActionLabel } from "@/pages/audit-format";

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
  if (/^(file|transfer)\./.test(code)) return "files";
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
  "ai.config_edit": ["AI 修改配置文件 {t}", "The AI edited {t}"],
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
  "portmap.create": ["新建端口映射", "Created a port mapping"],
  "portmap.update": ["修改端口映射", "Changed a port mapping"],
  "portmap.delete": ["删除端口映射", "Deleted a port mapping"],
  "portmap.test": ["检测端口映射", "Checked a port mapping"],
  "ws.v8.connect": ["建立实时连接", "Opened a live connection"],
  "api.v8.request": ["接口请求 {t}", "API request {t}"],
};

/** Messages that only restate the action are not worth showing. */
const routineMessage = /^(agent (file operation|session) \w+|[\w\s]+ completed|Docker state verified|AI provider registry updated|AI provider connection test|AI action confirmed by user|login succeeded|logout succeeded|V8 WebSocket admitted|inventory (refreshed|discovered)|host deleted|service lifecycle action requested.*|assistant settings saved|transfer relay completed|AI diagnostic workflow completed.*)$/i;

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
  return /^(ai\.host_exec|host_operation\.exec\.|mcp\.tool\.host)/.test(event.action) || (event.target || "").length > 80 || /[;|&]|\becho\b/.test(event.target || "");
}

export function usefulMessage(event: AuditEvent) {
  const message = (event.message || "").trim();
  if (!message || routineMessage.test(message) || /^exit=-?\d+/.test(message)) return "";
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

export function failed(event: AuditEvent) {
  return event.outcome !== "success";
}

export function outcomeLabel(outcome: string) {
  if (outcome === "success") return localize("成功", "Succeeded");
  if (outcome === "denied") return localize("被拒绝", "Denied");
  if (outcome === "planned") return localize("待确认", "Awaiting approval");
  return localize("失败", "Failed");
}

/** How the action reached the host, from the code and its message. */
export function auditChannel(event: AuditEvent) {
  const fields = messageFields(event.message || "");
  if (event.action.startsWith("mcp.")) return localize("外部 AI（MCP）", "External AI (MCP)");
  if (event.action.startsWith("ai.")) return localize("AI 助手", "AI assistant");
  if (fields.transport) return fields.transport === "agent-shell" ? localize("Agent 命令通道", "Agent shell") : fields.transport;
  if (event.action.startsWith("security.")) return localize("安全中心", "Security center");
  if (event.action.startsWith("api.") || event.action.startsWith("ws.")) return localize("面板接口", "Panel API");
  return localize("面板操作", "Panel");
}
