// The assistant's state: providers and models, scope, memory, the open
// conversation, the composer and the panels.
import { hostDisplayName } from "@/lib/host-name";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { providerID, providerModel, selectAIProvider, v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import type { RosterModel } from "@/components/ai-model-config";
import { supportedReasoningEffort, type ReasoningCapability } from "@/components/reasoning-effort-picker";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { effectiveMode, groupByDate, traitsFor, type ChatMode, type DateBucket } from "@/lib/ai-chat";
import { hostIdFromPath, routeFromPath } from "@/app/routes";
import { askTaker, onAskAI, takeAskAI, type AskAIRequest } from "@/lib/ask-ai";
import { setWorkspaceChoice } from "@/lib/ai-workspace-choice";
import { useWorkbenchVisible } from "@/layouts/workbench-context";
import { filterPrompts, markUsed, slashQuery, usePrompts, type SavedPrompt } from "@/components/ai-prompts";
import { BUILTIN_SLASH, BUILTIN_SLASH_PREFIX, COMMAND_SLASH_PREFIX, SLASH_WITH_ARGS, slashEntries, type BuiltinSlash } from "@/lib/ai-slash";
import { useExtensions, type ExtensionsTab } from "@/pages/ai/extensions-dialog";
import "@/i18n/pages/ai-extensions";
import type { AtReference } from "@/lib/ai-at-references";
import type { PanelWorkspace } from "@/lib/ai-side-panel";
import "@/i18n/pages/ai-project-memory";
import { configEvent, loadAllConversations, PREFS_KEY, readPrefs, useElementSize, useNow, writePrefs } from "@/pages/ai/shared";
import { normalizeContextWindow } from "@/pages/ai/context-size-picker";
import { nextPermissionMode, storedPermissionMode, type PermissionMode } from "@/pages/ai/permission-mode";
import { type ChatItem, nextKey, tokenLabel } from "@/pages/ai/transcript";
import type { CaseState } from "@/pages/ai/messages";
import type { AIAssistantPageProps } from "@/pages/ai/page-props";
import { usePageChips } from "@/components/ai-page-context";
import type { ContextUsage } from "@/components/ai-context-meter";
import type { QueuedInterjection } from "@/lib/ai-interject";
import "@/i18n/pages/use-ai-state";

export function useAIState(props: AIAssistantPageProps) {
  const { mode = "page", initialContext = "ai", initialSource = "", onClose } = props;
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
  // The permission mode (DA6); auto only while the administrator allows it.
  const [chosenPermissionMode, setPermissionMode] = useState<PermissionMode>(() => storedPermissionMode(prefs));
  const permissionInfo = useV8Query("ai-permissions:global", () => v8Api.call<{ autoModeDisabled?: boolean }>("GET", "/api/v8/ai/permissions"), [], { retry: 0, cacheTtlMs: 60_000 });
  const autoModeOff = permissionInfo.data?.autoModeDisabled === true;
  const permissionMode: PermissionMode = chosenPermissionMode === "auto" && autoModeOff ? "default" : chosenPermissionMode;
  const autonomy: "confirm" | "auto" = permissionMode === "auto" ? "auto" : "confirm";
  const setAutonomy = (value: "confirm" | "auto") => pickPermissionMode(value === "auto" ? "auto" : "default");
  const [reviewEdits, setReviewEdits] = useState(prefs.reviewEdits === true);
  const [contextWindow, setContextWindow] = useState(() => normalizeContextWindow(prefs.contextWindow));
  // Another window of this browser or client chose a size: follow it.
  useEffect(() => {
    const follow = (event: StorageEvent) => {
      if (event.key !== null && event.key !== PREFS_KEY) return;
      const stored = readPrefs();
      setContextWindow(normalizeContextWindow(stored.contextWindow));
      setPermissionMode(storedPermissionMode(stored));
      setReviewEdits(stored.reviewEdits === true);
    };
    window.addEventListener("storage", follow);
    return () => window.removeEventListener("storage", follow);
  }, []);
  const [items, setItems] = useState<ChatItem[]>([]);
  const [permissionsOpen, setPermissionsOpen] = useState(false);
  const [costOpen, setCostOpen] = useState(false);
  // Skills, commands and MCP servers (DA9).
  const [extensionsTab, setExtensionsTab] = useState<ExtensionsTab | null>(null);
  // What the composer attaches with "@" (DA9), and the workspaces it reads from.
  const [references, setReferences] = useState<AtReference[]>([]);
  const [referenceWorkspaces, setReferenceWorkspaces] = useState<PanelWorkspace[]>([]);
  // Runs a built-in "/" command; set by the actions, which own them.
  const slashRef = useRef<(name: BuiltinSlash, args: string) => boolean>(() => false);
  const [conversationId, setConversationId] = useState("");
  const [conversationTokens, setConversationTokens] = useState(0);
  const [contextUsage, setContextUsage] = useState<ContextUsage | null>(null);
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
  // The built-in commands and the workspace's and person's own (DA9) lead
  // the "/" menu, then the prompt library.
  const extensionsWorkspaceId = conversationId ? undefined : referenceWorkspaces[0]?.id;
  const extensions = useExtensions(input.startsWith("/") || extensionsTab !== null, conversationId, extensionsWorkspaceId);
  const extensionCommands = useMemo(() => extensions.data?.commands || [], [extensions.data]);
  const slashTitles = useMemo(() => Object.fromEntries(BUILTIN_SLASH.map((name) => [name, t(`aiExtensions.slash${name[0].toUpperCase()}${name.slice(1)}`)])) as Record<BuiltinSlash, string>, [t]);
  const promptMatches = promptQuery === null ? [] : [...slashEntries(promptQuery, slashTitles, extensionCommands), ...filterPrompts(savedPrompts.data || [], promptQuery)];
  const promptMenuOpen = promptQuery !== null && input !== promptMenuClosed;
  const placePrompt = (text: string) => {
    setInput(text);
    window.setTimeout(() => { const element = inputRef.current; if (element) { element.focus(); element.setSelectionRange(text.length, text.length); } }, 0);
  };
  const applyPrompt = (prompt: SavedPrompt) => {
    setPromptIndex(0);
    setLibraryOpen(false);
    if (prompt.id.startsWith(BUILTIN_SLASH_PREFIX)) {
      const name = prompt.id.slice(BUILTIN_SLASH_PREFIX.length) as BuiltinSlash;
      if (SLASH_WITH_ARGS.has(name)) placePrompt(`/${name} `);
      else {
        setInput("");
        slashRef.current(name, "");
      }
      return;
    }
    if (prompt.id.startsWith(COMMAND_SLASH_PREFIX)) {
      placePrompt(`/${prompt.id.slice(COMMAND_SLASH_PREFIX.length)} `);
      return;
    }
    markUsed(prompt);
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
  // Messages sent into the running turn and not read yet (DA7.5).
  const [queued, setQueued] = useState<QueuedInterjection[]>([]);
  const queuedRef = useRef(queued);
  queuedRef.current = queued;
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
    return hostDisplayName(id, hostList.length ? hostList : undefined, t);
  }, [hostList]);
  // What the user is looking at, sent with a question from the floating
  // window (the assistant page itself has no page to describe).
  const pageChipState = usePageChips(mode === "docked", hostName);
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
    if (!node) return;
    // An empty chat shows the composer at the top of the greeting: following
    // the "stream" there scrolled the composer half out of view on a phone.
    if (items.length === 0) node.scrollTop = 0;
    else if (stickRef.current) node.scrollTop = node.scrollHeight;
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
  // Two characters or more also search inside the questions and answers
  // (on the panel); until that answers, titles are filtered here.
  const [textHits, setTextHits] = useState<{ needle: string; rows: Array<Record<string, unknown>> } | null>(null);
  useEffect(() => {
    const needle = search.trim();
    if ([...needle].length < 2) {
      setTextHits(null);
      return;
    }
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      v8Api.call<{ conversations?: Array<Record<string, unknown>> }>("GET", "/api/v8/ai/conversations", undefined, { query: { q: needle, limit: 30 }, signal: controller.signal })
        .then((response) => setTextHits({ needle, rows: response.conversations || [] }))
        .catch(() => undefined);
    }, 300);
    return () => { window.clearTimeout(timer); controller.abort(); };
  }, [search]);
  const conversationGroups = useMemo(() => {
    const rows = (conversations.data?.conversations || []) as Array<Record<string, unknown>>;
    const needle = search.trim().toLowerCase();
    if (needle && textHits && textHits.needle.toLowerCase() === needle) return groupByDate(textHits.rows);
    return groupByDate(rows.filter((row) => !needle || String(row.title || "").toLowerCase().includes(needle)));
  }, [conversations.data, search, textHits]);
  const bucketTitle: Record<DateBucket, string> = {
    today: t("useAiState.today"),
    yesterday: t("useAiState.yesterday"),
    week: t("useAiState.previous7Days"),
    month: t("useAiState.previous30Days"),
    older: t("useAiState.older"),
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
    setItems((current) => [...current, { key: nextKey(), role: "note", content: t("useAiState.switchedToItWrites", { model: target, provider: providerName }) }]);
    if (chat.length < 8) return;
    const id = conversationId;
    void v8Api
      .call<{ compression: { coveredMessages: number; lastBeforeTokens: number; lastAfterTokens: number } }>("POST", `/api/v8/ai/conversations/${encodeURIComponent(id)}/compression`, { providerId: nextProvider, model: target })
      .then((response) => {
        const stats = response.compression;
        setItems((current) => [...current, { key: nextKey(), role: "note", content: t("useAiState.contextCompressedWithThe", { model: target, n: stats.coveredMessages, before: tokenLabel(stats.lastBeforeTokens), after: tokenLabel(stats.lastAfterTokens) }) }]);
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
  function pickPermissionMode(next: PermissionMode) {
    // Mid-run, the turn takes it up from its next round (plan mode changes the
    // tools, so it waits for the next turn) (DA7.5).
    if (sending && runRef.current && next !== "plan" && permissionMode !== "plan") void v8Api.call("POST", `/api/v8/ai/runs/${encodeURIComponent(runRef.current)}/messages`, { permissionMode: next }).catch(() => undefined);
    setPermissionMode(next);
    writePrefs({ permissionMode: next, autonomy: next === "auto" ? "auto" : "confirm" });
  }
  function toggleReviewEdits() {
    setReviewEdits((value) => {
      writePrefs({ reviewEdits: !value });
      return !value;
    });
  }
  function cyclePermissionMode() {
    pickPermissionMode(nextPermissionMode(permissionMode, autoModeOff));
  }
  function toggleAutonomy() {
    pickPermissionMode(autonomy === "auto" ? "default" : "auto");
  }
  function pickContextWindow(tokens: number) {
    const next = normalizeContextWindow(tokens);
    setContextWindow(next);
    writePrefs({ contextWindow: next });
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
    setContextUsage(null);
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
      openRef.current += 1;
      setScopeHost(hostId);
      setCaseState(null);
      setItems((current) => [...current.map((item) => item.tool?.status === "confirmation_required" && !item.tool.resolution ? { ...item, tool: { ...item.tool, resolution: "expired" as const } } : item), { key: nextKey(), role: "note", content: t("useAiState.switchedTo", { name: hostId ? hostName(hostId) : t("useAiState.allHosts") }) }]);
      conversations.reload();
    } catch (error) {
      if (opening === openRef.current) toast(t("useAiState.couldNotSwitchHost"), errorMessage(error, t));
    } finally {
      scopeChangeRef.current = false;
      setScopeChanging(false);
    }
  }
  // "Ask AI" from another page: start a fresh conversation on that host,
  // then send once the new scope has rendered and a provider is known.
  const [asked, setAsked] = useState<AskAIRequest | null>(null);
  // /ai?conversation=<id> opens that conversation (the client's Agent panel
  // moved to its own window).
  const linkedConversation = useRef(docked ? "" : new URLSearchParams(window.location.search).get("conversation") || "");
  // In the client the AI page can stay open in a background tab. It used to
  // take what the terminal handed to the Agent panel, out of sight.
  const shown = useWorkbenchVisible();
  const shownRef = useRef(shown);
  shownRef.current = shown;
  const takeRef = useRef<() => void>(() => undefined);
  useEffect(() => { if (shown && !docked) takeRef.current(); }, [shown, docked]);
  useEffect(() => {
    const take = () => {
      if (!askTaker(docked, shownRef.current, routeFromPath(window.location.pathname))) return;
      const linked = linkedConversation.current;
      linkedConversation.current = "";
      const request = takeAskAI() || (linked ? { prompt: "", conversationId: linked } : null);
      if (!request) return;
      if (request.draft) {
        // Handed over, not asked: it waits in the composer of this conversation.
        if (request.images?.length) setImages((current) => [...current, ...request.images!].slice(0, 4));
        if (request.prompt) setInput((current) => (current.trim() ? `${current.trimEnd()}\n\n${request.prompt}` : request.prompt));
        window.setTimeout(() => inputRef.current?.focus(), 0);
        return;
      }
      if (request.conversationId) {
        setAsked(request);
        return;
      }
      newConversation();
      setScopeHost(request.hostId || "");
      // From the code editor: the new conversation works in its project.
      if (request.workspace?.id) setWorkspaceChoice("", request.workspace);
      setAsked(request);
    };
    takeRef.current = take;
    take();
    return onAskAI(take);
    // newConversation only touches refs and setters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const { onConversation } = props;
  useEffect(() => { onConversation?.(conversationId); }, [conversationId, onConversation]);
  return { pageChipState, mode, initialContext, initialSource, onClose, t, tx, toast, confirm, confirmDialog, rootRef, width, height, overlay, docked, prefs, sourceHost, providers, hosts, conversations, scopeHost, setScopeHost, scopeChanging, setScopeChanging, scopeChangeRef, memories, providerOptions, providerId, setProviderId, provider, activeProviderId, models, roster, model, setModel, activeModel, activeModelRef, modelOptions, modelTraits, chatMode, setChatMode, activeMode, reasoningKey, reasoningEfforts, setReasoningEfforts, reasoningCapability, currentReasoningCapability, activeReasoningEffort, memoryOn, setMemoryOn, autonomy, setAutonomy, items, setItems, conversationId, setConversationId, conversationTokens, setConversationTokens, contextUsage, setContextUsage, compressionVersion, setCompressionVersion, caseState, setCaseState, input, setInput, editingQuestion, setEditingQuestion, ratings, setRatings, images, setImages, fileRef, linkedOps, opsOpen, setOpsOpen, opsTab, setOpsTab, traceQuery, setTraceQuery, sending, setSending, actionBusy, setActionBusy, sidebarOpen, setSidebarOpen, sidebarShown, search, setSearch, renaming, setRenaming, memoryOpen, setMemoryOpen, configOpen, setConfigOpen, session, isAdmin, libraryOpen, setLibraryOpen, filling, setFilling, promptIndex, setPromptIndex, promptMenuClosed, setPromptMenuClosed, promptQuery, savedPrompts, promptMatches, promptMenuOpen, placePrompt, applyPrompt, managedProviders, editableIds, configProviders, memoryDraft, setMemoryDraft, atBottom, setAtBottom, abortRef, openRef, runRef, queued, setQueued, queuedRef, turnStartedRef, scrollRef, inputRef, stickRef, itemsRef, now, hostList, hostName, defaults, awaitedProvider, onScroll, scrollToBottom, conversationGroups, bucketTitle, pickModel, reloadRef, configSaved, pickMode, toggleMemory, toggleAutonomy, permissionMode, pickPermissionMode, cyclePermissionMode, reviewEdits, toggleReviewEdits, autoModeOff, permissionsOpen, setPermissionsOpen, costOpen, setCostOpen, extensionsTab, setExtensionsTab, extensions, extensionCommands, slashRef, references, setReferences, referenceWorkspaces, setReferenceWorkspaces, contextWindow, pickContextWindow, toggleSidebar, detachView, newConversation, changeScope, asked, setAsked };
}
