import { isPanelApproval } from "@/pages/ai/tool-card-view";
// The composer and the conversation list, built from the state above.
import type { FormEvent } from "react";
import { ReferenceChips } from "@/pages/ai/at-references";
import { ArrowUp, Brain, Check, Copy, ImagePlus, Pencil, Plus, SlidersHorizontal, ShieldCheck, Sparkles, Square, X, BookMarked, ClipboardPaste } from "lucide-react";
import { DropdownMenu } from "@/components/ui/dropdown-menu";
import { useI18n } from "@/i18n";
import "@/i18n/pages/inspection-fixes";
import { Button } from "@/components/ui/button";
import { ReasoningEffortPicker } from "@/components/reasoning-effort-picker";
import { cn } from "@/lib/utils";
import { PromptMenu } from "@/components/ai-prompts";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Textarea } from "@/components/ui/textarea";
import "@/i18n/pages/ai-review";
import { RewindMenu } from "@/pages/ai/rewind-menu";
import { INTERJECTION_TOOL, interjectionText } from "@/lib/ai-interject";
import "@/i18n/pages/ai-interject";
import { InterjectionBubble, InterjectionQueue } from "@/pages/ai/interjections";
import { writePrefs } from "@/pages/ai/shared";
import { type ChatItem, ratingKey } from "@/pages/ai/transcript";
import { AssistantMessage, CaseCard } from "@/pages/ai/messages";
import { isQuietRead, ToolGroup } from "@/pages/ai/tool-cards";
import { ModelPicker, ModeSwitch, ScopePicker, showsReasoningEffort } from "@/pages/ai/pickers";
import { ContextSizePicker } from "@/pages/ai/context-size-picker";
import { PermissionModePicker } from "@/pages/ai/permission-mode";
import { desktopPost, nativeImagePicker } from "@/lib/desktop";
import { PageContextChips } from "@/components/ai-page-context";
import { WorkspacePicker } from "@/components/ai-workspace/workspace-picker";
import type { useAIState } from "@/pages/ai/use-ai-state";
import type { useAIConversation } from "@/pages/ai/use-ai-conversation";
import type { useAIActions } from "@/pages/ai/use-ai-actions";

/** A thin rule between the composer's groups of controls. */
function ToolbarDivider() {
  return <span aria-hidden="true" className="mx-1 h-4 w-px shrink-0 bg-border/80 max-md:hidden" />;
}

export function useAIParts(ctx: ReturnType<typeof useAIState> & ReturnType<typeof useAIConversation> & ReturnType<typeof useAIActions>) {
  const { t } = useI18n();
  const { atMenu, references, setReferences, pageChipState, activeMode, activeModel, activeProviderId, activeReasoningEffort, addImages, analyseClipboard, applyPrompt, autoModeOff, caseState, changeScope, closeCase, confirmTools, contextWindow, pickContextWindow, conversationId, copyText, currentReasoningCapability, docked, editingQuestion, empty, fileRef, greeting, hostList, hostName, images, input, inputRef, isAdmin, items, lastAssistantKey, lastUserKey, memoryOn, modelOptions, modelTraits, models, noProvider, now, onKeyDown, overlay, pickMode, pickModel, promptIndex, promptMatches, promptMenuOpen, provider, providerOptions, rateAnswer, ratings, reasoningCapability, reasoningEfforts, reasoningKey, regenerate, renderCard, resendEdited, roster, runCase, scopeChanging, scopeHost, send, sending, setConfigOpen, setEditingQuestion, setExtensionsTab, setImages, setInput, setLibraryOpen, setOpsOpen, setOpsTab, setPromptIndex, setReasoningEfforts, setTraceQuery, stopTurn, suggestions, supersededChecklists, toggleMemory, tx, waitingCards, rewindTo, actionBusy, interject, withdrawInterjection, queued, permissionMode, pickPermissionMode, reviewEdits, toggleReviewEdits, setPermissionsOpen } = ctx;
  const composer = (
    <form className={cn("mx-auto w-full max-w-3xl", docked ? "px-2 pb-2" : "px-4 pb-4 max-md:px-2 max-md:pb-2")} onSubmit={(event: FormEvent) => { event.preventDefault(); void send(input); }}>
      <div className="relative rounded-2xl border border-border/80 bg-card shadow-elev2 transition-[border-color,box-shadow] focus-within:border-primary/50 focus-within:shadow-[0_0_0_3px_hsl(var(--primary)/0.12)]">
        {promptMenuOpen && <PromptMenu below={empty} prompts={promptMatches} active={Math.min(promptIndex, Math.max(0, promptMatches.length - 1))} onPick={applyPrompt} onManage={() => { setInput(""); setLibraryOpen(true); }} />}
        {!promptMenuOpen && atMenu.menu}
        <PageContextChips chips={pageChipState.chips} onRemove={pageChipState.remove} />
        <ReferenceChips references={references} onRemove={(label) => setReferences((current) => current.filter((item) => item.label !== label))} />
        <InterjectionQueue queued={queued} onWithdraw={(key) => void withdrawInterjection(key)} />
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
          placeholder={sending ? t("aiInterject.placeholder") : scopeHost ? tx("描述问题，例如：nginx 访问很慢，帮我查一下", "Describe the problem, e.g. nginx is slow, please check") : tx("问我任何问题，或者让我做点什么…", "Ask me anything, or ask me to make something…")}
          className={cn("field-bare block max-h-[220px] w-full resize-none rounded-none bg-transparent px-4 pb-1 pt-3.5 text-title leading-6 placeholder:text-muted-foreground/70 focus-visible:ring-0 max-md:max-h-[140px] max-md:min-h-[44px] max-md:pt-2.5", empty && !docked ? "min-h-[88px]" : "min-h-[52px]")}
        />
        {/* One row: the tools used now and then sit behind 「+」, each with a
            full label; the model, mode, reasoning and host scope stay in view;
            send is always on the right. A switch that is off its usual state
            shows as a chip so it is never hidden. */}
        <div className="flex items-center gap-1 px-2 pb-2 pt-1">
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1 max-md:gap-y-1.5">
          <Input className="hidden" ref={fileRef} type="file" accept=".png,.jpg,.jpeg,.webp,.gif" multiple onChange={(event) => { void addImages(event.target.files); event.target.value = ""; }} />
          <DropdownMenu
            label={t("ai.composer.tools")}
            side={empty ? "bottom" : "top"}
            align="start"
            className="w-64"
            trigger={<Plus className="h-4 w-4 text-muted-foreground" />}
            items={[
              { label: tx("添加图片", "Add images"), icon: <ImagePlus />, disabled: images.length >= 4, onSelect: () => (nativeImagePicker() ? desktopPost({ t: "aiPickImages", count: 4 - images.length }) : fileRef.current?.click()) },
              ...(typeof navigator !== "undefined" && typeof navigator.clipboard?.readText === "function" ? [{ label: tx("剪贴板", "Clipboard"), icon: <ClipboardPaste />, disabled: sending || noProvider, onSelect: () => void analyseClipboard() }] : []),
              { label: tx("提示词", "Prompts"), icon: <BookMarked />, hint: "/", onSelect: () => setLibraryOpen(true) },
              { separator: true },
              { label: tx("记忆", "Memory"), icon: <Brain />, hint: memoryOn ? t("ai.composer.on") : t("ai.composer.off"), onSelect: toggleMemory },
              { label: t("aiPermissions.open"), icon: <ShieldCheck />, onSelect: () => setPermissionsOpen(true) },
              { label: t("inspectionFixes.extensionsSkills"), icon: <BookMarked />, hint: "/skills", onSelect: () => setExtensionsTab("skills") },
            ]}
          />
          <PermissionModePicker value={permissionMode} onChange={pickPermissionMode} autoOff={autoModeOff} compact={overlay} review={reviewEdits} onReview={toggleReviewEdits} />
          <ToolbarDivider />
          <ModelPicker providers={providerOptions} providerId={activeProviderId} model={activeModel} models={modelOptions} roster={roster.data?.models || []} traits={models.data?.traits as Record<string, unknown> | undefined} loading={models.loading} onPick={pickModel} onRefresh={() => models.reload()} onConfigure={isAdmin ? () => setConfigOpen(true) : undefined} tx={tx} disabled={!provider} />
          <ModeSwitch mode={activeMode} traits={modelTraits} onChange={pickMode} tx={tx} compact={overlay} />
          {showsReasoningEffort(activeMode, activeReasoningEffort) && <ReasoningEffortPicker key={reasoningKey} providerId={activeProviderId} model={activeModel} value={activeReasoningEffort} capability={currentReasoningCapability} admin={isAdmin} disabled={sending || scopeChanging || !provider} tx={tx} onTested={() => reasoningCapability.reload()} onChange={(value) => { const next = { ...reasoningEfforts, [reasoningKey]: value }; setReasoningEfforts(next); writePrefs({ reasoningEfforts: next }); }} />}
          <ContextSizePicker value={contextWindow} onChange={pickContextWindow} disabled={sending} compact={overlay} />
          <ToolbarDivider />
          <ScopePicker hosts={hostList} value={scopeHost} onChange={changeScope} disabled={sending || scopeChanging} compact={overlay} tx={tx} />
          <WorkspacePicker conversationId={conversationId} disabled={sending} />
          {!memoryOn && <PlainButton type="button" onClick={toggleMemory} title={t("ai.composer.memoryOffHint")} className="inline-flex h-7 items-center gap-1 rounded-full bg-muted px-2 text-micro text-muted-foreground hover:text-foreground"><Brain className="h-3 w-3" />{t("ai.composer.memoryOff")}</PlainButton>}
          </div>
          <div className="shrink-0 self-end">
            {sending ? (
              <span className="flex items-center gap-1">
              {input.trim() && <Button type="button" size="icon" className="h-8 w-8 rounded-lg" data-testid="interject-send" onClick={() => void interject(input, false)} aria-label={t("aiInterject.send")} title={t("aiInterject.send")}><ArrowUp className="h-4 w-4" /></Button>}
              <Button type="button" size="icon" variant="outline" className="h-8 w-8 rounded-lg" onClick={stopTurn} aria-label={tx("停止", "Stop")} title={tx("停止，包括正在执行的命令", "Stop, including any running command")}><Square className="h-3.5 w-3.5 fill-current" /></Button>
              </span>
            ) : (
              <Button type="submit" size="icon" className="h-8 w-8 rounded-lg" disabled={(!input.trim() && !images.length) || noProvider || scopeChanging} aria-label={tx("发送", "Send")} title={tx("发送（Enter），换行（Shift+Enter）", "Send (Enter); new line (Shift+Enter)")}><ArrowUp className="h-4 w-4" /></Button>
            )}
          </div>
        </div>
      </div>
      {!docked && <p className="mt-3 text-center text-micro text-muted-foreground/75 max-md:hidden">{reviewEdits && permissionMode !== "plan" ? t("aiReview.footer") : t(`aiPermissions.footer.${permissionMode}`)}</p>}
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
        if (item.tool?.toolName === INTERJECTION_TOOL) return <InterjectionBubble key={item.key} text={interjectionText(item.tool.result)} />;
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
              {conversationId && !sending && (item.messageId || item.requestId) && <RewindMenu disabled={actionBusy} onPick={(choice) => void rewindTo(item, choice)} />}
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
      {waitingCards.length > 1 && !waitingCards.some(isPanelApproval) && !sending && (
        <div className="flex items-center gap-2 pl-10 text-xs text-muted-foreground">
          <span>{tx("{count} 个操作待确认", "{count} actions need approval", { count: waitingCards.length })}</span>
          <Button size="sm" className="h-7 px-2 text-xs" onClick={() => void confirmTools(waitingCards)}><Check className="h-3.5 w-3.5" />{tx("全部确认", "Approve all")}</Button>
        </div>
      )}
      {caseState && caseState.conversationId === conversationId && !sending && <CaseCard state={caseState} tx={tx} onRun={(target) => void runCase(target)} onDismiss={closeCase} onOpen={() => { setOpsTab("reports"); setOpsOpen(true); }} />}
    </div>
  );
  const emptyState = (
    <div className={cn("mx-auto flex w-full max-w-3xl flex-col items-center text-center", docked ? "gap-4 px-3 py-8" : "gap-6 px-4 pb-6 pt-[12vh] max-md:gap-4 max-md:px-0 max-md:pt-6")}>
      <div className="flex items-center gap-3">
        <span className="grid h-10 w-10 place-items-center rounded-2xl bg-primary/10 text-primary"><Sparkles className="h-5 w-5" /></span>
        <p className={cn("font-semibold tracking-tight", docked ? "text-lg" : "text-3xl max-md:text-xl")}>{scopeHost ? tx("一起看看 {name}", "Let's look at {name}", { name: hostName(scopeHost) }) : tx("{greeting}，有什么可以帮你？", "{greeting}, how can I help?", { greeting })}</p>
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
        <div className={cn("grid w-full auto-rows-min content-start gap-2", docked ? "" : "sm:grid-cols-2 max-md:px-2")}>
          {suggestions.map((value) => <PlainButton key={value} type="button" onClick={() => void send(value)} className="rounded-xl border border-border/70 bg-card/60 px-3.5 py-2.5 text-left text-body-sm text-foreground/80 transition hover:border-primary/40 hover:bg-primary/5 hover:text-foreground">{value}</PlainButton>)}
        </div>
      )}
    </div>
  );
  return { composer, transcript, emptyState };
}
