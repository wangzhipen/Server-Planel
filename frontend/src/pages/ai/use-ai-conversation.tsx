// Conversations: opening, renaming, sending a turn, following its run as it
// streams, stopping and regenerating.
import "@/i18n/pages/ai-memory";
import { useCallback, useEffect, useRef } from "react";
import { v8Api, type V8AIChatRequest } from "@/api/v8";
import { forgetConversation, renameOfflineConversation } from "@/lib/ai-offline-cache";
import { errorMessage } from "@/errors";
import type { SSEMessage } from "@/lib/sse";
import { cancelRun, followRun as watchRun, newRunId, RunUnreachable } from "@/lib/ai-run";
import { routeFromPath } from "@/app/routes";
import { copyText as copyToClipboard } from "@/lib/clipboard";
import { ClientCallChain, clientOffer, clientToolHost, pendingClientCall, runClientCall, type ClientToolResult, type PendingClientCall } from "@/lib/client-tools";
import { adoptWorkspaceChoice, workspaceChoice, workspacePickSettled } from "@/lib/ai-workspace-choice";
import { composerCommand } from "@/lib/ai-composer-commands";
import "@/i18n/pages/ai-project-memory";
import { cardToken, ChatEventError, settleClientCard, type ChatItem, historyForModel, imageDataURL, nextKey, record, tokenLabel, type ToolCall, transcriptFromMessages, type V8AIConfirm } from "@/pages/ai/transcript";
import { contextUsageFrom } from "@/components/ai-context-meter";
import { useNativeEvent } from "@/desktop/native";
import { fileFromDataURL } from "@/lib/data-url-file";
import "@/i18n/pages/ai-context";
import "@/i18n/pages/ai-permissions";
import type { CaseTarget } from "@/pages/ai/messages";
import { permissionPayload, type PermissionMode } from "@/pages/ai/permission-mode";
import type { useAIState } from "@/pages/ai/use-ai-state";
import { INTERJECTION_TOOL, interjectionId, leftoverText } from "@/lib/ai-interject";
import "@/i18n/pages/ai-interject";
import { expandCommand, isBuiltinSlash, parseSlash } from "@/lib/ai-slash";
import { attachReferences } from "@/pages/ai/at-references";

export function useAIConversation(ctx: ReturnType<typeof useAIState>) {
  // Client tool cards last answered (plan CA2).
  const answeredClient = useRef<string[]>([]);
  const { slashRef, extensionCommands, references, setReferences, pageChipState, abortRef, activeMode, activeModel, activeModelRef, activeProviderId, activeReasoningEffort, asked, permissionMode, reviewEdits, queued, setQueued, queuedRef, contextWindow, caseState, confirm, conversationId, conversations, detachView, docked, images, initialContext, itemsRef, memories, memoryDraft, memoryOn, newConversation, openRef, overlay, prefs, providers, reasoningCapability, reasoningEfforts, reasoningKey, renaming, runRef, scopeChangeRef, scopeHost, sending, setAsked, setAtBottom, setCaseState, setCompressionVersion, setConversationId, setContextUsage, setConversationTokens, setEditingQuestion, setImages, setInput, setItems, setMemoryDraft, setRatings, setRenaming, setScopeHost, setSending, setSidebarOpen, stickRef, t, toast, turnStartedRef, tx } = ctx;
  useEffect(() => {
    if (!asked?.conversationId) return;
    setAsked(null);
    if (asked.conversationId !== conversationId) void openConversation({ id: asked.conversationId });
    // openConversation only needs the setters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [asked]);
  useEffect(() => {
    if (!asked || asked.conversationId || sending || conversationId || scopeHost !== (asked.hostId || "") || providers.loading) return;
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
      setContextUsage(null);
      stickRef.current = true;
      const rows = transcriptFromMessages((detail.messages || []) as Array<Record<string, unknown>>);
      itemsRef.current = rows;
      setItems(rows);
      setEditingQuestion(null);
      void loadRatings(id);
      if (overlay) setSidebarOpen(false);
      if (id !== conversationId) setQueued([]);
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
      forgetConversation(id);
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
      renameOfflineConversation(renaming.id, renaming.title.trim());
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
    if (!(await confirm(t("aiMemory.removeAsk"), { title: t("aiMemory.remove"), confirmLabel: t("aiMemory.remove"), destructive: true }))) return;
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
  // Pictures chosen in the client's own picker (aiPickImages).
  useNativeEvent("aiImages", (event) => {
    if (event.busy) return;
    const picked = Array.isArray(event.files) ? (event.files as Array<{ name?: string; type?: string; dataUrl?: string; error?: string }>) : [];
    if (picked.some((file) => file.error === "too_large")) toast(t("ai.composer.imageTooLarge"));
    void addImages(picked.flatMap((file) => {
      const decoded = file.dataUrl ? fileFromDataURL(file.dataUrl, file.name || "image", file.type || "") : null;
      return decoded ? [decoded] : [];
    }));
  });
  /** Applies what happened to the card holding this token. */
  function updateCard(token: string, update: (tool: ToolCall) => ToolCall) {
    if (!token) return;
    setItems((current) => current.map((item) => (item.tool && cardToken(item.tool) === token ? { ...item, tool: update(item.tool) } : item)));
  }
  /** Runs the client tools a turn asked for on this computer (each behind
   * the client's own question) and sends what they found back; a skipped
   * one tells the model it did not run, so it goes another way. */
  async function answerClientCalls(calls: PendingClientCall[], conversation: string, skip?: "refused" | "unavailable", chain = new ClientCallChain()) {
    if (!calls.length) return;
    const opening = openRef.current;
    const results: ClientToolResult[] = [];
    for (const call of calls) {
      if (opening !== openRef.current || scopeChangeRef.current) return;
      if (!chain.start(call)) continue;
      const since = Date.now();
      updateCard(call.token, (tool) => ({ ...tool, resolution: "running", since }));
      const result = skip ? { token: call.token, ok: false, error: skip } : await runClientCall(call);
      if (!result.ok) chain.refuse(call.tool);
      results.push(result);
      updateCard(result.token, (tool) => settleClientCard(tool, result));
    }
    if (!results.length || opening !== openRef.current) return;
    answeredClient.current = results.map((result) => result.token);
    // The page catches up with the finished turn before the next one starts.
    await new Promise((resolve) => window.setTimeout(resolve, 30));
    if (opening === openRef.current && !scopeChangeRef.current) await sendRef.current("", { clientResults: results, conversation, clientChain: chain });
  }
  /** Reads a turn to its end. The turn runs on the panel, so a dropped
   * connection only loses the view: it attaches again and reads on from the
   * last event seen. "gone" means the panel no longer holds the turn. */
  async function followRun(runId: string, first: Response | null, controller: AbortController, onFirst?: (event: Record<string, unknown>) => void, clientCalls = new Map<string, PendingClientCall>()): Promise<"done" | "gone"> {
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
      if (abortRef.current !== controller) return;
      if (message.type === "done") {
        flushStream();
        return;
      }
      if (!message.data.trim()) return;
      let event: Record<string, unknown>;
      try {
        event = JSON.parse(message.data) as Record<string, unknown>;
      } catch {
        throw new ChatEventError(tx("回复数据不完整，请重新打开会话", "Incomplete response. Reopen the conversation."), runId);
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
          return { ...tool, resolution: status === "success" ? "confirmed" : "failed", since: undefined, result: { hostId: previous.hostId, summary: previous.summary, status, result: event.result, ...(event.error ? { error: event.error } : {}), ...(event.change ? { change: event.change } : {}) } };
        });
        return;
      }
      if (type === "client_results") {
        // None counted: the cards had already been answered or ran out of time.
        if (Number(event.accepted) === 0) for (const token of answeredClient.current) updateCard(token, (tool) => ({ ...tool, resolution: "expired", since: undefined }));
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
        // A message the person sent mid-run was read: it leaves the queue
        // and shows where the answer read it (DA7.5).
        if (tool.toolName === INTERJECTION_TOOL) {
          const read = interjectionId(tool.result);
          setQueued((current) => current.filter((item) => item.id !== read));
        }
        const clientCall = pendingClientCall(tool);
        if (clientCall) {
          if (clientCalls.has(clientCall.token)) return;
          clientCalls.set(clientCall.token, clientCall);
        }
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
      if (type === "status" && event.status === "provider_paused") {
        const pause = record(event.result);
        const wait = Number(pause.waitSeconds || 0);
        updatePending((item) => ({ ...item, status: "provider_paused", statusAt: Date.now(), pauseUntil: Date.now() + wait * 1000, pauseRunId: String(pause.runId || ""), pauseCount: Number(pause.pause || 1) }));
        return;
      }
      if (type === "context") {
        setContextUsage(contextUsageFrom(event.result));
        return;
      }
      if (type === "status" && event.status === "context_compacted") {
        const done = record(event.result);
        setItems((current) => {
          const note: ChatItem = { key: nextKey(), role: "note", content: t("aiContext.compacted", { before: tokenLabel(Number(done.before || 0)), after: tokenLabel(Number(done.after || 0)), n: Number(done.compactions || 1) }) };
          const index = current.findIndex((item) => item.pending);
          return index < 0 ? [...current, note] : [...current.slice(0, index), note, ...current.slice(index)];
        });
        return;
      }
      if (type === "status" && event.status === "hooks_ran") {
        // Workspace hooks ran on the message or at the end of the run (DA6).
        const ran = record(event.result);
        const hooks = (Array.isArray(ran.hooks) ? ran.hooks : []).map((item) => record(item));
        if (hooks.length) {
          const eventName = t(`aiPermissions.events.${String(ran.event || "run_end")}`);
          const blocked = hooks.find((item) => item.blocked === true);
          const content = blocked ? t("aiPermissions.hookBlocked", { event: eventName, command: String(blocked.command || "") }) : t("aiPermissions.hooksRan", { event: eventName, commands: hooks.map((item) => String(item.command || "")).join(" · ") });
          setItems((current) => {
            const note: ChatItem = { key: nextKey(), role: "note", content };
            const index = current.findIndex((item) => item.pending);
            return index < 0 ? [...current, note] : [...current.slice(0, index), note, ...current.slice(index)];
          });
        }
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
    const owner = abortRef.current;
    if (outcome === "gone" && conversation) {
      // Finished long enough ago that the panel only has the stored result.
      const detail = await v8Api.getAIConversation(conversation);
      if (abortRef.current !== owner || owner?.signal.aborted) return;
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
  /** The workspace a "#" memory belongs to: the folder picked for this
   * conversation, else the first one its runs worked in. */
  async function quickMemoryWorkspace(): Promise<string> {
    const picked = workspaceChoice(conversationId);
    if (picked?.id) return picked.id;
    if (!conversationId) return "";
    try {
      const response = await v8Api.call<{ panel?: { workspaces?: Array<{ id?: string }> } }>("GET", `/api/v8/ai/conversations/${encodeURIComponent(conversationId)}/panel`);
      return String(response?.panel?.workspaces?.[0]?.id || "");
    } catch {
      return "";
    }
  }
  async function rememberQuick(content: string) {
    setInput("");
    try {
      const workspaceId = await quickMemoryWorkspace();
      if (workspaceId) {
        const result = await v8Api.call<{ duplicate?: boolean }>("POST", `/api/v8/ai/workspaces/${encodeURIComponent(workspaceId)}/memories`, { content });
        toast(result?.duplicate ? t("aiProjectMemory.duplicate") : t("aiProjectMemory.savedProject"), content);
        window.dispatchEvent(new CustomEvent("server-panel:project-memory", { detail: workspaceId }));
      } else {
        await v8Api.createAIMemory({ content, hostId: scopeHost || undefined });
        toast(t("aiProjectMemory.savedUser"), t("aiProjectMemory.savedUserHint"));
      }
    } catch (error) {
      setInput("# " + content);
      toast(t("aiProjectMemory.saveFailed"), errorMessage(error, t));
    }
  }
  async function send(text: string, options: { regenerate?: boolean; replace?: string; confirm?: V8AIConfirm[]; clientResults?: ClientToolResult[]; clientChain?: ClientCallChain; conversation?: string; permissionMode?: PermissionMode; expanded?: boolean } = {}) {
    const answering = options.clientResults?.length ? options.clientResults : undefined;
    // Approving a card or answering a client tool adds no question.
    const confirming = options.confirm?.length ? options.confirm : undefined;
    const quiet = Boolean(confirming || answering);
    const editing = !quiet && !options.regenerate && options.replace !== undefined;
    // "# fact" is remembered rather than sent; "/init" asks for AGENTS.md (DA4).
    const command = quiet || options.regenerate || editing || options.expanded ? null : composerCommand(text);
    if (command?.kind === "memory") {
      void rememberQuick(command.content);
      return;
    }
    if (command?.kind === "init") {
      await send(t("aiProjectMemory.initPrompt") + (command.focus ? "\n" + t("aiProjectMemory.initFocus", { focus: command.focus }) : ""), { ...options, expanded: true });
      return;
    }
    // "/plan", "/clear"… run here; a file command sends its text (DA9).
    const slash = quiet || options.regenerate || editing || options.expanded ? null : parseSlash(text);
    if (slash && isBuiltinSlash(slash.name) && slashRef.current(slash.name, slash.args)) {
      setInput("");
      return;
    }
    const fileCommand = slash ? extensionCommands.find((item) => item.name === slash.name) : undefined;
    if (fileCommand) {
      await send(expandCommand(fileCommand.body, slash?.args || ""), { ...options, expanded: true });
      return;
    }
    // While a turn runs, a new message goes into it (DA7.5).
    if (sending && abortRef.current && runRef.current && !quiet && !options.regenerate && !editing) {
      if (images.length) {
        toast(t("aiInterject.noImages"));
        return;
      }
      void interject(text, false);
      return;
    }
    let content = text.trim() || (images.length && !quiet && !options.regenerate && !editing ? tx("请看这张截图", "Please look at this screenshot") : "");
    if ((!content && !quiet) || (sending && abortRef.current) || scopeChangeRef.current) return;
    if (reasoningEfforts[reasoningKey] && reasoningCapability.loading) { toast(tx("正在读取推理能力，请稍候", "Loading reasoning support; please wait")); return; }
    const attached = quiet || options.regenerate || editing ? [] : images;
    if (!activeProviderId) {
      toast(tx("尚未配置 AI 接入", "No AI provider configured"), tx("请先在 系统设置 → AI 接入 中填写接口地址和 API Key。", "Add an endpoint and API key under Settings → AI."));
      return;
    }
    // "@" attachments are read now, so they are the current text (DA9).
    if (references.length && !quiet && !options.regenerate && !editing) {
      const attached = references;
      setReferences(() => []);
      content = await attachReferences(content, attached, t, (title) => toast(title));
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
    const outgoing = quiet ? history : [...history, { role: "user", content }];
    const requestId = newRunId();
    const assistant: ChatItem = { key: nextKey(), role: "assistant", content: "", reasoning: "", pending: true, status: quiet ? "tool_execute" : "accepted", startedAt, model: activeModel, requestId };
    const userItems: ChatItem[] = options.regenerate || quiet ? [] : [{ key: nextKey(), role: "user", content, requestId, images: attached.length ? attached : undefined }];
    setItems([...base, ...userItems, assistant]);
    if (!options.regenerate && !quiet && !editing) setInput("");
    if (attached.length) setImages([]);
    let activeConversation = options.conversation || conversationId;
    runRef.current = requestId;
    const clientCalls = new Map<string, PendingClientCall>();
    let completed = false;
    turnStartedRef.current = startedAt;
    try {
      // A folder still being opened goes with this message.
      await workspacePickSettled();
      if (!activeConversation) {
        const created = await v8Api.createAIConversation({ title: content.slice(0, 60), hostId: scopeHost || undefined }, { signal: controller.signal });
        activeConversation = String(record(created.conversation).id || "");
        if (!activeConversation) throw new Error(tx("无法创建会话", "Could not create a conversation"));
        setConversationId(activeConversation);
        adoptWorkspaceChoice(activeConversation);
      }
      const page = pageChipState.payload();
      const client = clientOffer(options.clientChain);
      const payload = { contextType: initialContext, conversationId: activeConversation, hostId: scopeHost || undefined, messages: outgoing, model: activeModel, providerId: activeProviderId, reasoning: activeMode === "deep", mode: activeMode, ...(activeReasoningEffort ? { reasoningEffort: activeReasoningEffort } : {}), memory: memoryOn, ...(contextWindow > 0 ? { contextWindow } : {}), requestId, ...permissionPayload(options.permissionMode || permissionMode), ...(reviewEdits ? { reviewEdits: true } : {}), ...(confirming ? { confirmActions: confirming } : {}), ...(answering ? { clientResults: answering } : {}), ...(client ? { client } : {}), ...(workspaceChoice(activeConversation) ? { workspaceId: workspaceChoice(activeConversation)?.id } : {}), ...(!quiet && page ? { page } : {}), ...(attached.length ? { images: attached } : {}), ...(options.regenerate ? { regenerate: true } : {}), ...(editing && options.replace ? { replaceQuestion: options.replace } : {}) } as V8AIChatRequest;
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
      const outcome = await followRun(requestId, response, controller, undefined, clientCalls);
      if (abortRef.current === controller) {
        await settleTurn(outcome, activeConversation);
        completed = outcome === "done" && abortRef.current === controller;
      }
    } catch (error) {
      failTurn(error, controller);
    } finally {
      endTurn(controller);
    }
    // The client runs what the turn asked of it; a stopped turn asks nothing.
    if (completed && clientCalls.size && clientToolHost() && !controller.signal.aborted && activeConversation) void answerClientCalls([...clientCalls.values()], activeConversation, undefined, options.clientChain);
  }
  /** Sends a message into the running turn; urgent cuts off the current step. */
  async function interject(text: string, urgent: boolean) {
    const content = text.trim();
    const runId = runRef.current;
    if (!content || !runId) return;
    const key = nextKey();
    setQueued((current) => [...current, { key, content, urgent }]);
    setInput("");
    try {
      const response = await v8Api.call<{ interjection?: { id?: string } }>("POST", `/api/v8/ai/runs/${encodeURIComponent(runId)}/messages`, { content, ...(urgent ? { urgent: true } : {}) });
      const id = String(response?.interjection?.id || "");
      setQueued((current) => current.map((item) => (item.key === key ? { ...item, id, late: !id } : item)));
    } catch (error) {
      const status = Number((error as { status?: unknown }).status);
      if (status === 410 || status === 404) {
        // The turn ended first: it goes out as the next one.
        setQueued((current) => current.map((item) => (item.key === key ? { ...item, late: true } : item)));
        return;
      }
      setQueued((current) => current.filter((item) => item.key !== key));
      setInput(content);
      toast(t("aiInterject.failed"), errorMessage(error, t));
    }
  }
  /** Takes back a message the turn has not read. */
  async function withdrawInterjection(key: string) {
    const item = queuedRef.current.find((other) => other.key === key);
    if (!item) return;
    if (item.id && !item.late && runRef.current) {
      try {
        await v8Api.call("DELETE", `/api/v8/ai/runs/${encodeURIComponent(runRef.current)}/messages/${encodeURIComponent(item.id)}`);
      } catch (error) {
        const status = Number((error as { status?: unknown }).status);
        // 409: the turn already read it; 410/404: the turn ended, so it is simply taken back.
        if (status === 409) {
          toast(t("aiInterject.alreadyRead"));
          return;
        }
      }
    }
    setQueued((current) => current.filter((other) => other.key !== key));
    setInput((current) => current || item.content);
  }
  // What the turn did not read goes out as the next turn once it ends.
  useEffect(() => {
    if (sending) return;
    const text = leftoverText(queued);
    if (text === null) return;
    setQueued([]);
    void send(text);
    // send reads the current render's state, which is what this checks.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sending, queued]);
  /** Stops the turn on the panel, including the command it is waiting for. */
  async function stopTurn() {
    const runId = runRef.current;
    const controller = abortRef.current;
    if (!runId || !controller) return;
    // Stopping keeps what was not read: it goes back in the message box.
    const unread = queuedRef.current.map((item) => item.content);
    if (unread.length) {
      setQueued([]);
      setInput((current) => [current, ...unread].filter(Boolean).join("\n\n"));
    }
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
  const sendRef = useRef(send);
  sendRef.current = send;
  return { interject, withdrawInterjection, answerClientCalls, openConversation, removeConversation, saveRename, addMemory, removeMemory, updatePending, runCase, closeCase, copyText, addImages, updateCard, followRun, settleTurn, failTurn, endTurn, attachRun, send, stopTurn, regenerate, resendEdited, loadRatings };
}
