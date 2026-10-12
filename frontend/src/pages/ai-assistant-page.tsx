import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import {
  Bot,
  Brain,
  Check,
  ChevronDown,
  ChevronRight,
  Globe2,
  History,
  Loader2,
  MessageSquarePlus,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Send,
  Server,
  ShieldAlert,
  Sparkles,
  Square,
  Trash2,
  UserRound,
  Wrench,
  X,
} from "lucide-react";
import { providerID, providerIsEnabled, providerModel, selectAIProvider, v8Api, type V8AIChatRequest } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { AIMessageContent } from "@/components/ai-message";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { readSSEStream } from "@/lib/sse";
import { formatTimestamp } from "@/lib/formatters";
import { appPath, hostIdFromPath, type RouteKey } from "@/app/routes";

type Role = "user" | "assistant" | "tool" | "note";

export interface ToolCall {
  toolName: string;
  status: string;
  host?: string;
  result?: unknown;
  /** Set after the user confirmed or rejected a pending action. */
  resolution?: "confirmed" | "rejected" | "failed";
}

interface ChatItem {
  key: string;
  role: Role;
  content: string;
  pending?: boolean;
  status?: string;
  tool?: ToolCall;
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
  };
  const label = labels[name];
  return label ? tx(label[0], label[1]) : name;
}

function statusLabel(status: string, tx: Tx) {
  const labels: Record<string, [string, string]> = {
    accepted: ["已接收", "Accepted"],
    context_prepare: ["准备上下文", "Preparing context"],
    memory_loading: ["读取记忆", "Loading memory"],
    provider_resolving: ["连接模型", "Resolving model"],
    collecting_context: ["收集面板数据", "Collecting panel data"],
    context_ready: ["上下文就绪", "Context ready"],
    capability_check: ["检查能力", "Checking capabilities"],
    tools_running: ["分析中", "Analyzing"],
    provider_request: ["等待模型", "Waiting for the model"],
    provider_connect: ["等待模型", "Waiting for the model"],
    provider_first_byte: ["模型思考中", "Model is thinking"],
    first_delta: ["生成回答", "Writing"],
    tool_running: ["调用工具", "Using tools"],
    tool_plan: ["调用工具", "Using tools"],
    tool_execute: ["执行工具", "Running tool"],
    verify: ["校验结果", "Verifying"],
    generating: ["生成回答", "Writing"],
  };
  const label = labels[status];
  return label ? tx(label[0], label[1]) : tx("处理中", "Working");
}

/** Rebuilds the visible transcript from persisted conversation rows. */
export function transcriptFromMessages(rows: Array<Record<string, unknown>>): ChatItem[] {
  const items: ChatItem[] = [];
  for (const row of rows) {
    const role = String(row.role || "");
    const content = typeof row.content === "string" ? row.content : JSON.stringify(row.content ?? "");
    if (role === "tool") {
      try {
        const parsed = record(JSON.parse(content));
        items.push({ key: nextKey(), role: "tool", content: "", tool: { toolName: String(parsed.toolName || "tool"), status: String(parsed.status || "success"), host: String(parsed.host || ""), result: parsed.result } });
      } catch {
        /* a malformed tool row is skipped rather than shown as raw JSON */
      }
    } else if (role === "user" && content.startsWith(autoNotePrefix)) {
      items.push({ key: nextKey(), role: "note", content: content.slice(autoNotePrefix.length).split("\n", 1)[0] });
    } else if (role === "user" || role === "assistant") {
      items.push({ key: nextKey(), role, content });
    }
  }
  return items;
}

/** The model-facing history: only finished user/assistant turns, bounded. */
export function historyForModel(items: ChatItem[], limit = 30) {
  return items
    .filter((item) => (item.role === "user" || item.role === "assistant" || item.role === "note") && !item.pending && item.content.trim())
    .map((item) => ({ role: item.role === "assistant" ? "assistant" : "user", content: item.role === "note" ? item.content : item.content.slice(0, 7000) }))
    .slice(-limit);
}

// Follow-up turns sent after the user confirms an action start with this
// marker so the transcript can show them as a compact note.
const autoNotePrefix = "[操作结果] ";

function resultText(value: unknown): string {
  const data = record(value);
  for (const key of ["output", "report", "statusAfter"]) {
    if (typeof data[key] === "string" && (data[key] as string).trim()) return data[key] as string;
  }
  const nested = record(data.result);
  for (const key of ["output", "report"]) {
    if (typeof nested[key] === "string" && (nested[key] as string).trim()) return nested[key] as string;
  }
  try {
    return JSON.stringify(value, null, 2);
  } catch {
    return String(value ?? "");
  }
}

function ToolCard({ tool, hostName, tx, onConfirm, onReject, busy }: { tool: ToolCall; hostName: (id?: string) => string; tx: Tx; onConfirm: (tool: ToolCall) => void; onReject: (tool: ToolCall) => void; busy: boolean }) {
  const [open, setOpen] = useState(false);
  const data = record(tool.result);
  const pending = tool.status === "confirmation_required" && !tool.resolution;
  const failed = tool.status === "failed" || tool.resolution === "failed";
  const summary = typeof data.summary === "string" ? data.summary : "";
  const command = typeof data.command === "string" ? data.command : "";
  const exitCode = typeof data.exitCode === "number" ? data.exitCode : undefined;
  const text = pending ? "" : resultText(tool.result);
  const hostLabel = hostName(String(data.hostId || tool.host || ""));
  return (
    <div className={`rounded-xl border text-xs ${pending ? "border-amber-400/60 bg-amber-50/60 dark:bg-amber-500/10" : failed ? "border-destructive/40 bg-destructive/5" : "bg-muted/30"}`}>
      <button type="button" className="flex w-full items-center gap-2 px-3 py-2 text-left" onClick={() => setOpen((value) => !value)} aria-expanded={open}>
        {pending ? <ShieldAlert className="h-3.5 w-3.5 shrink-0 text-amber-600" /> : failed ? <X className="h-3.5 w-3.5 shrink-0 text-destructive" /> : <Wrench className="h-3.5 w-3.5 shrink-0 text-primary" />}
        <span className="font-medium">{toolLabel(tool.toolName, tx)}</span>
        {hostLabel && <span className="truncate text-muted-foreground">· {hostLabel}</span>}
        {command && !pending && <code className="truncate rounded bg-background/70 px-1.5 py-0.5 font-mono text-[11px]">{command}</code>}
        <span className="ml-auto flex shrink-0 items-center gap-2">
          {exitCode !== undefined && <Badge variant={exitCode === 0 ? "success" : "warning"}>exit {exitCode}</Badge>}
          {pending ? <Badge variant="warning">{tx("待确认", "Needs approval")}</Badge> : tool.resolution === "rejected" ? <Badge variant="secondary">{tx("已拒绝", "Rejected")}</Badge> : failed ? <Badge variant="danger">{tx("失败", "Failed")}</Badge> : <Badge variant="success">{tx("完成", "Done")}</Badge>}
          {!pending && (open ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />)}
        </span>
      </button>
      {pending && (
        <div className="space-y-2 border-t border-amber-400/40 px-3 py-2.5">
          <pre className="whitespace-pre-wrap break-words rounded-lg bg-background/80 p-2 font-mono text-[11px] leading-5">{summary || tool.toolName}</pre>
          <p className="text-muted-foreground">{tx("该操作会修改主机，确认后才会执行，执行结果会自动交给 AI 继续分析。", "This changes the host. It runs only after you approve, and the result is sent back to the assistant.")}</p>
          <div className="flex gap-2">
            <Button size="sm" onClick={() => onConfirm(tool)} disabled={busy}>{busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Check className="h-3.5 w-3.5" />}{tx("确认执行", "Approve and run")}</Button>
            <Button size="sm" variant="outline" onClick={() => onReject(tool)} disabled={busy}>{tx("拒绝", "Reject")}</Button>
          </div>
        </div>
      )}
      {open && !pending && (
        <pre className="max-h-80 overflow-auto whitespace-pre-wrap break-words border-t px-3 py-2 font-mono text-[11px] leading-5 text-muted-foreground">{text || "—"}</pre>
      )}
    </div>
  );
}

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
  const docked = mode === "docked";
  const sourceHost = initialSource ? hostIdFromPath(initialSource) || initialSource.match(/\/hosts\/([^/?]+)/)?.[1] || "" : "";
  const providers = useV8Query("ai-providers", (signal) => v8Api.listAIProviders({ signal }), [], { passSignal: true });
  const hosts = useV8Query("hosts-list", (signal) => v8Api.listHosts({ signal }), [], { passSignal: true });
  const conversations = useV8Query("ai-conversations", (signal) => v8Api.listAIConversations({ signal }), [], { passSignal: true });
  const [scopeHost, setScopeHost] = useState(sourceHost);
  const memories = useV8Query(`ai-memory:${scopeHost || "all"}`, (signal) => v8Api.listAIMemory({ signal, query: { hostId: scopeHost || undefined, limit: 50 } }), [scopeHost], { passSignal: true, cacheTtlMs: 5000 });
  const providerOptions = useMemo(() => {
    const items = [...(providers.data?.providers || []), ...(providers.data?.managed || [])] as Array<Record<string, unknown>>;
    return items.filter((item, index) => providerID(item) && items.findIndex((other) => providerID(other) === providerID(item)) === index);
  }, [providers.data]);
  const [providerId, setProviderId] = useState("");
  const provider = useMemo(() => (providerId ? providerOptions.find((item) => providerID(item) === providerId) : selectAIProvider(providers.data)) as Record<string, unknown> | undefined, [providerId, providerOptions, providers.data]);
  const activeProviderId = providerID(provider);
  const models = useV8Query(`ai-models:${activeProviderId}`, (signal) => (activeProviderId ? v8Api.listAIProviderModels(activeProviderId, { signal }) : Promise.resolve(undefined)), [activeProviderId], { enabled: Boolean(activeProviderId), passSignal: true, retry: 0, cacheTtlMs: 300000, timeoutMs: 25000 });
  const [model, setModel] = useState("");
  const activeModel = model || providerModel(provider) || "";
  const modelOptions = useMemo(() => Array.from(new Set([providerModel(provider), ...(models.data?.models || [])].filter(Boolean) as string[])), [provider, models.data]);
  const [items, setItems] = useState<ChatItem[]>([]);
  const [conversationId, setConversationId] = useState("");
  const [input, setInput] = useState("");
  const [sending, setSending] = useState(false);
  const [status, setStatus] = useState("");
  const [actionBusy, setActionBusy] = useState(false);
  const [historyOpen, setHistoryOpen] = useState(!docked);
  const [search, setSearch] = useState("");
  const [renaming, setRenaming] = useState<{ id: string; title: string } | null>(null);
  const [memoryDraft, setMemoryDraft] = useState("");
  const abortRef = useRef<AbortController | null>(null);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const itemsRef = useRef(items);
  itemsRef.current = items;
  const hostList = hosts.data?.hosts || [];
  const hostName = useCallback((id?: string) => {
    if (!id) return "";
    const host = hostList.find((item) => item.id === id);
    return host?.name || host?.address || id;
  }, [hostList]);
  // Administrator defaults (Settings → AI) win over "first enabled provider".
  const defaults = useV8Query("ai-defaults", () => v8Api.call<{ ai?: { defaultProviderId?: string; defaultModel?: string } }>("GET", "/api/v8/settings/ai"), [], { retry: 0, cacheTtlMs: 60000 });
  useEffect(() => {
    if (providerId || !providerOptions.length || defaults.loading) return;
    const preferred = defaults.data?.ai?.defaultProviderId;
    const match = preferred ? providerOptions.find((item) => providerID(item) === preferred) : undefined;
    setProviderId(providerID(match || selectAIProvider(providers.data) || providerOptions[0]));
    if (match && defaults.data?.ai?.defaultModel) setModel(defaults.data.ai.defaultModel);
  }, [providerId, providerOptions, providers.data, defaults.loading, defaults.data]);
  useEffect(() => {
    scrollRef.current?.scrollTo({ top: scrollRef.current.scrollHeight, behavior: "smooth" });
  }, [items]);
  useEffect(() => () => abortRef.current?.abort(), []);

  const conversationRows = useMemo(() => {
    const rows = (conversations.data?.conversations || []) as Array<Record<string, unknown>>;
    const needle = search.trim().toLowerCase();
    return rows.filter((row) => !needle || String(row.title || "").toLowerCase().includes(needle));
  }, [conversations.data, search]);

  function newConversation() {
    abortRef.current?.abort();
    setItems([]);
    setConversationId("");
    setStatus("");
    setSending(false);
  }

  function changeScope(hostId: string) {
    if (hostId === scopeHost) return;
    setScopeHost(hostId);
    newConversation();
  }

  async function openConversation(row: Record<string, unknown>) {
    if (sending) return;
    const id = String(row.id || "");
    try {
      const detail = await v8Api.getAIConversation(id);
      const conversation = record(detail.conversation);
      setScopeHost(String(conversation.defaultHostId || ""));
      setConversationId(id);
      setItems(transcriptFromMessages((detail.messages || []) as Array<Record<string, unknown>>));
      if (docked) setHistoryOpen(false);
    } catch (error) {
      toast(tx("加载会话失败", "Could not load the conversation"), errorMessage(error, t));
    }
  }

  async function removeConversation(id: string) {
    if (!(await confirm(tx("删除后无法恢复，确定删除这个会话？", "Delete this conversation? This cannot be undone."), { title: tx("删除会话", "Delete conversation"), confirmLabel: tx("删除", "Delete"), destructive: true }))) return;
    try {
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

  async function send(text: string, options: { note?: string } = {}) {
    const content = text.trim();
    if (!content || sending) return;
    if (!activeProviderId) {
      toast(tx("尚未配置 AI 接入", "No AI provider configured"), tx("请先在 系统设置 → AI 接入 中填写接口地址和 API Key。", "Add an endpoint and API key under Settings → AI."));
      return;
    }
    const controller = new AbortController();
    abortRef.current = controller;
    setSending(true);
    setStatus("accepted");
    const userItem: ChatItem = options.note ? { key: nextKey(), role: "note", content: options.note } : { key: nextKey(), role: "user", content };
    const history = historyForModel(itemsRef.current);
    // Notes travel to the model as a user turn carrying the full result.
    const outgoing = [...history, { role: "user", content: options.note ? `${autoNotePrefix}${options.note}\n${content}` : content }];
    setItems((current) => [...current, userItem, { key: nextKey(), role: "assistant", content: "", pending: true, status: "accepted" }]);
    setInput("");
    let activeConversation = conversationId;
    try {
      if (!activeConversation) {
        const created = await v8Api.createAIConversation({ title: (options.note || content).slice(0, 60), hostId: scopeHost || undefined }, { signal: controller.signal });
        activeConversation = String(record(created.conversation).id || "");
        if (!activeConversation) throw new Error(tx("无法创建会话", "Could not create a conversation"));
        setConversationId(activeConversation);
      }
      const payload: V8AIChatRequest = { contextType: initialContext, conversationId: activeConversation, hostId: scopeHost || undefined, messages: outgoing, model: activeModel, providerId: activeProviderId, reasoning: false, requestId: globalThis.crypto?.randomUUID?.() || `${Date.now()}` };
      const response = await v8Api.chatAI(payload, { signal: controller.signal });
      let done = false;
      await readSSEStream(response, (message) => {
        if (message.type === "done") {
          done = true;
          return;
        }
        if (!message.data.trim()) return;
        let event: Record<string, unknown>;
        try {
          event = JSON.parse(message.data) as Record<string, unknown>;
        } catch {
          return;
        }
        const type = String(event.type || message.event || "").toLowerCase();
        if (type === "error") throw new Error(String(event.message || event.error || tx("AI 请求失败", "AI request failed")));
        if (type === "done") {
          done = true;
          return;
        }
        if (type === "delta" && typeof event.content === "string") {
          const delta = event.content;
          setStatus("generating");
          updatePending((item) => ({ ...item, content: item.content + delta, status: "generating" }));
          return;
        }
        if (type === "tool_result") {
          const tool: ToolCall = { toolName: String(event.toolName || "tool"), status: String(event.status || "success"), host: String(event.host || ""), result: event.result };
          // Tool cards appear above the answer that is still being written.
          setItems((current) => {
            const index = current.findIndex((item) => item.pending);
            const card: ChatItem = { key: nextKey(), role: "tool", content: "", tool };
            if (index < 0) return [...current, card];
            return [...current.slice(0, index), card, ...current.slice(index)];
          });
          return;
        }
        if (type === "status" && typeof event.status === "string") {
          const value = event.status.toLowerCase();
          if (value === "completed" || value === "done") return;
          setStatus(value);
          updatePending((item) => ({ ...item, status: value }));
        }
      });
      if (!done) throw new Error(tx("回答被中断，请重试", "The answer was interrupted; please retry"));
      setItems((current) => current.map((item) => (item.pending ? { ...item, pending: false } : item)).filter((item) => item.role !== "assistant" || item.content.trim() || item.pending));
    } catch (error) {
      const aborted = controller.signal.aborted;
      setItems((current) => current.map((item) => (item.pending ? { ...item, pending: false, content: item.content + (aborted ? `\n\n_${tx("已停止", "Stopped")}_` : `\n\n> ${errorMessage(error, t)}`) } : item)));
      if (!aborted) toast(tx("AI 请求失败", "AI request failed"), errorMessage(error, t));
    } finally {
      abortRef.current = null;
      setSending(false);
      setStatus("");
      conversations.reload();
      memories.reload();
    }
  }

  function markTool(target: ToolCall, resolution: ToolCall["resolution"], result?: unknown) {
    setItems((current) => current.map((item) => (item.tool === target ? { ...item, tool: { ...target, resolution, result: result ?? target.result } } : item)));
  }

  async function confirmTool(tool: ToolCall) {
    const data = record(tool.result);
    const token = String(data.confirmationToken || "");
    if (!token) return;
    if (String(data.risk || "").toUpperCase() === "L3" && !(await confirm(tx("这是高风险操作，确认继续？", "This is a high-risk action. Continue?"), { title: tx("高风险操作", "High-risk action"), confirmLabel: tx("确认执行", "Run"), destructive: true }))) return;
    setActionBusy(true);
    try {
      let outcome: Record<string, unknown>;
      if (data.source === "ai") {
        const response = await v8Api.confirmAIAction(token);
        outcome = record(response.action);
      } else {
        const response = await v8Api.invokeMCP({ hostId: String(data.hostId || scopeHost || ""), tool: String(data.tool || tool.toolName), arguments: { confirmationToken: token } });
        outcome = { status: response.success ? "success" : "failed", result: response.result };
      }
      const ok = outcome.status === "success";
      markTool(tool, ok ? "confirmed" : "failed", outcome);
      const label = String(data.summary || toolLabel(tool.toolName, tx)).split("\n", 1)[0];
      const body = outcome.error ? `错误：${String(outcome.error)}` : resultText(outcome.result).slice(0, 6000);
      void send(`执行${ok ? "成功" : "失败"}。输出：\n\`\`\`\n${body}\n\`\`\`\n请根据结果继续分析，必要时给出下一步。`, { note: `${ok ? tx("已执行", "Ran") : tx("执行失败", "Failed")}：${label}` });
    } catch (error) {
      markTool(tool, "failed");
      toast(tx("执行失败", "Action failed"), errorMessage(error, t));
    } finally {
      setActionBusy(false);
    }
  }

  async function rejectTool(tool: ToolCall) {
    const data = record(tool.result);
    if (data.source === "ai" && data.confirmationToken) await v8Api.rejectAIAction(String(data.confirmationToken)).catch(() => undefined);
    markTool(tool, "rejected");
  }

  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
      event.preventDefault();
      void send(input);
    }
  }

  const suggestions = scopeHost
    ? [
        tx("给这台主机做一次全面体检，列出风险和建议", "Give this host a full check-up and list risks"),
        tx("CPU 或内存为什么偏高？找出原因", "Why is CPU or memory high? Find the cause"),
        tx("最近一小时有哪些错误日志？", "What errors were logged in the last hour?"),
        tx("检查磁盘空间并给出清理建议", "Check disk space and suggest a cleanup"),
      ]
    : [
        tx("检查所有服务器的健康状况，列出需要关注的问题", "Check every server and list what needs attention"),
        tx("哪台服务器资源占用最高？", "Which server is under the most load?"),
        tx("最近有哪些失败的任务，原因是什么？", "Which tasks failed recently and why?"),
        tx("这个面板有哪些功能，分别怎么用？", "What can this panel do and how do I use it?"),
      ];
  const memoryRows = (memories.data?.memories || []) as Array<Record<string, unknown>>;
  // Only claim "no provider" after the list actually loaded (a hidden dock does not fetch).
  const noProvider = providers.data !== undefined && !providers.loading && !providerOptions.length;

  const sidebar = (
    <aside className={`flex min-h-0 flex-col gap-3 ${docked ? "border-b p-3" : "border-r p-3"}`}>
      <Button onClick={newConversation} className="w-full justify-center"><MessageSquarePlus className="h-4 w-4" />{tx("新对话", "New chat")}</Button>
      <label className="relative block">
        <Search className="pointer-events-none absolute left-2.5 top-2.5 h-3.5 w-3.5 text-muted-foreground" />
        <input value={search} onChange={(event) => setSearch(event.target.value)} placeholder={tx("搜索会话", "Search chats")} className="h-9 w-full rounded-lg border bg-background pl-8 pr-2 text-sm" />
      </label>
      <div className={`${docked ? "max-h-56" : "min-h-0 flex-1"} space-y-1 overflow-y-auto`}>
        <p className="flex items-center gap-1.5 px-1 text-[11px] font-medium uppercase tracking-wide text-muted-foreground"><History className="h-3 w-3" />{tx("历史会话", "History")}</p>
        {conversations.loading && !conversationRows.length ? <p className="px-1 text-xs text-muted-foreground">{tx("加载中…", "Loading…")}</p> : null}
        {!conversations.loading && !conversationRows.length ? <p className="px-1 text-xs text-muted-foreground">{tx("还没有会话", "No conversations yet")}</p> : null}
        {conversationRows.map((row) => {
          const id = String(row.id || "");
          const active = id === conversationId;
          return renaming?.id === id ? (
            <div key={id} className="flex gap-1">
              <input autoFocus value={renaming.title} onChange={(event) => setRenaming({ id, title: event.target.value })} onKeyDown={(event) => { if (event.key === "Enter") void saveRename(); if (event.key === "Escape") setRenaming(null); }} className="h-8 min-w-0 flex-1 rounded-md border bg-background px-2 text-xs" />
              <Button size="icon" variant="ghost" className="h-8 w-8" onClick={() => void saveRename()} aria-label={tx("保存", "Save")}><Check className="h-3.5 w-3.5" /></Button>
            </div>
          ) : (
            <div key={id} className={`group flex items-center gap-1 rounded-lg px-2 py-1.5 text-xs transition-colors ${active ? "bg-primary/10 text-primary" : "hover:bg-muted"}`}>
              <button type="button" className="min-w-0 flex-1 text-left" onClick={() => void openConversation(row)}>
                <span className="block truncate font-medium">{String(row.title || tx("未命名会话", "Untitled"))}</span>
                <span className="block truncate text-[11px] text-muted-foreground">{row.defaultHostId ? hostName(String(row.defaultHostId)) : tx("全局", "Global")} · {formatTimestamp(row.updatedAt)}</span>
              </button>
              <button type="button" className="rounded p-1 opacity-0 transition hover:bg-background group-hover:opacity-100" aria-label={tx("重命名", "Rename")} onClick={() => setRenaming({ id, title: String(row.title || "") })}><Pencil className="h-3 w-3" /></button>
              <button type="button" className="rounded p-1 text-destructive opacity-0 transition hover:bg-background group-hover:opacity-100" aria-label={tx("删除", "Delete")} onClick={() => void removeConversation(id)}><Trash2 className="h-3 w-3" /></button>
            </div>
          );
        })}
      </div>
      <div className="space-y-2 border-t pt-3">
        <p className="flex items-center gap-1.5 px-1 text-[11px] font-medium uppercase tracking-wide text-muted-foreground"><Brain className="h-3 w-3" />{tx("长期记忆", "Memory")}{scopeHost ? ` · ${hostName(scopeHost)}` : ""}</p>
        <div className="flex gap-1">
          <input value={memoryDraft} onChange={(event) => setMemoryDraft(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") void addMemory(); }} placeholder={tx("例如：web01 是生产数据库服务器", "e.g. web01 runs the production database")} className="h-8 min-w-0 flex-1 rounded-md border bg-background px-2 text-xs" />
          <Button size="icon" variant="outline" className="h-8 w-8" onClick={() => void addMemory()} disabled={!memoryDraft.trim()} aria-label={tx("添加记忆", "Add memory")}><Plus className="h-3.5 w-3.5" /></Button>
        </div>
        <div className={`${docked ? "max-h-32" : "max-h-48"} space-y-1 overflow-y-auto`}>
          {memoryRows.length === 0 ? <p className="px-1 text-[11px] text-muted-foreground">{tx("对话中说「记住……」或在这里添加，AI 之后会自动参考。", "Say \"remember …\" in chat or add one here; the assistant will use it later.")}</p> : memoryRows.map((row) => (
            <div key={String(row.id)} className="group flex items-start gap-1 rounded-md px-1.5 py-1 text-[11px] hover:bg-muted">
              <span className="min-w-0 flex-1 break-words"><span className="font-medium">{String(row.key || "")}</span>{row.value && row.value !== row.key ? <span className="text-muted-foreground"> — {String(row.value)}</span> : null}</span>
              <button type="button" className="rounded p-0.5 text-destructive opacity-0 group-hover:opacity-100" aria-label={tx("删除记忆", "Delete memory")} onClick={() => void removeMemory(String(row.id))}><X className="h-3 w-3" /></button>
            </div>
          ))}
        </div>
      </div>
    </aside>
  );

  const scopeSelect = (
    <label className="flex min-w-0 items-center gap-1.5 rounded-lg border bg-background px-2 text-xs">
      {scopeHost ? <Server className="h-3.5 w-3.5 shrink-0 text-primary" /> : <Globe2 className="h-3.5 w-3.5 shrink-0 text-primary" />}
      <select aria-label={tx("对话范围", "Scope")} value={scopeHost} onChange={(event) => changeScope(event.target.value)} disabled={sending} className="h-8 min-w-0 max-w-[12rem] bg-transparent outline-none">
        <option value="">{tx("全局（所有主机）", "Global (all hosts)")}</option>
        {hostList.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}
      </select>
    </label>
  );
  const modelSelect = (
    <div className="flex min-w-0 items-center gap-1">
      {providerOptions.length > 1 && (
        <select aria-label={tx("AI 接入", "Provider")} value={activeProviderId} onChange={(event) => { setProviderId(event.target.value); setModel(""); }} className="h-8 max-w-[9rem] rounded-lg border bg-background px-2 text-xs">
          {providerOptions.map((item) => <option key={providerID(item)} value={providerID(item)} disabled={!providerIsEnabled(item)}>{String(item.name || providerID(item))}</option>)}
        </select>
      )}
      <select aria-label={tx("模型", "Model")} value={activeModel} onChange={(event) => setModel(event.target.value)} disabled={!provider} className="h-8 min-w-0 max-w-[11rem] rounded-lg border bg-background px-2 text-xs">
        {modelOptions.length === 0 && <option value="">{tx("模型", "Model")}</option>}
        {modelOptions.map((value) => <option key={value} value={value}>{value}</option>)}
      </select>
      <Button size="icon" variant="ghost" className="h-8 w-8" onClick={() => models.reload()} title={tx("刷新模型列表", "Refresh models")} aria-label={tx("刷新模型列表", "Refresh models")}>{models.loading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}</Button>
    </div>
  );

  const chat = (
    <section className="flex min-h-0 min-w-0 flex-1 flex-col">
      <header className="flex flex-wrap items-center gap-2 border-b px-3 py-2">
        {docked && <Button size="icon" variant="ghost" className="h-8 w-8" onClick={() => setHistoryOpen((value) => !value)} aria-label={tx("会话与记忆", "Chats and memory")}><History className="h-4 w-4" /></Button>}
        {!docked && <div className="mr-auto flex min-w-0 items-center gap-2"><span className="grid h-8 w-8 place-items-center rounded-lg bg-primary text-primary-foreground"><Bot className="h-4 w-4" /></span><div className="min-w-0"><p className="truncate text-sm font-semibold">{tx("AI 运维助手", "AI operations assistant")}</p><p className="truncate text-[11px] text-muted-foreground">{tx("了解面板全部模块，可读取指标、诊断故障，并在你确认后操作主机", "Knows every panel module, reads metrics, diagnoses faults, and acts on hosts after you approve")}</p></div></div>}
        {scopeSelect}
        {modelSelect}
        {docked && onClose && <Button size="icon" variant="ghost" className="ml-auto h-8 w-8" onClick={onClose} aria-label={tx("关闭", "Close")}><X className="h-4 w-4" /></Button>}
      </header>
      <div ref={scrollRef} className="min-h-0 flex-1 space-y-4 overflow-y-auto px-3 py-4 md:px-6">
        {noProvider && (
          <div className="mx-auto max-w-xl rounded-xl border border-amber-300 bg-amber-50 p-4 text-sm text-amber-900 dark:bg-amber-500/10 dark:text-amber-200">
            <p className="font-medium">{tx("还没有配置 AI 接入", "No AI provider configured yet")}</p>
            <p className="mt-1 text-xs">{tx("填写兼容 OpenAI 的接口地址、API Key 和模型后即可使用，不需要先添加主机。", "Add an OpenAI-compatible endpoint, API key and model. No host is required.")}</p>
            <a className="mt-2 inline-block text-xs font-medium underline" href={appPath("/settings/ai")}>{tx("前往 AI 接入设置", "Open AI settings")}</a>
          </div>
        )}
        {!items.length && !noProvider && (
          <div className="mx-auto flex max-w-2xl flex-col items-center gap-4 py-8 text-center">
            <span className="grid h-12 w-12 place-items-center rounded-2xl bg-primary/10 text-primary"><Sparkles className="h-6 w-6" /></span>
            <div>
              <p className="text-base font-semibold">{scopeHost ? tx("正在分析：{name}", "Focused on {name}", { name: hostName(scopeHost) }) : tx("有什么可以帮你？", "How can I help?")}</p>
              <p className="mt-1 text-xs text-muted-foreground">{scopeHost ? tx("我可以读取这台主机的实时指标与日志、做体检，并在你确认后执行修复。", "I can read this host's metrics and logs, run a check-up, and apply fixes after you approve.") : tx("全局模式下我可以查看所有主机、告警和任务；也可以在上方选择一台主机深入分析。", "In global mode I can see every host, alert and task; pick a host above to dig into one.")}</p>
            </div>
            <div className="grid w-full gap-2 sm:grid-cols-2">
              {suggestions.map((value) => <button key={value} type="button" onClick={() => void send(value)} className="rounded-xl border bg-card px-3 py-2.5 text-left text-xs transition hover:border-primary/40 hover:bg-primary/5">{value}</button>)}
            </div>
          </div>
        )}
        {items.map((item) => {
          if (item.role === "tool" && item.tool) return <div key={item.key} className="ml-10 max-w-3xl"><ToolCard tool={item.tool} hostName={hostName} tx={tx} onConfirm={(tool) => void confirmTool(tool)} onReject={(tool) => void rejectTool(tool)} busy={actionBusy || sending} /></div>;
          if (item.role === "note") return <div key={item.key} className="flex justify-center"><span className="rounded-full border bg-muted/50 px-3 py-1 text-[11px] text-muted-foreground">{item.content}</span></div>;
          const user = item.role === "user";
          return (
            <div key={item.key} className={`flex gap-2.5 ${user ? "justify-end" : ""}`}>
              {!user && <span className="mt-0.5 grid h-7 w-7 shrink-0 place-items-center rounded-full bg-primary/10 text-primary"><Bot className="h-4 w-4" /></span>}
              <div className={`min-w-0 max-w-3xl rounded-2xl px-3.5 py-2.5 text-sm leading-6 ${user ? "bg-primary text-primary-foreground" : "border bg-card"}`}>
                {user ? <p className="whitespace-pre-wrap break-words">{item.content}</p> : item.pending && !item.content ? (
                  <span className="flex items-center gap-2 text-xs text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin text-primary" />{statusLabel(item.status || status, tx)}</span>
                ) : <AIMessageContent content={item.content} />}
                {!user && item.pending && item.content && <span className="mt-1 inline-flex items-center gap-1 text-[11px] text-muted-foreground"><Loader2 className="h-3 w-3 animate-spin" />{statusLabel(item.status || status, tx)}</span>}
              </div>
              {user && <span className="mt-0.5 grid h-7 w-7 shrink-0 place-items-center rounded-full bg-muted"><UserRound className="h-4 w-4" /></span>}
            </div>
          );
        })}
      </div>
      <form className="border-t p-3" onSubmit={(event: FormEvent) => { event.preventDefault(); void send(input); }}>
        <div className="mx-auto flex max-w-3xl items-end gap-2 rounded-2xl border bg-background p-2 shadow-sm focus-within:ring-2 focus-within:ring-primary/30">
          <Textarea value={input} onChange={(event) => setInput(event.target.value)} onKeyDown={onKeyDown} rows={1} placeholder={scopeHost ? tx("描述问题，例如：nginx 访问很慢，帮我查一下", "Describe the problem, e.g. nginx is slow, please check") : tx("问任何关于服务器或面板的问题（Enter 发送，Shift+Enter 换行）", "Ask anything about your servers or the panel (Enter to send, Shift+Enter for a new line)")} className="max-h-40 min-h-[40px] flex-1 resize-none border-0 bg-transparent px-2 py-2 shadow-none focus-visible:ring-0" disabled={noProvider} />
          {sending ? (
            <Button type="button" size="icon" variant="outline" onClick={() => abortRef.current?.abort()} aria-label={tx("停止", "Stop")}><Square className="h-4 w-4" /></Button>
          ) : (
            <Button type="submit" size="icon" disabled={!input.trim() || noProvider} aria-label={tx("发送", "Send")}><Send className="h-4 w-4" /></Button>
          )}
        </div>
        <p className="mx-auto mt-1.5 max-w-3xl text-center text-[10px] text-muted-foreground">{tx("只读诊断会自动执行；任何修改主机的操作都需要你确认。所有操作都会记录到审计日志。", "Read-only checks run automatically; anything that changes a host needs your approval. Every action is audited.")}</p>
      </form>
    </section>
  );

  return (
    <div className={docked ? "flex h-full min-h-0 flex-col overflow-hidden bg-background" : "flex h-[calc(100vh-7.5rem)] min-h-[560px] overflow-hidden rounded-2xl border bg-card shadow-elev2"}>
      {confirmDialog}
      {docked ? (
        <>
          {historyOpen && sidebar}
          {chat}
        </>
      ) : (
        <>
          <div className="hidden w-64 shrink-0 md:flex md:flex-col">{sidebar}</div>
          {chat}
        </>
      )}
    </div>
  );
}
