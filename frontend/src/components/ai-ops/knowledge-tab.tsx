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
import "@/i18n/pages/knowledge-tab";

export function KnowledgeTab() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [query, setQuery] = useState("");
  const [search, setSearch] = useState("");
  const knowledge = useV8Query(`ai-knowledge:${search}`, () => v8Api.call<{ items: Knowledge[] }>("GET", `/api/v8/ai/knowledge${search ? `?q=${encodeURIComponent(search)}` : ""}`), [search], { retry: 0 });
  const [draft, setDraft] = useState({ problem: "", analysis: "", solution: "" });
  const [adding, setAdding] = useState(false);
  const [importingOpen, setImportingOpen] = useState(false);
  const [importDraft, setImportDraft] = useState({ title: "", content: "", url: "", pdfBase64: "", pdfName: "" });
  const [importing, setImporting] = useState(false);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  async function handleFileSelect(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    const pdf = /\.pdf$/i.test(file.name) || file.type === "application/pdf";
    if (file.size > (pdf ? 8 * 1024 * 1024 : 512 * 1024)) {
      toast(t("knowledgeImport.failed"), t(pdf ? "knowledgeImport.pdfTooLarge" : "knowledgeImport.fileTooLarge"));
      return;
    }
    const baseTitle = file.name.replace(/\.(md|markdown|txt|pdf)$/i, "");
    if (pdf) {
      const bytes = new Uint8Array(await file.arrayBuffer());
      let binary = "";
      for (let index = 0; index < bytes.length; index += 0x8000) binary += String.fromCharCode(...bytes.subarray(index, index + 0x8000));
      setImportDraft((prev) => ({ title: prev.title.trim() || baseTitle, content: "", url: "", pdfBase64: btoa(binary), pdfName: file.name }));
      return;
    }
    const text = await file.text();
    setImportDraft((prev) => ({ title: prev.title.trim() || baseTitle, content: text, url: "", pdfBase64: "", pdfName: "" }));
  }
  async function submitImport() {
    setImporting(true);
    try {
      const res = await v8Api.call<{ imported: number; skipped: number }>("POST", "/api/v8/ai/knowledge/import", { title: importDraft.title, content: importDraft.content, url: importDraft.url, pdfBase64: importDraft.pdfBase64 });
      const msg = res.skipped > 0
        ? t("knowledgeImport.successSkipped", { imported: res.imported, skipped: res.skipped })
        : t("knowledgeImport.success", { imported: res.imported });
      toast(msg);
      setImportDraft({ title: "", content: "", url: "", pdfBase64: "", pdfName: "" });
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
      toast(t("knowledgeTab.saveFailed"), errorMessage(error, t));
    }
  }
  async function setConfirmed(item: Knowledge, confirmed: boolean) {
    await v8Api.call("POST", `/api/v8/ai/knowledge/${encodeURIComponent(item.id)}/confirm`, { confirmed }).catch((error) => toast(t("knowledgeTab.failed"), errorMessage(error, t)));
    knowledge.reload();
  }
  async function remove(item: Knowledge) {
    if (!(await confirm(t("knowledgeTab.deleteThisEntry"), { destructive: true, confirmLabel: t("knowledgeTab.delete") }))) return;
    await v8Api.call("DELETE", `/api/v8/ai/knowledge/${encodeURIComponent(item.id)}`).catch((error) => toast(t("knowledgeTab.deleteFailed"), errorMessage(error, t)));
    knowledge.reload();
  }
  const rows = knowledge.data?.items || [];
  return (
    <div className="space-y-3">
      {confirmDialog}
      <p className="text-xs text-muted-foreground">{t("knowledgeTab.theAssistantSearchesThese")}</p>
      <div className="flex gap-2">
        <label className="relative flex-1">
          <Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
          <Input className={`w-auto ${cn(field, "w-full pl-8")}`} placeholder={t("knowledgeTab.searchEGNginx")} value={query} onChange={(event) => setQuery(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") setSearch(query.trim()); }} />
        </label>
        <Button variant="outline" onClick={() => setSearch(query.trim())}>{t("knowledgeTab.search")}</Button>
        <Button variant="outline" onClick={() => { setImportingOpen((value) => !value); setAdding(false); }}><FileUp className="h-4 w-4" />{t("knowledgeImport.button")}</Button>
        <Button onClick={() => { setAdding((value) => !value); setImportingOpen(false); }}><Plus className="h-4 w-4" />{t("knowledgeTab.add")}</Button>
      </div>
      {importingOpen && (
        <div className="space-y-2 rounded-xl border p-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <p className="text-sm font-medium">{t("knowledgeImport.title")}</p>
              <p className="text-xs text-muted-foreground">{t("knowledgeImport.hint")}</p>
            </div>
            <Input ref={fileInputRef} type="file" accept=".md,.markdown,.txt,.pdf,text/markdown,text/plain,application/pdf" className="hidden" onChange={(e) => void handleFileSelect(e)} />
            <Button size="sm" variant="outline" onClick={() => fileInputRef.current?.click()}><FileUp className="h-3.5 w-3.5" />{t("knowledgeImport.pickFile")}</Button>
          </div>
          <Input className={`w-auto ${cn(field, "w-full")}`} placeholder={t("knowledgeImport.docTitlePlaceholder")} value={importDraft.title} onChange={(event) => setImportDraft({ ...importDraft, title: event.target.value })} />
          <Input className={`w-auto ${cn(field, "w-full font-mono text-xs")}`} placeholder={t("knowledgeImport.urlPlaceholder")} value={importDraft.url} disabled={Boolean(importDraft.content.trim() || importDraft.pdfBase64)} onChange={(event) => setImportDraft({ ...importDraft, url: event.target.value })} />
          {importDraft.pdfName && <p className="flex items-center gap-2 text-xs text-muted-foreground">{t("knowledgeImport.pdfChosen", { name: importDraft.pdfName })}<Button size="sm" variant="ghost" className="h-6 px-2" onClick={() => setImportDraft({ ...importDraft, pdfBase64: "", pdfName: "" })}>{t("common.cancel")}</Button></p>}
          <Textarea className="min-h-28 w-full rounded-lg border bg-background p-2.5 font-mono text-xs" disabled={Boolean(importDraft.url.trim() || importDraft.pdfBase64)} placeholder={t("knowledgeImport.contentPlaceholder")} value={importDraft.content} onChange={(event) => setImportDraft({ ...importDraft, content: event.target.value })} />
          <div className="flex justify-end">
            <Button size="sm" onClick={() => void submitImport()} disabled={importing || (!importDraft.content.trim() && !importDraft.url.trim() && !importDraft.pdfBase64)}>
              {importing ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Save className="h-3.5 w-3.5" />}
              {importing ? t("knowledgeImport.importing") : t("knowledgeImport.submit")}
            </Button>
          </div>
        </div>
      )}
      {adding && (
        <div className="space-y-2 rounded-xl border p-3">
          <Input className={`w-auto ${cn(field, "w-full")}`} placeholder={t("knowledgeTab.symptom")} value={draft.problem} onChange={(event) => setDraft({ ...draft, problem: event.target.value })} />
          <Textarea className="min-h-16 w-full rounded-lg border bg-background p-2.5 text-sm" placeholder={t("knowledgeTab.cause")} value={draft.analysis} onChange={(event) => setDraft({ ...draft, analysis: event.target.value })} />
          <Textarea className="min-h-16 w-full rounded-lg border bg-background p-2.5 text-sm" placeholder={t("knowledgeTab.fixAndHowIt")} value={draft.solution} onChange={(event) => setDraft({ ...draft, solution: event.target.value })} />
          <div className="flex justify-end"><Button size="sm" onClick={() => void add()} disabled={!draft.problem.trim() || !draft.solution.trim()}><Save className="h-3.5 w-3.5" />{t("knowledgeTab.save")}</Button></div>
        </div>
      )}
      <div className="max-h-[calc(100dvh-260px)] min-h-[260px] space-y-2 overflow-y-auto">
        {knowledge.loading && !rows.length ? <LoadingState className="py-4" /> : null}
        {knowledge.error && !rows.length ? <LoadFailed error={knowledge.error} onRetry={knowledge.reload} /> : null}
        {!knowledge.loading && !knowledge.error && !rows.length ? <EmptyState title={search ? t("knowledgeTab.noSimilarCases") : t("knowledgeTab.theKnowledgeBaseIs")} className="py-6" /> : null}
        {rows.map((item) => (
          <div key={item.id} className="group rounded-xl border p-3 text-sm">
            <div className="flex items-start gap-2">
              <p className="flex-1 font-medium">{item.problem}</p>
              {item.confirmed ? <Badge variant="success" title={t("knowledgeTab.checkedByAPerson")}>{t("knowledgeTab.confirmed")}</Badge> : <Badge variant="warning" title={t("knowledgeTab.writtenByTheAi")}>{t("knowledgeTab.unconfirmed")}</Badge>}
              {item.score !== undefined && <Badge variant="secondary">{Math.round(item.score * 100)}%</Badge>}
              <PlainButton type="button" className="rounded p-1 text-destructive opacity-50 hover:bg-destructive/10 group-hover:opacity-100" onClick={() => void remove(item)} aria-label={t("knowledgeTab.delete")}><Trash2 className="h-3.5 w-3.5" /></PlainButton>
            </div>
            {/* Case write-ups carry background, steps and conclusions; long
                entries fold to a few lines until opened. */}
            {item.analysis && <p className={cn("mt-1 whitespace-pre-wrap text-xs text-muted-foreground", !expanded[item.id] && "line-clamp-3")}>{t("knowledgeTab.analysis")}{item.analysis}</p>}
            <p className={cn("mt-1 whitespace-pre-wrap text-xs", !expanded[item.id] && "line-clamp-4")}>{t("knowledgeTab.fix")}{item.solution}</p>
            {(item.solution.length + (item.analysis || "").length > 280 || item.solution.split("\n").length > 4) && <PlainButton type="button" className="mt-1 text-micro text-primary hover:underline" onClick={() => setExpanded((value) => ({ ...value, [item.id]: !value[item.id] }))}>{expanded[item.id] ? t("knowledgeTab.less") : t("knowledgeTab.showAll")}</PlainButton>}
            <div className="mt-1 flex items-center gap-2 text-micro text-muted-foreground">
              <span>{formatTimestamp(item.createdAt)}</span>
              <PlainButton type="button" className="ml-auto text-primary hover:underline" onClick={() => void setConfirmed(item, !item.confirmed)}>{item.confirmed ? t("knowledgeTab.unconfirm") : t("knowledgeTab.checkedMarkAsConfirmed")}</PlainButton>
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}
