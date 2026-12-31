// The AI assistant, as a page or docked beside the workbench. Its state and
// actions are a chain of hooks under pages/ai/use-*.ts; the page lays them out.
import { EmptyState } from "@/components/ui/states";
import { useEffect } from "react";
import { ArrowDown, Brain, FileDown, FileText, MoreHorizontal, PanelLeftOpen, PanelRightOpen, Plus, SlidersHorizontal, Trash2, X } from "lucide-react";
import { DropdownMenu, type DropdownItem } from "@/components/ui/dropdown-menu";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { AIModelConfigDialog } from "@/components/ai-model-config";
import { AIOpsCenter } from "@/components/ai-ops-center";
import { AIWorkflowBar } from "@/components/ai-workflow-bar";
import { cn } from "@/lib/utils";
import { isDesktop } from "@/lib/desktop";
import { PromptFillDialog, PromptLibraryDialog } from "@/components/ai-prompts";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { nextKey, tokenLabel } from "@/pages/ai/transcript";
import { ConversationUsageChip } from "@/components/ai-conversation-usage";
import { ContextMeter } from "@/components/ai-context-meter";
import { CompressionControl } from "@/pages/ai/messages";
import { type AIAssistantPageProps } from "@/pages/ai/page-props";
import { useAIState } from "@/pages/ai/use-ai-state";
import { useAIConversation } from "@/pages/ai/use-ai-conversation";
import { useAIActions } from "@/pages/ai/use-ai-actions";
import { useAIParts } from "@/pages/ai/use-ai-parts";
import { SidePanel, useSidePanel } from "@/pages/ai/side-panel";
import { ConversationTabs, useConversationTabs } from "@/pages/ai/conversation-tabs";
import "@/i18n/pages/ai-side-panel";
import "@/i18n/pages/ai-phone";
import { PermissionsDialog } from "@/pages/ai/permissions-dialog";
import { CostDialog } from "@/pages/ai/cost-dialog";
import { ExtensionsDialog } from "@/pages/ai/extensions-dialog";
import { useWorkspaceChoice } from "@/lib/ai-workspace-choice";

export type { AIAssistantPageProps } from "@/pages/ai/page-props";

/** The state and actions of the AI assistant. */
export type AIAssistantController = ReturnType<typeof useAIState> & ReturnType<typeof useAIConversation> & ReturnType<typeof useAIActions> & ReturnType<typeof useAIParts>;

export function AIAssistantPage(props: AIAssistantPageProps) {
  const part0 = useAIState(props);
  const part1 = useAIConversation({ ...part0 });
  const part2 = useAIActions({ ...part0, ...part1 });
  const part3 = useAIParts({ ...part0, ...part1, ...part2 });
  const fm: AIAssistantController = { ...part0, ...part1, ...part2, ...part3 };
  const { activeProviderId, addMemory, applyPrompt, atBottom, caseState, composer, compressionVersion, configOpen, configProviders, configSaved, confirmDialog, contextUsage, conversationId, conversationTokens, conversations, docked, editableIds, empty, emptyState, exportConversation, filling, hostName, input, isAdmin, items, now, send, t, width, libraryOpen, memoryDraft, memoryOpen, memoryRows, newConversation, onClose, onScroll, opsOpen, opsTab, overlay, placePrompt, providerOptions, removeMemory, rootRef, roster, scopeHost, scrollRef, scrollToBottom, sending, setCaseState, setConfigOpen, setFilling, setItems, setLibraryOpen, setMemoryDraft, setMemoryOpen, setOpsOpen, setSidebarOpen, sidebar, sidebarShown, toggleSidebar, traceQuery, transcript, tx } = fm;
  const side = useSidePanel({ conversationId, items, sending, width, docked });
  const permissionWorkspace = useWorkspaceChoice(conversationId);
  // "@" reads from the conversation's workspaces, or the one picked for it (DA9).
  const { setReferenceWorkspaces } = fm;
  const referenceKey = side.panel.workspaces.map((ws) => ws.id).join(",") + "|" + (permissionWorkspace?.id || "");
  useEffect(() => {
    const list = side.panel.workspaces.length ? side.panel.workspaces : permissionWorkspace ? [{ id: permissionWorkspace.id, hostId: "", root: permissionWorkspace.root, git: false, writable: false }] : [];
    setReferenceWorkspaces(list);
    // Only when the workspaces change.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [referenceKey]);
  // The client keeps a tab per conversation opened, so several can run and
  // be followed side by side (DA5).
  const { openConversation, sessionStates } = fm;
  const conversationRows = (conversations.data?.conversations || []) as Array<Record<string, unknown>>;
  const titles = new Map(conversationRows.map((row) => [String(row.id), String(row.title || "")]));
  const tabbed = isDesktop() && !docked;
  const tabs = useConversationTabs(tabbed ? conversationId : "", sessionStates);
  const listed = conversations.data ? new Set(conversationRows.map((row) => String(row.id))) : null;
  useEffect(() => {
    if (listed && tabbed) tabs.prune(listed);
    // Only when the list itself changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [conversations.data]);
  function closeConversationTab(id: string) {
    const show = tabs.close(id);
    if (show === undefined) return;
    if (show) void openConversation({ id: show });
    else newConversation();
  }
  // A phone or a narrow window: the header keeps the buttons that are
  // used all the time and moves the rest into a menu, so every button keeps
  // its full tap area instead of being squeezed under its neighbours.
  const compact = width > 0 && width < 640;
  const canWriteUp = isAdmin && Boolean(conversationId) && !empty;
  const writeUp = () => { if (conversationId) setCaseState({ conversationId, status: "ask" }); };
  const meters = conversationId ? <>
    <CompressionControl conversationId={conversationId} version={compressionVersion} busy={sending} tx={tx} onCompressed={(stats) => setItems((current) => [...current, { key: nextKey(), role: "note", content: tx("已压缩上下文：前 {n} 条消息改用摘要发送，≈{before} → ≈{after} tokens", "Context compressed: the first {n} messages are now sent as a summary, ≈{before} → ≈{after} tokens", { n: stats.coveredMessages, before: tokenLabel(stats.lastBeforeTokens), after: tokenLabel(stats.lastAfterTokens) }) }])} />
    {contextUsage && <ContextMeter usage={contextUsage} />}
    {conversationTokens > 0 && <ConversationUsageChip conversationId={conversationId} tokens={conversationTokens} />}
  </> : null;
  const moreItems: DropdownItem[] = [
    ...(canWriteUp ? [{ label: t("aiPhone.writeUp"), icon: <FileText />, disabled: sending || caseState?.status === "running", onSelect: writeUp }] : []),
    ...(!empty ? [{ label: t("aiPhone.exportMarkdown"), icon: <FileDown />, disabled: sending, onSelect: exportConversation }] : []),
    ...(isAdmin ? [{ label: t("aiPhone.modelSettings"), icon: <SlidersHorizontal />, onSelect: () => setConfigOpen(true) }] : []),
  ];
  return (
    <div ref={rootRef} data-slot="ai-root" className={cn("relative flex min-h-0 overflow-hidden bg-background", docked ? "h-full" : isDesktop() ? "h-full min-h-[360px] rounded-xl border border-border/70 bg-card" : "h-[calc(100vh-6.5rem)] min-h-[520px] max-md:h-[calc(100dvh-8.75rem-env(safe-area-inset-bottom))] max-md:min-h-[380px] rounded-2xl border border-border/70 bg-card shadow-elev1")}>
      {confirmDialog}
      <PromptLibraryDialog open={libraryOpen} onOpenChange={setLibraryOpen} isAdmin={isAdmin} initialBody={input} onUse={applyPrompt} />
      <PromptFillDialog prompt={filling} onClose={() => setFilling(null)} onDone={(text) => { setFilling(null); placePrompt(text); }} />
      {sidebarShown && sidebar}
      {overlay && sidebarShown && <PlainButton type="button" aria-label={tx("关闭会话列表", "Close chats")} className="absolute inset-0 z-10 bg-foreground/10" onClick={() => setSidebarOpen(false)} />}
      <section className="relative flex min-h-0 min-w-0 flex-1 flex-col">
        <header className="flex h-12 shrink-0 items-center gap-1 px-2 [&>button]:shrink-0">
          {!sidebarShown && <Button size="icon" variant="ghost" className="h-8 w-8" onClick={toggleSidebar} aria-label={tx("显示会话列表", "Show chats")} title={tx("会话列表", "Chats")}><PanelLeftOpen className="h-4 w-4" /></Button>}
          {!sidebarShown && <Button size="icon" variant="ghost" className="h-8 w-8" onClick={newConversation} aria-label={tx("新对话", "New chat")} title={tx("新对话", "New chat")}><Plus className="h-4 w-4" /></Button>}
          <p className="min-w-0 flex-1 truncate px-1 text-sm font-medium text-foreground/80">
            {conversationId ? String(((conversations.data?.conversations || []) as Array<Record<string, unknown>>).find((row) => String(row.id) === conversationId)?.title || "") : ""}
          </p>
          {!compact && canWriteUp && <Button size="icon" variant="ghost" className="h-8 w-8" onClick={writeUp} disabled={sending || caseState?.status === "running"} aria-label={tx("整理成处理记录", "Write up as a process record")} title={tx("整理成处理记录（报告 / 知识库）", "Write up as a process record (reports / knowledge)")}><FileText className="h-4 w-4" /></Button>}
          {!compact && !empty && <Button size="icon" variant="ghost" className="h-8 w-8" onClick={exportConversation} disabled={sending} aria-label={tx("导出对话", "Export chat")} title={tx("导出为 Markdown", "Export as Markdown")}><FileDown className="h-4 w-4" /></Button>}
          {!compact && meters}
          {!compact && isAdmin && !sidebarShown && <Button size="icon" variant="ghost" className="h-8 w-8" onClick={() => setConfigOpen(true)} aria-label={tx("模型配置", "Model settings")} title={tx("模型配置", "Model settings")}><SlidersHorizontal className="h-4 w-4" /></Button>}
          {side.available && !side.open && <Button size="icon" variant="ghost" className="h-9 w-9" onClick={() => side.setOpen(true)} aria-label={t("aiSidePanel.open")} title={t("aiSidePanel.open")} data-testid="side-panel-toggle"><PanelRightOpen className="h-4 w-4" /></Button>}
          {compact && moreItems.length > 0 && <DropdownMenu label={t("aiPhone.more")} className="w-56" trigger={<span className="grid h-8 w-8 place-items-center rounded-md text-muted-foreground hover:bg-muted"><MoreHorizontal className="h-4 w-4" /></span>} items={moreItems} />}
          {docked && onClose && <Button size="icon" variant="ghost" className="h-8 w-8" onClick={onClose} aria-label={tx("关闭", "Close")}><X className="h-4 w-4" /></Button>}
        </header>
        {/* A phone has no room for the meters beside the title: they get a
            line of their own that scrolls sideways rather than wrapping. */}
        {compact && meters && <div className="no-scrollbar -mt-1 flex shrink-0 items-center gap-1.5 overflow-x-auto px-2 pb-1" data-testid="ai-header-meters">{meters}</div>}
        {tabbed && tabs.tabs.length > 1 && <ConversationTabs tabs={tabs.tabs} active={conversationId} titles={titles} states={sessionStates} onOpen={(id) => { if (id !== conversationId) void openConversation({ id }); }} onClose={closeConversationTab} onNew={newConversation} />}
        {conversationId && <AIWorkflowBar key={conversationId} conversationId={conversationId} items={items} />}
        {/* The jump-to-bottom button lives in the transcript area, so it always
            sits just above the composer whatever the composer's height. */}
        <div className="relative min-h-0 flex-1">
          <div ref={scrollRef} onScroll={onScroll} className="h-full overflow-y-auto">
            {empty ? emptyState : transcript}
          </div>
          {!atBottom && !empty && (
            <PlainButton type="button" onClick={scrollToBottom} aria-label={tx("回到底部", "Scroll to bottom")} title={tx("回到底部", "Scroll to bottom")} className="absolute bottom-3 left-1/2 z-10 grid h-8 w-8 -translate-x-1/2 place-items-center rounded-full border border-border/80 bg-card text-muted-foreground shadow-elev2 transition-colors hover:bg-muted hover:text-foreground"><ArrowDown className="h-4 w-4" /></PlainButton>
          )}
        </div>
        {(!empty || docked) && composer}
      </section>
      <SidePanel state={side} contextUsage={contextUsage} now={now} busy={sending} onAsk={(text) => void send(text)} />

      {isAdmin && <AIOpsCenter open={opsOpen} onOpenChange={setOpsOpen} providers={providerOptions} initialTab={opsTab} traceQuery={traceQuery} />}
      {isAdmin && <AIModelConfigDialog open={configOpen} onOpenChange={setConfigOpen} providers={configProviders} editableIds={editableIds} activeProviderId={activeProviderId} onSaved={configSaved} onRosterChanged={() => roster.reload()} />}
      <PermissionsDialog open={fm.permissionsOpen} onOpenChange={fm.setPermissionsOpen} workspaceId={permissionWorkspace?.id} />
      {conversationId && <CostDialog open={fm.costOpen} onOpenChange={fm.setCostOpen} conversationId={conversationId} />}
      <ExtensionsDialog open={fm.extensionsTab !== null} onOpenChange={(open) => { if (!open) fm.setExtensionsTab(null); }} tab={fm.extensionsTab || "skills"} onTab={fm.setExtensionsTab} conversationId={conversationId} workspaceId={conversationId ? undefined : permissionWorkspace?.id} onUseCommand={(name) => { fm.setExtensionsTab(null); placePrompt(`/${name} `); }} />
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
            {memoryRows.length === 0 ? <EmptyState title={tx("还没有记忆", "No memories yet")} className="py-6" /> : memoryRows.map((row) => (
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
