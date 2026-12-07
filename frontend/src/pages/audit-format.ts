import { localize, pickLanguage } from "@/i18n";
import { namedActions } from "@/pages/audit-named";
import "@/i18n/pages/audit-format";
import { translate } from "@/i18n";

type Pair = [string, string];

const areas: Record<string, Pair> = {
  agent: ["Agent", "Agent"],
  ai: ["AI 助手", "AI assistant"],
  auth: ["账号", "Account"],
  backup: ["备份", "Backup"],
  restore: ["恢复", "Restore"],
  cron: ["定时任务", "Scheduled task"],
  desktop: ["远程桌面", "Remote desktop"],
  remote_desktop: ["远程桌面", "Remote desktop"],
  docker: ["容器", "Container"],
  file: ["文件", "Files"],
  host: ["主机", "Host"],
  exec: ["执行命令", "Command"],
  market: ["软件", "Software"],
  services: ["服务", "Service"],
  website: ["网站", "Website"],
  mcp: ["MCP", "MCP"],
  probe: ["拨测", "Probe"],
  provider: ["AI 模型服务", "AI provider"],
  security: ["安全", "Security"],
  settings: ["设置", "Settings"],
  software: ["软件", "Software"],
  terminal: ["终端", "Terminal"],
  transfer: ["文件传输", "Transfer"],
  ws: ["实时连接", "Live connection"],
  api: ["接口请求", "API request"],
  runbook: ["运行手册", "Runbook"],
  database: ["数据库", "Database"],
  redis: ["Redis", "Redis"],
  notifications: ["通知", "Notifications"],
  k8s: ["Kubernetes", "Kubernetes"],
  firewall: ["防火墙", "Firewall"],
  alert: ["告警", "Alerts"],
};

const verbs: Record<string, Pair> = {
  exec: ["执行", "run"], sql: ["执行 SQL", "run SQL"], rollback: ["回滚", "roll back"], resend: ["重新发送", "resend"],
  create: ["创建", "create"], delete: ["删除", "delete"], remove: ["删除", "remove"], update: ["修改", "update"], save: ["保存", "save"],
  start: ["启动", "start"], stop: ["停止", "stop"], restart: ["重启", "restart"], run: ["立即执行", "run now"],
  enable: ["启用", "enable"], disable: ["停用", "disable"], install: ["安装", "install"], uninstall: ["卸载", "uninstall"], upgrade: ["升级", "upgrade"],
  list: ["浏览目录", "list folder"], read: ["读取文件", "read file"], write: ["写入文件", "write file"], stat: ["查看属性", "stat"], copy: ["复制", "copy"],
  delete_tree: ["删除目录", "delete folder"], drives: ["列出磁盘", "list drives"], capabilities: ["检测能力", "probe capabilities"], search: ["搜索", "search"],
  "archive.create": ["压缩", "compress"], "archive.extract": ["解压", "extract"], "session.open": ["打开会话", "open session"], "session.close": ["关闭会话", "close session"],
  "shell.session.open": ["打开终端", "open shell"], "shell.session.close": ["关闭终端", "close shell"],
  login: ["登录", "sign in"], logout: ["退出登录", "sign out"], success: ["完成", "completed"], clear: ["清空", "clear"], "log.clear": ["清空日志", "clear log"],
  test: ["测试", "test"], password: ["修改密码", "change password"], upload: ["上传", "upload"], image_pull: ["拉取镜像", "pull image"],
  connect: ["建立", "open"], request: ["", ""], discover: ["首次发现", "discovered"], refresh: ["刷新清单", "inventory refresh"],
  enrollment_issued: ["签发接入命令", "issue enrolment"], account_create: ["创建账户", "create account"], powershell: ["PowerShell", "PowerShell"],
  "account.create": ["创建账户", "create account"], "account.password": ["修改账户密码", "change account password"], "account.test": ["测试账户", "test account"],
  "environment.install": ["安装桌面环境", "install desktop"], "ssl.upload": ["上传证书", "upload certificate"], "ssl.remove": ["移除证书", "remove certificate"], "ssl.options": ["证书设置", "certificate options"],
  "settings.save": ["保存设置", "save settings"], "token.create": ["创建令牌", "create token"], "token.delete": ["删除令牌", "delete token"],
  "check.create": ["新建检查", "create check"], "check.update": ["修改检查", "update check"], "check.delete": ["删除检查", "delete check"], "settings.update": ["修改设置", "update settings"],
  "status_page.create": ["新建状态页", "create status page"], "status_page.delete": ["删除状态页", "delete status page"],
  "relay.complete": ["中转完成", "relay done"], resume: ["续传", "resume"],
  "panel_migration.start": ["开始迁移面板", "start panel migration"], "panel_migration.handover": ["把 Agent 移交新面板", "hand Agents to the new panel"], "panel_migration.cancel": ["取消面板迁移", "cancel panel migration"], "panel_diagnostics.download": ["下载面板诊断包", "download panel diagnostics"], "credentials.replace": ["替换凭据引用", "replace credential references"],
  "recording.play": ["播放录像", "play recording"], "recording.delete": ["删除录像", "delete recording"], "recording.settings": ["修改录像设置", "change recording setting"],
  "event.ignored": ["忽略事件", "ignore event"], "exception.end": ["结束限期例外", "end exception"], "event.open": ["重新打开事件", "reopen event"], "event.resolved": ["处理事件", "resolve event"],
  "file.purge": ["删除隔离文件", "purge file"], "file.quarantine": ["隔离文件", "quarantine file"], "host.isolate": ["隔离主机", "isolate host"], "host.unisolate": ["解除主机隔离", "lift host isolation"],
  "guard.block": ["封禁 IP", "block IP"], "guard.unblock": ["解封 IP", "unblock IP"], "guard.close": ["关闭防护", "guard off"], "guard.monitor": ["监控模式", "monitor mode"],
  "policy.save": ["保存策略", "save policy"], "tamper.enable": ["开启防篡改", "enable tamper guard"], "tamper.disable": ["关闭防篡改", "disable tamper guard"], "tamper.unlock": ["临时解锁", "unlock"],
  "tool.install": ["安装工具", "install tool"], "scan.lynis": ["Lynis 扫描", "Lynis scan"], "scan.rkhunter": ["Rootkit 扫描", "Rootkit scan"],
  "action.confirm": ["确认操作", "confirm action"], config_edit: ["修改配置", "edit config"], config_restore: ["恢复配置", "restore config"], host_exec: ["执行命令", "run command"],
  host_job_start: ["启动后台任务", "start job"], "host_policy.update": ["修改主机策略", "update host policy"], "tasks.update": ["修改定时巡检", "update scheduled checks"],
  "diagnostic.performance": ["性能诊断", "performance check"], "tool.file.write": ["工具写文件", "tool wrote file"], "tool.file.write.planned": ["工具计划写文件", "tool planned file write"],
};

const securityJobs: Record<string, Pair> = {
  "agent-upgrade": ["升级 Agent", "upgrade Agent"], container: ["容器安全检查", "container check"], firewall: ["防火墙检查", "firewall check"], fullscan: ["全面扫描", "full scan"],
  hardening: ["系统加固", "hardening"], "hardening-rollback": ["撤销加固", "undo hardening"], "install-rkhunter": ["安装 Rootkit Hunter", "install Rootkit Hunter"], integrity: ["文件完整性检查", "integrity check"],
  "policy-hardening": ["应用加固策略", "apply hardening policy"], "policy-ssh": ["应用 SSH 策略", "apply SSH policy"], precheck: ["检查前预检", "precheck"], "repair-rkhunter": ["修复 Rootkit Hunter", "repair Rootkit Hunter"],
  rkhunter: ["Rootkit 检查", "Rootkit check"], "fw-rollback": ["撤销防火墙变更", "undo firewall change"], "install-clamav": ["安装 ClamAV", "install ClamAV"], "install-fail2ban": ["安装 fail2ban", "install fail2ban"], "install-lynis": ["安装 Lynis", "install Lynis"], lynis: ["Lynis 基线检查", "Lynis baseline check"], patch: ["安装安全更新", "install security updates"], "policy-firewall": ["应用防火墙策略", "apply firewall policy"], windows: ["Windows 安全检查", "Windows check"], "windows-fix": ["Windows 安全修复", "Windows fix"], ssh: ["SSH 安全检查", "SSH check"], tools: ["检测组件状态", "tool status"], vuln: ["漏洞检查", "vulnerability check"], weblog: ["访问日志入侵检测", "web log check"], webshell: ["Webshell 扫描", "webshell scan"],
};

/** "file.agent.list" → "文件 · 浏览目录"; unknown codes are returned as is. */
/** The server's audit.SensitivePatterns (SQL LIKE, % only): deleting,
 * credentials and accounts, security and panel settings, restores and
 * rollbacks, commands run on hosts. Keep the two lists the same. */
export const SENSITIVE_PATTERNS = [
  "%delete%", "%remove%", "%purge%", "%uninstall%", "%rmdir%",
  "%password%", "%api_token%", "%token.create%", "user.%", "%grant%", "mfa.%",
  "security.policy%", "security.guard%", "security.tamper%", "security.whitelist%", "security.exception%", "security.host.%", "settings.panel_migration.%", "settings.panel_diagnostics.%", "%firewall%",
  "settings.%", "panel.%", "%restore%", "%rollback%",
  "%host_exec%", "ai.action.auto%", "%chmod%",
];

// The patterns hold only letters, "_", "." and "%", so "." is the one character to escape.
const sensitiveExpressions = SENSITIVE_PATTERNS.map((pattern) => new RegExp(`^${pattern.split("%").map((part) => part.split(".").join("\\.")).join(".*")}$`));

/** Whether an action is one worth a second look. */
export function isSensitiveAction(action: string) {
  const value = action.toLowerCase();
  return sensitiveExpressions.some((expression) => expression.test(value));
}

export function auditActionLabel(action: string) {
  const code = String(action || "");
  const named = namedActions[code];
  if (named) return pickLanguage(named[0], named[1]);
  let parts = code.split(".");
  if (parts[0] === "host_operation" && parts.length >= 3) parts = parts.slice(1);
  else if (parts[0] === "security" && parts[1] === "batch") {
    const job = securityJobs[parts.slice(2).join(".")];
    return job ? `${translate("auditFormat.security")} · ${localize(job[0], job[1])}` : code;
  }
  const area = areas[parts[0]];
  const rest = parts.slice(1).filter((part) => part !== "agent" && part !== "v8");
  const verb = verbs[rest.join(".")] || verbs[rest[rest.length - 1] || ""];
  if (!area || !verb) return code;
  const text = localize(verb[0], verb[1]);
  return text ? `${localize(area[0], area[1])} · ${text}` : localize(area[0], area[1]);
}

/** High-volume machine events hidden unless the operator asks for them. */
export const systemAuditActions = ["api.v8.request", "ws.v8.connect", "host.inventory.refresh"];
