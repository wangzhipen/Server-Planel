// Ratings, confirming and rejecting tool calls, and what the transcript shows.
import "@/i18n/pages/ai-sidebar-tools";
import "@/i18n/pages/ai-actions";
import { useEffect, useId, useRef, type KeyboardEvent } from "react";
import { AI_CARD_DECIDE_EVENT, matchesDecision, type CardDecision } from "@/lib/ai-card-decide";
import { inboxChanged } from "@/lib/inbox";
import { proposalFromCard, publishFileProposals, type FileProposal } from "@/lib/ai-file-proposals";
import { rememberConversation } from "@/lib/ai-offline-cache";
import { isDesktop } from "@/lib/desktop";
import { Bot, Brain, Check, MessageSquarePlus, PanelLeftClose, Pencil, Search, Server, ShieldCheck, SlidersHorizontal, Trash2 } from "lucide-react";
import { providerID, providerIsEnabled, v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { AIUsageSidebar } from "@/components/ai-usage-panel";
import { AIChangesButton } from "@/components/ai-changes";
import { errorMessage } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { greetingPart } from "@/lib/ai-chat";
import "@/i18n/pages/greeting";
import { cn } from "@/lib/utils";
import { askPrompts } from "@/lib/ask-prompts";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { isPanelApproval, skippedBatch } from "@/pages/ai/tool-card-view";
import { cardToken, type ChatItem, nextKey, ratingKey, record, type ToolCall, toolLabel, transcriptMarkdown, type UndoTarget, type V8AIConfirm } from "@/pages/ai/transcript";
import { TaskChecklist, ToolCard } from "@/pages/ai/tool-cards";
import { PlanCard } from "@/pages/ai/plan-card";
import { TaskBudgetCard } from "@/pages/ai/task-budget-card";
import { rewindRequest, type RewindChoice } from "@/pages/ai/rewind-menu";
import { PANEL_RELOAD_EVENT } from "@/pages/ai/side-panel";
import { rewindCounts } from "@/lib/ai-review";
import "@/i18n/pages/ai-review";
import "@/i18n/pages/ai-permissions";
import { ClientToolCard } from "@/pages/ai/client-tool-card";
import { CLIENT_PENDING } from "@/lib/client-tools";
import type { useAIState } from "@/pages/ai/use-ai-state";
import type { useAIConversation } from "@/pages/ai/use-ai-conversation";
import { SessionDot, useSessionStates } from "@/pages/ai/conversation-tabs";
import { useAtMenu } from "@/pages/ai/at-references";
import { tokenLabel } from "@/pages/ai/transcript";
import "@/i18n/pages/ai-extensions";
import type { BuiltinSlash } from "@/lib/ai-slash";

export function useAIActions(ctx: ReturnType<typeof useAIState> & ReturnType<typeof useAIConversation>) {
  const { slashRef, setExtensionsTab, references, setReferences, referenceWorkspaces, setCompressionVersion, modelOptions, activeProviderId, pickModel, interject, answerClientCalls, setPermissionsOpen, setCostOpen, cyclePermissionMode, pickPermissionMode, setInput, inputRef, session, actionBusy, activeModel, applyPrompt, bucketTitle, compressionVersion, confirm, conversationGroups, conversationId, conversations, height, hostName, initialSource, input, isAdmin, items, itemsRef, memories, newConversation, now, openConversation, overlay, promptIndex, promptMatches, promptMenuOpen, providerOptions, providers, roster, removeConversation, renaming, saveRename, scopeHost, search, send, sending, setActionBusy, setConfigOpen, setItems, setMemoryOpen, setOpsOpen, setOpsTab, setPromptIndex, setPromptMenuClosed, setRatings, setRenaming, setSearch, setTraceQuery, t, toast, toggleSidebar, tx } = ctx;
  // "@" attachments (DA9).
  const atMenu = useAtMenu({ input, setInput, inputRef, workspaces: referenceWorkspaces, items, references, setReferences, toast });
  // The built-in "/" commands (DA9); false leaves the text to be sent.
  slashRef.current = (name: BuiltinSlash, args: string) => {
    const note = (content: string) => setItems((current) => [...current, { key: nextKey(), role: "note", content }]);
    switch (name) {
      case "plan": pickPermissionMode("plan"); return true;
      case "review": void send(t("aiExtensions.reviewPrompt") + (args ? "\n" + t("aiExtensions.reviewFocus", { focus: args }) : "")); return true;
      case "agents": void send(t("aiExtensions.agentsPrompt")); return true;
      case "clear": newConversation(); return true;
      case "memory": setMemoryOpen(true); return true;
      case "permissions": setPermissionsOpen(true); return true;
      case "skills": setExtensionsTab("skills"); return true;
      case "mcp": setExtensionsTab("mcp"); return true;
      case "model": {
        if (!args) { toast(t("aiExtensions.modelHint")); return true; }
        const needle = args.toLowerCase();
        const wanted = modelOptions.find((item) => item.toLowerCase() === needle) || modelOptions.find((item) => item.toLowerCase().includes(needle));
        if (wanted && activeProviderId) { pickModel(activeProviderId, wanted); toast(t("aiExtensions.modelSwitched", { model: wanted })); return true; }
        // A model configured under another provider, as the model menu lists
        // them (found in acceptance, r424: /model only searched the current one).
        const usable = ((roster.data?.models || []) as Array<{ providerId: string; model: string; label?: string; enabled?: boolean }>).filter((item) => item.enabled && providerOptions.some((entry) => providerID(entry) === item.providerId && providerIsEnabled(entry)));
        const other = usable.find((item) => item.model.toLowerCase() === needle || (item.label || "").toLowerCase() === needle) || usable.find((item) => item.model.toLowerCase().includes(needle));
        if (other) { pickModel(other.providerId, other.model); toast(t("aiExtensions.modelSwitched", { model: other.model })); } else toast(t("aiExtensions.modelNotFound", { model: args }));
        return true;
      }
      case "compact": {
        if (!conversationId) { toast(t("aiExtensions.needConversation")); return true; }
        void v8Api.call<{ compression: { coveredMessages: number; lastBeforeTokens: number; lastAfterTokens: number } }>("POST", `/api/v8/ai/conversations/${encodeURIComponent(conversationId)}/compression`)
          .then((response) => { const stats = response.compression; note(t("aiExtensions.compactDone", { n: stats.coveredMessages, before: tokenLabel(stats.lastBeforeTokens), after: tokenLabel(stats.lastAfterTokens) })); setCompressionVersion((value) => value + 1); })
          .catch((error) => toast(t("aiExtensions.compactFailed"), errorMessage(error, t)));
        return true;
      }
      case "cost": {
        // Usage with estimated cost, and the conversation's budget (DA11).
        if (!conversationId) { toast(t("aiExtensions.needConversation")); return true; }
        setCostOpen(true);
        return true;
      }
      case "rewind": {
        const last = [...itemsRef.current].reverse().find((item) => item.role === "user" && (item.messageId || item.requestId));
        if (!conversationId || !last) { toast(t("aiExtensions.rewindNone")); return true; }
        void rewindTo(last, "both");
        return true;
      }
      default: return false;
    }
  };
  // What each conversation's run is doing, for the list and the tabs (DA5).
  const sessionStates = useSessionStates(conversationId, sending);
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
    if (!list.length || sending || actionBusy) return;
    if (list.some(isPanelApproval) && (!isAdmin || list.length !== 1)) return;
    if (list.some((tool) => String(record(tool.result).risk || "").toUpperCase() === "L3") && !(await confirm(tx("这是高风险操作，确认继续？", "This is a high-risk action. Continue?"), { title: tx("高风险操作", "High-risk action"), confirmLabel: tx("确认执行", "Run"), destructive: true }))) return;
    const since = Date.now();
    const actions: V8AIConfirm[] = list.map((tool) => {
      const data = record(tool.result);
      const label = String(data.summary || toolLabel(tool.toolName, tx)).split("\n", 1)[0];
      markTool(tool, "running", { since });
      return { token: cardToken(tool), source: data.source === "ai" ? "ai" : "mcp", tool: String(data.tool || tool.toolName), hostId: String(data.hostId || scopeHost || ""), noteOk: `${tx("已执行", "Ran")}：${label}`, noteFailed: `${tx("执行失败", "Failed")}：${label}` };
    });
    // The card leaves the client's notification once the run has claimed it,
    // not at the tray's next poll.
    window.setTimeout(inboxChanged, 3_000);
    await send("", { confirm: actions });
    inboxChanged();
  }
  const retryBusy = useRef(false);
  async function retrySkipped(tool: ToolCall) {
    const retry = skippedBatch(tool);
    if (!retry || !isAdmin || sending || actionBusy || retryBusy.current) return;
    retryBusy.current = true;
    setActionBusy(true);
    try {
      const response = await v8Api.call<{ card: Record<string, unknown>; tool: string }>("POST", "/api/v8/ai/actions/retry", { ...retry, conversationId });
      const next: ToolCall = { toolName: response.tool, result: response.card, status: "confirmation_required", host: retry.hostId };
      if (!cardToken(next)) throw new Error(t("aiToolCard.retryFailed"));
      const key = nextKey();
      setItems((current) => current.some((row) => row.tool === tool) ? [...current, { key, role: "tool", content: "", tool: next }] : current);
    } catch (err) {
      toast(t("aiToolCard.retryFailed"), errorMessage(err, t));
    } finally {
      retryBusy.current = false;
      setActionBusy(false);
    }
  }
  // "Always allow this kind" on a card: keep the rule, then approve this one (DA6).
  async function allowAlways(tool: ToolCall) {
    const offer = record(record(tool.result).rule);
    const rule = String(offer.rule || "");
    if (!rule || sending) return;
    try {
      const saved = await v8Api.call<{ success?: boolean; message?: string }>("POST", "/api/v8/ai/permissions/rules", { rule, action: "allow", ...(offer.workspaceId ? { workspaceId: String(offer.workspaceId) } : {}) });
      if (saved.success === false) throw new Error(saved.message || "");
      toast(t("aiPermissions.allowSaved", { rule }));
    } catch (error) {
      toast(t("aiPermissions.ruleSaveFailed"), errorMessage(error, t));
      return;
    }
    await confirmTools([tool]);
  }
  // A plan from plan mode: carry it out in the chosen mode, or ask for changes.
  function runPlan(mode: "default" | "acceptEdits", plan?: string) {
    pickPermissionMode(mode);
    void send(plan ? `${t("aiPermissions.planRunEditedPrompt")}\n\n${plan}` : t("aiPermissions.planRunPrompt"), { permissionMode: mode });
  }
  function refinePlan() {
    setInput(t("aiPermissions.planRefinePrompt"));
    window.requestAnimationFrame(() => inputRef.current?.focus());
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
    // Saved without a dialog: say where it went (acceptance 2026-11-23, bug 13).
    toast(t("aiActions.exported"), t("aiActions.exportedTo", { name: anchor.download }));
  }
  async function undoChanges(tool: ToolCall, targets: UndoTarget[]) {
    setActionBusy(true);
    try {
      for (const target of targets) {
        const note = `${t("aiActions.undone")}：${target.path}`;
        // A recorded change is undone on the server from its own record.
        const result = target.changeId
          ? await v8Api.call<{ success?: boolean; message?: string }>("POST", `/api/v8/ai/changes/${encodeURIComponent(target.changeId)}/undo`, { conversationId, note })
          : await v8Api.call<{ success?: boolean; message?: string }>("POST", "/api/v8/ai/undo", { hostId: target.hostId, path: target.path, ...(target.backup ? { backup: target.backup } : {}), ...(target.created ? { remove: true } : {}), conversationId, note });
        if (!result.success) throw new Error(result.message || t("aiActions.undoFailed"));
      }
      markTool(tool, tool.resolution, { undone: true });
      const undone = targets.length === 1 ? targets[0].path : tx("{count} 个文件", "{count} files", { count: targets.length });
      setItems((current) => [...current, { key: nextKey(), role: "note", content: `${t("aiActions.undone")}：${undone}` }]);
    } catch (error) {
      toast(t("aiActions.undoFailed"), errorMessage(error, t));
    } finally {
      setActionBusy(false);
    }
  }
  // Go back to one of the user messages (DA7): files, the transcript, or both.
  async function rewindTo(item: ChatItem, choice: RewindChoice) {
    if (!conversationId || (!item.messageId && !item.requestId)) return;
    const question = choice === "both" ? t("aiReview.rewindConfirmBoth") : choice === "files" ? t("aiReview.rewindConfirmFiles") : t("aiReview.rewindConfirmConversation");
    if (!(await confirm(question, { title: t("aiReview.rewindTitle"), confirmLabel: t("aiReview.rewind"), destructive: true }))) return;
    setActionBusy(true);
    try {
      const result = await v8Api.call<{ content?: string; files?: unknown; stagedDropped?: number }>("POST", `/api/v8/ai/conversations/${encodeURIComponent(conversationId)}/rewind`, rewindRequest(choice, item));
      const counts = rewindCounts(result?.files);
      const details = [choice !== "conversation" ? t("aiReview.rewoundFiles", { n: counts.restored }) : "", counts.skipped > 0 ? t("aiReview.rewoundSkipped", { n: counts.skipped }) : "", result?.stagedDropped ? t("aiReview.rewoundStaged", { n: result.stagedDropped }) : ""].filter(Boolean).join("；");
      toast(t("aiReview.rewound"), details || undefined);
      if (choice !== "files") {
        await openConversation({ id: conversationId });
        setInput(result?.content ?? item.content);
        window.requestAnimationFrame(() => inputRef.current?.focus());
      }
      window.dispatchEvent(new Event(PANEL_RELOAD_EVENT));
    } catch (error) {
      toast(t("aiReview.rewindFailed"), errorMessage(error, t));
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
    inboxChanged();
    // A declined step of a longer task: the model is told and goes on with
    // the rest, once no other card of this turn still waits (acceptance
    // 2026-11-23, bug 14b). A single change declined needs no answer.
    const current = itemsRef.current;
    const othersWaiting = current.some((item) => item.tool && item.tool !== tool && !item.tool.resolution && cardToken(item.tool));
    const checklist = [...current].reverse().find((item) => item.tool?.toolName === "todo_update")?.tool;
    const steps = Array.isArray(record(checklist?.result).items) ? (record(checklist?.result).items as unknown[]).map((item) => record(item)) : [];
    const open = steps.some((item) => item.status !== "done" && item.status !== "skipped");
    if (!othersWaiting && open && !sending) void send(t("aiActions.declinedGoOn", { label }));
  }
  // A notification's Approve or Decline for a card in this conversation.
  const decideRef = useRef<(decision: CardDecision) => void>(() => undefined);
  decideRef.current = (decision) => {
    if (!conversationId || decision.conversationId !== conversationId || sending || actionBusy) return;
    // The newest matching card: an older one with the same summary may be
    // left over from an earlier turn (acceptance 2026-11-23, bug 24).
    const target = [...itemsRef.current].reverse().find((item) => item.tool && !item.tool.resolution && cardToken(item.tool) && matchesDecision(record(item.tool.result), item.tool.toolName, decision))?.tool;
    if (!target) return;
    decision.handled = true;
    if (decision.approve) void confirmTools([target]);
    else void rejectTool(target);
  };
  useEffect(() => {
    const listener = (event: Event) => decideRef.current((event as CustomEvent<CardDecision>).detail);
    window.addEventListener(AI_CARD_DECIDE_EVENT, listener);
    return () => window.removeEventListener(AI_CARD_DECIDE_EVENT, listener);
  }, []);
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
    if (atMenu.onKeyDown(event)) return;
    if (promptMenuOpen && !event.nativeEvent.isComposing) {
      const count = promptMatches.length;
      if (event.key === "ArrowDown" && count) { event.preventDefault(); setPromptIndex((index) => (index + 1) % count); return; }
      if (event.key === "ArrowUp" && count) { event.preventDefault(); setPromptIndex((index) => (index - 1 + count) % count); return; }
      if ((event.key === "Enter" || event.key === "Tab") && count) { event.preventDefault(); applyPrompt(promptMatches[Math.min(promptIndex, count - 1)]); return; }
      if (event.key === "Escape") { event.preventDefault(); setPromptMenuClosed(input); return; }
    }
    // Ctrl+Enter while a turn runs: interrupt it and handle this now (DA7.5).
    if (event.key === "Enter" && (event.ctrlKey || event.metaKey) && sending && !event.nativeEvent.isComposing) {
      event.preventDefault();
      void interject(input, true);
      return;
    }
    if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
      event.preventDefault();
      void send(input);
      return;
    }
    // Shift+Tab moves to the next permission mode (DA6).
    if (event.key === "Tab" && event.shiftKey && !event.ctrlKey && !event.altKey && !event.metaKey && !event.nativeEvent.isComposing) {
      event.preventDefault();
      cyclePermissionMode();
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
  const greeting = t(`greeting.${greetingPart()}`);
  const lastAssistantKey = [...items].reverse().find((item) => item.role === "assistant")?.key;
  const lastUserKey = [...items].reverse().find((item) => item.role === "user")?.key;
  // Waiting file changes are shown in the file manager too (plan CA5).
  const owner = useId();
  const proposals = items.map((item) => proposalFromCard(item.tool, conversationId)).filter((item): item is FileProposal => item !== null);
  const proposalKey = proposals.map((item) => item.token).join(",");
  useEffect(() => { publishFileProposals(owner, proposals); }, [owner, proposalKey, conversationId]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => () => publishFileProposals(owner, []), [owner]);
  // In the client a finished conversation is kept for when the panel cannot be reached (plan CA8).
  const offlineUser = String((session.data?.user as { username?: string } | undefined)?.username || "");
  useEffect(() => {
    if (!isDesktop() || sending || !conversationId || !offlineUser) return;
    const title = String(((conversations.data?.conversations || []) as Array<Record<string, unknown>>).find((row) => String(row.id) === conversationId)?.title || "");
    rememberConversation(offlineUser, conversationId, title, itemsRef.current);
  }, [sending, conversationId, offlineUser, items.length]); // eslint-disable-line react-hooks/exhaustive-deps
  const waitingCards = items.filter((item) => item.tool?.status === "confirmation_required" && !item.tool.resolution && cardToken(item.tool)).map((item) => item.tool as ToolCall);
  const renderCard = (item: ChatItem) => item.tool?.status === CLIENT_PENDING ? <ClientToolCard tool={item.tool} tx={tx} busy={actionBusy || sending} onRun={(call) => void answerClientCalls([call], conversationId)} onSkip={(call, reason) => void answerClientCalls([call], conversationId, reason)} /> : item.tool?.toolName === "todo_update" ? <TaskChecklist tool={item.tool} tx={tx} live={sending && item.key === lastChecklistKey} /> : item.tool?.toolName === "plan_present" && record(item.tool.result).status === "presented" ? <PlanCard tool={item.tool} latest={item.key === openPlanKey} busy={actionBusy || sending} onRun={runPlan} onRefine={refinePlan} /> : item.tool?.toolName === "task_budget" ? <TaskBudgetCard tool={item.tool} conversationId={conversationId} latest={item.key === lastBudgetKey} busy={actionBusy || sending} onAsk={(text) => void send(text)} onOpen={() => setCostOpen(true)} /> : item.tool ? <ToolCard tool={item.tool} onRetrySkipped={(tool) => void retrySkipped(tool)} hostName={hostName} tx={tx} now={now} onConfirm={(tool) => void confirmTools([tool])} canConfirm={isAdmin || !isPanelApproval(item.tool)} onAllowAlways={(tool) => void allowAlways(tool)} onReject={(tool) => void rejectTool(tool)} onUndo={(tool, targets) => void undoChanges(tool, targets)} onAsk={(text) => void send(text)} busy={actionBusy || sending} /> : null;
  const empty = !items.length;
  // A task updates its checklist many times; each turn shows only the latest.
  const supersededChecklists = new Set<string>();
  const lastChecklistKey = [...items].reverse().find((item) => item.tool?.toolName === "todo_update")?.key;
  const lastBudgetKey = [...items].reverse().find((item) => item.role === "user" || item.tool?.toolName === "task_budget")?.key;
  // The newest plan, while nothing has been asked since: its buttons stay live.
  const lastPlanIndex = items.map((item) => item.tool?.toolName).lastIndexOf("plan_present");
  const openPlanKey = lastPlanIndex >= 0 && !items.slice(lastPlanIndex + 1).some((item) => item.role === "user") ? items[lastPlanIndex].key : undefined;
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
  const short = height > 0 && height < 640;
  const toolIcon = "grid h-8 w-8 shrink-0 place-items-center rounded-lg hover:bg-foreground/[0.05]";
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
                      <SessionDot state={active && sessionStates.get(id) !== "running" ? undefined : sessionStates.get(id)} className="ml-auto" />
                    </span>
                    {row.match ? <span className="mt-0.5 block truncate text-micro text-muted-foreground">{String(row.match)}</span> : null}
                  </PlainButton>
                  <PlainButton type="button" className="rounded p-1 text-muted-foreground opacity-0 transition hover:bg-background hover:text-foreground group-hover:opacity-100" aria-label={tx("重命名", "Rename")} onClick={() => setRenaming({ id, title: String(row.title || "") })}><Pencil className="h-3 w-3" /></PlainButton>
                  <PlainButton type="button" className="rounded p-1 text-destructive opacity-0 transition hover:bg-background group-hover:opacity-100" aria-label={tx("删除", "Delete")} onClick={() => void removeConversation(id)}><Trash2 className="h-3 w-3" /></PlainButton>
                </div>
              );
            })}
          </div>
        ))}
      </div>
      {short ? (
        // A short window (a detached one, a small screen) keeps the chat list
        // readable: the tools below it become one row of icons.
        <div className="space-y-1 border-t border-border/70 p-1.5" data-testid="ai-sidebar-tools-compact">
          {isAdmin && <div className="px-0.5"><AIUsageSidebar refreshKey={compressionVersion} compact /></div>}
          <div className="flex items-center gap-0.5">
          {isAdmin && <PlainButton type="button" onClick={() => setConfigOpen(true)} title={t("aiSidebarTools.modelSettingsWith", { model: activeModel })} aria-label={t("aiSidebarTools.modelSettings")} className={toolIcon}><SlidersHorizontal className="h-4 w-4 text-primary" /></PlainButton>}
          {isAdmin && <PlainButton type="button" onClick={() => { setOpsTab(undefined); setTraceQuery(undefined); setOpsOpen(true); }} title={t("aiSidebarTools.operations")} aria-label={t("aiSidebarTools.operations")} className={toolIcon}><Bot className="h-4 w-4 text-primary" /></PlainButton>}
          <AIChangesButton hostName={hostName} iconOnly className={toolIcon} />
          <PlainButton type="button" onClick={() => setMemoryOpen(true)} title={t("aiSidebarTools.memoryWith", { n: memoryRows.length })} aria-label={t("aiSidebarTools.memory")} className={toolIcon}><Brain className="h-4 w-4 text-primary" /></PlainButton>
          <PlainButton type="button" onClick={() => setPermissionsOpen(true)} title={t("aiPermissions.open")} aria-label={t("aiPermissions.open")} className={toolIcon}><ShieldCheck className="h-4 w-4 text-primary" /></PlainButton>
          </div>
        </div>
      ) : (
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
        <AIChangesButton hostName={hostName} />
        <PlainButton type="button" onClick={() => setMemoryOpen(true)} className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-body-sm text-foreground/80 hover:bg-foreground/[0.05]">
          <Brain className="h-4 w-4 text-primary" />
          <span className="flex-1">{tx("长期记忆", "Memory")}</span>
          <span className="text-xs text-muted-foreground">{memoryRows.length}</span>
        </PlainButton>
        <PlainButton type="button" onClick={() => setPermissionsOpen(true)} className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-body-sm text-foreground/80 hover:bg-foreground/[0.05]" data-testid="open-permissions">
          <ShieldCheck className="h-4 w-4 text-primary" />
          <span className="flex-1">{t("aiPermissions.open")}</span>
        </PlainButton>
      </div>
      )}
    </aside>
  );
  return { atMenu, rewindTo, rateAnswer, markTool, confirmTools, exportConversation, undoChanges, rejectTool, analyseClipboard, onKeyDown, suggestions, memoryRows, noProvider, greeting, lastAssistantKey, lastUserKey, waitingCards, renderCard, empty, supersededChecklists, lastChecklistKey, sidebar, sessionStates };
}
