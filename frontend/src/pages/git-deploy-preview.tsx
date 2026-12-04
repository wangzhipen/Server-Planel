// Pull-request previews for a Git deploy app (plan P-22): the settings in the
// app form, and the list of running previews with their links and logs.
import { useEffect, useState } from "react";
import { ExternalLink, Loader2, Play, RotateCcw, ScrollText, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import "@/i18n/pages/git-deploy-preview";

export type PreviewSettingsFields = { previews?: boolean; previewDeploy?: string; previewStop?: string; previewPort?: number; previewUrl?: string };
export type DeployPreview = { pr: number; title?: string; branch: string; port: number; url?: string; status: string; trigger: string; user: string; commit?: string; message?: string; error?: string; log?: string; started: number; finished?: number };

const API = "/api/v8/git-deploy";
const BUSY = new Set(["deploying", "removing"]);

/** Badge colours for a preview status. */
export function previewTone(status: string) {
  if (status === "ready") return "border-emerald-500/40 text-emerald-600 dark:text-emerald-400";
  if (BUSY.has(status)) return "border-sky-500/40 text-sky-600 dark:text-sky-400";
  return "border-destructive/40 text-destructive";
}

/** Whether a hand-started preview has what it needs. */
export function canStartPreview(pr: string, branch: string) {
  const number = Number(pr);
  return Number.isInteger(number) && number > 0 && /^[A-Za-z0-9._/-]{1,100}$/.test(branch.trim()) && !branch.includes("..") && !branch.trim().startsWith("-");
}

/** Only http(s) links are shown as links. */
export function safeLink(url?: string) {
  return url && /^https?:\/\//i.test(url) ? url : "";
}

export function PreviewSettings({ draft, set }: { draft: PreviewSettingsFields; set: (patch: PreviewSettingsFields) => void }) {
  const { t } = useI18n();
  const label = (text: string, hint?: string) => <span className="text-xs font-medium">{text}{hint && <span className="ml-1 font-normal text-muted-foreground">{hint}</span>}</span>;
  return <div className="space-y-3 rounded-lg border p-3 sm:col-span-2">
    <label className="flex items-start gap-2 text-sm"><Checkbox className="mt-0.5" checked={Boolean(draft.previews)} onChange={(event) => set({ previews: event.target.checked })} /><span><span className="font-medium">{t("gitDeployPreview.toggle")}</span><span className="block text-xs text-muted-foreground">{t("gitDeployPreview.toggleHint")}</span></span></label>
    {draft.previews && <div className="grid gap-3 sm:grid-cols-2">
      <label className="space-y-1 sm:col-span-2">{label(t("gitDeployPreview.deployLabel"), t("gitDeployPreview.deployHint"))}<Textarea className="min-h-14 w-full rounded-md border bg-background p-2 font-mono text-xs" value={draft.previewDeploy || ""} onChange={(event) => set({ previewDeploy: event.target.value })} placeholder={t("gitDeployPreview.deployPlaceholder")} /></label>
      <label className="space-y-1 sm:col-span-2">{label(t("gitDeployPreview.stopLabel"), t("gitDeployPreview.stopHint"))}<Textarea className="min-h-12 w-full rounded-md border bg-background p-2 font-mono text-xs" value={draft.previewStop || ""} onChange={(event) => set({ previewStop: event.target.value })} placeholder={t("gitDeployPreview.stopPlaceholder")} /></label>
      <label className="space-y-1">{label(t("gitDeployPreview.portLabel"), t("gitDeployPreview.portHint"))}<Input className="h-9 w-full font-mono text-xs" type="number" min={1024} max={65000} value={draft.previewPort || 20000} onChange={(event) => set({ previewPort: Number(event.target.value) })} /></label>
      <label className="space-y-1">{label(t("gitDeployPreview.urlLabel"), t("gitDeployPreview.urlHint", { port: "{port}", pr: "{pr}" }))}<Input className="h-9 w-full font-mono text-xs" value={draft.previewUrl || ""} onChange={(event) => set({ previewUrl: event.target.value })} placeholder="http://203.0.113.10:{port}" /></label>
      <p className="text-xs text-muted-foreground sm:col-span-2">{t("gitDeployPreview.forkNote")}</p>
    </div>}
  </div>;
}

export function PreviewsDialog({ app, message, onClose }: { app: { id: string; name: string; dir: string; branch: string }; message: (text?: string) => string; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const previews = useV8Query((signal) => v8Api.call<{ previews: DeployPreview[] }>("GET", `${API}/apps/${app.id}/previews`, undefined, { signal }).then((response) => response.previews ?? []), [app.id], { passSignal: true, dedupKey: `git-deploy-previews-${app.id}` });
  const [logFor, setLogFor] = useState(0);
  const [pr, setPr] = useState("");
  const [branch, setBranch] = useState("");
  const [busy, setBusy] = useState(false);
  const working = (previews.data ?? []).some((item) => BUSY.has(item.status));
  useEffect(() => {
    if (!working) return;
    const timer = window.setInterval(() => previews.reload(), 3000);
    return () => window.clearInterval(timer);
  }, [working, previews]);

  const start = async () => {
    setBusy(true);
    try {
      await v8Api.call("POST", `${API}/apps/${app.id}/previews`, { pr: Number(pr), branch: branch.trim() });
      toast(t("gitDeployPreview.started"), `#${pr}`);
      setPr("");
      setBranch("");
      previews.reload();
    } catch (error) {
      toast(t("gitDeployPreview.startFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  const remove = async (item: DeployPreview) => {
    if (!await confirm(t("gitDeployPreview.removeAsk", { pr: item.pr, dir: `${app.dir}/previews/pr-${item.pr}` }), { title: t("gitDeployPreview.remove"), confirmLabel: t("gitDeployPreview.remove"), destructive: true })) return;
    try {
      await v8Api.call("DELETE", `${API}/apps/${app.id}/previews/${item.pr}`);
      toast(t("gitDeployPreview.removed"), `#${item.pr}`);
      previews.reload();
    } catch (error) {
      toast(t("gitDeployPreview.removeFailed"), errorMessage(error, t));
    }
  };
  const shown = previews.data?.find((item) => item.pr === logFor);

  return <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
    <DialogContent className="max-w-3xl overflow-y-auto">
      <DialogHeader>
        <DialogTitle>{t("gitDeployPreview.title")} · {app.name}</DialogTitle>
        <DialogDescription>{t("gitDeployPreview.description", { dir: app.dir })}</DialogDescription>
      </DialogHeader>
      {previews.loading && !previews.data && <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />}
      {previews.data?.length === 0 && <p className="rounded-lg border border-dashed p-3 text-sm text-muted-foreground">{t("gitDeployPreview.none")}</p>}
      <div className="space-y-2">
        {previews.data?.map((item) => {
          const link = item.status === "ready" ? safeLink(item.url) : "";
          return <div key={item.pr} className="space-y-1 rounded-lg border p-2 text-sm">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium">#{item.pr}</span>
              <Badge variant="outline" className={previewTone(item.status)}>{BUSY.has(item.status) && <Loader2 className="mr-1 h-3 w-3 animate-spin" />}{t(`gitDeployPreview.status_${item.status}`)}</Badge>
              <span className="font-mono text-xs text-muted-foreground">{item.branch} · {t("gitDeployPreview.port", { port: item.port })}</span>
              <span className="ml-auto flex gap-1">
                {link && <a className="inline-flex h-8 items-center gap-1 rounded-md border px-2 text-xs hover:bg-muted" href={link} target="_blank" rel="noreferrer noopener"><ExternalLink className="h-4 w-4" />{t("gitDeployPreview.open")}</a>}
                <Button size="sm" variant="ghost" onClick={() => setLogFor(logFor === item.pr ? 0 : item.pr)}><ScrollText className="h-4 w-4" />{t("gitDeployPreview.log")}</Button>
                <Button size="sm" variant="ghost" aria-label={t("gitDeployPreview.remove")} disabled={BUSY.has(item.status)} onClick={() => void remove(item)}><Trash2 className="h-4 w-4" /></Button>
              </span>
            </div>
            {(item.title || item.commit) && <p className="truncate text-xs text-muted-foreground">{item.title}{item.commit ? ` · ${item.commit} ${item.message || ""}` : ""}</p>}
            {item.error && <p className="text-xs text-destructive">{message(item.error)}</p>}
          </div>;
        })}
      </div>
      {shown && <pre className="max-h-[40vh] overflow-auto whitespace-pre-wrap rounded-md bg-muted p-3 font-mono text-xs">{shown.log || "—"}</pre>}
      <div className="space-y-2 rounded-lg border p-3">
        <p className="text-xs font-medium">{t("gitDeployPreview.manual")}</p>
        <div className="flex flex-wrap items-end gap-2">
          <label className="space-y-1"><span className="text-xs text-muted-foreground">{t("gitDeployPreview.prNumber")}</span><Input className="h-9 w-28 font-mono text-xs" inputMode="numeric" value={pr} onChange={(event) => setPr(event.target.value.replace(/\D/g, "").slice(0, 8))} /></label>
          <label className="min-w-40 flex-1 space-y-1"><span className="text-xs text-muted-foreground">{t("gitDeployPreview.branch")}</span><Input className="h-9 font-mono text-xs" value={branch} onChange={(event) => setBranch(event.target.value)} placeholder="feature/login" /></label>
          <Button disabled={busy || !canStartPreview(pr, branch)} onClick={() => void start()}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{t("gitDeployPreview.start")}</Button>
        </div>
      </div>
      <div className="flex justify-end"><Button variant="outline" onClick={() => previews.reload()}><RotateCcw className="h-4 w-4" />{t("common.refresh")}</Button></div>
      {confirmDialog}
    </DialogContent>
  </Dialog>;
}
