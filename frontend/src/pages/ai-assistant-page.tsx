import { useConfirm } from "@/components/confirm-dialog";
import {
  FormEvent,
  KeyboardEvent as ReactKeyboardEvent,
  PointerEvent as ReactPointerEvent,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  Bot,
  GripVertical,
  Loader2,
  Minimize2,
  MessageSquare,
  RotateCcw,
  Send,
  ShieldCheck,
  Sparkles,
  Pencil,
  Trash2,
  UserRound,
  X,
} from "lucide-react";
import {
  providerID,
  providerIsEnabled,
  providerModel,
  selectAIProvider,
  v8Api,
  type V8AIChatRequest,
} from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { hostCapabilityReady } from "@/api/capabilities";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { appendAIStreamOutcome, settlePendingAIStream } from "@/lib/ai-stream-outcome";
import { buildAIChatMessages, canRetryAIChat, retryFailedAIChatTurn } from "@/lib/ai-retry";
import { AIMessageContent, type ToolResult } from "@/components/ai-message";
import { readSSEStream } from "@/lib/sse";
import { useHostContextReset } from "@/stores/app-store";
import { APP_ROUTES, appPath, type RouteKey } from "@/app/routes";

interface ChatMessage {
  role: "user" | "assistant" | "system" | "tool";
  content: string;
  tool?: ToolResult;
  pending?: boolean;
  status?: string;
  elapsedMs?: number;
  ops?: OpsCard;
}

interface OpsCard {
  kind: "plan" | "task" | "verification" | "failure" | "partial";
  status: string;
  title: string;
}

type WindowPosition = { x: number; y: number };

type FloatingDragState = {
  pointerId: number;
  startX: number;
  startY: number;
  origin: WindowPosition;
  moved: boolean;
};

type AIRetryContext = {
  prompt: string;
  requestId: string;
  conversationId: string;
  hostId: string;
  contextType: RouteKey;
  providerId: string;
  model: string;
};

type AIActiveAttempt = AIRetryContext & { toolActivityObserved: boolean };

function isToolProgressStatus(status: string) {
  const normalized = status.toLowerCase();
  return normalized.includes("tool") || normalized.startsWith("task.") ||
    normalized.startsWith("verification.") || normalized === "plan.created" ||
    normalized === "confirmation_required";
}

const floatingWindowStorageKey = "server-panel-ai-window-position-v2";
const floatingPanelWidth = 400;
const floatingPanelHeight = 520;
const hostBoundAIContexts = new Set<RouteKey>([
  "monitor", "terminal", "files", "transfers", "services", "processes", "ports", "software", "cron", "network", "docker", "compose", "websites", "database", "backups", "diagnostic",
]);

type StreamPayload = {
  type?: string;
  content?: string;
  message?: string;
  error?: string;
  toolName?: string;
  status?: string;
  time?: string;
  host?: string;
  result?: unknown;
  detail?: unknown;
  requestId?: string;
  elapsedMs?: number;
};

function requireSuccess<T extends { success?: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

function providerModels(provider: Record<string, unknown> | undefined) {
  const values = provider?.models;
  const models = Array.isArray(values)
    ? values
        .map((item) =>
          typeof item === "string"
            ? item
            : item && typeof item === "object"
              ? String(
                  (item as Record<string, unknown>).id ||
                    (item as Record<string, unknown>).name ||
                    (item as Record<string, unknown>).model ||
                    "",
                )
              : "",
        )
        .filter(Boolean)
    : [];
  const current = providerModel(provider);
  return Array.from(new Set(current ? [current, ...models] : models));
}

function lastPendingAssistantIndex(messages: ChatMessage[]) {
  for (let index = messages.length - 1; index >= 0; index -= 1) {
    if (messages[index].role === "assistant" && messages[index].pending) return index;
  }
  return -1;
}

function opsCardForStatus(status: string, title: string): OpsCard | undefined {
  const normalized = status.toLowerCase();
  if (normalized === "plan.created" || normalized === "confirmation_required") return { kind: "plan", status: normalized, title };
  if (normalized.startsWith("task.")) return { kind: normalized.endsWith("failed") ? "failure" : "task", status: normalized, title };
  if (normalized.startsWith("verification.")) return { kind: normalized.endsWith("failed") ? "failure" : "verification", status: normalized, title };
  if (normalized === "partial_success" || normalized === "partial.success") return { kind: "partial", status: normalized, title };
  return undefined;
}

async function readStream(
  response: Response,
  onDelta: (content: string) => void,
  onTool: (tool: ToolResult) => void,
  onStatus: (status: string, elapsedMs?: number) => void,
) {
  let output = "";
  let responseDone = false;
  await readSSEStream(response, (message) => {
    if (message.type === "done") {
      responseDone = true;
      onStatus("completed");
      return;
    }
    if (!message.data.trim()) return;
    let event: StreamPayload;
    try {
      event = JSON.parse(message.data) as StreamPayload;
    } catch {
      event = { type: message.event, content: message.data };
    }
    const type = String(event.type || message.event || "message").toLowerCase();
    if (type === "error")
      throw new Error(event.message || event.error || "AI stream failed");
    if (type === "done") {
      responseDone = true;
      onStatus("completed", event.elapsedMs);
      return;
    }
    if (["tool", "tool_result", "tool_call"].includes(type)) {
      onStatus("tool_running");
      onTool({
        toolName: event.toolName,
        status: event.status,
        time: event.time,
        host: event.host,
        result: event.result,
        detail: event.detail,
      });
      return;
    }
    if ([
      "plan.created",
      "tool.started",
      "tool.completed",
      "tool.failed",
      "task.started",
      "verification.started",
      "verification.completed",
      "verification.failed",
      "task.completed",
      "task.failed",
      "confirmation_required",
    ].includes(type)) {
      onStatus(type, event.elapsedMs);
      return;
    }
    if (["delta", "message", "content"].includes(type) && event.content) {
      output += event.content;
      onStatus("generating");
      onDelta(event.content);
    } else if (type === "status" && event.status) {
      onStatus(String(event.status).toLowerCase(), event.elapsedMs);
    } else if ([
      "accepted",
      "provider_resolving",
      "memory_loading",
      "capability_check",
      "tools_running",
      "collecting_context",
      "context_ready",
      "provider_request",
      "tool_running",
      "connecting",
      "collecting",
      "analyzing",
      "generating",
      "completed",
      "failed",
    ].includes(type)) {
      onStatus(type, event.elapsedMs);
    }
  });
  if (!responseDone) throw new Error("AI response stream ended before completion");
  // The shared reader also accumulates raw event data. Never use that raw
  // buffer as the answer: status/tool JSON must not turn an empty response
  // into a false success or leave the pending bubble spinning forever.
  return output;
}

export interface AIAssistantPageProps {
  mode?: "page" | "floating" | "docked";
  initialContext?: RouteKey;
  initialSource?: string;
  onClose?: () => void;
}

export function AIAssistantPage({
  mode = "page",
  initialContext = "ai",
  initialSource = "",
  onClose,
}: AIAssistantPageProps) {
  const [confirm, confirmDialog] = useConfirm();
  const dockedOnly = mode === "docked";
  const floatingOnly = mode === "floating" || dockedOnly;
  const { t } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const { toast } = useToast();
  const providers = useV8Query(
    (signal) =>
      v8Api
        .listAIProviders({ signal })
        .then((response) => requireSuccess(response, t("ai.requestFailed"))),
    [],
    { passSignal: true, dedupKey: "ai-providers" },
  );
  const hosts = useV8Query(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) => requireSuccess(response, t("ai.requestFailed"))),
    [],
    {
      passSignal: true,
      dedupKey: "hosts-list",
    },
  );
  const hostCapabilities = useV8Query(
    (signal) =>
      selectedHostId
        ? v8Api
            .getHostCapabilities(selectedHostId, { signal })
            .then((response) => requireSuccess(response, t("ai.requestFailed")))
        : Promise.resolve(undefined),
    [selectedHostId],
    {
      enabled: Boolean(
        selectedHostId &&
          hosts.data?.hosts.some((host) => host.id === selectedHostId),
      ),
      passSignal: true,
      // Share the workbench's host capability query so the persistent AI dock
      // does not issue a duplicate probe for the active workspace host.
      dedupKey: selectedHostId
        ? `host-capabilities:${selectedHostId}`
        : undefined,
      cacheTtlMs: 5000,
    },
  );
  const conversations = useV8Query(
    (signal) =>
      v8Api
        .listAIConversations({ signal })
        .then((response) => requireSuccess(response, t("ai.requestFailed"))),
    [],
    { passSignal: true, dedupKey: "ai-conversations" },
  );
  const memories = useV8Query(
    (signal) =>
      v8Api
        .listAIMemory({
          query: { hostId: selectedHostId || undefined, limit: 20 },
          signal,
        })
        .then((response) => requireSuccess(response, t("ai.requestFailed"))),
    [selectedHostId],
    {
      passSignal: true,
      dedupKey: `ai-memory:${selectedHostId || "all"}`,
      cacheTtlMs: 5000,
    },
  );
  const [messages, setMessages] = useState<ChatMessage[]>([
    { role: "system", content: t("ai.systemMessage") },
  ]);
  const [conversationId, setConversationId] = useState("");
  const [input, setInput] = useState("");
  const [sending, setSending] = useState(false);
  const [streamStatus, setStreamStatus] = useState("idle");
  const [streamStartedAt, setStreamStartedAt] = useState<number | null>(null);
  const [streamElapsedMs, setStreamElapsedMs] = useState(0);
  const [lastFailedPrompt, setLastFailedPrompt] = useState("");
  const [retryBlocked, setRetryBlocked] = useState(false);
  const [selectedProviderId, setSelectedProviderId] = useState("");
  const [modelOverride, setModelOverride] = useState("");
  const [loadingConversation, setLoadingConversation] = useState(false);
  const [conversationAction, setConversationAction] = useState<{
    kind: "rename" | "delete";
    id: string;
    title: string;
  } | null>(null);
  const [conversationActionBusy, setConversationActionBusy] = useState(false);
  const [memoryActionBusy, setMemoryActionBusy] = useState("");
  const [pageContext, setPageContext] = useState<RouteKey>(initialContext);
  const [pageSource, setPageSource] = useState(initialSource);
  const abortRef = useRef<AbortController | null>(null);
  const loadAbortRef = useRef<AbortController | null>(null);
  const floatingWindowRef = useRef<HTMLDivElement | null>(null);
  const dragRef = useRef<FloatingDragState | null>(null);
  const launcherDraggedRef = useRef(false);
  const [floatingOpen, setFloatingOpen] = useState(floatingOnly);
  const [floatingMinimized, setFloatingMinimized] = useState(false);
  const [launcherPosition, setLauncherPosition] = useState<WindowPosition>({
    x: 24,
    y: 88,
  });
  const launcherPositionRef = useRef<WindowPosition>({ x: 24, y: 88 });
  const [floatingPosition, setFloatingPosition] = useState<WindowPosition>({
    x: 24,
    y: 88,
  });
  const [dragging, setDragging] = useState(false);
  const requestVersion = useRef(0);
  const activePromptRef = useRef("");
  const retryContextRef = useRef<AIRetryContext | null>(null);
  const activeAttemptRef = useRef<AIActiveAttempt | null>(null);
  const conversationLoadVersion = useRef(0);
  const floatingContextRef = useRef({ context: initialContext, source: initialSource });

  const streamStatusLabel = useCallback(
    (status: string) => {
      const labels: Record<string, string> = {
        accepted: t("ai.waitingAccepted"),
        context_prepare: t("ai.collectingContext"),
        tool_plan: t("ai.analyzing"),
        tool_execute: t("ai.runningTool"),
        provider_connect: t("ai.resolvingProvider"),
        provider_first_byte: t("ai.waitingModel"),
        first_delta: t("ai.generating"),
        verify: t("ai.verificationStarted"),
        done: t("status.completed"),
        provider_resolving: t("ai.resolvingProvider"),
        collecting_context: t("ai.collectingContext"),
        context_ready: t("ai.contextReady"),
        memory_loading: t("ai.loadingMemory"),
        capability_check: t("ai.checkingCapabilities"),
        tools_running: t("ai.runningTool"),
        provider_request: t("ai.waitingModel"),
        tool_running: t("ai.runningTool"),
        connecting: t("ai.waitingModel"),
        collecting: t("ai.collectingContext"),
        analyzing: t("ai.analyzing"),
        generating: t("ai.generating"),
        completed: t("status.completed"),
        failed: t("status.failed"),
        stopped: t("ai.stopped"),
        "plan.created": t("ai.planCreated"),
        "tool.started": t("ai.toolStarted"),
        "tool.completed": t("ai.toolCompleted"),
        "tool.failed": t("ai.toolFailed"),
        "task.started": t("ai.runningTool"),
        "verification.started": t("ai.verificationStarted"),
        "verification.completed": t("ai.verificationCompleted"),
        "verification.failed": t("ai.verificationFailed"),
        "task.completed": t("ai.taskCompleted"),
        "task.failed": t("ai.taskFailed"),
      };
      return labels[status] || t("ai.waitingForResponse");
    },
    [t],
  );
  useEffect(() => {
    if (typeof window === "undefined") return;
    if (floatingOnly) {
      const contextChanged =
        floatingContextRef.current.context !== initialContext ||
        floatingContextRef.current.source !== initialSource;
      floatingContextRef.current = { context: initialContext, source: initialSource };
      if (contextChanged) {
        // The floating assistant remains mounted while the host page changes.
        // Invalidate and abort an in-flight request before publishing the new
        // page context so an old stream cannot update the new page.
        requestVersion.current += 1;
        abortRef.current?.abort();
        abortRef.current = null;
        setMessages((current) =>
          settlePendingAIStream(current, t("ai.contextChanged")),
        );
        setSending(false);
        setStreamStartedAt(null);
        setStreamStatus("idle");
        retryContextRef.current = null;
        setLastFailedPrompt("");
        setRetryBlocked(false);
      }
      setPageContext(initialContext);
      setPageSource(initialSource);
      setFloatingOpen(true);
      return;
    }
    const params = new URLSearchParams(window.location.search);
    const requestedContext = params.get("context");
    if (requestedContext && APP_ROUTES.some((item) => item.key === requestedContext)) {
      setPageContext(requestedContext as RouteKey);
    }
    setPageSource(params.get("source") || "");
    if (params.get("floating") !== "1") return;
    setFloatingOpen(true);
    params.delete("floating");
    params.delete("context");
    params.delete("source");
    const nextQuery = params.toString();
    window.history.replaceState(
      {},
      "",
      `${window.location.pathname}${nextQuery ? `?${nextQuery}` : ""}`,
    );
  }, [floatingOnly, initialContext, initialSource, t]);
  const providerOptions = useMemo(
    () =>
      [
        ...(providers.data?.providers || []),
        ...(providers.data?.managed || []),
      ].filter(
        (item, index, items) =>
          providerID(item) &&
          items.findIndex(
            (candidate) => providerID(candidate) === providerID(item),
          ) === index,
      ),
    [providers.data],
  );
  const provider = useMemo(
    () =>
      selectedProviderId
        ? providerOptions.find(
            (item) =>
              providerID(item) === selectedProviderId &&
              providerIsEnabled(item),
          )
        : selectAIProvider(providers.data),
    [providerOptions, providers.data, selectedProviderId],
  );
  const visibleConversations = useMemo(
    () =>
      (conversations.data?.conversations || []).filter(
        (item) =>
          !selectedHostId ||
          String(item.hostId || item.defaultHostId || "") === selectedHostId,
      ),
    [conversations.data, selectedHostId],
  );
  const activeModel = modelOverride || providerModel(provider);
  const activeProviderLabel = String(provider?.name || providerID(provider) || t("ai.provider"));
  const activeModelLabel = activeModel || t("ai.model");
  const providerModelLabel = `${activeProviderLabel} · ${activeModelLabel}`;
  const pageContextRoute = APP_ROUTES.find((item) => item.key === pageContext);
  const pageContextLabel = pageContextRoute ? t(pageContextRoute.labelKey) : t("ai.title");
  const contextNeedsHost = hostBoundAIContexts.has(pageContext);
  const selectedConversation = useMemo(
    () =>
      visibleConversations.find(
        (item) => String(item.id || item.ID || "") === conversationId,
      ),
    [conversationId, visibleConversations],
  );
  const selectedHost = hosts.data?.hosts.find((item) => item.id === selectedHostId);
  const hostReady = !hostCapabilities.error && hostCapabilityReady(
    String(selectedHost?.connectionMode || "agent"), hostCapabilities.data, "monitoring",
  );
  const availabilityState = resolveHostAvailability({
    hostsLoaded: Boolean(hosts.data),
    hostsCount: hosts.data?.hosts.length || 0,
    selectedHostId,
    selectedHostExists: Boolean(selectedHost),
    connectionMode: String(selectedHost?.connectionMode || "agent").toLowerCase(),
    hostStatus: readHostStatus(selectedHost),
    agentStatus: hostCapabilities.data?.agent.status,
    capabilityReady: hostReady,
    capabilityKnown: Boolean(hostCapabilities.data && !hostCapabilities.error),
  });
  const hostAvailabilityHint = hosts.loading || hostCapabilities.loading
    ? t("ai.checkingCapabilities")
    : hosts.error || hostCapabilities.error
      ? errorMessage(hosts.error || hostCapabilities.error, t)
      : hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "monitoring" });
  const clampFloatingPosition = useCallback((candidate: WindowPosition, size?: { width: number; height: number }): WindowPosition => {
    if (typeof window === "undefined") return candidate;
    const panel = floatingWindowRef.current;
    const width = size?.width || panel?.offsetWidth || Math.min(floatingPanelWidth, window.innerWidth - 24);
    const height = size?.height || panel?.offsetHeight || Math.min(floatingPanelHeight, window.innerHeight - 96);
    return {
      x: Math.min(Math.max(candidate.x, 12), Math.max(12, window.innerWidth - width - 12)),
      y: Math.min(Math.max(candidate.y, 64), Math.max(64, window.innerHeight - height - 12)),
    };
  }, []);
  const defaultLauncherPosition = useCallback(
    () =>
      typeof window === "undefined"
        ? { x: 24, y: 88 }
        : clampFloatingPosition(
            { x: window.innerWidth - 72, y: window.innerHeight - 144 },
            { width: 56, height: 56 },
          ),
    [clampFloatingPosition],
  );
  useEffect(() => {
    try {
      const stored = window.localStorage.getItem(floatingWindowStorageKey);
      if (stored) {
        const parsed = JSON.parse(stored) as Partial<WindowPosition>;
        if (typeof parsed.x === "number" && typeof parsed.y === "number") {
          const position = clampFloatingPosition(
            { x: parsed.x, y: parsed.y },
            { width: 56, height: 56 },
          );
          launcherPositionRef.current = position;
          setLauncherPosition(position);
          setFloatingPosition(position);
        }
      } else {
        const position = defaultLauncherPosition();
        launcherPositionRef.current = position;
        setLauncherPosition(position);
        setFloatingPosition(position);
      }
    } catch {
      const position = defaultLauncherPosition();
      launcherPositionRef.current = position;
      setLauncherPosition(position);
      setFloatingPosition(position);
    }
  }, [clampFloatingPosition, defaultLauncherPosition]);
  useEffect(() => {
    const onResize = () =>
      floatingOpen
        ? setFloatingPosition((current) => clampFloatingPosition(current))
        : setLauncherPosition((current) =>
            clampFloatingPosition(current, { width: 56, height: 56 }),
          );
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, [clampFloatingPosition, floatingOpen]);
  useEffect(() => {
    if (floatingOpen) setFloatingPosition((current) => clampFloatingPosition(current));
  }, [clampFloatingPosition, floatingOpen]);
  useEffect(() => {
    if (!sending || streamStartedAt === null) return;
    const update = () => setStreamElapsedMs(Math.max(0, Date.now() - streamStartedAt));
    update();
    const timer = window.setInterval(update, 250);
    return () => window.clearInterval(timer);
  }, [sending, streamStartedAt]);
  useEffect(() => {
    try {
      window.localStorage.setItem(
        floatingWindowStorageKey,
        JSON.stringify(floatingOpen ? floatingPosition : launcherPosition),
      );
    } catch {
      // Storage is optional; dragging remains available when it is disabled.
    }
  }, [floatingOpen, floatingPosition, launcherPosition]);
  function handleFloatingPointerDown(event: ReactPointerEvent<HTMLElement>, allowInteractive = false) {
    if (event.button !== 0 || (!allowInteractive && (event.target as HTMLElement).closest("button,select,input,textarea,a"))) return;
    launcherDraggedRef.current = false;
    dragRef.current = {
      pointerId: event.pointerId,
      startX: event.clientX,
      startY: event.clientY,
      origin: floatingOpen ? floatingPosition : launcherPositionRef.current,
      moved: false,
    };
    event.currentTarget.setPointerCapture(event.pointerId);
    setDragging(true);
  }
  function handleFloatingPointerMove(event: ReactPointerEvent<HTMLElement>) {
    const drag = dragRef.current;
    if (!drag || drag.pointerId !== event.pointerId) return;
    if (!drag.moved && Math.hypot(event.clientX - drag.startX, event.clientY - drag.startY) >= 4) {
      drag.moved = true;
      launcherDraggedRef.current = true;
    }
    const nextPosition = clampFloatingPosition({
      x: drag.origin.x + event.clientX - drag.startX,
      y: drag.origin.y + event.clientY - drag.startY,
    }, floatingOpen ? undefined : { width: 56, height: 56 });
    if (floatingOpen) setFloatingPosition(nextPosition);
    else {
      launcherPositionRef.current = nextPosition;
      setLauncherPosition(nextPosition);
    }
  }
  function stopFloatingDrag(event?: ReactPointerEvent<HTMLElement>) {
    if (event && dragRef.current?.pointerId !== event.pointerId) return;
    dragRef.current = null;
    setDragging(false);
  }
  function handleFloatingKeyDown(event: ReactKeyboardEvent<HTMLElement>) {
    const distance = event.shiftKey ? 64 : 16;
    const delta = {
      ArrowLeft: { x: -distance, y: 0 },
      ArrowRight: { x: distance, y: 0 },
      ArrowUp: { x: 0, y: -distance },
      ArrowDown: { x: 0, y: distance },
    }[event.key as "ArrowLeft" | "ArrowRight" | "ArrowUp" | "ArrowDown"];
    if (!delta) return;
    event.preventDefault();
    if (floatingOpen) {
      setFloatingPosition((current) =>
        clampFloatingPosition({ x: current.x + delta.x, y: current.y + delta.y }),
      );
    } else {
      setLauncherPosition((current) => {
        const next = clampFloatingPosition(
          { x: current.x + delta.x, y: current.y + delta.y },
          { width: 56, height: 56 },
        );
        launcherPositionRef.current = next;
        return next;
      });
    }
  }
  useEffect(() => {
    if (!selectedHostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, selectedHostId, setSelectedHostId]);
  useEffect(() => {
    if (!selectedProviderId && providerOptions[0])
      setSelectedProviderId(providerID(providerOptions[0]));
    if (
      selectedProviderId &&
      !providerOptions.some((item) => providerID(item) === selectedProviderId)
    )
      setSelectedProviderId(providerID(providerOptions[0]) || "");
  }, [providerOptions, selectedProviderId]);
  const resetConversation = useCallback(() => {
    requestVersion.current += 1;
    conversationLoadVersion.current += 1;
    abortRef.current?.abort();
    loadAbortRef.current?.abort();
    abortRef.current = null;
    loadAbortRef.current = null;
    setSending(false);
    setLoadingConversation(false);
    setStreamStatus("idle");
    setStreamStartedAt(null);
    setStreamElapsedMs(0);
    setConversationId("");
    setMessages([{ role: "system", content: t("ai.systemMessage") }]);
    setLastFailedPrompt("");
    setRetryBlocked(false);
    retryContextRef.current = null;
    activeAttemptRef.current = null;
    setConversationAction(null);
  }, [t]);
  useHostContextReset(resetConversation);
  useEffect(
    () => () => {
      requestVersion.current += 1;
      conversationLoadVersion.current += 1;
      abortRef.current?.abort();
      loadAbortRef.current?.abort();
    },
    [],
  );

  async function loadConversation(id: string) {
    if (!id || sending || loadingConversation) return;
    const version = ++conversationLoadVersion.current;
    const requestHostId = selectedHostId;
    const controller = new AbortController();
    loadAbortRef.current?.abort();
    loadAbortRef.current = controller;
    setLoadingConversation(true);
    try {
      const result = await v8Api.getAIConversation(id, {
        signal: controller.signal,
      });
      if (result.success !== true) throw new Error(t("ai.requestFailed"));
      const conversationHostId = String(
        result.conversation?.hostId || result.conversation?.hostID || "",
      );
      if (conversationHostId && conversationHostId !== requestHostId)
        throw new Error(t("ai.conversationHostMismatch"));
      if (
        conversationLoadVersion.current !== version ||
        selectedHostId !== requestHostId
      )
        return;
      const loaded = result.messages.map((message) => ({
        role: ["user", "assistant", "system", "tool"].includes(
          String(message.role),
        )
          ? (String(message.role) as ChatMessage["role"])
          : ("assistant" as const),
        content:
          typeof message.content === "string"
            ? message.content
            : JSON.stringify(message.content ?? ""),
      }));
      setConversationId(id);
      setMessages([
        { role: "system", content: t("ai.systemMessage") },
        ...loaded,
      ]);
      setStreamStatus("idle");
      setLastFailedPrompt("");
      setRetryBlocked(false);
      retryContextRef.current = null;
    } catch (error) {
      if (
        controller.signal.aborted ||
        (typeof DOMException !== "undefined" &&
          error instanceof DOMException &&
          error.name === "AbortError")
      )
        return;
      if (
        conversationLoadVersion.current !== version ||
        selectedHostId !== requestHostId
      )
        return;
      toast(t("ai.requestFailed"), errorMessage(error, t));
    } finally {
      if (conversationLoadVersion.current === version) {
        loadAbortRef.current = null;
        setLoadingConversation(false);
      }
    }
  }

  async function saveConversationAction() {
    if (!conversationAction || conversationActionBusy) return;
    setConversationActionBusy(true);
    try {
      if (conversationAction.kind === "rename") {
        const result = await v8Api.updateAIConversation(conversationAction.id, {
          title: conversationAction.title.trim(),
          hostId: selectedHostId,
        });
        if (result.success !== true) throw new Error(t("ai.requestFailed"));
        toast(t("ai.conversationUpdated"));
      } else {
        const result = await v8Api.deleteAIConversation(conversationAction.id);
        if (result.success !== true) throw new Error(t("ai.requestFailed"));
        if (conversationAction.id === conversationId) resetConversation();
        toast(t("ai.conversationDeleted"));
      }
      setConversationAction(null);
      conversations.reload();
    } catch (error) {
      toast(t("ai.requestFailed"), errorMessage(error, t));
    } finally {
      setConversationActionBusy(false);
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    const content = input.trim();
    if (!content || sending) return;
    if (contextNeedsHost && !hostReady) {
      toast(t("errors.hostOffline"), hostAvailabilityHint || t("core.offlineHint"));
      return;
    }
    const providerId = providerID(provider);
    if (!providerId) {
      toast(t("ai.providerMissing"), t("ai.providerMissingDescription"));
      return;
    }
    const retryContext = retryContextRef.current;
    const isRetry = Boolean(
      retryContext && retryContext.prompt === content &&
      retryContext.conversationId === conversationId &&
      retryContext.hostId === selectedHostId &&
      retryContext.contextType === pageContext &&
      retryContext.providerId === providerId &&
      retryContext.model === activeModel,
    );
    const requestId = isRetry && retryContext
      ? retryContext.requestId
      : typeof globalThis.crypto?.randomUUID === "function"
        ? globalThis.crypto.randomUUID()
        : `${Date.now()}-${Math.random().toString(36).slice(2)}`;
    retryContextRef.current = null;
    const nextMessages = buildAIChatMessages(messages, content, isRetry);
    const version = ++requestVersion.current;
    const requestHostId = selectedHostId;
    let activeConversationId = conversationId;
    const attempt: AIActiveAttempt = {
      prompt: content,
      requestId,
      conversationId: activeConversationId,
      hostId: requestHostId,
      contextType: pageContext,
      providerId,
      model: activeModel,
      toolActivityObserved: false,
    };
    activeAttemptRef.current = attempt;
    activePromptRef.current = content;
    const controller = new AbortController();
    abortRef.current = controller;
    const startedAt = Date.now();
    setStreamStartedAt(startedAt);
    setStreamElapsedMs(0);
    setMessages((current) => isRetry
      ? retryFailedAIChatTurn(current, content)
      : [
          ...current,
          { role: "user", content },
          { role: "assistant", content: "", pending: true, status: "accepted" },
        ]);
    setInput("");
    setLastFailedPrompt("");
    setRetryBlocked(false);
    setSending(true);
    setStreamStatus("accepted");
    let requestFailed = false;
    try {
      if (!activeConversationId) {
        const created = await v8Api.createAIConversation({
          title: content.slice(0, 80),
          hostId: selectedHostId,
        }, { signal: controller.signal });
        if (created.success !== true) throw new Error(t("ai.requestFailed"));
        activeConversationId = String(
          created.conversation?.id || created.conversation?.ID || "",
        );
        if (!activeConversationId)
          throw new Error("AI conversation could not be created");
        setConversationId(activeConversationId);
        attempt.conversationId = activeConversationId;
      }
      const payload: V8AIChatRequest = {
        contextType: pageContext,
        conversationId: activeConversationId,
        hostId: selectedHostId,
        messages: nextMessages.map((message) => ({
          role: message.role,
          content: message.content,
        })),
        model: activeModel,
        providerId,
        reasoning: false,
        requestId,
      };
      const response = await v8Api.chatAI(payload, {
        signal: controller.signal,
      });
      const answer = await readStream(
        response,
        (delta) => {
          if (
            requestVersion.current !== version ||
            selectedHostId !== requestHostId
          )
            return;
          setMessages((current) => {
            const pendingIndex = lastPendingAssistantIndex(current);
            if (pendingIndex >= 0) {
              const pending = current[pendingIndex];
              return [
                ...current.slice(0, pendingIndex),
                { ...pending, content: pending.content + delta, pending: false, status: "generating" },
                ...current.slice(pendingIndex + 1),
              ];
            }
            const last = current[current.length - 1];
            if (last?.role === "assistant")
              return [
                ...current.slice(0, -1),
                { ...last, content: last.content + delta },
              ];
            return [...current, { role: "assistant", content: delta }];
          });
        },
        (tool) => {
          if (activeAttemptRef.current?.requestId === requestId)
            activeAttemptRef.current.toolActivityObserved = true;
          if (
            requestVersion.current === version &&
            selectedHostId === requestHostId
          )
            setMessages((current) => [
              ...current,
              { role: "tool", content: "", tool },
            ]);
        },
        (status, elapsedMs) => {
          if (isToolProgressStatus(status) && activeAttemptRef.current?.requestId === requestId)
            activeAttemptRef.current.toolActivityObserved = true;
          if (
            requestVersion.current === version &&
            selectedHostId === requestHostId
          ) {
            setStreamStatus(status);
            if (typeof elapsedMs === "number") setStreamElapsedMs(elapsedMs);
            setMessages((current) => {
              const pendingIndex = lastPendingAssistantIndex(current);
              if (pendingIndex < 0) return current;
              const pending = current[pendingIndex];
              const next = [
                ...current.slice(0, pendingIndex),
                { ...pending, status, elapsedMs: typeof elapsedMs === "number" ? elapsedMs : pending.elapsedMs },
                ...current.slice(pendingIndex + 1),
              ];
              const card = opsCardForStatus(status, streamStatusLabel(status));
              return card ? [...next, { role: "system", content: "", ops: card }] : next;
            });
          }
        },
      );
      if (!answer) throw new Error(t("ai.noResponse"));
    } catch (error) {
      if (error instanceof DOMException && error.name === "AbortError") return;
      requestFailed = true;
      if (
        requestVersion.current !== version ||
        selectedHostId !== requestHostId
      )
        return;
      if (
        requestVersion.current === version &&
        selectedHostId === requestHostId
      )
        setStreamStatus("failed");
      const message = errorMessage(error, t);
      const currentAttempt = activeAttemptRef.current?.requestId === requestId
        ? activeAttemptRef.current
        : attempt;
      const canRetry = canRetryAIChat(content, currentAttempt.toolActivityObserved);
      setMessages((current) => {
        const pendingIndex = lastPendingAssistantIndex(current);
        if (pendingIndex < 0) return [...current, { role: "assistant", content: message }];
        const pending = current[pendingIndex];
        return [
          ...current.slice(0, pendingIndex),
          { ...pending, content: appendAIStreamOutcome(pending.content, t("ai.partialResponseFailed", { message })), pending: false, status: "failed" },
          ...current.slice(pendingIndex + 1),
        ];
      });
      setLastFailedPrompt(canRetry ? content : "");
      setRetryBlocked(!canRetry);
      retryContextRef.current = canRetry ? {
        prompt: content,
        requestId,
        conversationId: activeConversationId,
        hostId: requestHostId,
        contextType: pageContext,
        providerId,
        model: activeModel,
      } : null;
      toast(t("ai.requestFailed"), message);
    } finally {
      if (requestVersion.current === version) {
        abortRef.current = null;
        setSending(false);
        setStreamStartedAt(null);
        setStreamStatus(requestFailed ? "failed" : "completed");
        conversations.reload();
        activePromptRef.current = "";
        activeAttemptRef.current = null;
      }
    }
  }

  function stop() {
    if (streamStartedAt !== null) {
      setStreamElapsedMs(Math.max(0, Date.now() - streamStartedAt));
    }
    requestVersion.current += 1;
    abortRef.current?.abort();
    abortRef.current = null;
    setSending(false);
    setStreamStartedAt(null);
    setStreamStatus("stopped");
    const stoppedAttempt = activeAttemptRef.current;
    const canRetry = stoppedAttempt && canRetryAIChat(stoppedAttempt.prompt, stoppedAttempt.toolActivityObserved);
    if (stoppedAttempt && canRetry) {
      retryContextRef.current = {
        prompt: stoppedAttempt.prompt,
        requestId: stoppedAttempt.requestId,
        conversationId: stoppedAttempt.conversationId,
        hostId: stoppedAttempt.hostId,
        contextType: stoppedAttempt.contextType,
        providerId: stoppedAttempt.providerId,
        model: stoppedAttempt.model,
      };
      setLastFailedPrompt(stoppedAttempt.prompt);
      setRetryBlocked(false);
    } else if (stoppedAttempt) {
      retryContextRef.current = null;
      setLastFailedPrompt("");
      setRetryBlocked(true);
    }
    activePromptRef.current = "";
    activeAttemptRef.current = null;
    setMessages((current) => {
      const pendingIndex = lastPendingAssistantIndex(current);
      if (pendingIndex < 0) return current;
      const pending = current[pendingIndex];
      return [
        ...current.slice(0, pendingIndex),
        { ...pending, content: appendAIStreamOutcome(pending.content, t("ai.stopped")), pending: false, status: "stopped" },
        ...current.slice(pendingIndex + 1),
      ];
    });
  }

  function retryFailedRequest() {
    const retry = retryContextRef.current;
    if (!retry || retry.hostId !== selectedHostId || retry.contextType !== pageContext ||
      retry.conversationId !== conversationId || retry.providerId !== providerID(provider) ||
      retry.model !== activeModel) {
      retryContextRef.current = null;
      setLastFailedPrompt("");
      toast(t("ai.requestFailed"), t("ai.contextChanged"));
      return;
    }
    setInput(retry.prompt);
  }

  async function deleteMemory(memoryID: string) {
    if (!memoryID || memoryActionBusy) return;
    setMemoryActionBusy(memoryID);
    try {
      const response = await v8Api.deleteAIMemory(memoryID);
      requireSuccess(response, t("ai.memoryDeleteFailed"));
      toast(t("ai.memoryDeleted"));
      memories.reload();
    } catch (error) {
      toast(t("ai.memoryDeleteFailed"), errorMessage(error, t));
    } finally {
      setMemoryActionBusy("");
    }
  }

  async function confirmTool(token: string, tool: string, risk?: string, hostId?: string) {
    if (!token || !tool || sending) return;
    if (risk?.toUpperCase() === "L3" && typeof window !== "undefined" && !(await confirm(t("ai.strongConfirmationPrompt"), { title: "高风险操作确认", confirmLabel: "确认执行", destructive: true }))) return;
    try {
      const targetHostId = hostId || selectedHostId;
      const result = await v8Api.invokeMCP({ hostId: targetHostId, tool, arguments: { confirmationToken: token } });
      if (result.success !== true) throw new Error(t("ai.confirmationFailed"));
      const confirmed = result.result && typeof result.result === "object" ? result.result as Record<string, unknown> : {};
      const verified = confirmed.verified === true;
      const taskValue = confirmed.task;
      const taskId = typeof confirmed.taskId === "string" ? confirmed.taskId : taskValue && typeof taskValue === "object" && typeof (taskValue as Record<string, unknown>).id === "string" ? String((taskValue as Record<string, unknown>).id) : "";
      const status = verified ? "success" : taskId ? "accepted" : "verification_failed";
      setMessages((current) => [...current, { role: "tool", content: "", tool: { toolName: tool, status, host: targetHostId, result: result.result } }]);
      if (!verified && !taskId) throw new Error(t("ai.verificationFailed"));
      toast(t("ai.confirmationCompleted"));
    } catch (error) {
      toast(t("ai.confirmationFailed"), errorMessage(error, t));
    }
  }

  return (
    <div className={dockedOnly ? "relative flex h-full min-h-0 flex-col" : "relative min-h-[calc(100vh-13rem)]"}>
      {confirmDialog}
      {!floatingOpen && !floatingOnly ? (
        <div
          className="fixed z-50"
          style={{ left: launcherPosition.x, top: launcherPosition.y }}
        >
          <Button
            type="button"
            size="icon"
            className="relative h-14 w-14 rounded-full shadow-xl ring-4 ring-primary/15 transition-transform hover:scale-105"
            onClick={(event) => {
              if (launcherDraggedRef.current) {
                launcherDraggedRef.current = false;
                event.preventDefault();
                return;
              }
              setFloatingPosition(
                clampFloatingPosition(launcherPositionRef.current, {
                  width: Math.min(floatingPanelWidth, window.innerWidth - 24),
                  height: Math.min(floatingPanelHeight, window.innerHeight - 96),
                }),
              );
              setFloatingOpen(true);
            }}
            onPointerDown={(event) => handleFloatingPointerDown(event, true)}
            onPointerMove={handleFloatingPointerMove}
            onPointerUp={stopFloatingDrag}
            onPointerCancel={stopFloatingDrag}
            onKeyDown={handleFloatingKeyDown}
            aria-label={t("ai.openWindow")}
            title={t("ai.openWindow")}
          >
            <Bot className="h-6 w-6" />
            <span
              className={`absolute right-0.5 top-0.5 h-3 w-3 rounded-full border-2 border-primary ${provider ? "bg-emerald-400" : "bg-amber-400"}`}
              aria-hidden="true"
            />
          </Button>
        </div>
      ) : (
        <div
          ref={floatingWindowRef}
          role="dialog"
          aria-label={t("ai.floatingWindow")}
          className={dockedOnly ? "relative flex h-full min-h-0 w-full flex-col overflow-hidden bg-background" : "fixed z-50 flex h-[min(520px,calc(100vh-96px))] w-[min(400px,calc(100vw-24px))] flex-col overflow-hidden rounded-2xl border bg-background/95 shadow-2xl backdrop-blur supports-[backdrop-filter]:bg-background/85"}
          style={dockedOnly ? undefined : { left: floatingPosition.x, top: floatingPosition.y }}
        >
          <div
            className={`flex shrink-0 items-center justify-between gap-2 border-b bg-muted/70 px-3 py-2.5 select-none ${dragging ? "cursor-grabbing" : "cursor-grab"}`}
            onPointerDown={dockedOnly ? undefined : handleFloatingPointerDown}
            onPointerMove={dockedOnly ? undefined : handleFloatingPointerMove}
            onPointerUp={dockedOnly ? undefined : stopFloatingDrag}
            onPointerCancel={dockedOnly ? undefined : stopFloatingDrag}
            onKeyDown={dockedOnly ? undefined : handleFloatingKeyDown}
            tabIndex={dockedOnly ? undefined : 0}
            aria-label={t("ai.dragWindow")}
          >
            <div className="flex min-w-0 items-center gap-2">
              {!dockedOnly && <GripVertical className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />}
              <div className="grid h-7 w-7 shrink-0 place-items-center rounded-lg bg-primary text-primary-foreground">
                <Bot className="h-4 w-4" />
              </div>
              <div className="min-w-0">
                <p className="truncate text-sm font-semibold">{t("ai.title")}</p>
                <p className="truncate text-xs text-muted-foreground" title={dockedOnly ? providerModelLabel : t("ai.description")}>
                  {dockedOnly ? providerModelLabel : t("ai.description")}
                </p>
              </div>
            </div>
            <div className="flex shrink-0 items-center gap-1" onPointerDown={(event) => event.stopPropagation()}>
              {!dockedOnly && <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t("ai.resetWindowPosition")}
                title={t("ai.resetWindowPosition")}
                onClick={() => setFloatingPosition(clampFloatingPosition({ x: 24, y: 88 }))}
              >
                <RotateCcw className="h-4 w-4" />
              </Button>}
              {!dockedOnly && <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={floatingMinimized ? t("ai.restoreWindow") : t("ai.minimizeWindow")}
                title={floatingMinimized ? t("ai.restoreWindow") : t("ai.minimizeWindow")}
                onClick={() => setFloatingMinimized((value) => !value)}
              >
                <Minimize2 className="h-4 w-4" />
              </Button>}
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t("ai.closeWindow")}
                title={t("ai.closeWindow")}
                onClick={() => {
                  const nextLauncherPosition = clampFloatingPosition(floatingPosition, {
                    width: 56,
                    height: 56,
                  });
                  launcherPositionRef.current = nextLauncherPosition;
                  setLauncherPosition(nextLauncherPosition);
                  if (onClose) onClose();
                  else setFloatingOpen(false);
                }}
              >
                <X className="h-4 w-4" />
              </Button>
            </div>
          </div>
          {floatingMinimized ? (
            <div className="flex items-center justify-between gap-3 px-4 py-3 text-sm">
              <span className="truncate text-muted-foreground">{t("ai.minimizedHint")}</span>
              <Button type="button" size="sm" variant="outline" onClick={() => setFloatingMinimized(false)}>
                {t("ai.restoreWindow")}
              </Button>
            </div>
          ) : (
            <div className={dockedOnly ? "min-h-0 flex-1 overflow-y-auto p-2" : "min-h-0 flex-1 overflow-hidden p-3"}>
      <div className="mb-3 flex flex-col justify-between gap-2">
        <p className={floatingOpen ? "hidden" : "text-sm text-muted-foreground"}>{t("ai.description")}</p>
        <div className="flex min-w-0 items-center gap-2 rounded-lg border bg-primary/5 px-3 py-2 text-xs text-muted-foreground" aria-live="polite">
          <Sparkles className="h-3.5 w-3.5 shrink-0 text-primary" aria-hidden="true" />
          <span className="truncate">{t("ai.currentPage", { page: pageContextLabel })}</span>
          {pageSource && <span className="hidden truncate text-[11px] opacity-70 sm:inline">{pageSource}</span>}
        </div>
        <div className="flex flex-wrap gap-2">
          <select
            aria-label={t("common.selectHost")}
            title={selectedHost?.name || selectedHost?.address || t("common.selectHost")}
            value={selectedHostId}
            onChange={(event) => setSelectedHostId(event.target.value)}
            className="h-9 min-w-0 flex-1 rounded-md border bg-background px-2 text-sm"
          >
            <option value="">{t("common.selectHost")}</option>
            {hosts.data?.hosts.map((host) => (
              <option key={host.id} value={host.id}>
                {host.name || host.address}
              </option>
            ))}
          </select>
          <select
            aria-label={t("ai.provider")}
            title={provider ? activeProviderLabel : t("ai.waitingProvider")}
            value={selectedProviderId}
            onChange={(event) => {
              setSelectedProviderId(event.target.value);
              setModelOverride("");
            }}
            className="h-9 min-w-0 flex-1 rounded-md border bg-background px-2 text-sm"
            disabled={!providerOptions.length}
          >
            <option value="">{t("ai.provider")}</option>
            {providerOptions.map((item) => (
              <option
                key={providerID(item)}
                value={providerID(item)}
                disabled={!providerIsEnabled(item)}
              >
                {String(item.name || item.id || t("ai.provider"))}
              </option>
            ))}
          </select>
          <select
            aria-label={t("ai.model")}
            title={activeModelLabel}
            value={activeModel}
            onChange={(event) => setModelOverride(event.target.value)}
            className="h-9 min-w-0 flex-1 rounded-md border bg-background px-2 text-sm"
            disabled={!provider}
          >
            <option value="">{t("ai.model")}</option>
            {providerModels(provider).map((model) => (
              <option key={model} value={model}>
                {model}
              </option>
            ))}
          </select>
          <Badge
            variant={
              streamStatus === "completed"
                ? "success"
                : streamStatus === "failed" || streamStatus === "stopped"
                  ? "warning"
                  : "secondary"
            }
          >
            {streamStatus === "idle" ? t("status.waiting") : streamStatusLabel(streamStatus)}
          </Badge>
          {(sending || streamElapsedMs > 0) && (
            <span className="text-[11px] tabular-nums text-muted-foreground" aria-live="polite">
              {t("ai.elapsed", { seconds: Math.floor(streamElapsedMs / 1000) })}
            </span>
          )}
        </div>
      </div>
      <section className={floatingOpen ? "flex min-h-0 flex-col gap-3" : "grid gap-3"}>
        <Card className={dockedOnly ? "flex h-[min(440px,65vh)] min-h-[300px] shrink-0 flex-col" : floatingOpen ? "flex h-[min(380px,calc(100vh-220px))] min-h-0 flex-col" : "min-h-[420px]"}>
          <CardHeader className={floatingOpen ? "shrink-0 px-3 py-3" : undefined}>
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-3">
                <div className="grid h-10 w-10 place-items-center rounded-xl bg-primary text-primary-foreground">
                  <Bot className="h-5 w-5" />
                </div>
                <div>
                  <CardTitle>{t("ai.conversation")}</CardTitle>
                  <CardDescription>
                    {conversationId
                      ? `${String(selectedConversation?.title || conversationId)} · ${selectedHostId || t("common.selectHost")}`
                      : t("ai.conversationDescription")}
                  </CardDescription>
                </div>
              </div>
              <Badge variant={provider ? "success" : "warning"}>
                {provider ? t("ai.connected") : t("ai.waitingProvider")}
              </Badge>
            </div>
          </CardHeader>
          <CardContent className={floatingOpen ? "flex min-h-0 flex-1 flex-col px-3 pb-3" : "flex min-h-[340px] flex-col"}>
            <div className={floatingOpen ? "min-h-0 flex-1 space-y-3 overflow-y-auto rounded-xl bg-muted/30 p-3" : "flex-1 space-y-3 overflow-auto rounded-xl bg-muted/30 p-3"}>
              {messages.map((message, index) => (
                <div
                  key={String(index) + message.role}
                  className={
                    "flex gap-3 " +
                    (message.role === "user" ? "justify-end" : "")
                  }
                >
                  <div
                    className={
                      "grid h-8 w-8 shrink-0 place-items-center rounded-full " +
                      (message.role === "user"
                        ? "order-2 bg-slate-900 text-white dark:bg-white dark:text-slate-900"
                        : "bg-primary/10 text-primary")
                    }
                  >
                    {message.role === "user" ? (
                      <UserRound className="h-4 w-4" />
                    ) : (
                      <Bot className="h-4 w-4" />
                    )}
                  </div>
                  <div
                    className={
                        "max-w-[80%] rounded-xl px-3 py-2 text-sm leading-6 " +
                      (message.role === "user"
                        ? "bg-primary text-primary-foreground"
                        : "bg-card shadow-sm")
                    }
                  >
                    {message.role === "user" ? (
                      <p className="whitespace-pre-wrap">{message.content}</p>
                    ) : message.ops ? (
                      <div className="flex items-center gap-2 rounded-lg border border-primary/15 bg-primary/5 px-2.5 py-2 text-xs" role="status" aria-live="polite">
                        {message.ops.kind === "failure" ? (
                          <X className="h-3.5 w-3.5 shrink-0 text-red-500" />
                        ) : message.ops.kind === "verification" ? (
                          <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-emerald-600" />
                        ) : message.ops.kind === "task" ? (
                          <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-primary" />
                        ) : (
                          <Sparkles className="h-3.5 w-3.5 shrink-0 text-primary" />
                        )}
                        <span className="font-medium">{message.ops.title}</span>
                      </div>
                    ) : message.pending && !message.content ? (
                      <div className="flex items-center gap-2 text-muted-foreground" role="status" aria-live="polite">
                        <Loader2 className="h-3.5 w-3.5 animate-spin text-primary" />
                        <span>{streamStatusLabel(message.status || streamStatus)}</span>
                        <span className="tabular-nums text-[11px]">{t("ai.elapsed", { seconds: Math.floor((message.elapsedMs ?? streamElapsedMs) / 1000) })}</span>
                      </div>
                    ) : (
                      <AIMessageContent
                        content={message.content}
                        tool={message.tool}
                        onConfirm={confirmTool}
                      />
                    )}
                  </div>
                </div>
              ))}
            </div>
            {lastFailedPrompt && (
              <div className="mt-3 flex items-center justify-between rounded border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700">
                <span>{t("ai.retryResponse")}</span>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={retryFailedRequest}
                >
                  {t("common.retry")}
                </Button>
              </div>
            )}
            {retryBlocked && !lastFailedPrompt && (
              <div className="mt-3 rounded border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900" role="alert">
                {t("ai.retryNeedsTaskCheck")}
              </div>
            )}
            <form onSubmit={submit} className="mt-3 flex gap-2">
              <Textarea
                value={input}
                onChange={(event) => setInput(event.target.value)}
                placeholder={t("ai.placeholder")}
                className="min-h-12 resize-none"
                disabled={sending}
              />
              <Button
                type="submit"
                aria-label={
                  sending ? t("ai.stopGeneration") : t("common.execute")
                }
                size="icon"
                onClick={
                  sending
                    ? (event) => {
                        event.preventDefault();
                        stop();
                      }
                    : undefined
                }
                disabled={
                  !sending && (!input.trim() || !provider || (contextNeedsHost && !hostReady))
                }
              >
                {sending ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Send className="h-4 w-4" />
                )}
              </Button>
            </form>
          </CardContent>
        </Card>
        <div className="space-y-3">
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <ShieldCheck className="h-4 w-4 text-emerald-600" />
                {t("ai.securityBoundary")}
              </CardTitle>
            </CardHeader>
            <CardContent className="space-y-3 text-sm text-muted-foreground">
              <p>{t("ai.readOnlyContext")}</p>
              <p>{t("ai.hostPermission")}</p>
              <p>{t("ai.auditCalls")}</p>
              <p>{t("ai.noDangerousCommands")}</p>
              <p>{hostReady ? t("ai.hostReady") : hostAvailabilityHint || t("ai.hostNotReady")}</p>
            </CardContent>
          </Card>
          {!provider && (
            <Card className="border-amber-200 bg-amber-50">
              <CardContent className="pt-5 text-sm text-amber-800">
                <p>{t("ai.providerMissingDescription")}</p>
                <a className="mt-2 inline-block underline" href={appPath("/settings/ai")}>
                  {t("ai.openProviderSettings")}
                </a>
              </CardContent>
            </Card>
          )}
          <Card>
            <CardHeader>
              <div className="flex items-center justify-between">
                <div>
                  <CardTitle>{t("ai.suggestions")}</CardTitle>
                  <CardDescription>
                    {t("ai.suggestionsDescription")}
                  </CardDescription>
                </div>
                <Button size="sm" variant="outline" onClick={resetConversation}>
                  {t("ai.newConversation")}
                </Button>
              </div>
            </CardHeader>
            <CardContent className="space-y-2">
              {[t("ai.currentStatus"), t("ai.highCpu"), t("ai.nginxLogs")].map(
                (prompt) => (
                  <button
                    key={prompt}
                    type="button"
                    onClick={() => setInput(prompt)}
                    className="flex min-h-11 w-full items-center gap-2 rounded-lg border p-3 text-left text-sm transition-colors hover:bg-muted"
                  >
                    <MessageSquare className="h-4 w-4 text-primary" />
                    {prompt}
                  </button>
                ),
              )}
              {visibleConversations.length > 0 && (
                <div className="mt-4 space-y-2 border-t pt-3">
                  <p className="text-xs font-medium text-muted-foreground">
                    {t("ai.history")}
                  </p>
                  {visibleConversations.slice(0, 8).map((item) => {
                    const id = String(item.id || item.ID || "");
                    const title = String(item.title || item.name || id);
                    return (
                      <div
                        key={id}
                        className={`flex min-h-11 items-center gap-2 rounded-lg border p-2 transition-colors hover:bg-muted ${conversationId === id ? "border-primary bg-primary/5" : ""}`}
                      >
                        <button
                          type="button"
                          onClick={() => void loadConversation(id)}
                          disabled={!id || loadingConversation}
                          className="min-w-0 flex-1 px-1 text-left text-xs"
                        >
                          <span className="block truncate font-medium">
                            {title}
                          </span>
                          <span className="mt-1 block truncate text-muted-foreground">
                            {String(item.hostId || item.defaultHostId || selectedHostId || "—")} ·{" "}
                            {String(item.providerId || item.provider || "—")} ·{" "}
                            {String(item.updatedAt || item.createdAt || "")}
                          </span>
                        </button>
                        <Button
                          type="button"
                          size="icon"
                          variant="ghost"
                          aria-label={t("ai.renameConversation")}
                          onClick={() =>
                            setConversationAction({ kind: "rename", id, title })
                          }
                          disabled={
                            !id || loadingConversation || conversationActionBusy
                          }
                        >
                          <Pencil className="h-4 w-4" />
                        </Button>
                        <Button
                          type="button"
                          size="icon"
                          variant="ghost"
                          aria-label={t("ai.deleteConversation")}
                          onClick={() =>
                            setConversationAction({ kind: "delete", id, title })
                          }
                          disabled={
                            !id || loadingConversation || conversationActionBusy
                          }
                        >
                          <Trash2 className="h-4 w-4 text-red-600" />
                        </Button>
                      </div>
                    );
                  })}
                </div>
              )}
              {visibleConversations.length ? (
                <p className="pt-2 text-xs text-muted-foreground">
                  {t("ai.historyCount", {
                    count: visibleConversations.length,
                  })}
                </p>
              ) : null}
              <div className="mt-4 space-y-2 border-t pt-3">
                <div className="flex items-center justify-between gap-2">
                  <div>
                    <p className="text-xs font-medium">{t("ai.memoryTitle")}</p>
                    <p className="text-[11px] text-muted-foreground">{t("ai.memoryDescription")}</p>
                  </div>
                  <Button type="button" size="sm" variant="ghost" onClick={() => memories.reload()} disabled={Boolean(memories.loading)}>
                    {memories.loading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RotateCcw className="h-3.5 w-3.5" />}
                    <span className="sr-only">{t("actions.reload")}</span>
                  </Button>
                </div>
                {memories.error ? (
                  <p className="text-xs text-amber-700">{t("ai.memoryUnavailable")}</p>
                ) : (memories.data?.memories || []).length === 0 ? (
                  <p className="text-xs text-muted-foreground">{t("ai.memoryEmpty")}</p>
                ) : (
                  <div className="space-y-1.5">
                    {(memories.data?.memories || []).slice(0, 8).map((item) => {
                      const id = String(item.id || item.ID || "");
                      return (
                        <div key={id} className="flex items-start gap-2 rounded-md border px-2 py-1.5 text-xs">
                          <div className="min-w-0 flex-1">
                            <p className="truncate font-medium">{String(item.key || item.type || t("ai.memoryItem"))}</p>
                            <p className="break-words text-muted-foreground">{String(item.value || "")}</p>
                            <p className="mt-0.5 text-[10px] text-muted-foreground">{String(item.scope || "")} · {String(item.source || "")}</p>
                          </div>
                          <Button type="button" size="icon" variant="ghost" className="h-7 w-7 shrink-0" aria-label={t("ai.memoryDelete")} onClick={() => void deleteMemory(id)} disabled={!id || Boolean(memoryActionBusy)}>
                            {memoryActionBusy === id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Trash2 className="h-3.5 w-3.5 text-red-600" />}
                          </Button>
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            </CardContent>
          </Card>
        </div>
      </section>
      <Dialog
        open={Boolean(conversationAction)}
        onOpenChange={(open) => !open && setConversationAction(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {conversationAction?.kind === "rename"
                ? t("ai.renameConversation")
                : t("ai.deleteConversation")}
            </DialogTitle>
            <DialogDescription>
              {conversationAction?.kind === "rename"
                ? t("ai.renameConversationDescription")
                : t("ai.deleteConversationDescription")}
            </DialogDescription>
          </DialogHeader>
          {conversationAction?.kind === "rename" && (
            <input
              value={conversationAction.title}
              onChange={(event) =>
                setConversationAction((current) =>
                  current ? { ...current, title: event.target.value } : current,
                )
              }
              className="h-10 rounded-md border bg-background px-3 text-sm"
              aria-label={t("ai.renameConversation")}
              autoFocus
            />
          )}
          <div className="flex justify-end gap-2">
            <Button
              variant="outline"
              onClick={() => setConversationAction(null)}
            >
              {t("common.cancel")}
            </Button>
            <Button
              variant={
                conversationAction?.kind === "delete"
                  ? "destructive"
                  : "default"
              }
              onClick={() => void saveConversationAction()}
              disabled={
                conversationActionBusy ||
                (conversationAction?.kind === "rename" &&
                  !conversationAction.title.trim())
              }
            >
              {conversationActionBusy ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : null}
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
