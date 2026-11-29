// The assistant's knowledge base.
import { EmptyState, LoadingState } from "@/components/ui/states";
import { useRef, useState, type ChangeEvent } from "react";
import { FileUp, Loader2, Plus, Save, Search, Trash2 } from "lucide-react";
import "@/i18n/pages/knowledge-import";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { LoadFailed } from "@/components/load-failed";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Textarea } from "@/components/ui/textarea";
import { field, type Knowledge } from "@/components/ai-ops/shared";

export function KnowledgeTab() {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [query, setQuery] = useState("");
  const [search, setSearch] = useState("");
  const knowledge = useV8Query(`ai-knowledge:${search}`, () => v8Api.call<{ items: Knowledge[] }>("GET", `/api/v8/ai/knowledge${search ? `?q=${encodeURIComponent(search)}` : ""}`), [search], { retry: 0 });
  const [draft, setDraft] = useState({ problem: "", analysis: "", solution: "" });
  const [adding, setAdding] = useState(false);
  const [importingOpen, setImportingOpen] = useState(false);
  const [importDraft, setImportDraft] = useState({ title: "", content: "" });
  const [importing, setImporting] = useState(false);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  async function handleFileSelect(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    if (file.size > 512 * 1024) {
      toast(t("knowledgeImport.failed"), t("knowledgeImport.fileTooLarge"));
      return;
    }
    const text = await file.text();
    const baseTitle = file.name.replace(/\.(md|markdown|txt)$/i, "");
    setImportDraft((prev) => ({ title: prev.title.trim() || baseTitle, content: text }));
  }
  async function submitImport() {
    setImporting(true);
    try {
      const res = await v8Api.call<{ imported: number; skipped: number }>("POST", "/api/v8/ai/knowledge/import", importDraft);
      const msg = res.skipped > 0
        ? t("knowledgeImport.successSkipped", { imported: res.imported, skipped: res.skipped })
        : t("knowledgeImport.success", { imported: res.imported });
      toast(msg);
      setImportDraft({ title: "", content: "" });
      setImportingOpen(false);
      knowledge.reload();
    } catch (error) {
      toast(t("knowledgeImport.failed"), errorMessage(error, t));
    } finally {
      setImporting(false);
    }
  }
  async function add() {
    try {
      await v8Api.call("POST", "/api/v8/ai/knowledge", draft);
      setDraft({ problem: "", analysis: "", solution: "" });
      setAdding(false);
      knowledge.reload();
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    }
  }
  async function setConfirmed(item: Knowledge, confirmed: boolean) {
    await v8Api.call("POST", `/api/v8/ai/knowledge/${encodeURIComponent(item.id)}/confirm`, { confirmed }).catch((error) => toast(tx("操作失败", "Failed"), errorMessage(error, t)));
    knowledge.reload();
  }
  async function remove(item: Knowledge) {
    if (!(await confirm(tx("删除这条知识？", "Delete this entry?"), { destructive: true, confirmLabel: tx("删除", "Delete") }))) return;
    await v8Api.call("DELETE", `/api/v8/ai/knowledge/${encodeURIComponent(item.id)}`).catch((error) => toast(tx("删除失败", "Delete failed"), errorMessage(error, t)));
    knowledge.reload();
  }
  const rows = knowledge.data?.items || [];
  return (
    <div className="space-y-3">
      {confirmDialog}
      <p className="text-xs text-muted-foreground">{tx("AI 排查故障时会先检索这里的历史案例；故障解决后 AI 会调用 knowledge_save 沉淀，告警分析也可以自动写入。AI 写入的条目是“待确认”，核对后标记为“已确认”，检索时会优先使用。", "The assistant searches these cases before troubleshooting; it saves solved problems with knowledge_save, and alert analyses can add entries. Entries the AI writes start unconfirmed; mark them confirmed once checked and they rank first.")}</p>
      <div className="flex gap-2">
        <label className="relative flex-1">
          <Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
          <Input className={`w-auto ${cn(field, "w-full pl-8")}`} placeholder={tx("检索，例如：nginx 502、磁盘写满", "Search, e.g. nginx 502, disk full")} value={query} onChange={(event) => setQuery(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") setSearch(query.trim()); }} />
        </label>
        <Button variant="outline" onClick={() => setSearch(query.trim())}>{tx("检索", "Search")}</Button>
        <Button variant="outline" onClick={() => { setImportingOpen((value) => !value); setAdding(false); }}><FileUp className="h-4 w-4" />{t("knowledgeImport.button")}</Button>
        <Button onClick={() => { setAdding((value) => !value); setImportingOpen(false); }}><Plus className="h-4 w-4" />{tx("新增", "Add")}</Button>
      </div>
      {importingOpen && (
        <div className="space-y-2 rounded-xl border p-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <p className="text-sm font-medium">{t("knowledgeImport.title")}</p>
              <p className="text-xs text-muted-foreground">{t("knowledgeImport.hint")}</p>
            </div>
            <Input ref={fileInputRef} type="file" accept=".md,.markdown,.txt,text/markdown,text/plain" className="hidden" onChange={(e) => void handleFileSelect(e)} />
            <Button size="sm" variant="outline" onClick={() => fileInputRef.current?.click()}><FileUp className="h-3.5 w-3.5" />{t("knowledgeImport.pickFile")}</Button>
          </div>
          <Input className={`w-auto ${cn(field, "w-full")}`} placeholder={t("knowledgeImport.docTitlePlaceholder")} value={importDraft.title} onChange={(event) => setImportDraft({ ...importDraft, title: event.target.value })} />
          <Textarea className="min-h-28 w-full rounded-lg border bg-background p-2.5 font-mono text-xs" placeholder={t("knowledgeImport.contentPlaceholder")} value={importDraft.content} onChange={(event) => setImportDraft({ ...importDraft, content: event.target.value })} />
          <div className="flex justify-end">
            <Button size="sm" onClick={() => void submitImport()} disabled={importing || !importDraft.content.trim()}>
              {importing ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Save className="h-3.5 w-3.5" />}
              {importing ? t("knowledgeImport.importing") : t("knowledgeImport.submit")}
            </Button>
          </div>
        </div>
      )}
      {adding && (
        <div className="space-y-2 rounded-xl border p-3">
          <Input className={`w-auto ${cn(field, "w-full")}`} placeholder={tx("故障现象", "Symptom")} value={draft.problem} onChange={(event) => setDraft({ ...draft, problem: event.target.value })} />
          <Textarea className="min-h-16 w-full rounded-lg border bg-background p-2.5 text-sm" placeholder={tx("原因分析", "Cause")} value={draft.analysis} onChange={(event) => setDraft({ ...draft, analysis: event.target.value })} />
          <Textarea className="min-h-16 w-full rounded-lg border bg-background p-2.5 text-sm" placeholder={tx("解决办法与验证方式", "Fix and how it was verified")} value={draft.solution} onChange={(event) => setDraft({ ...draft, solution: event.target.value })} />
          <div className="flex justify-end"><Button size="sm" onClick={() => void add()} disabled={!draft.problem.trim() || !draft.solution.trim()}><Save className="h-3.5 w-3.5" />{tx("保存", "Save")}</Button></div>
        </div>
      )}
      <div className="max-h-[calc(100dvh-260px)] min-h-[260px] space-y-2 overflow-y-auto">
        {knowledge.loading && !rows.length ? <LoadingState className="py-4" /> : null}
        {knowledge.error && !rows.length ? <LoadFailed error={knowledge.error} onRetry={knowledge.reload} /> : null}
        {!knowledge.loading && !knowledge.error && !rows.length ? <EmptyState title={search ? tx("没有相似案例", "No similar cases") : tx("知识库还是空的", "The knowledge base is empty")} className="py-6" /> : null}
        {rows.map((item) => (
          <div key={item.id} className="group rounded-xl border p-3 text-sm">
            <div className="flex items-start gap-2">
              <p className="flex-1 font-medium">{item.problem}</p>
              {item.confirmed ? <Badge variant="success" title={tx("已由人工核对，检索时优先", "Checked by a person; ranked first in searches")}>{tx("已确认", "Confirmed")}</Badge> : <Badge variant="warning" title={tx("由 AI 总结，尚未人工核对", "Written by the AI and not yet checked")}>{tx("待确认", "Unconfirmed")}</Badge>}
              {item.score !== undefined && <Badge variant="secondary">{Math.round(item.score * 100)}%</Badge>}
              <PlainButton type="button" className="rounded p-1 text-destructive opacity-50 hover:bg-destructive/10 group-hover:opacity-100" onClick={() => void remove(item)} aria-label={tx("删除", "Delete")}><Trash2 className="h-3.5 w-3.5" /></PlainButton>
            </div>
            {/* Case write-ups carry background, steps and conclusions; long
                entries fold to a few lines until opened. */}
            {item.analysis && <p className={cn("mt-1 whitespace-pre-wrap text-xs text-muted-foreground", !expanded[item.id] && "line-clamp-3")}>{tx("分析：", "Analysis: ")}{item.analysis}</p>}
            <p className={cn("mt-1 whitespace-pre-wrap text-xs", !expanded[item.id] && "line-clamp-4")}>{tx("解决：", "Fix: ")}{item.solution}</p>
            {(item.solution.length + (item.analysis || "").length > 280 || item.solution.split("\n").length > 4) && <PlainButton type="button" className="mt-1 text-micro text-primary hover:underline" onClick={() => setExpanded((value) => ({ ...value, [item.id]: !value[item.id] }))}>{expanded[item.id] ? tx("收起", "Less") : tx("展开全部", "Show all")}</PlainButton>}
            <div className="mt-1 flex items-center gap-2 text-micro text-muted-foreground">
              <span>{formatTimestamp(item.createdAt)}</span>
              <PlainButton type="button" className="ml-auto text-primary hover:underline" onClick={() => void setConfirmed(item, !item.confirmed)}>{item.confirmed ? tx("撤销确认", "Unconfirm") : tx("核对无误，标记为已确认", "Checked, mark as confirmed")}</PlainButton>
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}
