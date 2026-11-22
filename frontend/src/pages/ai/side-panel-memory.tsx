// The work panel's project instructions and memory (DA4): which instruction
// files the prompt carries for each workspace, and the facts remembered for
// it, which the person can add, edit and delete.
import "@/i18n/pages/ai-project-memory";
import { useCallback, useEffect, useState } from "react";
import { Bot, FileText, Pencil, Trash2, User } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { parseProjectMemory, type ProjectMemory } from "@/lib/ai-side-panel";

function memoriesPath(workspaceId: string, id?: string) {
  const base = `/api/v8/ai/workspaces/${encodeURIComponent(workspaceId)}/memories`;
  return id ? `${base}/${encodeURIComponent(id)}` : base;
}

/** One workspace's instructions and memories; sample shows fixed data (the gallery). */
export function ProjectMemoryPanel({ workspaceId, title, tick, onAsk, busy, sample }: { workspaceId: string; title?: string; tick: string; onAsk: (text: string) => void; busy: boolean; sample?: ProjectMemory }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [data, setData] = useState<ProjectMemory | null>(sample ?? null);
  const [failed, setFailed] = useState(false);
  const [draft, setDraft] = useState("");
  const [editing, setEditing] = useState<{ id: string; text: string } | null>(null);
  const [working, setWorking] = useState("");

  const load = useCallback(async (signal?: AbortSignal) => {
    if (sample) return;
    try {
      const response = await v8Api.call<unknown>("GET", memoriesPath(workspaceId), undefined, { signal });
      setData(parseProjectMemory(response));
      setFailed(false);
    } catch {
      if (!signal?.aborted) setFailed(true);
    }
  }, [workspaceId, sample]);

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    // A "#" memory from the composer lands here at once.
    const onSaved = (event: Event) => {
      if ((event as CustomEvent).detail === workspaceId) void load();
    };
    window.addEventListener("server-panel:project-memory", onSaved);
    return () => {
      controller.abort();
      window.removeEventListener("server-panel:project-memory", onSaved);
    };
  }, [load, tick, workspaceId]);

  async function act(key: string, work: () => Promise<unknown>) {
    if (sample) return;
    setWorking(key);
    try {
      await work();
      await load();
      return true;
    } catch (error) {
      toast(t("aiProjectMemory.failed"), errorMessage(error, t));
      return false;
    } finally {
      setWorking("");
    }
  }

  async function add() {
    const content = draft.trim();
    if (!content) return;
    if (await act("add", () => v8Api.call("POST", memoriesPath(workspaceId), { content }))) setDraft("");
  }

  async function saveEdit() {
    if (!editing || !editing.text.trim()) return;
    const current = editing;
    if (await act(current.id, () => v8Api.call("POST", memoriesPath(workspaceId), { id: current.id, content: current.text.trim() }))) setEditing(null);
  }

  async function remove(id: string) {
    if (!(await confirm(t("aiProjectMemory.removeConfirm"), { title: t("aiProjectMemory.removeTitle"), confirmLabel: t("aiProjectMemory.remove"), destructive: true }))) return;
    await act(id, () => v8Api.call("DELETE", memoriesPath(workspaceId, id)));
  }

  if (!data) return failed ? <p className="text-xs text-muted-foreground">{t("aiProjectMemory.loadFailed")}</p> : null;
  return (
    <div className="space-y-2 text-xs" data-testid="side-panel-memory">
      {confirmDialog}
      {title && <p className="truncate font-medium text-foreground/80" title={title}>{title}</p>}
      {data.files.length > 0 ? (
        <p className="flex items-start gap-1.5 text-muted-foreground">
          <FileText className="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <span className="min-w-0 break-words">{t("aiProjectMemory.files", { names: data.files.map((file) => file.path).join(" · ") })}{data.files.some((file) => file.truncated) ? t("aiProjectMemory.filesTruncated") : ""}</span>
        </p>
      ) : (
        <div className="flex items-center gap-2 text-muted-foreground">
          <span className="min-w-0 flex-1">{t("aiProjectMemory.noFiles")}</span>
          <Button size="sm" variant="outline" className="h-7 shrink-0" disabled={busy} onClick={() => onAsk("/init")}>{t("aiProjectMemory.init")}</Button>
        </div>
      )}
      {data.memories.length === 0 ? (
        <p className="text-muted-foreground">{t("aiProjectMemory.empty")}</p>
      ) : (
        <ul className="space-y-1">
          {data.memories.map((memory) => (
            <li key={memory.id} className="group rounded-md px-1.5 py-1 hover:bg-muted">
              {editing?.id === memory.id ? (
                <div className="space-y-1">
                  <Textarea value={editing.text} onChange={(event) => setEditing({ id: memory.id, text: event.target.value })} maxLength={2000} rows={3} className="min-h-0 text-xs" aria-label={t("aiProjectMemory.edit")} />
                  <div className="flex gap-1.5">
                    <Button size="sm" className="h-7" loading={working === memory.id} onClick={() => void saveEdit()}>{t("aiProjectMemory.save")}</Button>
                    <Button size="sm" variant="ghost" className="h-7" onClick={() => setEditing(null)}>{t("aiProjectMemory.cancel")}</Button>
                  </div>
                </div>
              ) : (
                <div className="flex items-start gap-1.5">
                  <span className="mt-0.5 shrink-0 text-muted-foreground" title={memory.source === "user" ? t("aiProjectMemory.fromUser") : t("aiProjectMemory.fromAI")}>
                    {memory.source === "user" ? <User className="h-3 w-3" /> : <Bot className="h-3 w-3" />}
                  </span>
                  <span className="min-w-0 flex-1 break-words text-foreground/90">{memory.content}</span>
                  <span className="flex shrink-0 gap-0.5 opacity-0 focus-within:opacity-100 group-hover:opacity-100 max-md:opacity-100">
                    <PlainButton type="button" className="rounded p-0.5 text-muted-foreground hover:bg-background hover:text-foreground md:min-h-0 md:min-w-0" aria-label={t("aiProjectMemory.edit")} title={t("aiProjectMemory.edit")} onClick={() => setEditing({ id: memory.id, text: memory.content })}><Pencil className="h-3 w-3" /></PlainButton>
                    <PlainButton type="button" className="rounded p-0.5 text-muted-foreground hover:bg-background hover:text-destructive md:min-h-0 md:min-w-0" aria-label={t("aiProjectMemory.remove")} title={t("aiProjectMemory.remove")} disabled={working === memory.id} onClick={() => void remove(memory.id)}><Trash2 className="h-3 w-3" /></PlainButton>
                  </span>
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
      <form className="flex items-center gap-1" onSubmit={(event) => { event.preventDefault(); void add(); }}>
        <Input value={draft} onChange={(event) => setDraft(event.target.value)} maxLength={2000} placeholder={t("aiProjectMemory.add")} aria-label={t("aiProjectMemory.add")} className="h-7 min-w-0 flex-1 text-xs" />
        <Button type="submit" size="sm" variant="outline" className="h-7 shrink-0" loading={working === "add"} disabled={!draft.trim()}>{t("aiProjectMemory.addButton")}</Button>
      </form>
      {data.memories.length > 0 && <p className="text-right text-micro tabular-nums text-muted-foreground">{t("aiProjectMemory.count", { n: data.memories.length, limit: data.limit })}</p>}
    </div>
  );
}
