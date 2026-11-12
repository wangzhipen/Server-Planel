import { uiLocale } from "@/lib/formatters";
import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode } from "react";
import {
  ArrowDown,
  ArrowUp,
  Bot,
  Brain,
  FastForward,
  Check,
  ChevronDown,
  Circle,
  CircleCheck,
  ListChecks,
  ChevronRight,
  Copy,
  FileDown,
  FileText,
  Globe2,
  ImagePlus,
  Loader2,
  MessageSquarePlus,
  PanelLeftClose,
  PanelLeftOpen,
  Pencil,
  Plus,
  RefreshCw,
  RotateCcw,
  Search,
  Server,
  SlidersHorizontal,
  ShieldAlert,
  ShieldCheck,
  Shrink,
  Sparkles,
  Square,
  ThumbsDown,
  ThumbsUp,
  Trash2,
  Wrench,
  Undo2,
  X,
  Zap,
  BookMarked,
  ClipboardPaste,
} from "lucide-react";
import { providerID, providerIsEnabled, providerModel, selectAIProvider, v8Api, type V8AIChatRequest } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { MenuItem, MenuLabel, MenuSeparator, Popover } from "@/components/ui/popover";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { AIMessageContent } from "@/components/ai-message";
import { ProjectActions } from "@/components/ai-project";
import { AIModelConfigDialog, type RosterModel } from "@/components/ai-model-config";
import { AIUsageSidebar } from "@/components/ai-usage-panel";
import { ReasoningEffortPicker, supportedReasoningEffort, type ReasoningEffort, type ReasoningCapability } from "@/components/reasoning-effort-picker";
import { AIOpsCenter } from "@/components/ai-ops-center";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { type SSEMessage } from "@/lib/sse";
import { cancelRun, followRun as watchRun, newRunId, RunUnreachable } from "@/lib/ai-run";
import { formatTimestamp } from "@/lib/formatters";
import { effectiveMode, formatElapsed, greetingPart, groupByDate, traitsFor, modelWaitState, type ChatMode, type DateBucket, type ModelTraits } from "@/lib/ai-chat";
import { cn } from "@/lib/utils";
import { isDesktop } from "@/lib/desktop";
import { appPath, hostIdFromPath, routeFromPath, type RouteKey } from "@/app/routes";
import { copyText as copyToClipboard } from "@/lib/clipboard";
import { askPrompts, onAskAI, takeAskAI, type AskAIRequest } from "@/lib/ask-ai";
import { PromptFillDialog, PromptLibraryDialog, PromptMenu, filterPrompts, markUsed, slashQuery, usePrompts, type SavedPrompt } from "@/components/ai-prompts";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Textarea } from "@/components/ui/textarea";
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

interface ChatItem {
  key: string;
  role: Role;
  content: string;
  pending?: boolean;
  status?: string;
  statusAt?: number;
  modelRound?: number;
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
  /** The stored answer this text belongs to, for its rating. */
  messageId?: string;
  /** The turn this answer was written in, for rating it before a reload. */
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
async function imageDataURL(file: File): Promise<string> {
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

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

let keySeed = 0;
const nextKey = () => `m${Date.now().toString(36)}${(keySeed += 1)}`;

function record(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : {};
}

export function toolLabel(name: string, tx: Tx) {
  const labels: Record<string, [string, string]> = {
    panel_overview: ["全局概览", "Fleet overview"],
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
    panel_api_catalog: ["面板接口目录", "Panel API catalog"],
    panel_api_read: ["读取面板接口", "Read panel API"],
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

function statusLabel(status: string, tx: Tx) {
  const labels: Record<string, [string, string]> = {
    stopping: ["正在停止", "Stopping"],
    accepted: ["已发送", "Sent"],
    context_prepare: ["准备上下文", "Preparing context"],
    memory_loading: ["读取记忆", "Loading memory"],
    provider_resolving: ["选择模型", "Selecting the model"],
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
    rounds_extended: ["任务较长，继续执行", "Long task, carrying on"],
    task_continue: ["继续执行剩余步骤", "Carrying on with the remaining steps"],
  };
  const label = labels[status];
  return label ? tx(label[0], label[1]) : tx("处理中", "Working");
}

// A stored result of an approved or declined card starts with this marker, so
// the transcript can put it back on the card instead of showing it as a message.
const autoNotePrefix = "[操作结果] ";
/** An error the panel reported inside the answer stream. */
class ChatEventError extends Error {
  constructor(message: string, readonly requestId: string) {
    super(message);
  }
}

/** A card the user approves in a turn: which one, and how to report it. */
interface V8AIConfirm { token: string; source: string; tool: string; hostId: string; noteOk: string; noteFailed: string }

/** The token that approves a card. A card read back from the conversation
 * keeps it under another name. */
function cardToken(tool: ToolCall) {
  const data = record(tool.result);
  return String(data.confirmationToken || data.actionToken || "");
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
    } else if (role === "user" && content.startsWith(autoNotePrefix)) {
      for (const block of content.split(/\n\n(?=\[操作结果\] )/)) {
        const note = block.slice(autoNotePrefix.length).split("\n", 1)[0];
        const settled = resolveFromNote(items, note, block);
        items.push({ key: nextKey(), role: "note", content: note, silent: settled });
      }
    } else if (role === "user") {
      items.push({ key: nextKey(), role: "user", content, images: Array.isArray(row.images) ? row.images.filter((value): value is string => typeof value === "string" && value.startsWith("data:image/")) : undefined });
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
    result: rejected ? previous : { hostId: previous.hostId, summary: previous.summary, status: failed ? "failed" : "success", result: storedResult(block), ...(error ? { error } : {}) },
  };
  return true;
}

/** The model-facing history: only finished user/assistant turns, bounded. */
export function historyForModel(items: ChatItem[], limit = 30) {
  const turns: Array<{ role: string; content: string }> = [];
  // What the tools found in earlier turns travels with the answer, so a
  // follow-up ("继续") builds on that evidence instead of collecting it again.
  const evidence = items.filter((item) => item.role === "tool" && item.tool && item.tool.status === "success" && item.tool.result !== undefined);
  const recent = new Set(evidence.slice(-10));
  for (const item of items) {
    if (item.role === "tool" && recent.has(item) && item.tool) {
      const host = item.tool.host ? `@${item.tool.host}` : "";
      const note = `[已获取 ${item.tool.toolName}${host}] ${resultText(item.tool.result).replace(/\s+/g, " ").slice(0, 500)}`;
      const previous = turns[turns.length - 1];
      if (previous?.role === "assistant") previous.content = `${previous.content}\n${note}`;
      else turns.push({ role: "assistant", content: note });
      continue;
    }
    if (item.role === "tool" && item.tool?.status === "confirmation_required" && item.tool.resolution && item.tool.resolution !== "running") {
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

function resultText(value: unknown): string {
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

/* ---------- preferences ---------- */

interface Prefs {
  providerId?: string;
  model?: string;
  mode?: ChatMode;
  reasoningEfforts?: Record<string, ReasoningEffort | "">;
  memory?: boolean;
  sidebar?: boolean;
  autonomy?: "confirm" | "auto";
}
const prefsKey = "server-panel-ai-prefs-v1";
function readPrefs(): Prefs {
  try {
    return JSON.parse(window.localStorage.getItem(prefsKey) || "{}") as Prefs;
  } catch {
    return {};
  }
}
function writePrefs(patch: Prefs) {
  try {
    window.localStorage.setItem(prefsKey, JSON.stringify({ ...readPrefs(), ...patch }));
  } catch {
    /* preferences only */
  }
}

/** The element's current size (0 until measured). */
function useElementSize(ref: React.RefObject<HTMLElement | null>) {
  const [size, setSize] = useState({ width: 0, height: 0 });
  useEffect(() => {
    const node = ref.current;
    if (!node || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(([entry]) => setSize({ width: Math.round(entry.contentRect.width), height: Math.round(entry.contentRect.height) }));
    observer.observe(node);
    return () => observer.disconnect();
  }, [ref]);
  return size;
}

/** Re-renders every `interval` ms while active (for live timers). */
function useNow(active: boolean, interval = 100) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) return;
    setNow(Date.now());
    const timer = window.setInterval(() => setNow(Date.now()), interval);
    return () => window.clearInterval(timer);
  }, [active, interval]);
  return now;
}

/* ---------- message parts ---------- */

/** Files a confirmed config_edit (alone or inside a plan) changed, with what
 * is needed to put each one back. */
export interface UndoTarget { hostId: string; path: string; backup?: string; created?: boolean }

export function undoTargets(tool: ToolCall): UndoTarget[] {
  const outcome = record(tool.result);
  const auto = outcome.autoApproved === true && tool.status === "success";
  if (tool.undone || (tool.resolution !== "confirmed" && !auto)) return [];
  const inner = auto && !outcome.result ? outcome : record(outcome.result);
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
  if (tool.toolName === "plan_submit" && Array.isArray(inner.steps)) {
    return (inner.steps as unknown[]).map(record).filter((step) => step.tool === "config_edit" && step.status === "success").map((step) => fromEdit(record(step.result))).filter((item): item is UndoTarget => item !== null);
  }
  return [];
}

/** The long-task checklist the model keeps (todo_update). */
function TaskChecklist({ tool, tx, live }: { tool: ToolCall; tx: Tx; live: boolean }) {
  const data = record(tool.result);
  const items = (Array.isArray(data.items) ? data.items : []).map((item) => record(item));
  const done = items.filter((item) => item.status === "done" || item.status === "skipped").length;
  return (
    <div className="w-full max-w-2xl rounded-xl border border-border/70 bg-muted/30 px-3 py-2.5 text-xs">
      <div className="flex items-center gap-2">
        <ListChecks className="h-3.5 w-3.5 shrink-0 text-primary" />
        <span className="font-medium">{tx("任务进度", "Task progress")}</span>
        <span className="ml-auto text-muted-foreground">{tx("{done}/{total} 已完成", "{done}/{total} done", { done, total: items.length })}</span>
      </div>
      <div className="mt-2 h-1 overflow-hidden rounded-full bg-border/60"><div className="h-full rounded-full bg-primary transition-all" style={{ width: `${items.length ? (done / items.length) * 100 : 0}%` }} /></div>
      <ol className="mt-2 space-y-1">
        {items.map((item, index) => {
          const status = String(item.status || "pending");
          return (
            <li key={index} className="flex items-start gap-2">
              {status === "done" ? <CircleCheck className="mt-0.5 h-3.5 w-3.5 shrink-0 text-success" /> : status === "in_progress" && live ? <Loader2 className="mt-0.5 h-3.5 w-3.5 shrink-0 animate-spin text-primary" /> : <Circle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-muted-foreground/60" />}
              <span className={cn("min-w-0 break-words", status === "done" ? "text-muted-foreground" : status === "skipped" ? "text-muted-foreground line-through" : status === "in_progress" ? "font-medium text-foreground" : "text-foreground/80")}>{String(item.title || "")}</span>
            </li>
          );
        })}
      </ol>
    </div>
  );
}

function ToolCard({ tool, hostName, tx, now, onConfirm, onReject, onUndo, onAsk, busy }: { onAsk?: (text: string) => void; tool: ToolCall; hostName: (id?: string) => string; tx: Tx; now: number; onConfirm: (tool: ToolCall) => void; onReject: (tool: ToolCall) => void; onUndo?: (tool: ToolCall, targets: UndoTarget[]) => void; busy: boolean }) {
  const undo = onUndo ? undoTargets(tool) : [];
  const [open, setOpen] = useState(false);
  const data = record(tool.result);
  const pending = tool.status === "confirmation_required" && !tool.resolution;
  const running = tool.resolution === "running";
  const failed = tool.status === "failed" || tool.resolution === "failed";
  const stopped = failed && /^(已停止|Stopped)$|用户中止/.test(String(data.error || ""));
  const summary = typeof data.summary === "string" ? data.summary : "";
  const command = typeof data.command === "string" ? data.command : "";
  const exitCode = typeof data.exitCode === "number" ? data.exitCode : undefined;
  const text = pending || running ? "" : (failed && typeof data.detail === "string" && data.detail) || resultText(tool.result);
  const hostLabel = hostName(String(data.hostId || tool.host || ""));
  const destructive = String(data.risk || "").toUpperCase() === "L3";
  const firstLine = summary.split("\n", 1)[0];
  return (
    // Cards sit at the left like the answer text: as wide as their title
    // while folded, at most a readable column when opened or awaiting approval.
    <div className={cn("min-w-0 rounded-xl border text-xs", open || pending ? "w-full max-w-2xl" : "w-fit min-w-[16rem] max-w-[min(100%,36rem)]", pending ? (destructive ? "border-destructive/60 bg-destructive/5" : "border-warning/50 bg-warning/5") : failed ? "border-destructive/40 bg-destructive/5" : "border-border/70 bg-muted/30")}>
      <PlainButton type="button" className="flex w-full items-center gap-2 px-3 py-2 text-left" onClick={() => setOpen((value) => !value)} aria-expanded={open}>
        {pending ? <ShieldAlert className="h-3.5 w-3.5 shrink-0 text-warning" /> : running ? <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-primary" /> : failed ? <X className="h-3.5 w-3.5 shrink-0 text-destructive" /> : <Wrench className="h-3.5 w-3.5 shrink-0 text-primary" />}
        <span className="font-medium">{toolLabel(tool.toolName, tx)}</span>
        {hostLabel && <span className="truncate text-muted-foreground">· {hostLabel}</span>}
        {/* A long command is cut here (full text when opened) so it never
            widens the card past its column. */}
        {command && !pending && <code className="min-w-0 max-w-[18rem] truncate rounded bg-background/70 px-1.5 py-0.5 font-mono text-micro" title={command}>{command}</code>}
        <span className="ml-auto flex shrink-0 items-center gap-2">
          {exitCode !== undefined && <Badge variant={exitCode === 0 ? "success" : "warning"}>exit {exitCode}</Badge>}
          {data.autoApproved === true && <Badge variant="secondary">{tx("自动执行", "Ran automatically")}</Badge>}
          {pending && destructive && <Badge variant="danger">{tx("高危 L3", "High risk L3")}</Badge>}
          {pending ? <Badge variant="warning">{tx("待确认", "Needs approval")}</Badge> : running ? <Badge variant="secondary">{tx("执行中 {time}", "Running {time}", { time: formatElapsed(Math.max(0, now - (tool.since || now))) })}</Badge> : tool.undone ? <Badge variant="secondary">{tx("已撤销", "Undone")}</Badge> : tool.resolution === "expired" ? <Badge variant="secondary">{tx("已失效", "Expired")}</Badge> : tool.resolution === "rejected" ? <Badge variant="secondary">{tx("已拒绝", "Rejected")}</Badge> : failed ? (stopped ? <Badge variant="secondary">{tx("已停止", "Stopped")}</Badge> : <Badge variant="danger">{tx("失败", "Failed")}</Badge>) : tool.toolName === "host_job_start" ? <Badge variant="secondary">{tx("已在后台启动", "Started")}</Badge> : <Badge variant="success">{tx("完成", "Done")}</Badge>}
          {!pending && !running && (open ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />)}
        </span>
      </PlainButton>
      {!pending && firstLine && (running || tool.resolution) && <p className="truncate border-t border-border/50 px-3 py-1.5 text-muted-foreground" title={firstLine}>{firstLine}</p>}
      {pending && (
        <div className="space-y-2 border-t border-warning/30 px-3 py-2.5">
          <pre className="max-h-96 overflow-auto whitespace-pre-wrap break-words rounded-lg bg-background/80 p-2 font-mono text-micro leading-5"><DiffText text={summary || tool.toolName} /></pre>
          {destructive && <p className="font-medium text-destructive">{tx("高危操作：可能删除数据、中断服务或断开连接，且难以恢复。请逐字核对，确认时还需二次确认。", "High-risk action: it can delete data, stop services or cut access and is hard to undo. Check it carefully; approving asks a second time.")}</p>}
          <div className="flex gap-2">
            <Button size="sm" onClick={() => onConfirm(tool)} disabled={busy}><Check className="h-3.5 w-3.5" />{tx("确认执行", "Approve and run")}</Button>
            <Button size="sm" variant="outline" onClick={() => onReject(tool)} disabled={busy}>{tx("拒绝", "Reject")}</Button>
          </div>
        </div>
      )}
      {open && !pending && !running && <pre className="max-h-80 overflow-auto whitespace-pre-wrap break-words border-t px-3 py-2 font-mono text-micro leading-5 text-muted-foreground">{text || "—"}</pre>}
      {!pending && !running && !failed && (tool.toolName === "project_write" || tool.toolName === "project_deploy") && <ProjectActions result={record(data.result).projectId ? record(data.result) : data} onAsk={onAsk} busy={busy} />}
      {undo.length > 0 && onUndo && (
        <div className="flex items-center gap-2 border-t border-border/60 px-3 py-1.5">
          <span className="min-w-0 flex-1 truncate text-muted-foreground" title={undo.map((item) => item.path).join("\n")}>{undo.length === 1 ? tx("已备份，可撤销：{path}", "Backed up; can be undone: {path}", { path: undo[0].path }) : tx("已备份 {count} 个文件，可撤销", "{count} files backed up; can be undone", { count: undo.length })}</span>
          <Button size="sm" variant="outline" className="h-7 px-2 text-xs" disabled={busy} onClick={() => onUndo(tool, undo)}><Undo2 className="h-3.5 w-3.5" />{tx("撤销", "Undo")}</Button>
        </div>
      )}
    </div>
  );
}

/** A read that finished normally: nothing to decide, so runs of them fold. */
function isQuietRead(item?: ChatItem) {
  const tool = item?.tool;
  return Boolean(item?.role === "tool" && tool && tool.toolName !== "todo_update" && tool.status === "success" && !tool.resolution && record(tool.result).autoApproved !== true);
}

/** Several checks in a row, folded to one line the reader can open. */
function ToolGroup({ tools, tx, render }: { tools: ChatItem[]; tx: Tx; render: (item: ChatItem) => ReactNode }) {
  const [open, setOpen] = useState(false);
  const names = Array.from(new Set(tools.map((item) => toolLabel(item.tool?.toolName || "", tx))));
  return (
    <div className="min-w-0 max-w-2xl">
      <PlainButton type="button" onClick={() => setOpen((value) => !value)} aria-expanded={open} className="inline-flex max-w-full items-center gap-1.5 rounded-md py-1 text-left text-xs text-muted-foreground hover:text-foreground">
        <Wrench className="h-3.5 w-3.5 shrink-0 text-primary" />
        <span className="truncate">{tx("已查询 {count} 项：{names}", "Checked {count} items: {names}", { count: tools.length, names: names.slice(0, 4).join(tx("、", ", ")) + (names.length > 4 ? tx(" 等", " and more") : "") })}</span>
        {open ? <ChevronDown className="h-3.5 w-3.5 shrink-0" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0" />}
      </PlainButton>
      {open && <div className="mt-1.5 space-y-2">{tools.map((item) => <div key={item.key}>{render(item)}</div>)}</div>}
    </div>
  );
}

/** Colours diff lines ("+ " added, "- " removed, "@@" hunk headers) in a
 * confirmation summary; other lines render as plain text. */
function DiffText({ text }: { text: string }) {
  return (
    <>
      {text.split("\n").map((line, index) => (
        <span key={index} className={cn("block", line.startsWith("+ ") ? "bg-success/10 text-success" : line.startsWith("- ") ? "bg-destructive/10 text-destructive" : line.startsWith("@@") ? "text-muted-foreground" : "")}>{line || "\u00a0"}</span>
      ))}
    </>
  );
}

/** The list and its search are on this side, so they need every conversation.
 * A row that moves between two pages comes twice; one row per conversation. */
async function loadAllConversations(signal?: AbortSignal) {
  const page = (offset: number) => v8Api.call<{ conversations?: Array<Record<string, unknown>>; total?: number }>("GET", "/api/v8/ai/conversations", undefined, { signal, query: { limit: 50, offset } });
  const first = await page(0);
  const rows = new Map((first.conversations || []).map((row) => [String(row.id), row]));
  for (let offset = rows.size; offset < Number(first.total || 0); offset += 50) {
    const next = await page(offset);
    if (!next.conversations?.length) break;
    for (const row of next.conversations) rows.set(String(row.id), row);
  }
  return { ...first, conversations: [...rows.values()] };
}

/** The model's reasoning: open while it streams, folded once the answer starts. */
function ThinkingBlock({ item, tx, now }: { item: ChatItem; tx: Tx; now: number }) {
  const active = Boolean(item.pending && item.reasoning && !item.content);
  const [open, setOpen] = useState<boolean | null>(null);
  const expanded = open ?? active;
  // Counted from the request, like "thought for N seconds" in Claude: the
  // model is reasoning before its first visible reasoning token arrives.
  const start = item.startedAt || item.reasoningAt || now;
  const end = item.reasoningEndAt || item.firstTokenAt || item.finishedAt || now;
  const seconds = formatElapsed(Math.max(0, (active ? now : end) - start));
  const bodyRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (active && bodyRef.current) bodyRef.current.scrollTop = bodyRef.current.scrollHeight;
  }, [active, item.reasoning]);
  if (!item.reasoning) return null;
  return (
    // Like the tool cards: at the left, as wide as its title while folded,
    // a readable column when open.
    <div className={cn("mb-3 rounded-xl border border-border/70 bg-muted/30", expanded ? "w-full max-w-2xl" : "w-fit min-w-[12rem] max-w-[min(100%,36rem)]")}>
      <PlainButton type="button" onClick={() => setOpen(!expanded)} aria-expanded={expanded} className="flex w-full items-center gap-2 px-3 py-2 text-left text-xs text-muted-foreground hover:text-foreground">
        <Brain className={cn("h-3.5 w-3.5", active ? "animate-pulse text-primary" : "")} />
        <span className="font-medium">{active ? tx("思考中… {time}", "Thinking… {time}", { time: seconds }) : tx("已思考 {time}", "Thought for {time}", { time: seconds })}</span>
        <ChevronDown className={cn("ml-auto h-3.5 w-3.5 transition-transform", expanded ? "" : "-rotate-90")} />
      </PlainButton>
      {expanded && (
        <div ref={bodyRef} className="max-h-72 overflow-y-auto whitespace-pre-wrap break-words border-t border-border/60 px-3 py-2.5 text-xs leading-6 text-muted-foreground">
          {item.reasoning}
        </div>
      )}
    </div>
  );
}

/** What is happening before the first token arrives, with a live timer. */
function WaitingLine({ item, tx, now }: { item: ChatItem; tx: Tx; now: number }) {
  const waited = now - (item.startedAt || now);
  const { waitingModel, level } = modelWaitState(item.status, now, item.statusAt, item.startedAt);
  return (
    <div className="space-y-1.5" aria-live="polite">
      <div className="flex items-center gap-2 text-sm text-muted-foreground">
        <span className="relative flex h-2.5 w-2.5">
          <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-primary/60" />
          <span className="relative inline-flex h-2.5 w-2.5 rounded-full bg-primary" />
        </span>
        <span className="ai-shimmer font-medium">{(item.modelRound || 0) > 1 && waitingModel ? tx("第 {n} 轮 · {status}", "Round {n} · {status}", { n: item.modelRound || 1, status: statusLabel(item.status || "accepted", tx) }) : statusLabel(item.status || "accepted", tx)}</span>
        <span className="num text-xs tabular-nums">{formatElapsed(waited)}</span>
      </div>
      {level !== "normal" && (
        <p className={cn("text-xs", level === "stalled" ? "text-warning" : "text-muted-foreground")}>
          {level === "slow"
            ? tx("模型首字响应较慢，仍在等待，请稍候…", "The model is slow to produce its first token; still waiting…")
            : tx("本轮模型响应较慢，可继续等待，或停止后切换模型。", "This model round is taking a while. Keep waiting, or stop and switch models.")}
        </p>
      )}
    </div>
  );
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
  for (const item of items) {
    if (item.role === "user") {
      lines.push(`## ${tx("提问", "Question")}`, "", item.content, "");
    } else if (item.role === "assistant") {
      const text = displayText(item.content);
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

type CaseTarget = "report" | "knowledge" | "both";
type CaseState = { conversationId: string; status: "ask" | "running" | "done" | "failed"; target?: CaseTarget; title?: string; savedReport?: boolean; savedKnowledge?: boolean; message?: string };

/** Writes a task up as a process record, on request: its background, goal,
 * steps, problems met, what was solved and the outcome. */
function CaseCard({ state, tx, onRun, onDismiss, onOpen }: { state: CaseState; tx: Tx; onRun: (target: CaseTarget) => void; onDismiss: () => void; onOpen: () => void }) {
  return (
    <div className="ml-10 max-w-2xl rounded-xl border border-primary/30 bg-primary/5 p-3 text-sm">
      <p className="flex items-center gap-2 font-medium"><FileText className="h-4 w-4 text-primary" />{state.status === "done" ? tx("处理记录已生成", "Process record written") : tx("整理成处理记录", "Write up as a process record")}</p>
      {state.status === "ask" && (
        <>
          <p className="mt-1 text-xs text-muted-foreground">{tx("会根据整段对话和工具记录，生成包含背景、立项（目标与范围）、处理步骤、过程中遇到的问题、已解决的问题、最终结论和验证方式的完整记录。存入报告便于回顾，存入知识库后，以后遇到类似问题 AI 会先检索到它。", "From the whole chat and its tool records: background, goal and scope, each step, problems met, what was solved, the conclusion and how it was verified. Reports keep the record; the knowledge base lets the assistant find it for similar problems.")}</p>
          <div className="mt-2 flex flex-wrap gap-2">
            <Button size="sm" onClick={() => onRun("both")}>{tx("报告和知识库都存", "Save to both")}</Button>
            <Button size="sm" variant="outline" onClick={() => onRun("report")}>{tx("汇总到报告", "To reports")}</Button>
            <Button size="sm" variant="outline" onClick={() => onRun("knowledge")}>{tx("汇总到知识库", "To knowledge")}</Button>
            <Button size="sm" variant="ghost" onClick={onDismiss}>{tx("取消", "Cancel")}</Button>
          </div>
        </>
      )}
      {state.status === "running" && <p className="mt-1.5 flex items-center gap-2 text-xs text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{tx("正在整理整段处理过程，通常需要 30～90 秒…", "Writing up the whole task; this usually takes 30 to 90 seconds…")}</p>}
      {state.status === "done" && (
        <>
          <p className="mt-1 text-xs text-muted-foreground">{[state.title ? `《${state.title}》` : "", state.savedReport ? tx("已存入报告", "saved to reports") : "", state.savedKnowledge ? tx("已存入知识库", "saved to the knowledge base") : ""].filter(Boolean).join(" · ")}</p>
          <div className="mt-2 flex gap-2">
            <Button size="sm" variant="outline" onClick={onOpen}>{tx("在 AI 运维中心查看", "Open in AI operations")}</Button>
            <Button size="sm" variant="ghost" onClick={onDismiss}>{tx("关闭", "Close")}</Button>
          </div>
        </>
      )}
      {state.status === "failed" && (
        <>
          <p className="mt-1 text-xs text-destructive">{state.message}</p>
          <div className="mt-2 flex gap-2">
            <Button size="sm" variant="outline" onClick={() => onRun(state.target || "both")}>{tx("重试", "Retry")}</Button>
            <Button size="sm" variant="ghost" onClick={onDismiss}>{tx("关闭", "Close")}</Button>
          </div>
        </>
      )}
    </div>
  );
}

interface CompressionStats {
  compressions: number;
  autoCompressions: number;
  coveredMessages: number;
  lastBeforeTokens: number;
  lastAfterTokens: number;
  savedTokens: number;
  requests: number;
  lastAt?: string;
  messages: number;
  summary?: string;
}

/** Context compression for the open conversation: what the summary replaces,
 * what that has saved, and a button to compress now. */
function CompressionControl({ conversationId, version, busy, tx, onCompressed }: { conversationId: string; version: number; busy: boolean; tx: Tx; onCompressed: (stats: CompressionStats) => void }) {
  const { toast } = useToast();
  const [open, setOpen] = useState(false);
  const [running, setRunning] = useState(false);
  const [showSummary, setShowSummary] = useState(false);
  const path = `/api/v8/ai/conversations/${encodeURIComponent(conversationId)}/compression`;
  const query = useV8Query(`ai-compression-${conversationId}`, () => v8Api.call<{ compression: CompressionStats }>("GET", path), [conversationId, version], { retry: 0 });
  const stats = query.data?.compression;
  const percent = stats && stats.lastBeforeTokens > 0 ? Math.max(0, Math.round((1 - stats.lastAfterTokens / stats.lastBeforeTokens) * 100)) : 0;
  const compressed = Boolean(stats && (stats.compressions || stats.autoCompressions));
  async function compress() {
    setRunning(true);
    try {
      const result = await v8Api.call<{ compression: CompressionStats }>("POST", path);
      const next = result.compression;
      toast(tx("上下文已压缩", "Context compressed"), tx("≈{before} → ≈{after} tokens", "≈{before} → ≈{after} tokens", { before: tokenLabel(next.lastBeforeTokens), after: tokenLabel(next.lastAfterTokens) }));
      onCompressed(next);
      query.reload();
    } catch (error) {
      toast(tx("压缩失败", "Compression failed"), error instanceof Error ? error.message : String(error));
    } finally {
      setRunning(false);
    }
  }
  const row = (label: string, value: string) => (
    <div className="flex items-baseline justify-between gap-4 py-0.5"><span className="text-muted-foreground">{label}</span><span className="tabular-nums">{value}</span></div>
  );
  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      trigger={
        <PlainButton type="button" className="inline-flex h-8 shrink-0 items-center gap-1 rounded-md px-2 text-micro text-muted-foreground hover:bg-muted hover:text-foreground" title={tx("上下文压缩", "Context compression")} aria-label={tx("上下文压缩", "Context compression")}>
          <Shrink className="h-4 w-4" />
          {stats && stats.savedTokens > 0 && <span className="tabular-nums">{tx("省 ≈{n}", "saved ≈{n}", { n: tokenLabel(stats.savedTokens) })}</span>}
        </PlainButton>
      }
    >
      <div className="w-80 space-y-2 p-3 text-xs">
        <p className="text-sm font-medium">{tx("上下文压缩", "Context compression")}</p>
        <p className="text-muted-foreground">{tx("较早的对话改由模型写的摘要代替发送，最近 4 条消息始终完整保留。长对话每隔几轮会自动压缩，也可以立即压缩。", "Older turns are sent as a model-written summary; the last 4 messages always go in full. Long chats compress every few turns, or compress now.")}</p>
        {stats ? (
          <div className="rounded-lg border border-border/70 bg-muted/30 px-2.5 py-1.5">
            {row(tx("对话消息", "Messages"), String(stats.messages))}
            {row(tx("摘要已覆盖", "Covered by the summary"), compressed ? tx("{n} 条", "{n}", { n: stats.coveredMessages }) : tx("尚未压缩", "Not yet"))}
            {compressed && row(tx("上次压缩", "Last compression"), `≈${tokenLabel(stats.lastBeforeTokens)} → ≈${tokenLabel(stats.lastAfterTokens)}${percent ? ` (−${percent}%)` : ""}`)}
            {row(tx("累计节省", "Saved so far"), stats.savedTokens > 0 ? tx("≈{n} tokens（{r} 次请求）", "≈{n} tokens ({r} requests)", { n: tokenLabel(stats.savedTokens), r: stats.requests }) : "—")}
            {compressed && row(tx("压缩次数", "Compressions"), tx("手动 {m} · 自动 {a}", "manual {m} · auto {a}", { m: stats.compressions, a: stats.autoCompressions }))}
            {stats.lastAt && compressed && row(tx("最近一次", "Latest"), formatTimestamp(stats.lastAt))}
          </div>
        ) : (
          <p className="text-muted-foreground">{query.loading ? tx("读取中…", "Loading…") : tx("暂时无法读取压缩状态", "Compression status unavailable")}</p>
        )}
        {stats?.summary && (
          <div>
            <PlainButton type="button" className="text-primary hover:underline" onClick={() => setShowSummary((value) => !value)}>{showSummary ? tx("收起摘要", "Hide summary") : tx("查看当前摘要", "Show the summary")}</PlainButton>
            {showSummary && <pre className="mt-1 max-h-48 overflow-auto whitespace-pre-wrap break-words rounded-lg bg-muted/50 p-2 text-micro leading-5">{stats.summary}</pre>}
          </div>
        )}
        <Button size="sm" className="w-full" disabled={running || busy || !stats || stats.messages <= 5} onClick={() => void compress()}>
          {running ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Shrink className="h-3.5 w-3.5" />}
          {running ? tx("正在压缩…", "Compressing…") : tx("立即压缩", "Compress now")}
        </Button>
        {stats && stats.messages <= 5 && <p className="text-center text-micro text-muted-foreground">{tx("对话还很短，暂不需要压缩", "This chat is still too short to compress")}</p>}
      </div>
    </Popover>
  );
}

/** The key an answer's rating is kept under: its stored ID, or its turn's. */
export function ratingKey(item: Pick<ChatItem, "messageId" | "requestId">): string {
  return item.messageId || (item.requestId ? `request:${item.requestId}` : "");
}

/** Helpful or not, with an optional note on what was wrong. */
function AnswerRating({ rating, tx, onRate }: { rating?: string; tx: Tx; onRate: (rating: string, note?: string) => Promise<boolean> }) {
  const [noting, setNoting] = useState(false);
  const [note, setNote] = useState("");
  const [saving, setSaving] = useState(false);
  async function rate(next: string, text?: string) {
    if (saving) return;
    setSaving(true);
    const ok = await onRate(next, text);
    setSaving(false);
    if (!ok) return;
    setNoting(next === "down" && text === undefined);
    if (text !== undefined) setNote("");
  }
  const button = "inline-flex h-7 w-7 items-center justify-center rounded-md hover:bg-muted hover:text-foreground disabled:opacity-50";
  return (
    <>
      <PlainButton type="button" disabled={saving} aria-pressed={rating === "up"} onClick={() => void rate(rating === "up" ? "" : "up")} className={cn(button, rating === "up" && "text-primary")} title={rating === "up" ? tx("取消评价", "Take back rating") : tx("有帮助", "Helpful")}><ThumbsUp className={cn("h-3.5 w-3.5", rating === "up" && "fill-current")} /></PlainButton>
      <PlainButton type="button" disabled={saving} aria-pressed={rating === "down"} onClick={() => void rate(rating === "down" ? "" : "down")} className={cn(button, rating === "down" && "text-destructive")} title={rating === "down" ? tx("取消评价", "Take back rating") : tx("没帮助", "Not helpful")}><ThumbsDown className={cn("h-3.5 w-3.5", rating === "down" && "fill-current")} /></PlainButton>
      {noting && rating === "down" && (
        <form className="flex w-full items-center gap-1.5 pt-1 sm:w-auto sm:pt-0" onSubmit={(event) => { event.preventDefault(); void rate("down", note.trim()); }}>
          <Input autoFocus value={note} maxLength={500} onChange={(event) => setNote(event.target.value)} onKeyDown={(event) => { if (event.key === "Escape") setNoting(false); }} placeholder={tx("哪里不对？（可选，回车提交）", "What was wrong? (optional, Enter to send)")} className="h-7 min-w-0 flex-1 rounded-md border border-input bg-background px-2 text-xs text-foreground outline-none focus-visible:ring-1 focus-visible:ring-ring sm:w-64" />
          <PlainButton type="button" onClick={() => setNoting(false)} className="h-7 rounded-md px-1.5 hover:bg-muted hover:text-foreground">{tx("跳过", "Skip")}</PlainButton>
        </form>
      )}
    </>
  );
}

function AssistantMessage({ item, tx, now, last, busy, continued, turnEnd, turnText, question, rating, onRate, onCopy, onRegenerate, onTrace }: { item: ChatItem; tx: Tx; now: number; last: boolean; busy: boolean; continued: boolean; turnEnd: boolean; turnText: string; question: string; rating?: string; onRate?: (rating: string, note?: string) => Promise<boolean>; onCopy: (text: string) => void; onRegenerate: () => void; onTrace?: (requestId: string) => void }) {
  const shown = displayText(item.content);
  const waiting = item.pending && !item.content && !item.reasoning;
  const firstToken = item.firstTokenAt && item.startedAt ? item.firstTokenAt - item.startedAt : undefined;
  const total = item.finishedAt && item.startedAt ? item.finishedAt - item.startedAt : undefined;
  return (
    <div className="group flex gap-3">
      {continued ? <span className="w-7 shrink-0" aria-hidden /> : <span className="mt-0.5 grid h-7 w-7 shrink-0 place-items-center rounded-full bg-primary/10 text-primary"><Sparkles className="h-3.5 w-3.5" /></span>}
      <div className="min-w-0 flex-1 pt-0.5">
        <ThinkingBlock item={item} tx={tx} now={now} />
        {waiting ? (
          <WaitingLine item={item} tx={tx} now={now} />
        ) : shown ? (
          <div className={cn("ai-answer text-title leading-7", item.pending ? "ai-streaming" : "")}>
            <AIMessageContent content={shown} bare />
          </div>
        ) : item.pending ? (
          <p className="flex items-center gap-2 text-xs text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin text-primary" />{statusLabel(item.status || "reasoning", tx)}</p>
        ) : null}
        {item.pending && item.content && item.status && !["first_delta", "generating", "reasoning"].includes(item.status) && (
          <p className="mt-1 flex items-center gap-1.5 text-micro text-muted-foreground"><Loader2 className="h-3 w-3 animate-spin" />{statusLabel(item.status, tx)}</p>
        )}
        {!item.pending && item.traceId && onTrace && (
          <PlainButton type="button" onClick={() => onTrace(item.traceId as string)} className="mt-1 inline-flex h-7 items-center gap-1 rounded-md px-1.5 text-micro text-primary hover:bg-muted">{tx("查看请求追踪（{id}）", "View request trace ({id})", { id: item.traceId.slice(0, 8) })}</PlainButton>
        )}
        {!item.pending && item.content && turnEnd && (
          <div className={cn("mt-1.5 flex flex-wrap items-center gap-1 text-micro text-muted-foreground transition-opacity", last ? "opacity-100" : "opacity-60 group-hover:opacity-100 focus-within:opacity-100")}>
            {displayText(turnText) && <PlainButton type="button" onClick={() => onCopy(displayText(turnText))} className="inline-flex h-7 items-center gap-1 rounded-md px-1.5 hover:bg-muted hover:text-foreground" title={tx("复制回答", "Copy answer")}><Copy className="h-3.5 w-3.5" />{tx("复制", "Copy")}</PlainButton>}
            {displayText(turnText) && question && <PlainButton type="button" onClick={() => onCopy(`${tx("提问", "Question")}：\n${question}\n\n${tx("回答", "Answer")}：\n${displayText(turnText)}`)} className="inline-flex h-7 items-center gap-1 rounded-md px-1.5 hover:bg-muted hover:text-foreground" title={tx("复制这一轮的提问和回答", "Copy this question and its answer")}><Copy className="h-3.5 w-3.5" />{tx("复制问答", "Copy Q&A")}</PlainButton>}
            {onRate && !item.failed && <AnswerRating rating={rating} tx={tx} onRate={onRate} />}
            {last && <PlainButton type="button" disabled={busy} onClick={onRegenerate} className="inline-flex h-7 items-center gap-1 rounded-md px-1.5 hover:bg-muted hover:text-foreground disabled:opacity-50" title={tx("重新生成", "Regenerate")}><RotateCcw className="h-3.5 w-3.5" />{tx("重新生成", "Regenerate")}</PlainButton>}
            {(firstToken !== undefined || total !== undefined || item.model || item.tokens) && (
              <span className="ml-1 truncate">
                {[item.model, firstToken !== undefined ? tx("首字 {time}", "first token {time}", { time: formatElapsed(firstToken) }) : "", total !== undefined ? tx("用时 {time}", "total {time}", { time: formatElapsed(total) }) : "", item.tokens ? `${item.estimatedTokens ? "≈" : ""}${tokenLabel(item.tokens)} tokens` : "", item.savedContext ? tx("上下文压缩省 ≈{n} tokens", "context compression saved ≈{n} tokens", { n: tokenLabel(item.savedContext) }) : ""].filter(Boolean).join(" · ")}
              </span>
            )}
          </div>
        )}
      </div>
    </div>
  );
}

/* ---------- controls ---------- */

const modeOptions: Array<{ mode: ChatMode; icon: ReactNode; zh: string; en: string; hint: [string, string] }> = [
  { mode: "fast", icon: <Zap className="h-3.5 w-3.5" />, zh: "快速", en: "Fast", hint: ["优先响应速度，支持时降低思考强度", "Prioritizes speed; lowers reasoning effort where supported"] },
  { mode: "standard", icon: <Sparkles className="h-3.5 w-3.5" />, zh: "标准", en: "Standard", hint: ["平衡速度与质量", "Balanced speed and quality"] },
  { mode: "deep", icon: <Brain className="h-3.5 w-3.5" />, zh: "深度思考", en: "Deep thinking", hint: ["先推理再回答，适合排查复杂问题", "Reasons before answering; for hard problems"] },
];

function thinkingNote(traits: ModelTraits, tx: Tx) {
  switch (traits.thinking) {
    case "always":
      return tx("此模型总是先思考，不支持快速模式", "This model always reasons; Fast mode is unavailable");
    case "toggle":
      return tx("此模型支持开关思考，深度思考时会显示思考过程", "This model can switch reasoning on; Deep thinking shows its thoughts");
    case "effort":
      return tx("此模型按推理强度工作：快速=低、标准=中、深度=高", "This model uses reasoning effort: fast=low, standard=medium, deep=high");
    default:
      return tx("此模型没有原生思考能力，深度思考通过更严格的分析提示实现", "No native reasoning; Deep thinking uses a stricter analysis prompt");
  }
}

function ModeSwitch({ mode, traits, onChange, tx, compact }: { mode: ChatMode; traits: ModelTraits; onChange: (mode: ChatMode) => void; tx: Tx; compact?: boolean }) {
  return (
    <div role="radiogroup" aria-label={tx("回答模式", "Answer mode")} className="flex items-center rounded-lg bg-muted/70 p-0.5">
      {modeOptions.map((option) => {
        const available = traits.modes.includes(option.mode);
        const active = mode === option.mode;
        return (
          <PlainButton
            key={option.mode}
            type="button"
            role="radio"
            aria-checked={active}
            disabled={!available}
            onClick={() => onChange(option.mode)}
            title={available ? tx(option.hint[0], option.hint[1]) : thinkingNote(traits, tx)}
            className={cn("inline-flex h-7 items-center gap-1 rounded-md px-2 text-xs transition-colors disabled:cursor-not-allowed disabled:opacity-35", active ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground")}
          >
            {option.icon}
            {(!compact || active) && <span>{tx(option.zh, option.en)}</span>}
          </PlainButton>
        );
      })}
    </div>
  );
}

function traitLabel(traits: ModelTraits, tx: Tx) {
  return traits.thinking === "always" ? tx("推理", "Reasoning") : traits.thinking === "toggle" ? tx("可思考", "Thinking") : traits.thinking === "effort" ? tx("推理强度", "Effort") : "";
}

function ModelPicker({ providers, providerId, model, models, roster = [], traits, loading, onPick, onRefresh, onConfigure, tx, disabled }: {
  providers: Array<Record<string, unknown>>;
  providerId: string;
  model: string;
  models: string[];
  /** Models an administrator added and ticked in Model settings. */
  roster?: RosterModel[];
  traits: Record<string, unknown> | undefined;
  loading: boolean;
  onPick: (providerId: string, model: string) => void;
  onRefresh: () => void;
  onConfigure?: () => void;
  tx: Tx;
  disabled?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const needle = query.trim().toLowerCase();
  const visible = models.filter((value) => !needle || value.toLowerCase().includes(needle));
  const configured = roster.filter((item) => item.enabled && providers.some((entry) => providerID(entry) === item.providerId && providerIsEnabled(entry)) && (!needle || `${item.model} ${item.label || ""}`.toLowerCase().includes(needle)));
  const current = providers.find((item) => providerID(item) === providerId);
  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      side="top"
      align="start"
      className="w-80"
      trigger={
        <PlainButton type="button" disabled={disabled} onClick={() => setOpen((value) => !value)} aria-expanded={open} className="inline-flex h-8 max-w-[14rem] items-center gap-1.5 rounded-lg px-2 text-xs font-medium text-foreground transition-colors hover:bg-muted disabled:opacity-50">
          <Sparkles className="h-3.5 w-3.5 shrink-0 text-primary" />
          <span className="truncate">{model || tx("选择模型", "Choose a model")}</span>
          <ChevronDown className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
        </PlainButton>
      }
    >
      {providers.length > 1 && (
        <>
          <MenuLabel>{tx("AI 接入", "Provider")}</MenuLabel>
          <div className="flex flex-wrap gap-1 px-1.5 pb-1.5">
            {providers.map((item) => {
              const id = providerID(item);
              return (
                <PlainButton key={id} type="button" disabled={!providerIsEnabled(item)} onClick={() => onPick(id, "")} className={cn("rounded-md border px-2 py-1 text-xs disabled:opacity-40", id === providerId ? "border-primary/40 bg-primary/10 text-foreground" : "border-border/70 text-muted-foreground hover:text-foreground")}>
                  {String(item.name || id)}
                </PlainButton>
              );
            })}
          </div>
          <MenuSeparator />
        </>
      )}
      <div className="flex items-center gap-1 px-1.5 pb-1.5 pt-1">
        <label className="relative min-w-0 flex-1">
          <Search className="pointer-events-none absolute left-2 top-2 h-3.5 w-3.5 text-muted-foreground" />
          <Input autoFocus value={query} onChange={(event) => setQuery(event.target.value)} placeholder={tx("搜索 {name} 的模型", "Search {name} models", { name: String(current?.name || "") })} className="h-8 w-full rounded-md border bg-background pl-7 pr-2 text-xs" />
        </label>
        <PlainButton type="button" onClick={onRefresh} title={tx("刷新模型列表", "Refresh models")} aria-label={tx("刷新模型列表", "Refresh models")} className="grid h-8 w-8 place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground">
          {loading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}
        </PlainButton>
      </div>
      <div className="max-h-80 overflow-y-auto">
        {configured.length > 0 && (
          <>
            <MenuLabel>{tx("已配置的模型", "Configured models")}</MenuLabel>
            {configured.map((item) => {
              const active = item.providerId === providerId && item.model === model;
              const owner = providers.find((entry) => providerID(entry) === item.providerId);
              return (
                <PlainButton key={item.providerId + item.model} type="button" role="menuitem" onClick={() => { onPick(item.providerId, item.model); setOpen(false); }} className={cn("flex min-h-9 w-full items-center gap-2 rounded-lg px-2.5 text-left text-sm transition-colors", active ? "bg-primary/10" : "hover:bg-muted")}>
                  <span className={cn("h-1.5 w-1.5 shrink-0 rounded-full", item.testedAt ? (item.testOk ? "bg-success" : "bg-destructive") : "bg-muted-foreground/40")} title={item.testedAt ? (item.testOk ? tx("测试通过", "Tested OK") : item.testMessage || tx("测试失败", "Test failed")) : tx("未测试", "Untested")} />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-mono text-body-sm">{item.label || item.model}</span>
                    {providers.length > 1 && <span className="block truncate text-micro text-muted-foreground">{String(owner?.name || item.providerId)}</span>}
                  </span>
                  {active && <Check className="h-3.5 w-3.5 shrink-0 text-primary" />}
                </PlainButton>
              );
            })}
            <MenuSeparator />
            <MenuLabel>{tx("{name} 的全部模型", "All models of {name}", { name: String(current?.name || "") })}</MenuLabel>
          </>
        )}
        {!visible.length && <p className="px-2.5 py-3 text-xs text-muted-foreground">{loading ? tx("正在读取模型列表…", "Loading models…") : tx("没有匹配的模型", "No matching models")}</p>}
        {visible.map((value) => {
          const label = traitLabel(traitsFor(value, traits), tx);
          return (
            <PlainButton key={value} type="button" role="menuitem" onClick={() => { onPick(providerId, value); setOpen(false); }} className={cn("flex min-h-9 w-full items-center gap-2 rounded-lg px-2.5 text-left text-sm transition-colors", value === model ? "bg-primary/10" : "hover:bg-muted")}>
              <span className="min-w-0 flex-1 truncate font-mono text-body-sm">{value}</span>
              {label && <span className="shrink-0 rounded-full bg-muted px-1.5 py-0.5 text-micro text-muted-foreground">{label}</span>}
              {value === model && <Check className="h-3.5 w-3.5 shrink-0 text-primary" />}
            </PlainButton>
          );
        })}
      </div>
      {onConfigure && (
        <>
          <MenuSeparator />
          <MenuItem icon={<SlidersHorizontal />} onSelect={() => { setOpen(false); onConfigure(); }}>{tx("模型配置…", "Model settings…")}</MenuItem>
        </>
      )}
    </Popover>
  );
}

/** Chooses which host the conversation is about. A themed menu rather than a
 * native select, whose option list ignores the dark theme on Windows. */
function ScopePicker({ hosts, value, onChange, disabled, compact, tx }: {
  hosts: Array<{ id: string; name?: string; address?: string }>;
  value: string;
  onChange: (hostId: string) => void;
  disabled?: boolean;
  compact?: boolean;
  tx: Tx;
}) {
  const [open, setOpen] = useState(false);
  const current = hosts.find((host) => host.id === value);
  const label = current ? current.name || current.address || current.id : tx("全部主机", "All hosts");
  const pick = (hostId: string) => {
    setOpen(false);
    onChange(hostId);
  };
  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      side="top"
      align="start"
      className="w-64"
      trigger={
        <PlainButton type="button" disabled={disabled} onClick={() => setOpen((next) => !next)} aria-expanded={open} aria-haspopup="menu" title={tx("对话范围", "Scope")} className="inline-flex h-8 min-w-0 items-center gap-1 rounded-lg px-2 text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground disabled:opacity-50">
          {value ? <Server className="h-3.5 w-3.5 shrink-0 text-primary" /> : <Globe2 className="h-3.5 w-3.5 shrink-0" />}
          <span className={cn("truncate", compact ? "max-w-[5rem]" : "max-w-[9rem]", value && "text-foreground")}>{label}</span>
          <ChevronDown className="h-3.5 w-3.5 shrink-0" />
        </PlainButton>
      }
    >
      <MenuLabel>{tx("对话范围", "Scope")}</MenuLabel>
      <div className="max-h-72 overflow-y-auto">
        <PlainButton type="button" role="menuitem" onClick={() => pick("")} className={cn("flex min-h-9 w-full items-center gap-2.5 rounded-lg px-2.5 text-left text-sm transition-colors", !value ? "bg-primary/10" : "hover:bg-muted")}>
          <Globe2 className="h-4 w-4 shrink-0 text-muted-foreground" />
          <span className="min-w-0 flex-1">
            <span className="block">{tx("全部主机", "All hosts")}</span>
            <span className="block text-micro text-muted-foreground">{tx("跨主机提问，AI 按需选择主机", "Ask across hosts; the AI picks hosts as needed")}</span>
          </span>
          {!value && <Check className="h-3.5 w-3.5 shrink-0 text-primary" />}
        </PlainButton>
        {hosts.map((host) => (
          <PlainButton key={host.id} type="button" role="menuitem" onClick={() => pick(host.id)} className={cn("flex min-h-9 w-full items-center gap-2.5 rounded-lg px-2.5 text-left text-sm transition-colors", host.id === value ? "bg-primary/10" : "hover:bg-muted")}>
            <Server className="h-4 w-4 shrink-0 text-muted-foreground" />
            <span className="min-w-0 flex-1">
              <span className="block truncate">{host.name || host.address || host.id}</span>
              {host.address && host.name && <span className="block truncate font-mono text-micro text-muted-foreground">{host.address}</span>}
            </span>
            {host.id === value && <Check className="h-3.5 w-3.5 shrink-0 text-primary" />}
          </PlainButton>
        ))}
      </div>
    </Popover>
  );
}

/** Tells every assistant instance (page and floating window) that the model
 * settings changed. */
const configEvent = "server-panel:ai-config-changed";

/* ---------- page ---------- */

export interface AIAssistantPageProps {
  mode?: "page" | "docked";
  initialContext?: RouteKey;
  initialSource?: string;
  onClose?: () => void;
}

export function AIAssistantPage({ mode = "page", initialContext = "ai", initialSource = "", onClose }: AIAssistantPageProps) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const rootRef = useRef<HTMLDivElement | null>(null);
  const { width, height } = useElementSize(rootRef);
  // The floating window and narrow screens show the chat list as an overlay.
  const overlay = mode === "docked" || (width > 0 && width < 820);
  const docked = mode === "docked";
  const prefs = useMemo(readPrefs, []);
  const sourceHost = initialSource ? hostIdFromPath(initialSource) || initialSource.match(/\/hosts\/([^/?]+)/)?.[1] || "" : "";
  const providers = useV8Query("ai-providers", (signal) => v8Api.listAIProviders({ signal }), [], { passSignal: true });
  const hosts = useV8Query("hosts-list", (signal) => v8Api.listHosts({ signal }), [], { passSignal: true });
  const conversations = useV8Query("ai-conversations", (signal) => loadAllConversations(signal), [], { passSignal: true });
  const [scopeHost, setScopeHost] = useState(sourceHost);
  const [scopeChanging, setScopeChanging] = useState(false);
  const scopeChangeRef = useRef(false);
  const memories = useV8Query(`ai-memory:${scopeHost || "all"}`, (signal) => v8Api.listAIMemory({ signal, query: { hostId: scopeHost || undefined, limit: 50 } }), [scopeHost], { passSignal: true, cacheTtlMs: 5000 });
  const providerOptions = useMemo(() => {
    const items = [...(providers.data?.providers || []), ...(providers.data?.managed || [])] as Array<Record<string, unknown>>;
    return items.filter((item, index) => providerID(item) && items.findIndex((other) => providerID(other) === providerID(item)) === index);
  }, [providers.data]);
  const [providerId, setProviderId] = useState(prefs.providerId || "");
  const provider = useMemo(() => (providerId ? providerOptions.find((item) => providerID(item) === providerId) : undefined) || (selectAIProvider(providers.data) as Record<string, unknown> | undefined), [providerId, providerOptions, providers.data]);
  const activeProviderId = providerID(provider);
  const models = useV8Query(`ai-models:${activeProviderId}`, (signal) => (activeProviderId ? v8Api.listAIProviderModels(activeProviderId, { signal }) : Promise.resolve(undefined)), [activeProviderId], { enabled: Boolean(activeProviderId), passSignal: true, retry: 0, cacheTtlMs: 300000, timeoutMs: 25000 });
  // Models an administrator added and tested in Model settings.
  const roster = useV8Query("ai-roster", () => v8Api.call<{ models?: RosterModel[] }>("GET", "/api/v8/ai/models"), [], { retry: 0, cacheTtlMs: 60_000 });
  const [model, setModel] = useState(prefs.model || "");
  const activeModel = model || providerModel(provider) || "";
  // A turn picked up after a reload starts before the providers have loaded.
  const activeModelRef = useRef(activeModel);
  activeModelRef.current = activeModel;
  const modelOptions = useMemo(() => Array.from(new Set([providerModel(provider), activeModel, ...(models.data?.models || [])].filter(Boolean) as string[])), [provider, activeModel, models.data]);
  const modelTraits = traitsFor(activeModel, models.data?.traits as Record<string, unknown> | undefined);
  const [chatMode, setChatMode] = useState<ChatMode>(prefs.mode || "standard");
  const activeMode = effectiveMode(chatMode, modelTraits);
  const reasoningKey = `${activeProviderId}:${activeModel}`;
  const [reasoningEfforts, setReasoningEfforts] = useState(prefs.reasoningEfforts || {});
  const reasoningCapability = useV8Query(`ai-reasoning:${reasoningKey}`, (signal) => v8Api.call<{ capability: ReasoningCapability }>("GET", `/api/v8/ai/providers/${encodeURIComponent(activeProviderId)}/reasoning?model=${encodeURIComponent(activeModel)}`, undefined, { signal }), [activeProviderId, activeModel], { enabled: Boolean(activeProviderId && activeModel), passSignal: true, retry: 0, cacheTtlMs: 60_000 });
  const currentReasoningCapability = reasoningCapability.data?.capability?.providerId === activeProviderId && reasoningCapability.data.capability.model === activeModel ? reasoningCapability.data.capability : undefined;
  const activeReasoningEffort = supportedReasoningEffort(reasoningEfforts[reasoningKey], currentReasoningCapability);

  const [memoryOn, setMemoryOn] = useState(prefs.memory !== false);
  const [autonomy, setAutonomy] = useState<"confirm" | "auto">(prefs.autonomy === "auto" ? "auto" : "confirm");
  const [items, setItems] = useState<ChatItem[]>([]);
  const [conversationId, setConversationId] = useState("");
  const [conversationTokens, setConversationTokens] = useState(0);
  const [compressionVersion, setCompressionVersion] = useState(0);
  const [caseState, setCaseState] = useState<CaseState | null>(null);
  const [input, setInput] = useState("");
  const [editingQuestion, setEditingQuestion] = useState<{ key: string; text: string } | null>(null);
  const [ratings, setRatings] = useState<Record<string, string>>({});
  const [images, setImages] = useState<string[]>([]);
  const fileRef = useRef<HTMLInputElement | null>(null);
  // ?ops=knowledge (from the daily brief) opens that part of the AI ops center.
  const linkedOps = useMemo(() => docked ? null : new URLSearchParams(window.location.search).get("ops"), [docked]);
  const [opsOpen, setOpsOpen] = useState(Boolean(linkedOps));
  const [opsTab, setOpsTab] = useState<string | undefined>(linkedOps || undefined);
  const [traceQuery, setTraceQuery] = useState<string | undefined>(undefined);
  const [sending, setSending] = useState(false);
  const [actionBusy, setActionBusy] = useState(false);
  const [sidebarOpen, setSidebarOpen] = useState(docked ? false : prefs.sidebar !== false);
  const sidebarShown = sidebarOpen && !(overlay && !docked && width === 0);
  useEffect(() => {
    if (overlay) setSidebarOpen(false);
  }, [overlay]);
  const [search, setSearch] = useState("");
  const [renaming, setRenaming] = useState<{ id: string; title: string } | null>(null);
  const [memoryOpen, setMemoryOpen] = useState(false);
  const [configOpen, setConfigOpen] = useState(false);
  const session = useV8Query("current-session", (signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true });
  const isAdmin = session.data?.user?.role === "admin";
  // Saved prompts: "/" in the composer lists them.
  const [libraryOpen, setLibraryOpen] = useState(false);
  const [filling, setFilling] = useState<SavedPrompt | null>(null);
  const [promptIndex, setPromptIndex] = useState(0);
  const [promptMenuClosed, setPromptMenuClosed] = useState("");
  const promptQuery = slashQuery(input);
  const savedPrompts = usePrompts(promptQuery !== null || libraryOpen);
  const promptMatches = promptQuery === null ? [] : filterPrompts(savedPrompts.data || [], promptQuery);
  const promptMenuOpen = promptQuery !== null && input !== promptMenuClosed;
  const placePrompt = (text: string) => {
    setInput(text);
    window.setTimeout(() => { const element = inputRef.current; if (element) { element.focus(); element.setSelectionRange(text.length, text.length); } }, 0);
  };
  const applyPrompt = (prompt: SavedPrompt) => {
    markUsed(prompt);
    setPromptIndex(0);
    setLibraryOpen(false);
    if (prompt.variables.length) {
      setInput("");
      setFilling(prompt);
    } else placePrompt(prompt.body);
  };
  // "managed" holds the full stored records (address included) and only those
  // can be edited; the public list may add the read-only environment default.
  const managedProviders = useMemo(() => ((providers.data?.managed || []) as Array<Record<string, unknown>>), [providers.data]);
  const editableIds = useMemo(() => new Set(managedProviders.map((item) => providerID(item)).filter(Boolean)), [managedProviders]);
  const configProviders = useMemo(() => providerOptions.map((item) => ({ ...item, ...(managedProviders.find((full) => providerID(full) === providerID(item)) || {}) })), [providerOptions, managedProviders]);
  const [memoryDraft, setMemoryDraft] = useState("");
  const [atBottom, setAtBottom] = useState(true);
  // Watching the current turn. Aborting only stops watching: the turn runs on
  // the panel until it ends or the user presses stop.
  const abortRef = useRef<AbortController | null>(null);
  // Bumped whenever the view moves on, so a slow conversation load can tell it is stale.
  const openRef = useRef(0);
  const runRef = useRef("");
  const turnStartedRef = useRef(0);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const inputRef = useRef<HTMLTextAreaElement | null>(null);
  const stickRef = useRef(true);
  const itemsRef = useRef(items);
  itemsRef.current = items;
  const now = useNow(sending);
  const hostList = hosts.data?.hosts || [];
  const hostName = useCallback((id?: string) => {
    if (!id) return "";
    const host = hostList.find((item) => item.id === id);
    return host?.name || host?.address || id;
  }, [hostList]);
  // Administrator defaults (Settings → AI) apply until the user picks a model.
  const defaults = useV8Query("ai-defaults", () => v8Api.call<{ ai?: { defaultProviderId?: string; defaultModel?: string } }>("GET", "/api/v8/settings/ai"), [], { retry: 0, cacheTtlMs: 60000 });
  // A provider saved a moment ago may not be in the reloaded list yet.
  const awaitedProvider = useRef("");
  useEffect(() => {
    if (!providerOptions.length || defaults.loading) return;
    if (providerId && providerOptions.some((item) => providerID(item) === providerId)) {
      awaitedProvider.current = "";
      return;
    }
    if (providerId && providerId === awaitedProvider.current) return;
    const preferred = defaults.data?.ai?.defaultProviderId;
    const match = preferred ? providerOptions.find((item) => providerID(item) === preferred) : undefined;
    setProviderId(providerID(match || selectAIProvider(providers.data) || providerOptions[0]));
    setModel(match && defaults.data?.ai?.defaultModel ? defaults.data.ai.defaultModel : "");
  }, [providerId, providerOptions, providers.data, defaults.loading, defaults.data]);

  // Follow the stream unless the reader scrolled up.
  useEffect(() => {
    const node = scrollRef.current;
    if (node && stickRef.current) node.scrollTop = node.scrollHeight;
  }, [items]);
  useEffect(() => () => abortRef.current?.abort(), []);
  useEffect(() => {
    const node = inputRef.current;
    if (!node) return;
    node.style.height = "auto";
    node.style.height = `${Math.min(node.scrollHeight, 220)}px`;
    // Re-measure on resize too: measured while the layout was still narrow,
    // the wrapped placeholder would otherwise leave the box several lines tall.
  }, [input, width, items.length === 0]);

  function onScroll() {
    const node = scrollRef.current;
    if (!node) return;
    const bottom = node.scrollHeight - node.scrollTop - node.clientHeight < 48;
    stickRef.current = bottom;
    setAtBottom(bottom);
  }
  function scrollToBottom() {
    const node = scrollRef.current;
    stickRef.current = true;
    setAtBottom(true);
    node?.scrollTo({ top: node.scrollHeight, behavior: "smooth" });
  }

  const conversationGroups = useMemo(() => {
    const rows = (conversations.data?.conversations || []) as Array<Record<string, unknown>>;
    const needle = search.trim().toLowerCase();
    return groupByDate(rows.filter((row) => !needle || String(row.title || "").toLowerCase().includes(needle)));
  }, [conversations.data, search]);
  const bucketTitle: Record<DateBucket, string> = {
    today: tx("今天", "Today"),
    yesterday: tx("昨天", "Yesterday"),
    week: tx("最近 7 天", "Previous 7 days"),
    month: tx("最近 30 天", "Previous 30 days"),
    older: tx("更早", "Older"),
  };

  function pickModel(nextProvider: string, nextModel: string) {
    const owner = providerOptions.find((item) => providerID(item) === nextProvider);
    const target = nextModel || providerModel(owner) || "";
    const changed = nextProvider !== activeProviderId || target !== activeModel;
    setProviderId(nextProvider);
    setModel(nextModel);
    writePrefs({ providerId: nextProvider, model: nextModel });
    // Switching model inside a conversation: say so where it happens, since
    // models differ in price and speed, and hand a long history to the new
    // model as a summary (written by that model) instead of in full.
    const chat = itemsRef.current.filter((item) => item.role === "user" || item.role === "assistant");
    if (!changed || !conversationId || !chat.length || !target) return;
    const providerName = String(owner?.name || nextProvider);
    setItems((current) => [...current, { key: nextKey(), role: "note", content: tx("已切换到 {model}（{provider}），之后的回答由它生成。不同模型的计费和速度不同，请留意用量。", "Switched to {model} ({provider}); it writes the answers from here. Models differ in price and speed, so keep an eye on usage.", { model: target, provider: providerName }) }]);
    if (chat.length < 8) return;
    const id = conversationId;
    void v8Api
      .call<{ compression: { coveredMessages: number; lastBeforeTokens: number; lastAfterTokens: number } }>("POST", `/api/v8/ai/conversations/${encodeURIComponent(id)}/compression`, { providerId: nextProvider, model: target })
      .then((response) => {
        const stats = response.compression;
        setItems((current) => [...current, { key: nextKey(), role: "note", content: tx("已用 {model} 压缩上下文：前 {n} 条消息改用摘要，≈{before} → ≈{after} tokens", "Context compressed with {model}: the first {n} messages now go as a summary, ≈{before} → ≈{after} tokens", { model: target, n: stats.coveredMessages, before: tokenLabel(stats.lastBeforeTokens), after: tokenLabel(stats.lastAfterTokens) }) }]);
        setCompressionVersion((value) => value + 1);
      })
      .catch(() => undefined);
  }
  // A save in either instance reloads both and switches them to the saved model.
  const reloadRef = useRef<() => void>(() => undefined);
  reloadRef.current = () => {
    providers.reload();
    defaults.reload();
    models.reload();
  };
  useEffect(() => {
    const onChange = (event: Event) => {
      const detail = (event as CustomEvent<{ providerId: string; model: string }>).detail;
      awaitedProvider.current = detail?.providerId || "";
      setProviderId(detail?.providerId || "");
      setModel(detail?.model || "");
      reloadRef.current();
    };
    window.addEventListener(configEvent, onChange);
    return () => window.removeEventListener(configEvent, onChange);
  }, []);
  function configSaved(nextProvider: string, nextModel: string) {
    writePrefs({ providerId: nextProvider, model: nextModel });
    window.dispatchEvent(new CustomEvent(configEvent, { detail: { providerId: nextProvider, model: nextModel } }));
  }

  function pickMode(value: ChatMode) {
    setChatMode(value);
    writePrefs({ mode: value });
  }
  function toggleMemory() {
    setMemoryOn((value) => {
      writePrefs({ memory: !value });
      return !value;
    });
  }
  function toggleAutonomy() {
    const next = autonomy === "auto" ? "confirm" : "auto";
    setAutonomy(next);
    writePrefs({ autonomy: next });
  }
  function toggleSidebar() {
    setSidebarOpen((value) => {
      if (!overlay) writePrefs({ sidebar: !value });
      return !value;
    });
  }

  /** Stops watching; the turn carries on and can be opened again. */
  function detachView() {
    openRef.current += 1;
    const controller = abortRef.current;
    abortRef.current = null;
    controller?.abort();
  }

  function newConversation() {
    detachView();
    setCaseState(null);
    setItems([]);
    setConversationId("");
    setConversationTokens(0);
    setSending(false);
    if (overlay) setSidebarOpen(false);
    window.setTimeout(() => inputRef.current?.focus(), 0);
  }

  async function changeScope(hostId: string) {
    if (hostId === scopeHost || sending || scopeChangeRef.current) return;
    if (!conversationId) { setScopeHost(hostId); return; }
    scopeChangeRef.current = true;
    setScopeChanging(true);
    const id = conversationId;
    const opening = openRef.current;
    try {
      await v8Api.call("PATCH", `/api/v8/ai/conversations/${encodeURIComponent(id)}`, { hostId });
      if (opening !== openRef.current) return;
      // Keep the transcript, draft and attachments. Historical confirmations
      // remain pinned to their original targets and are not offered again.
      setScopeHost(hostId);
      setCaseState(null);
      setItems((current) => [...current.map((item) => item.tool?.status === "confirmation_required" && !item.tool.resolution ? { ...item, tool: { ...item.tool, resolution: "expired" as const } } : item), { key: nextKey(), role: "note", content: tx("已切换到 {name}", "Switched to {name}", { name: hostId ? hostName(hostId) : tx("全部主机", "All hosts") }) }]);
      conversations.reload();
    } catch (error) {
      if (opening === openRef.current) toast(tx("切换主机失败", "Could not switch host"), errorMessage(error, t));
    } finally {
      scopeChangeRef.current = false;
      setScopeChanging(false);
    }
  }

  // "Ask AI" from another page: start a fresh conversation on that host,
  // then send once the new scope has rendered and a provider is known.
  const [asked, setAsked] = useState<AskAIRequest | null>(null);
  useEffect(() => {
    const take = () => {
      // On the AI page the hidden floating copy leaves the request to the page.
      if (docked && routeFromPath(window.location.pathname) === "ai") return;
      const request = takeAskAI();
      if (!request) return;
      newConversation();
      setScopeHost(request.hostId || "");
      setAsked(request);
    };
    take();
    return onAskAI(take);
    // newConversation only touches refs and setters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  useEffect(() => {
    if (!asked || sending || conversationId || scopeHost !== (asked.hostId || "") || providers.loading) return;
    setAsked(null);
    void send(asked.prompt);
    // send reads the current render's state, which is what the guard checks.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [asked, sending, conversationId, scopeHost, providers.loading]);

  async function openConversation(row: Record<string, unknown>) {
    const id = String(row.id || "");
    if (id && id === conversationId && sending) return;
    detachView();
    const opening = openRef.current;
    setSending(false);
    setCaseState(null);
    try {
      // Asked together: a turn under way shows as soon as the transcript does.
      const running = v8Api.call<{ runs?: Array<{ id: string; startedAt?: string }> }>("GET", "/api/v8/ai/runs", undefined, { query: { conversationId: id } }).catch(() => ({ runs: [] }));
      const detail = await v8Api.getAIConversation(id);
      // Another conversation or a new question came first: this answer is stale,
      // and showing it would drop the turn already being followed.
      if (opening !== openRef.current) return;
      const conversation = record(detail.conversation);
      setScopeHost(String(conversation.defaultHostId || ""));
      setConversationId(id);
      setConversationTokens(Number(conversation.tokens || 0));
      stickRef.current = true;
      const rows = transcriptFromMessages((detail.messages || []) as Array<Record<string, unknown>>);
      itemsRef.current = rows;
      setItems(rows);
      setEditingQuestion(null);
      void loadRatings(id);
      if (overlay) setSidebarOpen(false);
      // Still being worked on: pick the turn up where it is.
      const run = (await running).runs?.[0];
      if (run && !abortRef.current && opening === openRef.current) void attachRun(run.id, id, Date.parse(run.startedAt || "") || Date.now());
    } catch (error) {
      toast(tx("加载会话失败", "Could not load the conversation"), errorMessage(error, t));
    }
  }

  // After a reload or a page change, go back to the turn still being worked on.
  useEffect(() => {
    if (docked && routeFromPath(window.location.pathname) === "ai") return;
    let cancelled = false;
    const opening = openRef.current;
    void v8Api.call<{ runs?: Array<{ id: string; conversationId?: string; startedAt?: string }> }>("GET", "/api/v8/ai/runs").then((active) => {
      const run = [...(active.runs || [])].sort((a, b) => String(b.startedAt || "").localeCompare(String(a.startedAt || ""))).find((item) => item.conversationId && !item.conversationId.startsWith("diagnostic:"));
      if (cancelled || !run || abortRef.current || itemsRef.current.length || opening !== openRef.current) return;
      void openConversation({ id: run.conversationId });
    }).catch(() => undefined);
    return () => {
      cancelled = true;
    };
    // Once per mount; openConversation only needs the setters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  async function removeConversation(id: string) {
    if (!(await confirm(tx("删除后无法恢复，确定删除这个会话？", "Delete this conversation? This cannot be undone."), { title: tx("删除会话", "Delete conversation"), confirmLabel: tx("删除", "Delete"), destructive: true }))) return;
    try {
      if (id === conversationId && sending && runRef.current) await cancelRun(runRef.current);
      await v8Api.deleteAIConversation(id);
      if (id === conversationId) newConversation();
      conversations.reload();
    } catch (error) {
      toast(tx("删除失败", "Delete failed"), errorMessage(error, t));
    }
  }

  async function saveRename() {
    if (!renaming?.title.trim()) return;
    try {
      const row = (conversations.data?.conversations || []).find((item) => String((item as Record<string, unknown>).id) === renaming.id) as Record<string, unknown> | undefined;
      await v8Api.updateAIConversation(renaming.id, { title: renaming.title.trim(), hostId: String(row?.defaultHostId || "") || undefined });
      setRenaming(null);
      conversations.reload();
    } catch (error) {
      toast(tx("重命名失败", "Rename failed"), errorMessage(error, t));
    }
  }

  async function addMemory() {
    const content = memoryDraft.trim();
    if (!content) return;
    try {
      const result = await v8Api.createAIMemory({ content, hostId: scopeHost || undefined });
      if (result.success !== true) throw new Error(tx("保存失败", "Save failed"));
      setMemoryDraft("");
      memories.reload();
    } catch (error) {
      toast(tx("记忆未保存", "Memory not saved"), errorMessage(error, t));
    }
  }

  async function removeMemory(id: string) {
    try {
      await v8Api.deleteAIMemory(id);
      memories.reload();
    } catch (error) {
      toast(tx("删除失败", "Delete failed"), errorMessage(error, t));
    }
  }

  const updatePending = useCallback((update: (item: ChatItem) => ChatItem) => {
    setItems((current) => {
      const index = current.findIndex((item) => item.pending);
      if (index < 0) return current;
      const next = [...current];
      next[index] = update(next[index]);
      return next;
    });
  }, []);

  async function runCase(target: CaseTarget) {
    const id = caseState?.conversationId || conversationId;
    if (!id) return;
    setCaseState({ conversationId: id, status: "running", target });
    try {
      const response = await v8Api.call<{ report?: { title?: string }; knowledgeId?: string }>("POST", `/api/v8/ai/conversations/${encodeURIComponent(id)}/case`, { target, providerId: activeProviderId || undefined, model: activeModel || undefined });
      setCaseState({ conversationId: id, status: "done", target, title: response.report?.title, savedReport: Boolean(response.report), savedKnowledge: Boolean(response.knowledgeId) });
    } catch (error) {
      setCaseState({ conversationId: id, status: "failed", target, message: errorMessage(error, t) });
    }
  }

  function closeCase() {
    setCaseState(null);
  }

  async function copyText(text: string) {
    try {
      await copyToClipboard(text);
      toast(tx("已复制", "Copied"));
    } catch {
      toast(tx("复制失败", "Copy failed"));
    }
  }

  async function addImages(files: FileList | File[] | null) {
    const list = Array.from(files || []).filter((file) => file.type.startsWith("image/"));
    if (!list.length) return;
    try {
      const encoded = await Promise.all(list.slice(0, 4).map(imageDataURL));
      setImages((current) => [...current, ...encoded].slice(0, 4));
    } catch {
      toast(tx("图片读取失败", "Could not read the image"));
    }
  }

  /** Applies what happened to the card holding this token. */
  function updateCard(token: string, update: (tool: ToolCall) => ToolCall) {
    if (!token) return;
    setItems((current) => current.map((item) => (item.tool && cardToken(item.tool) === token ? { ...item, tool: update(item.tool) } : item)));
  }

  /** Reads a turn to its end. The turn runs on the panel, so a dropped
   * connection only loses the view: it attaches again and reads on from the
   * last event seen. "gone" means the panel no longer holds the turn. */
  async function followRun(runId: string, first: Response | null, controller: AbortController, onFirst?: (event: Record<string, unknown>) => void): Promise<"done" | "gone"> {
    runRef.current = runId;
    let started = false;
    // Text and reasoning arrive a few characters at a time; re-rendering
    // the whole answer for each one made long answers (and code) stutter
    // and freeze. They are applied together at most every 50 ms, and
    // always before any other event so the order on screen stays right.
    let textBuffer = "";
    let reasoningBuffer = "";
    let flushTimer = 0;
    const flushStream = () => {
      if (flushTimer) window.clearTimeout(flushTimer);
      flushTimer = 0;
      const text = textBuffer;
      const reasoning = reasoningBuffer;
      textBuffer = "";
      reasoningBuffer = "";
      if (abortRef.current !== controller) return;
      if (reasoning) updatePending((item) => ({ ...item, reasoning: (item.reasoning || "") + reasoning, reasoningAt: item.reasoningAt || Date.now(), status: "reasoning" }));
      if (text)
        updatePending((item) => {
          const at = Date.now();
          return { ...item, content: item.content + text, status: "generating", firstTokenAt: item.firstTokenAt || at, reasoningEndAt: item.reasoning && !item.reasoningEndAt ? at : item.reasoningEndAt };
        });
    };
    const scheduleFlush = () => {
      if (!flushTimer) flushTimer = window.setTimeout(flushStream, 50);
    };
    const consume = (message: SSEMessage) => {
      if (message.type === "done") {
        flushStream();
        return;
      }
      if (!message.data.trim()) return;
      let event: Record<string, unknown>;
      try {
        event = JSON.parse(message.data) as Record<string, unknown>;
      } catch {
        return;
      }
      if (!started) {
        started = true;
        onFirst?.(event);
      }
      const type = String(event.type || message.event || "").toLowerCase();
      if (type === "delta" && typeof event.content === "string") {
        textBuffer += event.content;
        scheduleFlush();
        return;
      }
      if (type === "reasoning" && typeof event.reasoning === "string") {
        // Reasoning that follows answer text belongs after it.
        if (textBuffer) flushStream();
        reasoningBuffer += event.reasoning;
        scheduleFlush();
        return;
      }
      flushStream();
      if (type === "error") throw new ChatEventError(String(event.message || event.error || tx("AI 请求失败", "AI request failed")), String(event.requestId || ""));
      if (type === "done") return;
      if (type === "action_started") {
        updateCard(String(event.token || ""), (tool) => (tool.resolution === "running" ? tool : { ...tool, resolution: "running", since: turnStartedRef.current || Date.now() }));
        return;
      }
      if (type === "action_result") {
        const status = String(event.status || "");
        updateCard(String(event.token || ""), (tool) => {
          const previous = record(tool.result);
          if (status === "expired") return { ...tool, resolution: "expired", since: undefined };
          return { ...tool, resolution: status === "success" ? "confirmed" : "failed", since: undefined, result: { hostId: previous.hostId, summary: previous.summary, status, result: event.result, ...(event.error ? { error: event.error } : {}) } };
        });
        return;
      }
      if (type === "usage") {
        const usage = record(event.result);
        const used = Number(usage.totalTokens || 0);
        if (used > 0) {
          updatePending((item) => ({ ...item, tokens: used, estimatedTokens: usage.estimated === true }));
          setConversationTokens((value) => value + used);
        }
        return;
      }
      if (type === "tool_result") {
        const tool: ToolCall = { toolName: String(event.toolName || "tool"), status: String(event.status || "success"), host: String(event.host || ""), result: event.result };
        // The answer reads top to bottom: text written before the tool stays
        // above its card, and what the model writes next continues below it.
        setItems((current) => {
          const index = current.findIndex((item) => item.pending);
          const card: ChatItem = { key: nextKey(), role: "tool", content: "", tool };
          if (index < 0) return [...current, card];
          const pending = current[index];
          if (!pending.content.trim() && !pending.reasoning) return [...current.slice(0, index), card, ...current.slice(index)];
          const at = Date.now();
          const sealed: ChatItem = { ...pending, pending: false, finishedAt: at, reasoningEndAt: pending.reasoning && !pending.reasoningEndAt ? at : pending.reasoningEndAt };
          const next: ChatItem = { key: nextKey(), role: "assistant", content: "", reasoning: "", pending: true, status: "tool_running", statusAt: at, modelRound: pending.modelRound, startedAt: pending.startedAt, firstTokenAt: pending.firstTokenAt, model: pending.model, requestId: pending.requestId };
          return [...current.slice(0, index), sealed, card, next, ...current.slice(index + 1)];
        });
        return;
      }
      if (type === "status" && event.status === "fallback") {
        const backup = String(record(event.result).model || "");
        updatePending((item) => ({ ...item, status: "fallback", model: backup ? `${backup} (${tx("备用", "backup")})` : item.model }));
        return;
      }
      if (type === "status" && event.status === "context_compressed") {
        const saved = Number(record(event.result).savedTokens || 0);
        if (saved > 0) updatePending((item) => ({ ...item, savedContext: saved }));
        return;
      }
      if (type === "status" && typeof event.status === "string") {
        const value = event.status.toLowerCase();
        // Calling a tool is the end of the thinking, not more of it.
        if (value === "tool_preparing" || value === "tool_running") updatePending((item) => (item.reasoning && !item.reasoningEndAt ? { ...item, reasoningEndAt: Date.now() } : item));
        if (value === "completed" || value === "done" || value === "provider_resolving_done") return;
        updatePending((item) => ({ ...item, status: item.content && value === "first_delta" ? "generating" : value, statusAt: Date.now(), modelRound: (item.modelRound || 0) + (value === "provider_request" ? 1 : 0) }));
      }
    };
    try {
      return await watchRun({
        runId,
        first,
        signal: controller.signal,
        onMessage: consume,
        onDropped: () => updatePending((item) => ({ ...item, status: "reconnecting" })),
        onResumed: () => updatePending((item) => (item.status === "reconnecting" ? { ...item, status: "working" } : item)),
        unreachableMessage: tx("连接一直没有恢复。任务仍在面板上继续，刷新页面可以接着看。", "The connection did not come back. The task keeps running on the panel; reload the page to follow it."),
        sessionExpiredMessage: tx("登录已过期", "The session has expired"),
      });
    } finally {
      flushStream();
    }
  }

  /** The turn ended: settle what is on screen. */
  async function settleTurn(outcome: "done" | "gone", conversation: string) {
    const finishedAt = Date.now();
    if (outcome === "gone" && conversation) {
      // Finished long enough ago that the panel only has the stored result.
      const detail = await v8Api.getAIConversation(conversation);
      setItems(transcriptFromMessages((detail.messages || []) as Array<Record<string, unknown>>));
      return;
    }
    setItems((current) => current.map((item) => (item.pending ? { ...item, pending: false, finishedAt } : item)).filter((item) => item.role !== "assistant" || item.content.trim() || item.reasoning || item.pending));
  }

  function failTurn(error: unknown, controller: AbortController) {
    if (abortRef.current !== controller) return;
    const aborted = controller.signal.aborted;
    const finishedAt = Date.now();
    // The panel's own words (already readable) beat a generic mapping that
    // would call every failed turn a configuration problem.
    const reason = error instanceof RunUnreachable ? error.message : error instanceof ChatEventError && /\p{Script=Han}/u.test(error.message) ? error.message + (error.requestId ? tx("（请求编号 {id}）", " (request {id})", { id: error.requestId.slice(0, 8) }) : "") : errorMessage(error, t);
    const traceId = error instanceof ChatEventError ? error.requestId : undefined;
    setItems((current) => current.map((item) => {
      if (item.tool?.resolution === "running") return { ...item, tool: { ...item.tool, resolution: "failed" as const, since: undefined, result: { ...record(item.tool.result), error: aborted ? tx("已停止", "Stopped") : reason } } };
      return item.pending ? { ...item, pending: false, finishedAt, failed: !aborted && !item.content, traceId: aborted ? undefined : traceId, content: item.content + (aborted ? (item.content ? `\n\n_${tx("已停止", "Stopped")}_` : `_${tx("已停止", "Stopped")}_`) : `\n\n> ${reason}`) } : item;
    }));
    if (!aborted) toast(tx("AI 请求失败", "AI request failed"), reason);
  }

  function endTurn(controller: AbortController) {
    if (abortRef.current === controller) {
      abortRef.current = null;
      setSending(false);
    }
    conversations.reload();
    memories.reload();
    // Summaries are refreshed after answers; show the new figures.
    setCompressionVersion((value) => value + 1);
  }

  /** Watches a turn this page did not start or lost: a reload, a page change,
   * another conversation opened in between. */
  async function attachRun(runId: string, conversation: string, startedAt: number) {
    turnStartedRef.current = startedAt;
    const controller = new AbortController();
    abortRef.current = controller;
    setSending(true);
    setItems((current) => [...current, { key: nextKey(), role: "assistant", content: "", reasoning: "", pending: true, status: "working", startedAt, model: activeModelRef.current || prefs.model, requestId: runId }]);
    // Events are replayed from the start, so what this turn has stored so far
    // gives way to them. A card still waiting on the first event is the one
    // being approved: the turn has stored nothing yet.
    const onFirst = (event: Record<string, unknown>) => {
      setItems((current) => {
        const rest = current.filter((item) => !item.pending);
        const token = typeof event.token === "string" ? event.token : "";
        if (token && rest.some((item) => item.tool && !item.tool.resolution && cardToken(item.tool) === token)) return current;
        let index = rest.length;
        while (index > 0 && rest[index - 1].role !== "user" && rest[index - 1].role !== "note") index -= 1;
        return [...rest.slice(0, index), ...current.filter((item) => item.pending)];
      });
    };
    try {
      const outcome = await followRun(runId, null, controller, onFirst);
      // What was stored is the whole answer, whatever this view missed on the way.
      if (abortRef.current === controller) await settleTurn(itemsRef.current.at(-1)?.content.trim() ? outcome : "gone", conversation);
    } catch (error) {
      failTurn(error, controller);
    } finally {
      endTurn(controller);
    }
  }

  async function send(text: string, options: { regenerate?: boolean; replace?: string; confirm?: V8AIConfirm[] } = {}) {
    const confirming = options.confirm?.length ? options.confirm : undefined;
    const editing = !confirming && !options.regenerate && options.replace !== undefined;
    const content = text.trim() || (images.length && !confirming && !options.regenerate && !editing ? tx("请看这张截图", "Please look at this screenshot") : "");
    if ((!content && !confirming) || sending || scopeChangeRef.current) return;
    if (reasoningEfforts[reasoningKey] && reasoningCapability.loading) { toast(tx("正在读取推理能力，请稍候", "Loading reasoning support; please wait")); return; }
    const attached = confirming || options.regenerate || editing ? [] : images;
    if (!activeProviderId) {
      toast(tx("尚未配置 AI 接入", "No AI provider configured"), tx("请先在 系统设置 → AI 接入 中填写接口地址和 API Key。", "Add an endpoint and API key under Settings → AI."));
      return;
    }
    openRef.current += 1;
    const controller = new AbortController();
    abortRef.current = controller;
    setSending(true);
    setCaseState(null);
    stickRef.current = true;
    setAtBottom(true);
    const startedAt = Date.now();
    let base = itemsRef.current;
    if (options.regenerate) {
      // Drop the last answer (and its tool cards) and ask again.
      let index = base.length - 1;
      while (index >= 0 && base[index].role !== "user") index -= 1;
      base = base.slice(0, index + 1);
    } else if (editing) {
      // The edited question takes the place of the last one and its answer.
      let index = base.length - 1;
      while (index >= 0 && base[index].role !== "user") index -= 1;
      base = base.slice(0, Math.max(index, 0));
    }
    const history = historyForModel(options.regenerate ? base.slice(0, -1) : base);
    // Approving a card adds no question: the panel adds the result to the turn.
    const outgoing = confirming ? history : [...history, { role: "user", content }];
    const requestId = newRunId();
    const assistant: ChatItem = { key: nextKey(), role: "assistant", content: "", reasoning: "", pending: true, status: confirming ? "tool_execute" : "accepted", startedAt, model: activeModel, requestId };
    const userItems: ChatItem[] = options.regenerate || confirming ? [] : [{ key: nextKey(), role: "user", content, images: attached.length ? attached : undefined }];
    setItems([...base, ...userItems, assistant]);
    if (!options.regenerate && !confirming && !editing) setInput("");
    if (attached.length) setImages([]);
    let activeConversation = conversationId;
    runRef.current = requestId;
    turnStartedRef.current = startedAt;
    try {
      if (!activeConversation) {
        const created = await v8Api.createAIConversation({ title: content.slice(0, 60), hostId: scopeHost || undefined }, { signal: controller.signal });
        activeConversation = String(record(created.conversation).id || "");
        if (!activeConversation) throw new Error(tx("无法创建会话", "Could not create a conversation"));
        setConversationId(activeConversation);
      }
      const payload = { contextType: initialContext, conversationId: activeConversation, hostId: scopeHost || undefined, messages: outgoing, model: activeModel, providerId: activeProviderId, reasoning: activeMode === "deep", mode: activeMode, ...(activeReasoningEffort ? { reasoningEffort: activeReasoningEffort } : {}), memory: memoryOn, requestId, ...(autonomy === "auto" ? { autonomy } : {}), ...(confirming ? { confirmActions: confirming } : {}), ...(attached.length ? { images: attached } : {}), ...(options.regenerate ? { regenerate: true } : {}), ...(editing && options.replace ? { replaceQuestion: options.replace } : {}) } as V8AIChatRequest;
      // A gateway error before the answer starts is retried with the same
      // requestId: the panel attaches to the turn instead of starting another.
      let response: Response;
      for (let attempt = 0; ; attempt += 1) {
        try {
          response = await v8Api.chatAI(payload, { signal: controller.signal });
          break;
        } catch (error) {
          const status = Number((error as { status?: unknown }).status);
          const transient = status === 502 || status === 503 || status === 504 || error instanceof TypeError;
          if (!transient || attempt >= 4 || controller.signal.aborted) throw error;
          updatePending((item) => ({ ...item, status: "reconnecting" }));
          await new Promise((resolve) => window.setTimeout(resolve, 1500 * (attempt + 1)));
        }
      }
      const outcome = await followRun(requestId, response, controller);
      if (abortRef.current === controller) await settleTurn(outcome, activeConversation);
    } catch (error) {
      failTurn(error, controller);
    } finally {
      endTurn(controller);
    }
  }

  /** Stops the turn on the panel, including the command it is waiting for. */
  async function stopTurn() {
    const runId = runRef.current;
    const controller = abortRef.current;
    if (!runId || !controller) return;
    try {
      updatePending((item) => ({ ...item, status: "stopping" }));
      await cancelRun(runId);
      if (abortRef.current === controller) controller.abort();
    } catch {
      if (abortRef.current === controller) {
        updatePending((item) => ({ ...item, status: "working" }));
        toast(tx("停止尚未确认", "Stop not confirmed"), tx("无法确认后台已停止，连接将继续。请重试。", "The server has not confirmed cancellation. Keeping the connection; please retry."));
      }
    }
  }

  function regenerate() {
    const lastUser = [...itemsRef.current].reverse().find((item) => item.role === "user");
    if (lastUser) void send(lastUser.content, { regenerate: true });
  }

  /** Asks the edited last question in place of the original. */
  function resendEdited(original: string, edited: string) {
    setEditingQuestion(null);
    if (!edited.trim() || edited.trim() === original.trim()) return;
    void send(edited, { replace: original });
  }

  async function loadRatings(conversation: string) {
    try {
      const response = await v8Api.call<{ ratings?: Record<string, string> }>("GET", `/api/v8/ai/conversations/${encodeURIComponent(conversation)}/ratings`);
      setRatings((current) => ({ ...current, ...(response.ratings || {}) }));
    } catch {
      /* ratings are an extra: the conversation reads the same without them */
    }
  }

  async function rateAnswer(item: ChatItem, rating: string, note?: string): Promise<boolean> {
    const key = ratingKey(item);
    if (!conversationId || !key) return false;
    try {
      await v8Api.call("POST", `/api/v8/ai/conversations/${encodeURIComponent(conversationId)}/ratings`, { ...(item.messageId ? { messageId: item.messageId } : { requestId: item.requestId }), rating, ...(note ? { note } : {}) });
      setRatings((current) => ({ ...current, [key]: rating }));
      if (note) toast(tx("已记下，谢谢", "Noted, thanks"), tx("可在 AI 用量 中查看评价统计。", "Rating totals are under AI usage."));
      return true;
    } catch (error) {
      toast(tx("评价未保存", "Rating not saved"), errorMessage(error, t));
      return false;
    }
  }

  function markTool(target: ToolCall, resolution: ToolCall["resolution"], patch: Partial<ToolCall> = {}) {
    // The ref is updated at once: the follow-up send() reads it in the same tick.
    const next = itemsRef.current.map((item) => (item.tool === target ? { ...item, tool: { ...target, resolution, ...patch } } : item));
    itemsRef.current = next;
    setItems(next);
  }

  /** Approves cards and continues the turn with their results, as one run the
   * user can watch and stop. */
  async function confirmTools(tools: ToolCall[]) {
    const list = tools.filter((tool) => cardToken(tool));
    if (!list.length || sending) return;
    if (list.some((tool) => String(record(tool.result).risk || "").toUpperCase() === "L3") && !(await confirm(tx("这是高风险操作，确认继续？", "This is a high-risk action. Continue?"), { title: tx("高风险操作", "High-risk action"), confirmLabel: tx("确认执行", "Run"), destructive: true }))) return;
    const since = Date.now();
    const actions: V8AIConfirm[] = list.map((tool) => {
      const data = record(tool.result);
      const label = String(data.summary || toolLabel(tool.toolName, tx)).split("\n", 1)[0];
      markTool(tool, "running", { since });
      return { token: cardToken(tool), source: data.source === "ai" ? "ai" : "mcp", tool: String(data.tool || tool.toolName), hostId: String(data.hostId || scopeHost || ""), noteOk: `${tx("已执行", "Ran")}：${label}`, noteFailed: `${tx("执行失败", "Failed")}：${label}` };
    });
    await send("", { confirm: actions });
  }

  function exportConversation() {
    const title = conversationId ? String(((conversations.data?.conversations || []) as Array<Record<string, unknown>>).find((row) => String(row.id) === conversationId)?.title || "") : "";
    const markdown = transcriptMarkdown(title, itemsRef.current, tx, hostName);
    const url = URL.createObjectURL(new Blob([markdown], { type: "text/markdown;charset=utf-8" }));
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = `${(title || "ai-chat").replace(/[\\/:*?"<>|\s]+/g, "-").slice(0, 60)}-${new Date().toISOString().slice(0, 10)}.md`;
    anchor.click();
    URL.revokeObjectURL(url);
  }

  async function undoChanges(tool: ToolCall, targets: UndoTarget[]) {
    setActionBusy(true);
    try {
      for (const target of targets) {
        const result = await v8Api.call<{ success?: boolean; message?: string }>("POST", "/api/v8/ai/undo", { hostId: target.hostId, path: target.path, ...(target.backup ? { backup: target.backup } : {}), ...(target.created ? { remove: true } : {}), conversationId, note: `${tx("已撤销", "Undone")}：${target.path}` });
        if (!result.success) throw new Error(result.message || tx("撤销失败", "Undo failed"));
      }
      markTool(tool, tool.resolution, { undone: true });
      const undone = targets.length === 1 ? targets[0].path : tx("{count} 个文件", "{count} files", { count: targets.length });
      setItems((current) => [...current, { key: nextKey(), role: "note", content: `${tx("已撤销", "Undone")}：${undone}` }]);
    } catch (error) {
      toast(tx("撤销失败", "Undo failed"), errorMessage(error, t));
    } finally {
      setActionBusy(false);
    }
  }

  async function rejectTool(tool: ToolCall) {
    const data = record(tool.result);
    const token = cardToken(tool);
    const label = String(data.summary || toolLabel(tool.toolName, tx)).split("\n", 1)[0];
    markTool(tool, "rejected");
    if (token) await v8Api.call("POST", `/api/v8/ai/actions/${encodeURIComponent(token)}/reject`, { conversationId, hostId: String(data.hostId || scopeHost || ""), note: `${tx("已拒绝", "Rejected")}：${label}` }).catch(() => undefined);
  }

  // A log or an error someone copied, analysed without pasting it by hand.
  async function analyseClipboard() {
    let text = "";
    try {
      text = (await navigator.clipboard.readText()).trim();
    } catch {
      // Reading was refused; said below like an empty clipboard.
    }
    if (!text) {
      toast(tx("剪贴板里没有文字", "There is no text on the clipboard"), tx("先复制要分析的日志或报错。截图可以直接粘贴到输入框。", "Copy the log or error first. A screenshot can be pasted into the composer."));
      return;
    }
    void send(askPrompts.clipboard(text));
  }

  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (promptMenuOpen && !event.nativeEvent.isComposing) {
      const count = promptMatches.length;
      if (event.key === "ArrowDown" && count) { event.preventDefault(); setPromptIndex((index) => (index + 1) % count); return; }
      if (event.key === "ArrowUp" && count) { event.preventDefault(); setPromptIndex((index) => (index - 1 + count) % count); return; }
      if ((event.key === "Enter" || event.key === "Tab") && count) { event.preventDefault(); applyPrompt(promptMatches[Math.min(promptIndex, count - 1)]); return; }
      if (event.key === "Escape") { event.preventDefault(); setPromptMenuClosed(input); return; }
    }
    if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
      event.preventDefault();
      void send(input);
    }
  }

  // Opened from the Kubernetes pages: questions about the clusters.
  const suggestions = !scopeHost && initialSource.includes("/k8s")
    ? [
        tx("检查集群的健康状况，列出未就绪或反复重启的 Pod 和原因", "Check the clusters and list pods that are not ready or keep restarting, with causes"),
        tx("有哪些负载的副本没有全部就绪？为什么？", "Which workloads are not fully ready, and why?"),
        tx("集群的节点资源还够吗？哪些项目用得最多？", "Do the nodes have enough resources? Which projects use the most?"),
        tx("最近的 Warning 事件说明了什么问题？", "What do the recent warning events point to?"),
      ]
    : scopeHost
    ? [
        tx("这台主机现在有问题吗？", "Is anything wrong with this host right now?"),
        tx("CPU 或内存为什么偏高？找出原因", "Why is CPU or memory high? Find the cause"),
        tx("最近一小时有哪些错误日志？", "What errors were logged in the last hour?"),
        tx("磁盘空间被什么占了？哪些可以清理", "What is using the disk, and what can be cleaned up?"),
      ]
    : [
        tx("做一个咖啡店官网，并部署到我的服务器上", "Build a coffee shop website and deploy it to my server"),
        tx("搜一下今天的科技新闻，挑三条讲讲", "Search today's tech news and walk me through three stories"),
        tx("检查所有服务器的健康状况，列出需要关注的问题", "Check every server and list what needs attention"),
        tx("用 Python 写一个批量重命名文件的脚本", "Write a Python script that renames files in bulk"),
      ];
  const memoryRows = (memories.data?.memories || []) as Array<Record<string, unknown>>;
  // Only claim "no provider" after the list actually loaded (a hidden dock does not fetch).
  const noProvider = providers.data !== undefined && !providers.loading && !providerOptions.length;
  const greeting = { morning: tx("早上好", "Good morning"), noon: tx("中午好", "Good afternoon"), afternoon: tx("下午好", "Good afternoon"), evening: tx("晚上好", "Good evening") }[greetingPart()];
  const lastAssistantKey = [...items].reverse().find((item) => item.role === "assistant")?.key;
  const lastUserKey = [...items].reverse().find((item) => item.role === "user")?.key;
  const waitingCards = items.filter((item) => item.tool?.status === "confirmation_required" && !item.tool.resolution && cardToken(item.tool)).map((item) => item.tool as ToolCall);
  const renderCard = (item: ChatItem) => item.tool?.toolName === "todo_update" ? <TaskChecklist tool={item.tool} tx={tx} live={sending && item.key === lastChecklistKey} /> : item.tool ? <ToolCard tool={item.tool} hostName={hostName} tx={tx} now={now} onConfirm={(tool) => void confirmTools([tool])} onReject={(tool) => void rejectTool(tool)} onUndo={(tool, targets) => void undoChanges(tool, targets)} onAsk={(text) => void send(text)} busy={actionBusy || sending} /> : null;
  const empty = !items.length;
  // A task updates its checklist many times; each turn shows only the latest.
  const supersededChecklists = new Set<string>();
  const lastChecklistKey = [...items].reverse().find((item) => item.tool?.toolName === "todo_update")?.key;
  {
    let latest = "";
    for (const item of items) {
      if (item.role === "user") latest = "";
      else if (item.tool?.toolName === "todo_update") {
        if (latest) supersededChecklists.add(latest);
        latest = item.key;
      }
    }
  }

  const sidebar = (
    <aside className={cn("flex min-h-0 w-64 shrink-0 flex-col border-r border-border/70", overlay ? "absolute inset-y-0 left-0 z-20 max-w-[85%] bg-card shadow-elev3" : "bg-muted/20")}>
      <div className="flex items-center gap-1 p-2">
        <Button variant="ghost" className="h-9 flex-1 justify-start gap-2 px-2.5" onClick={newConversation}><MessageSquarePlus className="h-4 w-4 text-primary" />{tx("新对话", "New chat")}</Button>
        <Button variant="ghost" size="icon" className="h-9 w-9" onClick={toggleSidebar} aria-label={tx("收起会话列表", "Hide chats")}><PanelLeftClose className="h-4 w-4" /></Button>
      </div>
      <label className="relative mx-2 mb-2 block">
        <Search className="pointer-events-none absolute left-2.5 top-2.5 h-3.5 w-3.5 text-muted-foreground" />
        <Input value={search} onChange={(event) => setSearch(event.target.value)} placeholder={tx("搜索会话", "Search chats")} className="h-9 w-full rounded-lg border border-border/70 bg-background pl-8 pr-2 text-sm" />
      </label>
      <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-2">
        {conversations.loading && !conversationGroups.length ? <p className="px-2 py-1 text-xs text-muted-foreground">{tx("加载中…", "Loading…")}</p> : null}
        {!conversations.loading && !conversationGroups.length ? <p className="px-2 py-1 text-xs text-muted-foreground">{search ? tx("没有匹配的会话", "No matching chats") : tx("还没有会话", "No conversations yet")}</p> : null}
        {conversationGroups.map((group) => (
          <div key={group.bucket} className="mb-2">
            <p className="px-2 pb-1 pt-2 text-micro font-medium text-muted-foreground">{bucketTitle[group.bucket]}</p>
            {group.rows.map((row) => {
              const id = String(row.id || "");
              const active = id === conversationId;
              return renaming?.id === id ? (
                <div key={id} className="flex gap-1 py-0.5">
                  <Input autoFocus value={renaming.title} onChange={(event) => setRenaming({ id, title: event.target.value })} onKeyDown={(event) => { if (event.key === "Enter") void saveRename(); if (event.key === "Escape") setRenaming(null); }} className="h-8 min-w-0 flex-1 rounded-md border bg-background px-2 text-xs" />
                  <Button size="icon" variant="ghost" className="h-8 w-8" onClick={() => void saveRename()} aria-label={tx("保存", "Save")}><Check className="h-3.5 w-3.5" /></Button>
                </div>
              ) : (
                <div key={id} className={cn("group flex items-center gap-1 rounded-lg px-2 py-1.5 text-body-sm transition-colors", active ? "bg-card font-medium text-foreground shadow-elev1" : "text-foreground/80 hover:bg-foreground/[0.05]")}>
                  <PlainButton type="button" className="min-w-0 flex-1 text-left" onClick={() => void openConversation(row)} title={`${String(row.title || "")} · ${formatTimestamp(row.updatedAt)}`}>
                    <span className="flex items-center gap-1.5">
                      {row.defaultHostId ? <Server className="h-3 w-3 shrink-0 text-muted-foreground" /> : null}
                      <span className="truncate">{String(row.title || tx("未命名会话", "Untitled"))}</span>
                    </span>
                  </PlainButton>
                  <PlainButton type="button" className="rounded p-1 text-muted-foreground opacity-0 transition hover:bg-background hover:text-foreground group-hover:opacity-100" aria-label={tx("重命名", "Rename")} onClick={() => setRenaming({ id, title: String(row.title || "") })}><Pencil className="h-3 w-3" /></PlainButton>
                  <PlainButton type="button" className="rounded p-1 text-destructive opacity-0 transition hover:bg-background group-hover:opacity-100" aria-label={tx("删除", "Delete")} onClick={() => void removeConversation(id)}><Trash2 className="h-3 w-3" /></PlainButton>
                </div>
              );
            })}
          </div>
        ))}
      </div>
      <div className="space-y-0.5 border-t border-border/70 p-2">
        {isAdmin && (
          <PlainButton type="button" onClick={() => setConfigOpen(true)} className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-body-sm text-foreground/80 hover:bg-foreground/[0.05]">
            <SlidersHorizontal className="h-4 w-4 text-primary" />
            <span className="flex-1">{tx("模型配置", "Model settings")}</span>
            <span className="max-w-[6rem] truncate text-xs text-muted-foreground">{activeModel}</span>
          </PlainButton>
        )}
        {/* A short page keeps the chat list readable: usage shrinks to its total. */}
        {isAdmin && <div className="px-0.5 pb-1"><AIUsageSidebar refreshKey={compressionVersion} compact={overlay || (height > 0 && height < 860)} /></div>}
        {isAdmin && (
          <PlainButton type="button" onClick={() => { setOpsTab(undefined); setTraceQuery(undefined); setOpsOpen(true); }} className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-body-sm text-foreground/80 hover:bg-foreground/[0.05]">
            <Bot className="h-4 w-4 text-primary" />
            <span className="flex-1">{tx("AI 运维中心", "AI operations")}</span>
          </PlainButton>
        )}
        <PlainButton type="button" onClick={() => setMemoryOpen(true)} className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-body-sm text-foreground/80 hover:bg-foreground/[0.05]">
          <Brain className="h-4 w-4 text-primary" />
          <span className="flex-1">{tx("长期记忆", "Memory")}</span>
          <span className="text-xs text-muted-foreground">{memoryRows.length}</span>
        </PlainButton>
      </div>
    </aside>
  );

  const composer = (
    <form className={cn("mx-auto w-full max-w-3xl", docked ? "px-2 pb-2" : "px-4 pb-4")} onSubmit={(event: FormEvent) => { event.preventDefault(); void send(input); }}>
      <div className="relative rounded-2xl border border-border/80 bg-card shadow-elev2 transition-[border-color,box-shadow] focus-within:border-primary/50 focus-within:shadow-[0_0_0_3px_hsl(var(--primary)/0.12)]">
        {promptMenuOpen && <PromptMenu below={empty} prompts={promptMatches} active={Math.min(promptIndex, Math.max(0, promptMatches.length - 1))} onPick={applyPrompt} onManage={() => { setInput(""); setLibraryOpen(true); }} />}
        {images.length > 0 && (
          <div className="flex flex-wrap gap-2 px-3 pt-3">
            {images.map((src, index) => (
              <span key={index} className="relative">
                <img src={src} alt="" className="h-14 w-20 rounded-lg border object-cover" />
                <PlainButton type="button" onClick={() => setImages((current) => current.filter((_, other) => other !== index))} className="absolute -right-1.5 -top-1.5 grid h-5 w-5 place-items-center rounded-full bg-foreground text-background" aria-label={tx("移除图片", "Remove image")}><X className="h-3 w-3" /></PlainButton>
              </span>
            ))}
          </div>
        )}
        <Textarea
          ref={inputRef}
          data-ai-composer
          value={input}
          onChange={(event) => { setInput(event.target.value); setPromptIndex(0); }}
          onPaste={(event) => {
            const files = Array.from(event.clipboardData?.files || []).filter((file) => file.type.startsWith("image/"));
            if (files.length) {
              event.preventDefault();
              void addImages(files);
            }
          }}
          onKeyDown={onKeyDown}
          rows={1}
          disabled={noProvider}
          placeholder={scopeHost ? tx("描述问题，例如：nginx 访问很慢，帮我查一下", "Describe the problem, e.g. nginx is slow, please check") : tx("问我任何问题，或者让我做点什么…", "Ask me anything, or ask me to make something…")}
          className="field-bare block max-h-[220px] min-h-[52px] w-full resize-none bg-transparent px-4 pb-1 pt-3.5 text-title leading-6 placeholder:text-muted-foreground/70 max-md:max-h-[140px] max-md:min-h-[44px] max-md:pt-2.5"
        />
        <div className="flex flex-wrap items-center gap-1 px-2 pb-2">
          <ModelPicker providers={providerOptions} providerId={activeProviderId} model={activeModel} models={modelOptions} roster={roster.data?.models || []} traits={models.data?.traits as Record<string, unknown> | undefined} loading={models.loading} onPick={pickModel} onRefresh={() => models.reload()} onConfigure={isAdmin ? () => setConfigOpen(true) : undefined} tx={tx} disabled={!provider} />
          <ModeSwitch mode={activeMode} traits={modelTraits} onChange={pickMode} tx={tx} compact={overlay} />
          <ReasoningEffortPicker key={reasoningKey} providerId={activeProviderId} model={activeModel} value={activeReasoningEffort} capability={currentReasoningCapability} admin={isAdmin} disabled={sending || scopeChanging || !provider} tx={tx} onTested={() => reasoningCapability.reload()} onChange={(value) => { const next = { ...reasoningEfforts, [reasoningKey]: value }; setReasoningEfforts(next); writePrefs({ reasoningEfforts: next }); }} />
          <Input className="w-auto" ref={fileRef} type="file" accept="image/png,image/jpeg,image/webp,image/gif" multiple hidden onChange={(event) => { void addImages(event.target.files); event.target.value = ""; }} />
          <PlainButton type="button" onClick={() => fileRef.current?.click()} disabled={images.length >= 4} title={tx("附上截图（也可直接粘贴）。需要模型支持图片识别。", "Attach a screenshot (or paste one). The model must support images.")} className="inline-flex h-8 items-center gap-1 rounded-lg px-2 text-xs text-muted-foreground transition-colors hover:bg-muted disabled:opacity-50">
            <ImagePlus className="h-3.5 w-3.5" />{!overlay && tx("截图", "Image")}
          </PlainButton>
          <PlainButton type="button" onClick={toggleMemory} aria-pressed={memoryOn} title={memoryOn ? tx("记忆已开启：会参考你保存的长期记忆，并记住你说「记住…」的内容", "Memory on: uses saved memories and keeps what you ask it to remember") : tx("记忆已关闭：本次对话不读取也不保存长期记忆", "Memory off: this chat neither reads nor saves memories")} className={cn("inline-flex h-8 items-center gap-1 rounded-lg px-2 text-xs transition-colors", memoryOn ? "text-primary hover:bg-primary/10" : "text-muted-foreground line-through decoration-muted-foreground/60 hover:bg-muted")}>
            <Brain className="h-3.5 w-3.5" />{!overlay && tx("记忆", "Memory")}
          </PlainButton>
          {typeof navigator !== "undefined" && typeof navigator.clipboard?.readText === "function" && <PlainButton type="button" disabled={sending || noProvider} onClick={() => void analyseClipboard()} title={tx("分析剪贴板里的日志、报错或配置", "Analyse a log, error or configuration on the clipboard")} className="inline-flex h-8 items-center gap-1 rounded-lg px-2 text-xs text-muted-foreground transition-colors hover:bg-muted disabled:opacity-50">
            <ClipboardPaste className="h-3.5 w-3.5" />{!overlay && tx("剪贴板", "Clipboard")}
          </PlainButton>}
          <PlainButton type="button" onClick={() => setLibraryOpen(true)} title={tx("提示词库：常用的提问存起来，输入 / 就能调出", "Prompt library: keep questions you ask often and bring them up with /")} className="inline-flex h-8 items-center gap-1 rounded-lg px-2 text-xs text-muted-foreground transition-colors hover:bg-muted">
            <BookMarked className="h-3.5 w-3.5" />{!overlay && tx("提示词", "Prompts")}
          </PlainButton>
          <PlainButton type="button" onClick={toggleAutonomy} aria-pressed={autonomy === "auto"} title={autonomy === "auto" ? tx("自动执行：修改操作不再逐个确认，全部记入审计；高危操作（L3）仍然需要你确认。点击改回逐个确认", "Automatic: changes run without asking and are audited; high-risk (L3) actions still ask you. Click to approve each change") : tx("逐个确认：每个修改操作都等你确认。点击改为自动执行（高危操作仍会确认）", "Approve each: every change waits for you. Click to run changes automatically (high-risk actions still ask)")} className={cn("inline-flex h-8 items-center gap-1 rounded-lg px-2 text-xs transition-colors", autonomy === "auto" ? "bg-warning/10 text-warning hover:bg-warning/15" : "text-muted-foreground hover:bg-muted")}>
            {autonomy === "auto" ? <FastForward className="h-3.5 w-3.5" /> : <ShieldCheck className="h-3.5 w-3.5" />}{!overlay && (autonomy === "auto" ? tx("自动执行", "Automatic") : tx("逐个确认", "Approve each"))}
          </PlainButton>
          <ScopePicker hosts={hostList} value={scopeHost} onChange={changeScope} disabled={sending || scopeChanging} compact={overlay} tx={tx} />
          <div className="ml-auto">
            {sending ? (
              <Button type="button" size="icon" variant="outline" className="h-8 w-8 rounded-lg" onClick={stopTurn} aria-label={tx("停止", "Stop")} title={tx("停止，包括正在执行的命令", "Stop, including any running command")}><Square className="h-3.5 w-3.5 fill-current" /></Button>
            ) : (
              <Button type="submit" size="icon" className="h-8 w-8 rounded-lg" disabled={(!input.trim() && !images.length) || noProvider || scopeChanging} aria-label={tx("发送", "Send")} title={tx("发送（Enter），换行（Shift+Enter）", "Send (Enter); new line (Shift+Enter)")}><ArrowUp className="h-4 w-4" /></Button>
            )}
          </div>
        </div>
      </div>
      {!docked && <p className="mt-2 text-center text-micro text-muted-foreground max-md:hidden">{autonomy === "auto" ? tx("修改操作会自动执行并记入审计日志，高危操作仍需你确认。AI 也可能出错，请核对关键信息。", "Changes run automatically and are audited; high-risk actions still ask you. AI can be wrong; double-check what matters.") : tx("只读检查会自动执行；修改主机的操作需要你确认，并全部记入审计日志。AI 也可能出错，请核对关键信息。", "Read-only checks run automatically; changes need your approval and are audited. AI can be wrong; double-check what matters.")}</p>}
    </form>
  );

  const transcript = (
    <div className={cn("mx-auto w-full max-w-3xl space-y-6", docked ? "px-3 py-4" : "px-4 py-6")}>
      {items.map((item, index) => {
        // Text and tool cards of one answer sit close together, in order.
        const previous = items[index - 1];
        const inTurn = (other?: ChatItem) => other?.role === "assistant" || other?.role === "tool";
        const tight = inTurn(previous) && inTurn(item) ? "!mt-3" : "";
        if (isQuietRead(item) && isQuietRead(previous)) return null;
        if (item.tool?.toolName === "todo_update" && supersededChecklists.has(item.key)) return null;
        if (isQuietRead(item) && isQuietRead(items[index + 1])) {
          let stop = index + 1;
          while (isQuietRead(items[stop])) stop += 1;
          return <div key={item.key} className={cn("flex min-w-0 justify-start pl-10", tight)}><ToolGroup tools={items.slice(index, stop)} tx={tx} render={renderCard} /></div>;
        }
        if (item.role === "tool" && item.tool) return <div key={item.key} className={cn("flex min-w-0 justify-start pl-10", tight)}>{renderCard(item)}</div>;
        if (item.silent) return null;
        if (item.role === "note") return <div key={item.key} className="flex min-w-0 justify-center"><span title={item.content} className="min-w-0 max-w-[90%] truncate rounded-full border border-border/70 bg-muted/50 px-3 py-1 text-micro text-muted-foreground">{item.content}</span></div>;
        if (item.role === "user" && editingQuestion?.key === item.key) return (
          <form key={item.key} className="flex flex-col items-end gap-1.5" onSubmit={(event) => { event.preventDefault(); resendEdited(item.content, editingQuestion.text); }}>
            <Textarea autoFocus value={editingQuestion.text} rows={Math.min(8, Math.max(2, editingQuestion.text.split("\n").length))} onChange={(event) => setEditingQuestion({ key: item.key, text: event.target.value })} onKeyDown={(event) => { if (event.key === "Escape") setEditingQuestion(null); if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) { event.preventDefault(); resendEdited(item.content, editingQuestion.text); } }} className="w-full max-w-[85%] resize-y rounded-2xl rounded-br-md border border-primary/40 bg-background px-4 py-2.5 text-title leading-7 outline-none focus-visible:ring-2 focus-visible:ring-ring/40" />
            <div className="flex items-center gap-1.5 text-micro text-muted-foreground">
              <span className="hidden sm:inline">{tx("改好后会替换原来的提问和回答", "Replaces the original question and its answer")}</span>
              <Button type="button" size="sm" variant="ghost" className="h-7" onClick={() => setEditingQuestion(null)}>{tx("取消", "Cancel")}</Button>
              <Button type="submit" size="sm" className="h-7" disabled={!editingQuestion.text.trim() || editingQuestion.text.trim() === item.content.trim()}>{tx("重新发送", "Resend")}</Button>
            </div>
          </form>
        );
        if (item.role === "user") return (
          <div key={item.key} className="group flex flex-col items-end">
            <div className="min-w-0 max-w-[85%] whitespace-pre-wrap rounded-2xl [overflow-wrap:anywhere] rounded-br-md bg-muted px-4 py-2.5 text-title leading-7">
              {item.images?.length ? <div className="mb-2 flex flex-wrap gap-1.5">{item.images.map((src, index) => <img key={index} src={src} alt="" className="h-20 max-w-[10rem] rounded-lg border object-cover" />)}</div> : null}
              {item.content}
            </div>
            <div className="mt-1 flex items-center gap-0.5 text-micro text-muted-foreground opacity-60 transition-opacity focus-within:opacity-100 group-hover:opacity-100">
              <PlainButton type="button" onClick={() => void copyText(item.content)} className="inline-flex h-6 items-center gap-1 rounded-md px-1.5 hover:bg-muted hover:text-foreground" title={tx("复制提问", "Copy question")}><Copy className="h-3 w-3" />{tx("复制", "Copy")}</PlainButton>
              {item.key === lastUserKey && !item.images?.length && conversationId && !sending && <PlainButton type="button" onClick={() => setEditingQuestion({ key: item.key, text: item.content })} className="inline-flex h-6 items-center gap-1 rounded-md px-1.5 hover:bg-muted hover:text-foreground" title={tx("修改这个提问并重新发送", "Edit this question and send it again")}><Pencil className="h-3 w-3" />{tx("编辑", "Edit")}</PlainButton>}
            </div>
          </div>
        );
        let start = index;
        while (start > 0 && inTurn(items[start - 1])) start -= 1;
        let end = index;
        while (end < items.length - 1 && inTurn(items[end + 1])) end += 1;
        const turnText = items.slice(start, end + 1).filter((other) => other.role === "assistant").map((other) => other.content.trim()).filter(Boolean).join("\n\n");
        const turnEnd = !items.slice(index + 1, end + 1).some((other) => other.role === "assistant" && (other.content.trim() || other.pending));
        // The question this answer replies to, for "copy question and answer".
        const question = [...items.slice(0, start)].reverse().find((other) => other.role === "user")?.content || "";
        return <div key={item.key} className={tight}><AssistantMessage item={item} tx={tx} now={now} last={item.key === lastAssistantKey || (turnEnd && end === items.length - 1)} busy={sending} continued={items.slice(start, index).some((other) => other.role === "assistant")} turnEnd={turnEnd} turnText={turnText} question={question} rating={ratings[ratingKey(item)]} onRate={conversationId && ratingKey(item) ? (rating, note) => rateAnswer(item, rating, note) : undefined} onCopy={(text) => void copyText(text)} onRegenerate={regenerate} onTrace={isAdmin ? (id) => { setTraceQuery(id.slice(0, 8)); setOpsTab("traces"); setOpsOpen(true); } : undefined} /></div>;
      })}
      {waitingCards.length > 1 && !sending && (
        <div className="flex items-center gap-2 pl-10 text-xs text-muted-foreground">
          <span>{tx("{count} 个操作待确认", "{count} actions need approval", { count: waitingCards.length })}</span>
          <Button size="sm" className="h-7 px-2 text-xs" onClick={() => void confirmTools(waitingCards)}><Check className="h-3.5 w-3.5" />{tx("全部确认", "Approve all")}</Button>
        </div>
      )}
      {caseState && caseState.conversationId === conversationId && !sending && <CaseCard state={caseState} tx={tx} onRun={(target) => void runCase(target)} onDismiss={closeCase} onOpen={() => { setOpsTab("reports"); setOpsOpen(true); }} />}
    </div>
  );

  const emptyState = (
    <div className={cn("mx-auto flex w-full max-w-3xl flex-col items-center text-center", docked ? "gap-4 px-3 py-8" : "gap-6 px-4 pb-6 pt-[12vh]")}>
      <div className="flex items-center gap-3">
        <span className="grid h-10 w-10 place-items-center rounded-2xl bg-primary/10 text-primary"><Sparkles className="h-5 w-5" /></span>
        <p className={cn("font-semibold tracking-tight", docked ? "text-lg" : "text-3xl")}>{scopeHost ? tx("一起看看 {name}", "Let's look at {name}", { name: hostName(scopeHost) }) : tx("{greeting}，有什么可以帮你？", "{greeting}, how can I help?", { greeting })}</p>
      </div>
      {noProvider ? (
        <div className="w-full max-w-xl rounded-2xl border border-warning/40 bg-warning/5 p-4 text-left text-sm">
          <p className="font-medium">{tx("还没有配置 AI 接入", "No AI provider configured yet")}</p>
          <p className="mt-1 text-xs text-muted-foreground">{tx("填写兼容 OpenAI 的接口地址、API Key 和模型后即可使用，不需要先添加主机。", "Add an OpenAI-compatible endpoint, API key and model. No host is required.")}</p>
          {isAdmin ? <Button size="sm" className="mt-3" onClick={() => setConfigOpen(true)}><SlidersHorizontal className="h-4 w-4" />{tx("配置模型", "Set up a model")}</Button> : <p className="mt-2 text-xs text-muted-foreground">{tx("请联系管理员在 AI 助手中配置模型。", "Ask an administrator to set up a model in the AI assistant.")}</p>}
        </div>
      ) : null}
      {!docked && composer}
      {!noProvider && (
        <div className={cn("grid w-full gap-2", docked ? "" : "sm:grid-cols-2")}>
          {suggestions.map((value) => <PlainButton key={value} type="button" onClick={() => void send(value)} className="rounded-xl border border-border/70 bg-card/60 px-3.5 py-2.5 text-left text-body-sm text-foreground/80 transition hover:border-primary/40 hover:bg-primary/5 hover:text-foreground">{value}</PlainButton>)}
        </div>
      )}
    </div>
  );

  return (
    <div ref={rootRef} data-slot="ai-root" className={cn("relative flex min-h-0 overflow-hidden bg-background", docked ? "h-full" : isDesktop() ? "h-full min-h-[360px] rounded-xl border border-border/70 bg-card" : "h-[calc(100vh-6.5rem)] min-h-[520px] max-md:h-[calc(100dvh-8.75rem-env(safe-area-inset-bottom))] max-md:min-h-[380px] rounded-2xl border border-border/70 bg-card shadow-elev1")}>
      {confirmDialog}
      <PromptLibraryDialog open={libraryOpen} onOpenChange={setLibraryOpen} isAdmin={isAdmin} initialBody={input} onUse={applyPrompt} />
      <PromptFillDialog prompt={filling} onClose={() => setFilling(null)} onDone={(text) => { setFilling(null); placePrompt(text); }} />
      {sidebarShown && sidebar}
      {overlay && sidebarShown && <PlainButton type="button" aria-label={tx("关闭会话列表", "Close chats")} className="absolute inset-0 z-10 bg-foreground/10" onClick={() => setSidebarOpen(false)} />}
      <section className="relative flex min-h-0 min-w-0 flex-1 flex-col">
        <header className="flex h-12 shrink-0 items-center gap-1 px-2">
          {!sidebarShown && <Button size="icon" variant="ghost" className="h-8 w-8" onClick={toggleSidebar} aria-label={tx("显示会话列表", "Show chats")} title={tx("会话列表", "Chats")}><PanelLeftOpen className="h-4 w-4" /></Button>}
          {!sidebarShown && <Button size="icon" variant="ghost" className="h-8 w-8" onClick={newConversation} aria-label={tx("新对话", "New chat")} title={tx("新对话", "New chat")}><Plus className="h-4 w-4" /></Button>}
          <p className="min-w-0 flex-1 truncate px-1 text-sm font-medium text-foreground/80">
            {conversationId ? String(((conversations.data?.conversations || []) as Array<Record<string, unknown>>).find((row) => String(row.id) === conversationId)?.title || "") : ""}
          </p>
          {isAdmin && conversationId && !empty && <Button size="icon" variant="ghost" className="h-8 w-8" onClick={() => setCaseState({ conversationId, status: "ask" })} disabled={sending || caseState?.status === "running"} aria-label={tx("整理成处理记录", "Write up as a process record")} title={tx("整理成处理记录（报告 / 知识库）", "Write up as a process record (reports / knowledge)")}><FileText className="h-4 w-4" /></Button>}
          {!empty && <Button size="icon" variant="ghost" className="h-8 w-8" onClick={exportConversation} disabled={sending} aria-label={tx("导出对话", "Export chat")} title={tx("导出为 Markdown", "Export as Markdown")}><FileDown className="h-4 w-4" /></Button>}
          {conversationId && <CompressionControl conversationId={conversationId} version={compressionVersion} busy={sending} tx={tx} onCompressed={(stats) => setItems((current) => [...current, { key: nextKey(), role: "note", content: tx("已压缩上下文：前 {n} 条消息改用摘要发送，≈{before} → ≈{after} tokens", "Context compressed: the first {n} messages are now sent as a summary, ≈{before} → ≈{after} tokens", { n: stats.coveredMessages, before: tokenLabel(stats.lastBeforeTokens), after: tokenLabel(stats.lastAfterTokens) }) }])} />}
          {conversationId && conversationTokens > 0 && <span className="shrink-0 rounded-full bg-muted px-2 py-0.5 text-micro tabular-nums text-muted-foreground" title={tx("本对话累计消耗的 token", "Tokens used by this conversation")}>{tokenLabel(conversationTokens)} tokens</span>}
          {isAdmin && !sidebarShown && <Button size="icon" variant="ghost" className="h-8 w-8" onClick={() => setConfigOpen(true)} aria-label={tx("模型配置", "Model settings")} title={tx("模型配置", "Model settings")}><SlidersHorizontal className="h-4 w-4" /></Button>}
          {docked && onClose && <Button size="icon" variant="ghost" className="h-8 w-8" onClick={onClose} aria-label={tx("关闭", "Close")}><X className="h-4 w-4" /></Button>}
        </header>
        {/* The jump-to-bottom button lives in the transcript area, so it always
            sits just above the composer whatever the composer's height. */}
        <div className="relative min-h-0 flex-1">
          <div ref={scrollRef} onScroll={onScroll} className="h-full overflow-y-auto">
            {empty ? emptyState : transcript}
          </div>
          {!atBottom && !empty && (
            <PlainButton type="button" onClick={scrollToBottom} aria-label={tx("回到底部", "Scroll to bottom")} title={tx("回到底部", "Scroll to bottom")} className="absolute bottom-3 left-1/2 z-10 grid h-8 w-8 -translate-x-1/2 max-md:left-auto max-md:right-3 max-md:translate-x-0 place-items-center rounded-full border border-border/80 bg-card text-muted-foreground shadow-elev2 transition-colors hover:bg-muted hover:text-foreground"><ArrowDown className="h-4 w-4" /></PlainButton>
          )}
        </div>
        {(!empty || docked) && composer}
      </section>

      {isAdmin && <AIOpsCenter open={opsOpen} onOpenChange={setOpsOpen} providers={providerOptions} initialTab={opsTab} traceQuery={traceQuery} />}
      {isAdmin && <AIModelConfigDialog open={configOpen} onOpenChange={setConfigOpen} providers={configProviders} editableIds={editableIds} activeProviderId={activeProviderId} onSaved={configSaved} onRosterChanged={() => roster.reload()} />}
      <Dialog open={memoryOpen} onOpenChange={setMemoryOpen}>
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2"><Brain className="h-4 w-4 text-primary" />{tx("长期记忆", "Long-term memory")}{scopeHost ? ` · ${hostName(scopeHost)}` : ""}</DialogTitle>
            <DialogDescription>{tx("AI 会在回答时参考这些内容。也可以在对话里直接说「记住……」。输入框旁的「记忆」开关可以为单次对话关闭记忆。", "The assistant uses these when answering. You can also say \"remember …\" in chat. The Memory switch by the input turns it off for a chat.")}</DialogDescription>
          </DialogHeader>
          <div className="flex gap-2">
            <Input value={memoryDraft} onChange={(event) => setMemoryDraft(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") void addMemory(); }} placeholder={tx("例如：web01 是生产数据库服务器", "e.g. web01 runs the production database")} className="h-9 min-w-0 flex-1 rounded-lg border bg-background px-3 text-sm" />
            <Button onClick={() => void addMemory()} disabled={!memoryDraft.trim()}><Plus className="h-4 w-4" />{tx("添加", "Add")}</Button>
          </div>
          <div className="max-h-80 space-y-1 overflow-y-auto">
            {memoryRows.length === 0 ? <p className="py-6 text-center text-sm text-muted-foreground">{tx("还没有记忆", "No memories yet")}</p> : memoryRows.map((row) => (
              <div key={String(row.id)} className="group flex items-start gap-2 rounded-lg px-2.5 py-2 text-sm hover:bg-muted">
                <span className="min-w-0 flex-1 break-words">{String(row.key || "").startsWith("explicit_") ? String(row.value || "") : <><span className="font-medium">{String(row.key || "")}</span>{row.value && row.value !== row.key ? <span className="text-muted-foreground"> — {String(row.value)}</span> : null}</>}</span>
                <PlainButton type="button" className="rounded p-1 text-destructive opacity-60 hover:bg-destructive/10 group-hover:opacity-100" aria-label={tx("删除记忆", "Delete memory")} onClick={() => void removeMemory(String(row.id))}><Trash2 className="h-3.5 w-3.5" /></PlainButton>
              </div>
            ))}
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
