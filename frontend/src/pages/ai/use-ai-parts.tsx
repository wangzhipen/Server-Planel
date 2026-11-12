// The composer and the conversation list, built from the state above.
import type { FormEvent } from "react";
import { ArrowUp, Brain, FastForward, Check, Copy, ImagePlus, Pencil, SlidersHorizontal, ShieldCheck, Sparkles, Square, X, BookMarked, ClipboardPaste } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ReasoningEffortPicker } from "@/components/reasoning-effort-picker";
import { cn } from "@/lib/utils";
import { PromptMenu } from "@/components/ai-prompts";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Textarea } from "@/components/ui/textarea";
import { writePrefs } from "@/pages/ai/shared";
import { type ChatItem, ratingKey } from "@/pages/ai/transcript";
import { AssistantMessage, CaseCard } from "@/pages/ai/messages";
import { isQuietRead, ToolGroup } from "@/pages/ai/tool-cards";
import { ModelPicker, ModeSwitch, ScopePicker } from "@/pages/ai/pickers";
import type { useAIState } from "@/pages/ai/use-ai-state";
import type { useAIConversation } from "@/pages/ai/use-ai-conversation";
import type { useAIActions } from "@/pages/ai/use-ai-actions";

export function useAIParts(ctx: ReturnType<typeof useAIState> & ReturnType<typeof useAIConversation> & ReturnType<typeof useAIActions>) {
  const { activeMode, activeModel, activeProviderId, activeReasoningEffort, addImages, analyseClipboard, applyPrompt, autonomy, caseState, changeScope, closeCase, confirmTools, conversationId, copyText, currentReasoningCapability, docked, editingQuestion, empty, fileRef, greeting, hostList, hostName, images, input, inputRef, isAdmin, items, lastAssistantKey, lastUserKey, memoryOn, modelOptions, modelTraits, models, noProvider, now, onKeyDown, overlay, pickMode, pickModel, promptIndex, promptMatches, promptMenuOpen, provider, providerOptions, rateAnswer, ratings, reasoningCapability, reasoningEfforts, reasoningKey, regenerate, renderCard, resendEdited, roster, runCase, scopeChanging, scopeHost, send, sending, setConfigOpen, setEditingQuestion, setImages, setInput, setLibraryOpen, setOpsOpen, setOpsTab, setPromptIndex, setReasoningEfforts, setTraceQuery, stopTurn, suggestions, supersededChecklists, toggleAutonomy, toggleMemory, tx, waitingCards } = ctx;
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
  return { composer, transcript, emptyState };
}
