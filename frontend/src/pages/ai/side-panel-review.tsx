// The work panel's edits waiting for review (DA7): in review mode the
// assistant's file edits are staged, not written. Each file can be accepted
// whole or by block, or rejected with a reason the assistant is told.
import "@/i18n/pages/ai-review";
import { useCallback, useEffect, useState } from "react";
import { Check, ChevronDown, ChevronRight, Loader2, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { hunkLine, parseStaged, pickedBlocks, type StagedFile } from "@/lib/ai-review";
import { cn } from "@/lib/utils";

function stagedPath(workspaceId: string, id?: string) {
  const base = `/api/v8/ai/workspaces/${encodeURIComponent(workspaceId)}/staged`;
  return id ? `${base}/${encodeURIComponent(id)}` : base;
}

/** One workspace's staged edits; sample shows fixed data (the gallery). */
export function StagedReview({ workspaceId, conversationId, title, tick, busy, onChanged, sample }: { workspaceId: string; conversationId: string; title?: string; tick: string; busy: boolean; onChanged: () => void; sample?: StagedFile[] }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [files, setFiles] = useState<StagedFile[] | null>(sample ?? null);
  const [failed, setFailed] = useState(false);
  const [openId, setOpenId] = useState<string>(sample?.[0]?.id || "");
  const [picked, setPicked] = useState<Record<string, Set<number>>>({});
  const [rejecting, setRejecting] = useState<{ id: string; reason: string } | null>(null);
  const [working, setWorking] = useState("");

  const load = useCallback(async (signal?: AbortSignal) => {
    if (sample) return;
    try {
      const response = await v8Api.call<unknown>("GET", stagedPath(workspaceId), undefined, { signal });
      setFiles(parseStaged(response, conversationId));
      setFailed(false);
    } catch {
      if (!signal?.aborted) setFailed(true);
    }
  }, [workspaceId, conversationId, sample]);

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load, tick]);

  async function decide(file: StagedFile, accept: boolean, reason = ""): Promise<boolean> {
    if (sample) return true;
    const hunks = accept ? pickedBlocks(file, picked[file.id]) : undefined;
    try {
      await v8Api.call("POST", stagedPath(workspaceId, file.id), { accept, ...(hunks ? { hunks } : {}), ...(reason.trim() ? { reason: reason.trim() } : {}) });
      return true;
    } catch (error) {
      toast(t("aiReview.decideFailed"), `${file.path}: ${errorMessage(error, t)}`);
      return false;
    }
  }

  async function one(file: StagedFile, accept: boolean, reason = "") {
    setWorking(file.id);
    const ok = await decide(file, accept, reason);
    setWorking("");
    if (ok) {
      toast(accept ? t("aiReview.accepted", { path: file.path }) : t("aiReview.rejected", { path: file.path }));
      setRejecting(null);
      await load();
      onChanged();
    }
  }

  async function all(accept: boolean) {
    const list = files || [];
    if (!accept && !(await confirm(t("aiReview.rejectAllConfirm", { n: list.length }), { title: t("aiReview.rejectAllTitle"), confirmLabel: t("aiReview.rejectAll"), destructive: true }))) return;
    setWorking("*");
    let done = 0;
    for (const file of list) if (await decide({ ...file, hunks: [] }, accept)) done += 1;
    setWorking("");
    toast(accept ? t("aiReview.acceptedSome", { n: done }) : t("aiReview.rejectedSome", { n: done }));
    await load();
    onChanged();
  }

  function toggleBlock(file: StagedFile, index: number) {
    setPicked((current) => {
      const next = new Set(current[file.id] ?? file.hunks.map((hunk) => hunk.index));
      if (next.has(index)) next.delete(index);
      else next.add(index);
      return { ...current, [file.id]: next };
    });
  }

  if (failed) return <p className="text-xs text-destructive">{t("aiReview.loadFailed")}</p>;
  if (!files) return <p className="flex items-center gap-1.5 text-xs text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{t("aiReview.loading")}</p>;
  if (files.length === 0) return null;
  const disabled = Boolean(working) || busy;
  return (
    <div data-testid="staged-review" className="space-y-1.5">
      {confirmDialog}
      {title && <p className="truncate text-micro text-muted-foreground" title={title}>{title}</p>}
      <ul className="space-y-1 text-xs">
        {files.map((file) => {
          const open = openId === file.id;
          const blocks = file.hunks.length;
          const chosen = picked[file.id];
          const partial = blocks > 1 && chosen !== undefined && chosen.size < blocks;
          return (
            <li key={file.id} className="rounded-md border border-border/70 bg-background/60">
              <div className="flex items-center gap-1.5 px-1.5 py-1">
                <PlainButton type="button" aria-expanded={open} className="flex min-w-0 flex-1 items-center gap-1 text-left md:min-h-0 md:min-w-0" onClick={() => setOpenId(open ? "" : file.id)}>
                  {open ? <ChevronDown className="h-3.5 w-3.5 shrink-0 text-muted-foreground" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />}
                  <span className="min-w-0 truncate font-mono" title={file.path}>{file.path}</span>
                  {file.kind === "create" && <span className="shrink-0 rounded bg-success/15 px-1 text-micro text-success">{t("aiReview.created")}</span>}
                </PlainButton>
                <span className="shrink-0 tabular-nums">
                  {file.added > 0 && <span className="text-success">+{file.added}</span>}
                  {file.removed > 0 && <span className="ml-1 text-destructive">−{file.removed}</span>}
                </span>
              </div>
              {open && (
                <div className="border-t border-border/60 px-1.5 py-1.5">
                  <div className="max-h-72 space-y-1.5 overflow-y-auto">
                    {file.hunks.map((hunk) => (
                      <div key={hunk.index} className="overflow-hidden rounded border border-border/60">
                        <label className={cn("flex items-center gap-1.5 bg-muted/60 px-1.5 py-0.5 text-micro text-muted-foreground", blocks > 1 && "cursor-pointer")}>
                          {blocks > 1 && <Checkbox checked={chosen ? chosen.has(hunk.index) : true} onChange={() => toggleBlock(file, hunk.index)} aria-label={t("aiReview.block", { n: hunk.index + 1, line: hunk.line })} className="h-3.5 w-3.5" />}
                          <span>{t("aiReview.block", { n: hunk.index + 1, line: hunk.line })}</span>
                        </label>
                        <pre className="overflow-x-auto font-mono text-micro leading-4">
                          {hunk.lines.map((line, index) => {
                            const view = hunkLine(line);
                            return <div key={index} className={cn("whitespace-pre px-1.5", view.kind === "add" ? "bg-success/10 text-success" : view.kind === "remove" ? "bg-destructive/10 text-destructive" : "text-muted-foreground")}>{view.kind === "add" ? "+" : view.kind === "remove" ? "−" : " "} {view.text}</div>;
                          })}
                        </pre>
                      </div>
                    ))}
                  </div>
                  {rejecting?.id === file.id ? (
                    <form className="mt-1.5 flex items-center gap-1.5" onSubmit={(event) => { event.preventDefault(); void one(file, false, rejecting.reason); }}>
                      <Input autoFocus value={rejecting.reason} onChange={(event) => setRejecting({ id: file.id, reason: event.target.value })} onKeyDown={(event) => { if (event.key === "Escape") setRejecting(null); }} placeholder={t("aiReview.reasonPlaceholder")} aria-label={t("aiReview.reasonPlaceholder")} className="h-7 min-w-0 flex-1 text-xs" maxLength={500} />
                      <Button type="submit" size="sm" variant="destructive" className="h-7" loading={working === file.id} disabled={disabled}>{t("aiReview.rejectConfirm")}</Button>
                      <Button type="button" size="icon" variant="ghost" className="h-7 w-7" onClick={() => setRejecting(null)} aria-label={t("common.cancel")}><X className="h-3.5 w-3.5" /></Button>
                    </form>
                  ) : (
                    <div className="mt-1.5 flex flex-wrap gap-1.5">
                      <Button size="sm" className="h-7" data-testid="staged-accept" loading={working === file.id} disabled={disabled || (partial && chosen?.size === 0)} onClick={() => void one(file, true)}><Check className="h-3.5 w-3.5" />{partial ? t("aiReview.acceptPicked", { n: chosen?.size || 0 }) : t("aiReview.accept")}</Button>
                      <Button size="sm" variant="outline" className="h-7" data-testid="staged-reject" disabled={disabled} onClick={() => setRejecting({ id: file.id, reason: "" })}><X className="h-3.5 w-3.5" />{t("aiReview.reject")}</Button>
                    </div>
                  )}
                </div>
              )}
            </li>
          );
        })}
      </ul>
      {files.length > 1 && (
        <div className="flex flex-wrap gap-1.5">
          <Button size="sm" variant="outline" className="h-7" loading={working === "*"} disabled={disabled} onClick={() => void all(true)}><Check className="h-3.5 w-3.5" />{t("aiReview.acceptAll")}</Button>
          <Button size="sm" variant="ghost" className="h-7" disabled={disabled} onClick={() => void all(false)}><X className="h-3.5 w-3.5" />{t("aiReview.rejectAll")}</Button>
        </div>
      )}
    </div>
  );
}
