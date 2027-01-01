// The assistant's conversation as data: messages and tool calls, what the
// model is sent, labels, and the transcript as Markdown.
import { INTERJECTION_TOOL, interjectionText } from "@/lib/ai-interject";
import { uiLocale } from "@/lib/formatters";
import { paperColors } from "@/lib/color-values";

type Role = "user" | "assistant" | "tool" | "note";

export interface ToolCall {
  toolName: string;
  status: string;
  host?: string;
  result?: unknown;
  /** Set after the user confirmed or rejected a pending action. */
  resolution?: "running" | "confirmed" | "rejected" | "failed" | "expired";
  /** When an approved action started running, for its timer. */
  since?: number;
  /** The change was put back with the undo button. */
  undone?: boolean;
}

export interface ChatItem {
  key: string;
  role: Role;
  content: string;
  pending?: boolean;
  status?: string;
  statusAt?: number;
  modelRound?: number;
  /** While the run waits for its model service: when it asks again, which run, which wait. */
  pauseUntil?: number;
  pauseRunId?: string;
  pauseCount?: number;
  tool?: ToolCall;
  reasoning?: string;
  startedAt?: number;
  firstTokenAt?: number;
  reasoningAt?: number;
  reasoningEndAt?: number;
  finishedAt?: number;
  /** Tokens this answer's turn used; estimated when the provider reported none. */
  tokens?: number;
  estimatedTokens?: boolean;
  /** Tokens this turn saved by sending a summary instead of older history. */
  savedContext?: number;
  /** The request ID of a failed turn, for its trace. */
  traceId?: string;
  /** The stored message (an answer, for its rating; a question, to go back to it). */
  messageId?: string;
  /** The turn this text was written in, for rating or going back before a reload. */
  requestId?: string;
  model?: string;
  failed?: boolean;
  /** For a stored tool card: how much of the answer had been written when it ran. */
  offset?: number;
  /** Screenshots sent with a user message (this session only). */
  images?: string[];
  /** A stored note its card already shows; kept only as a place in the turn. */
  silent?: boolean;
}

/** Shrinks a pasted or picked image to at most 1600px, as JPEG. */
export async function imageDataURL(file: File): Promise<string> {
  const source = await new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result || ""));
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(file);
  });
  const image = await new Promise<HTMLImageElement>((resolve, reject) => {
    const element = new Image();
    element.onload = () => resolve(element);
    element.onerror = () => reject(new Error("image"));
    element.src = source;
  });
  const scale = Math.min(1, 1600 / Math.max(image.width, image.height));
  const canvas = document.createElement("canvas");
  canvas.width = Math.max(1, Math.round(image.width * scale));
  canvas.height = Math.max(1, Math.round(image.height * scale));
  const context = canvas.getContext("2d");
  if (!context) return source;
  context.fillStyle = paperColors.paper;
  context.fillRect(0, 0, canvas.width, canvas.height);
  context.drawImage(image, 0, 0, canvas.width, canvas.height);
  return canvas.toDataURL("image/jpeg", 0.85);
}

export type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

let keySeed = 0;

export const nextKey = () => `m${Date.now().toString(36)}${(keySeed += 1)}`;

export function record(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : {};
}

export function toolLabel(name: string, tx: Tx) {
  const labels: Record<string, [string, string]> = {
    panel_overview: ["全局概览", "Fleet overview"],
    local_net_check: ["本机网络检查", "Network check from this computer"],
    local_screenshot: ["框选截图", "Screenshot of a region"],
    local_file_attach: ["本机文件", "File from this computer"],
    local_clipboard_read: ["读取剪贴板", "Read the clipboard"],
    local_open: ["打开工作现场", "Set up the workspace"],
    list_hosts: ["主机列表", "Host list"],
    host_metrics: ["实时指标", "Live metrics"],
    host_metrics_history: ["历史趋势", "Metric history"],
    host_diagnose: ["主机体检", "Host check-up"],
    host_exec: ["执行命令", "Run command"],
    host_service_logs: ["服务日志", "Service logs"],
    host_service_action: ["服务操作", "Service action"],
    list_alerts: ["告警", "Alerts"],
    list_tasks: ["任务", "Tasks"],
    list_audit: ["审计日志", "Audit log"],
    host_docker: ["Docker 状态", "Docker status"],
    memory_save: ["保存记忆", "Save memory"],
    market_search: ["搜索软件", "Search software"],
    market_check: ["软件兼容检查", "Software compatibility check"],
    market_install: ["安装软件", "Install software"],
    market_installed: ["已装软件", "Installed software"],
    port_mappings_list: ["端口映射", "Port mappings"],
    port_mapping_create: ["新建端口映射", "Create port mapping"],
    port_mapping_test: ["测试端口映射", "Test port mapping"],
    knowledge_search: ["检索知识库", "Search knowledge base"],
    knowledge_save: ["沉淀到知识库", "Save to knowledge base"],
    config_read: ["读取配置", "Read config"],
    config_edit: ["修改配置", "Edit config"],
    plan_submit: ["执行计划", "Run plan"],
    task_fanout: ["多台主机并行检查", "Check hosts in parallel"],
    agent_task: ["派出子 Agent", "Sub-agents"],
    host_job_start: ["后台任务", "Background job"],
    host_job_status: ["后台任务进度", "Job status"],
    host_job_stop: ["停止后台任务", "Stop job"],
    runbook_list: ["查看预案", "Runbooks"],
    runbook_save: ["保存预案", "Save runbook"],
    recent_changes: ["最近变更", "Recent changes"],
    config_restore: ["撤销修改", "Undo change"],
    schedule_task: ["新建定时任务", "Schedule task"],
    scheduled_tasks: ["定时任务", "Scheduled tasks"],
    alert_tuning: ["告警阈值评估", "Alert tuning"],
    alert_rule_save: ["告警规则", "Alert rule"],
    backup_status: ["备份状态", "Backup status"],
    backup_run_policy: ["执行备份", "Run backup"],
    security_overview: ["安全概览", "Security overview"],
    security_events: ["安全事件", "Security events"],
    security_report: ["安全扫描结果", "Security scan report"],
    security_scan: ["发起安全扫描", "Start security scan"],
    agent_versions: ["Agent 版本", "Agent versions"],
    agent_upgrade: ["升级 Agent", "Upgrade Agent"],
    probe_checks: ["拨测状态", "Probe checks"],
    probe_test: ["拨测", "Probe test"],
    probe_block_check: ["拦截检测", "Block check"],
    "file.write": ["写入文件", "Write file"],
    "file.delete": ["删除文件", "Delete file"],
    "file.mkdir": ["新建目录", "Create directory"],
    "file.move": ["移动文件", "Move file"],
    "host.info": ["主机信息", "Host info"],
    todo_update: ["任务进度", "Task progress"],
    "linux.host.info": ["主机信息", "Host info"],
    "linux.disk.usage": ["磁盘用量", "Disk usage"],
    "linux.log.read": ["读取日志", "Read log"],
    "linux.process.list": ["进程列表", "Process list"],
    "linux.service.list": ["服务列表", "Service list"],
    "service.status": ["服务状态", "Service status"],
    "service.restart": ["重启服务", "Restart service"],
    "docker.list": ["容器列表", "Container list"],
    "docker.logs": ["容器日志", "Container logs"],
    "docker.inspect": ["容器详情", "Container details"],
    "docker.stats": ["容器资源", "Container stats"],
    "docker.action": ["容器操作", "Container action"],
    "docker.container.list": ["容器列表", "Container list"],
    "docker.container.logs": ["容器日志", "Container logs"],
    "docker.container.status": ["容器状态", "Container status"],
    "docker.container.start": ["启动容器", "Start container"],
    "docker.container.stop": ["停止容器", "Stop container"],
    "docker.container.restart": ["重启容器", "Restart container"],
    "docker.container.remove": ["删除容器", "Remove container"],
    "docker.container.create": ["创建容器", "Create container"],
    "docker.image.list": ["镜像列表", "Image list"],
    "docker.compose.status": ["Compose 状态", "Compose status"],
    "docker.snapshot": ["Docker 快照", "Docker snapshot"],
    "cron.status": ["计划任务", "Cron status"],
    "cron.log": ["计划任务日志", "Cron log"],
    "website.create": ["创建网站", "Create website"],
    "website.update": ["修改网站", "Update website"],
    "website.delete": ["删除网站", "Delete website"],
    "app.install": ["安装应用", "Install app"],
    "app.upgrade": ["升级应用", "Upgrade app"],
    "app.rollback": ["回滚应用", "Roll back app"],
    "app.uninstall": ["卸载应用", "Uninstall app"],
    "portmap.list": ["端口映射", "Port mappings"],
    "portmap.create": ["新建端口映射", "Create port mapping"],
    "portmap.update": ["修改端口映射", "Update port mapping"],
    "portmap.delete": ["删除端口映射", "Delete port mapping"],
    "portmap.test": ["测试端口映射", "Test port mapping"],
    "metrics.summary": ["指标摘要", "Metrics summary"],
    file_browse: ["浏览文件", "Browse files"],
    file_manage: ["文件操作", "File action"],
    host_query: ["查询主机", "Query host"],
    host_change: ["修改主机", "Change host"],
    find_tools: ["查找工具", "Find tools"],
    web_search: ["联网搜索", "Web search"],
    web_fetch: ["读取网页", "Read web page"],
    project_write: ["保存项目", "Save project"],
    project_read: ["查看项目", "Read project"],
    project_deploy: ["部署到网站", "Deploy to website"],
    k8s_clusters: ["K8s 集群", "K8s clusters"],
    k8s_list: ["K8s 资源", "K8s resources"],
    k8s_diagnose: ["K8s 诊断", "K8s diagnosis"],
    k8s_logs: ["K8s 日志", "K8s logs"],
    k8s_files: ["K8s 文件", "K8s files"],
    k8s_apply_yaml: ["应用 YAML", "Apply YAML"],
    k8s_delete: ["删除 K8s 资源", "Delete K8s resource"],
    k8s_node_manage: ["K8s 节点操作", "K8s node action"],
    k8s_workload_action: ["K8s 工作负载操作", "K8s workload action"],
    k8s_delivery: ["K8s 交付状态", "K8s delivery"],
    k8s_release: ["K8s 发布", "K8s release"],
    k8s_build_run: ["K8s 镜像构建", "K8s image build"],
    k8s_blueprint_apply: ["K8s 蓝图", "K8s blueprint"],
    panel_api_catalog: ["面板接口目录", "Panel API catalog"],
    panel_api_read: ["读取面板接口", "Read panel API"],
    panel_api_batch: ["批量变更", "Batch changes"],
    panel_api_call: ["调用面板接口", "Call panel API"],
    "database.backup": ["备份数据库", "Back up database"],
    "database.create": ["创建数据库", "Create database"],
    "database.restore": ["恢复数据库", "Restore database"],
    "software.dependencies": ["软件依赖", "Software dependencies"],
    "software.detect": ["检测软件", "Detect software"],
    "software.info": ["软件信息", "Software info"],
    "software.install": ["安装软件", "Install software"],
    "software.plan": ["软件安装计划", "Software install plan"],
    "software.restart": ["重启软件", "Restart software"],
    "software.search": ["搜索软件", "Search software"],
    "software.start": ["启动软件", "Start software"],
    "software.stop": ["停止软件", "Stop software"],
    "software.uninstall": ["卸载软件", "Uninstall software"],
    "software.upgrade": ["升级软件", "Upgrade software"],
    "software.versions": ["软件版本", "Software versions"],
  };
  const label = labels[name];
  if (!label && name.startsWith("ext_")) return tx("外部工具 · {name}", "External tool · {name}", { name: name.split("__").slice(1).join("__") || name });
  return label ? tx(label[0], label[1]) : name;
}

export function statusLabel(status: string, tx: Tx) {
  const labels: Record<string, [string, string]> = {
    stopping: ["正在停止", "Stopping"],
    accepted: ["已发送", "Sent"],
    context_prepare: ["准备上下文", "Preparing context"],
    memory_loading: ["读取记忆", "Loading memory"],
    provider_resolving: ["选择模型", "Selecting the model"],
    light_model: ["简单问题，改用轻量模型回答", "A simple question: the light model answers"],
    fallback: ["主模型不可用，已切换备用模型", "Main model unavailable; using the backup model"],
    reconnecting: ["连接中断，正在接回。任务仍在面板上继续", "Connection dropped, reattaching. The task keeps running on the panel"],
    collecting_context: ["收集面板数据", "Collecting panel data"],
    context_ready: ["上下文就绪", "Context ready"],
    capability_check: ["检查能力", "Checking capabilities"],
    tools_running: ["准备工具", "Preparing tools"],
    provider_request: ["请求模型", "Calling the model"],
    provider_connect: ["等待模型响应", "Waiting for the model"],
    provider_first_byte: ["模型已响应，等待首字", "Model connected, waiting for the first token"],
    reasoning: ["深度思考中", "Thinking"],
    first_delta: ["正在回答", "Writing"],
    tool_preparing: ["正在准备调用工具", "Preparing a tool call"],
    tool_running: ["调用工具", "Using tools"],
    tool_plan: ["调用工具", "Using tools"],
    tool_execute: ["执行工具", "Running a tool"],
    verify: ["校验结果", "Verifying"],
    generating: ["正在回答", "Writing"],
    provider_retry: ["模型服务暂时出错，正在自动重试", "The model service hiccupped; retrying"],
    provider_paused: ["模型服务暂时不可用，等待后自动重试", "Model service unavailable; waiting to retry"],
    client_waiting: ["等待这台电脑上的客户端重新连接（请打开 Server Panel 客户端并保持登录）", "Waiting for the client on your computer to reconnect (open the Server Panel client and stay signed in)"],
    client_back: ["客户端已重新连接，继续执行", "The client is back; carrying on"],
    context_compacting: ["正在整理上下文", "Compacting the context"],
    rounds_extended: ["任务较长，继续执行", "Long task, carrying on"],
    task_continue: ["继续执行剩余步骤", "Carrying on with the remaining steps"],
    agents_started: ["子 Agent 正在工作，进度见工作面板", "Sub-agents at work; follow them in the work panel"],
    agents_finished: ["正在汇总子 Agent 的结果", "Summarizing sub-agent results"],
  };
  const label = labels[status];
  return label ? tx(label[0], label[1]) : tx("处理中", "Working");
}

// A stored result of an approved or declined card starts with this marker, so
// the transcript can put it back on the card instead of showing it as a message.
const autoNotePrefix = "[操作结果] ";

/** An error the panel reported inside the answer stream. */
export class ChatEventError extends Error {
  constructor(message: string, readonly requestId: string) {
    super(message);
  }
}

/** A card the user approves in a turn: which one, and how to report it. */
export interface V8AIConfirm { token: string; source: string; tool: string; hostId: string; noteOk: string; noteFailed: string }

/** The token that approves a card. A card read back from the conversation
 * keeps it under another name. */
export function cardToken(tool: ToolCall) {
  const data = record(tool.result);
  return String(data.confirmationToken || data.actionToken || data.clientToken || "");
}

/** The start of the message that carries client tool results to the model
 * (internal/ai/client_tools.go clientResultsPrefix). */
export const clientResultsPrefix = "（客户端工具结果：";

/** A client tool card once the client answered it: ran, skipped or failed. */
export function settleClientCard(tool: ToolCall, result: { ok: boolean; content?: string; error?: string; image?: string }): ToolCall {
  const previous = record(tool.result);
  const skipped = result.error === "refused" || result.error === "unavailable";
  const output = result.content || (result.image ? "[screenshot]" : "");
  return {
    ...tool,
    resolution: result.ok ? "confirmed" : skipped ? "rejected" : "failed",
    since: undefined,
    result: { ...previous, ...(result.ok ? { output } : { error: result.error || "failed" }) },
  };
}

/** Read back from a stored client results message: each block settles the
 * oldest open card of its tool. */
function resolveClientResults(items: ChatItem[], content: string) {
  const blocks = content.split(/\n\n(?=工具 )/).filter((block) => block.startsWith("工具 "));
  for (const block of blocks) {
    const match = block.match(/^工具 ([a-z_]+)(?: 的结果：|：)([\s\S]*)$/);
    if (!match) continue;
    const target = items.find((item) => item.tool?.status === "client_pending" && !item.tool.resolution && item.tool.toolName === match[1]);
    if (!target?.tool) continue;
    const body = match[2];
    const fenced = body.match(/```\n([\s\S]*?)\n```/);
    if (fenced) target.tool = settleClientCard(target.tool, { ok: true, content: fenced[1] });
    else if (/^用户框选的截图/.test(body)) target.tool = settleClientCard(target.tool, { ok: true, image: "stored" });
    else target.tool = settleClientCard(target.tool, { ok: false, error: /^用户拒绝了|^客户端不在线/.test(body) ? "refused" : body.split("。", 1)[0].slice(0, 200) });
  }
}

// What the panel writes into a conversation when one of its changes is
// approved, declined or expired from the waiting list (internal/ai/confirmations.go).
// It is stored as a user row for the model, but the user did not type it.
const waitingNotePattern = /^（(?:用户在「待我确认」里(?:批准|拒绝)了：|这项修改等待确认超过 24 小时，已自动取消，没有执行：)[\s\S]*）$/;

/** Settles the card a waiting-list decision answered and returns the note to
 * show in its place. */
export function resolveWaitingNote(items: ChatItem[], content: string): string {
  const body = content.slice(1, -1);
  const approved = body.startsWith("用户在「待我确认」里批准了：");
  const rejected = body.startsWith("用户在「待我确认」里拒绝了：");
  let detail = body.slice(body.indexOf("：") + 1);
  let error: string | undefined;
  if (approved) {
    const failedAt = detail.lastIndexOf("。执行失败：");
    const doneAt = detail.lastIndexOf("。已执行");
    if (failedAt >= 0) {
      error = detail.slice(failedAt + "。执行失败：".length);
      detail = detail.slice(0, failedAt);
    } else if (doneAt >= 0) detail = detail.slice(0, doneAt);
  }
  const open = items.filter((item) => item.tool?.status === "confirmation_required" && !item.tool.resolution);
  const target = [...open].reverse().find((item) => {
    const summary = String(record(item.tool?.result).summary || "").split("\n", 1)[0];
    return summary && detail.startsWith(summary.slice(0, 60));
  }) || (open.length === 1 ? open[0] : undefined);
  if (target?.tool) {
    const previous = record(target.tool.result);
    target.tool = approved
      ? { ...target.tool, resolution: error ? "failed" : "confirmed", result: { hostId: previous.hostId, summary: previous.summary, status: error ? "failed" : "success", ...(error ? { error } : {}) } }
      : { ...target.tool, resolution: rejected ? "rejected" : "expired" };
  }
  return body.replace(/^用户/, "");
}

/** Rebuilds the visible transcript from persisted conversation rows. A
 * regenerated answer replaces its turn on the server, so a question asked
 * twice is shown twice, with both answers. */
export function transcriptFromMessages(rows: Array<Record<string, unknown>>): ChatItem[] {
  const items: ChatItem[] = [];
  for (const row of rows) {
    const role = String(row.role || "");
    const content = typeof row.content === "string" ? row.content : JSON.stringify(row.content ?? "");
    if (role === "tool") {
      try {
        const parsed = record(JSON.parse(content));
        const offset = typeof parsed.offset === "number" && parsed.offset >= 0 ? parsed.offset : undefined;
        items.push({ key: nextKey(), role: "tool", content: "", offset, tool: { toolName: String(parsed.toolName || "tool"), status: String(parsed.status || "success"), host: String(parsed.host || ""), result: parsed.result } });
      } catch {
        /* a malformed tool row is skipped rather than shown as raw JSON */
      }
    } else if (role === "user" && content.startsWith("[scope-change] ")) {
      for (const item of items) if (item.tool?.status === "confirmation_required" && !item.tool.resolution) item.tool = { ...item.tool, resolution: "expired" };
      items.push({ key: nextKey(), role: "note", content: content.slice("[scope-change] ".length) });
    } else if (role === "user" && waitingNotePattern.test(content)) {
      items.push({ key: nextKey(), role: "note", content: resolveWaitingNote(items, content) });
    } else if (role === "user" && content.startsWith(clientResultsPrefix)) {
      resolveClientResults(items, content);
    } else if (role === "user" && content.startsWith(autoNotePrefix)) {
      for (const block of content.split(/\n\n(?=\[操作结果\] )/)) {
        const note = block.slice(autoNotePrefix.length).split("\n", 1)[0];
        const settled = resolveFromNote(items, note, block);
        items.push({ key: nextKey(), role: "note", content: note, silent: settled });
      }
    } else if (role === "user") {
      items.push({ key: nextKey(), role: "user", content, messageId: typeof row.id === "string" && row.id ? row.id : undefined, images: Array.isArray(row.images) ? row.images.filter((value): value is string => typeof value === "string" && value.startsWith("data:image/")) : undefined });
    } else if (role === "assistant") {
      const model = typeof row.model === "string" ? row.model : undefined;
      const messageId = typeof row.id === "string" && row.id ? row.id : undefined;
      // The answer is stored once; tool rows remember where in it they ran,
      // so the turn is laid out in the order it was written.
      let first = items.length;
      while (first > 0 && items[first - 1].role === "tool") first -= 1;
      const tools = items.splice(first);
      let cursor = 0;
      for (const tool of tools) {
        const at = Math.min(Math.max(tool.offset ?? 0, cursor), content.length);
        const text = content.slice(cursor, at).trim();
        if (text) items.push({ key: nextKey(), role: "assistant", content: text, model, messageId });
        items.push(tool);
        cursor = at;
      }
      const rest = content.slice(cursor).trim();
      if (rest || !tools.length) items.push({ key: nextKey(), role: "assistant", content: tools.length ? rest : content, model, messageId });
      const last = items[items.length - 1];
      if (last?.role === "assistant" && typeof row.tokens === "number" && row.tokens > 0) last.tokens = row.tokens;
    }
  }
  // A card whose token ran out can no longer be approved.
  const now = Date.now();
  for (const item of items) {
    const tool = item.tool;
    if (!tool || tool.status !== "confirmation_required" || tool.resolution) continue;
    const expires = Date.parse(String(record(tool.result).expiresAt || ""));
    if (Number.isFinite(expires) && expires < now) item.tool = { ...tool, resolution: "expired" };
  }
  return items;
}

/** The output stored with a result, when it is whole enough to read back. */
function storedResult(block: string): unknown {
  const fenced = block.match(/```\n([\s\S]*?)\n```/);
  if (!fenced) return undefined;
  try {
    return JSON.parse(fenced[1]);
  } catch {
    return fenced[1];
  }
}

/** A stored note ("已执行：…" / "执行失败：…" / "已拒绝：…") settles the pending
 * card it reports on, so a reloaded conversation shows what happened on the
 * card and does not offer it again. True when a card now shows it. */
function resolveFromNote(items: ChatItem[], note: string, block = ""): boolean {
  const detail = note.replace(/^[^：:]*[：:]\s*/, "");
  if (/^(已撤销|Undone)/.test(note)) {
    const changed = [...items].reverse().find((item) => item.tool && undoTargets(item.tool).some((target) => target.path === detail));
    if (changed?.tool) changed.tool = { ...changed.tool, undone: true };
    return false;
  }
  const failed = /^(执行失败|Failed)/.test(note);
  const rejected = /^(已拒绝|Rejected)/.test(note);
  const open = items.filter((item) => item.tool?.status === "confirmation_required" && !item.tool.resolution);
  const target = [...open].reverse().find((item) => {
    const summary = String(record(item.tool?.result).summary || "").split("\n", 1)[0];
    return summary && detail.startsWith(summary.slice(0, 60));
  }) || open[open.length - 1];
  if (!target?.tool) return false;
  const previous = record(target.tool.result);
  // The line after the note reads "<outcome>: <error>".
  const error = failed ? block.split("\n")[1]?.replace(/^[^：:]*[：:]\s*/, "") : undefined;
  target.tool = {
    ...target.tool,
    resolution: rejected ? "rejected" : failed ? "failed" : "confirmed",
    result: rejected ? previous : { hostId: previous.hostId, summary: previous.summary, status: failed ? "failed" : "success", result: storedResult(block), ...(error ? { error } : {}), ...(failed || rejected ? {} : storedChange(block)) },
  };
  return true;
}

/** The model-facing history: only finished user/assistant turns, bounded. */
export function historyForModel(items: ChatItem[], limit = 30) {
  const turns: Array<{ role: string; content: string }> = [];
  // What the tools found in earlier turns travels with the answer, so a
  // follow-up ("继续") builds on that evidence instead of collecting it again.
  const evidence = items.filter((item) => item.role === "tool" && item.tool && item.tool.toolName !== INTERJECTION_TOOL && item.tool.status === "success" && item.tool.result !== undefined);
  const recent = new Set(evidence.slice(-10));
  for (const item of items) {
    // What the person said while a turn worked is their message (DA7.5).
    if (item.tool?.toolName === INTERJECTION_TOOL) {
      const said = interjectionText(item.tool.result);
      if (said) turns.push({ role: "user", content: said });
      continue;
    }
    if (item.role === "tool" && recent.has(item) && item.tool) {
      const host = item.tool.host ? `@${item.tool.host}` : "";
      const note = `[已获取 ${item.tool.toolName}${host}] ${resultText(item.tool.result).replace(/\s+/g, " ").slice(0, 500)}`;
      const previous = turns[turns.length - 1];
      if (previous?.role === "assistant") previous.content = `${previous.content}\n${note}`;
      else turns.push({ role: "assistant", content: note });
      continue;
    }
    if (item.role === "tool" && (item.tool?.status === "confirmation_required" || item.tool?.status === "client_pending") && item.tool.resolution && item.tool.resolution !== "running") {
      // What became of a card: the model must not take it as still waiting.
      const label = String(record(item.tool.result).summary || item.tool.toolName).split("\n", 1)[0].slice(0, 120);
      const outcome = item.tool.resolution === "confirmed" ? "ran" : item.tool.resolution === "failed" ? "failed" : item.tool.resolution === "rejected" ? "rejected by the user, not run" : "expired, not run";
      const body = item.tool.resolution === "confirmed" || item.tool.resolution === "failed" ? `\n${resultText(item.tool.result).replace(/\s+/g, " ").slice(0, 500)}` : "";
      turns.push({ role: "user", content: `${autoNotePrefix}${outcome}：${label}${body}` });
      continue;
    }
    if ((item.role !== "user" && item.role !== "assistant" && item.role !== "note") || item.silent || item.pending || item.failed || !item.content.trim()) continue;
    const role = item.role === "assistant" ? "assistant" : "user";
    const previous = turns[turns.length - 1];
    // An answer written around tool calls is one assistant turn.
    if (role === "assistant" && previous?.role === "assistant") previous.content = `${previous.content}\n\n${item.content}`;
    else turns.push({ role, content: role === "assistant" ? displayText(item.content) : item.content });
  }
  return turns.map((turn) => ({ role: turn.role, content: turn.role === "assistant" ? turn.content.slice(0, 7000) : turn.content })).slice(-limit);
}

export function resultText(value: unknown): string {
  const data = record(value);
  if (typeof data.error === "string" && data.error) return data.error;
  for (const key of ["output", "report", "statusAfter"]) {
    if (typeof data[key] === "string" && (data[key] as string).trim()) return data[key] as string;
  }
  const nested = record(data.result);
  for (const key of ["output", "report"]) {
    if (typeof nested[key] === "string" && (nested[key] as string).trim()) return nested[key] as string;
  }
  try {
    return JSON.stringify(typeof data.status === "string" && "result" in data ? data.result : value, null, 2);
  } catch {
    return String(value ?? "");
  }
}

/* ---------- message parts ---------- */

/** What the server said after a confirmed change ran (plan A6): the check
 * and whether it can be undone. It travels in the result note as plain
 * lines, so a reloaded chat still knows. */
export function storedChange(block: string): { change?: Record<string, unknown> } {
  const check = block.match(/改动后的检查：(没有)?通过\s*(.*)/);
  const undoable = block.match(/一键撤销（(.*)）。变更编号：([0-9a-f]+(?:-[0-9a-f]+)+)/);
  const reason = block.match(/这次修改不能一键撤销：(.+)/);
  if (!check && !undoable && !reason) return {};
  const change: Record<string, unknown> = {};
  if (check) Object.assign(change, { verified: !check[1], ...((check[2] || "").trim() ? { verification: (check[2] || "").trim() } : {}) });
  if (undoable) Object.assign(change, { changeId: undoable[2], undo: { available: true, summary: undoable[1] } });
  else if (reason) change.undo = { available: false, reason: reason[1].trim() };
  return { change };
}

/** The check and undo facts of a change, wherever the result carries them:
 * on the card for an approved change, on the result for an automatic one. */
export function changeFacts(tool: ToolCall): { verified?: boolean; verification?: string; undoReason?: string } {
  const outcome = record(tool.result);
  const facts = outcome.change ? record(outcome.change) : outcome;
  const undo = record(facts.undo);
  return {
    ...(typeof facts.verified === "boolean" ? { verified: facts.verified } : {}),
    ...(typeof facts.verification === "string" && facts.verification ? { verification: facts.verification } : {}),
    ...(undo.available === false && typeof undo.reason === "string" ? { undoReason: undo.reason } : {}),
  };
}

/** What a finished change can put back: a change the server recorded (by
 * its id), or, in older chats, the files a config_edit changed with what is
 * needed to put each one back. */
export interface UndoTarget { hostId: string; path: string; backup?: string; created?: boolean; changeId?: string }

export function undoTargets(tool: ToolCall): UndoTarget[] {
  const outcome = record(tool.result);
  const auto = outcome.autoApproved === true && tool.status === "success";
  if (tool.undone || (tool.resolution !== "confirmed" && !auto)) return [];
  const recorded = (value: Record<string, unknown>): UndoTarget | null => {
    const undo = record(value.undo);
    return typeof value.changeId === "string" && undo.available === true ? { changeId: value.changeId, hostId: String(value.hostId || outcome.hostId || ""), path: String(undo.summary || tool.toolName) } : null;
  };
  const own = recorded(outcome.change ? record(outcome.change) : outcome);
  if (own) return [own];
  const inner = auto && !outcome.result ? outcome : record(outcome.result);
  if ((tool.toolName === "plan_submit" || tool.toolName === "panel_api_batch") && Array.isArray(inner.steps)) {
    const steps = (inner.steps as unknown[]).map(record).map(recorded).filter((item): item is UndoTarget => item !== null);
    if (steps.length) return steps;
  }
  if (outcome.change || typeof outcome.changeId === "string") return [];
  const fromEdit = (value: Record<string, unknown>): UndoTarget | null => {
    if (value.verified !== true || typeof value.path !== "string") return null;
    if (typeof value.backup === "string" && value.backup) return { hostId: String(value.hostId || outcome.hostId || ""), path: value.path, backup: value.backup };
    if (value.created === true) return { hostId: String(value.hostId || outcome.hostId || ""), path: value.path, created: true };
    return null;
  };
  if (tool.toolName === "config_edit") {
    const target = fromEdit(inner);
    return target ? [target] : [];
  }
  if ((tool.toolName === "plan_submit" || tool.toolName === "panel_api_batch") && Array.isArray(inner.steps)) {
    return (inner.steps as unknown[]).map(record).filter((step) => step.tool === "config_edit" && step.status === "success").map((step) => fromEdit(record(step.result))).filter((item): item is UndoTarget => item !== null);
  }
  return [];
}

// The server ends a turn that produced a confirmation card with this line
// (the model reads it too). The card itself shows whether the action waits,
// ran or was rejected, so the line is not shown, also in older chats.
const PENDING_LINE = "已生成待确认的操作，请在上方卡片中核对后点击「确认执行」；执行结果会自动发回给我继续分析。";

/** Tool calls some models wrote out as text, in chats from before the server
 * caught them. */
const toolMarkup = /<\s*[｜|]+\s*(?:DSML|tool▁)[\s\S]*$|<tool_call>[\s\S]*?(?:<\/tool_call>|$)/g;

export function displayText(content: string) {
  const cleaned = content.includes(PENDING_LINE) ? content.split(PENDING_LINE).join("") : content;
  return cleaned.includes("<") ? cleaned.replace(toolMarkup, "").trim() : cleaned.trim() === cleaned ? cleaned : cleaned.trim();
}

export function tokenLabel(value: number) {
  if (value >= 1_000_000) return `${(value / 1_000_000).toFixed(1)}M`;
  if (value >= 1000) return `${(value / 1000).toFixed(1)}k`;
  return String(value);
}

/** The conversation as Markdown, for keeping a record of how a problem was
 * handled: questions, answers, and each tool call with its outcome. */
export function transcriptMarkdown(title: string, items: ChatItem[], tx: Tx, hostName: (id?: string) => string, exportedAt = new Date()) {
  const lines: string[] = [`# ${title || tx("AI 对话", "AI conversation")}`, "", `> ${tx("导出时间", "Exported")}: ${exportedAt.toLocaleString(uiLocale())}`, ""];
  // Each turn's answer gets its own heading, so it does not read as part of
  // the question (acceptance 2026-11-23, bug 12).
  let answered = true;
  for (const item of items) {
    if (item.role === "user") {
      lines.push(`## ${tx("提问", "Question")}`, "", item.content, "");
      answered = false;
    } else if (item.role === "assistant") {
      const text = displayText(item.content);
      if (text && !answered) {
        lines.push(`## ${tx("回答", "Answer")}`, "");
        answered = true;
      }
      if (text) lines.push(text, "");
    } else if (item.role === "note" && !item.silent) {
      lines.push(`> ${item.content}`, "");
    } else if (item.role === "tool" && item.tool) {
      const tool = item.tool;
      const data = record(tool.result);
      const host = hostName(String(data.hostId || tool.host || ""));
      const state = tool.resolution === "confirmed" ? tx("已确认执行", "approved") : tool.resolution === "rejected" ? tx("已拒绝", "rejected") : tool.resolution === "expired" ? tx("已失效", "expired") : tool.status === "confirmation_required" ? tx("待确认", "awaiting approval") : tool.status === "failed" || tool.resolution === "failed" ? tx("失败", "failed") : tx("完成", "done");
      lines.push(`> **${toolLabel(tool.toolName, tx)}**${host ? ` · ${host}` : ""} · ${state}`);
      const summary = typeof data.summary === "string" ? data.summary : "";
      if (summary) lines.push(">", ...summary.split("\n").map((line) => `>     ${line}`));
      lines.push("");
    }
  }
  return lines.join("\n").replace(/\n{3,}/g, "\n\n").trim() + "\n";
}

/** The key an answer's rating is kept under: its stored ID, or its turn's. */
export function ratingKey(item: Pick<ChatItem, "messageId" | "requestId">): string {
  return item.messageId || (item.requestId ? `request:${item.requestId}` : "");
}
