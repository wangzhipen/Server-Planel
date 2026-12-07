import { useCallback, useEffect, useState } from "react";
import { CloudDownload, Loader2, RefreshCw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { appPath } from "@/app/routes";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Progress } from "@/components/ui/progress";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import "@/i18n/pages/panel-update";

export type UpdateChannel = "stable" | "test";
type Note = { release: number; date: string; items: { area: string; zh: string; en: string }[] };
export interface PanelUpdate {
  config: { channel: UpdateChannel; feedUrl: string };
  current: string;
  latest?: { version: string; channel: string; size: number; publishedAt: string; notes?: Note[] };
  available: boolean;
  checkedAt?: string;
  checkError?: string;
  download?: { version: string; bytes: number; size: number; error?: string; done: boolean };
  pending: boolean;
  last?: { state: "running" | "succeeded" | "failed"; message?: string; from?: string; to?: string; at: string };
  installed: boolean;
}

type Reply = { success: boolean; message?: string; update?: PanelUpdate };
export const panelUpdateApi = {
  get: () => v8Api.call<Reply>("GET", "/api/v8/settings/panel-update"),
  save: (config: PanelUpdate["config"]) => v8Api.call<Reply>("PUT", "/api/v8/settings/panel-update", config),
  check: () => v8Api.call<Reply>("POST", "/api/v8/settings/panel-update/check"),
  upgrade: () => v8Api.call<Reply>("POST", "/api/v8/settings/panel-update/upgrade", { confirm: "upgrade" }),
};

/** What the card is doing right now, from the panel's view. */
export function updatePhase(update: PanelUpdate): "downloading" | "installing" | "idle" {
  if (update.pending || update.last?.state === "running") return "installing";
  if (update.download && !update.download.done && !update.download.error) return "downloading";
  return "idle";
}

/** Checking for and installing newer signed releases (delivery plan 2.2). */
export function PanelUpdateCard() {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [update, setUpdate] = useState<PanelUpdate | null>(null);
  const [draft, setDraft] = useState<PanelUpdate["config"]>({ channel: "stable", feedUrl: "" });
  const [busy, setBusy] = useState("");
  const apply = useCallback((next?: PanelUpdate) => {
    if (!next) return;
    setUpdate(next);
    setDraft(next.config);
  }, []);
  const load = useCallback(() => panelUpdateApi.get().then((r) => apply(r.update)).catch(() => setUpdate(null)), [apply]);
  useEffect(() => { void load(); }, [load]);

  const phase = update ? updatePhase(update) : "idle";
  // While downloading, follow the progress. Once the root unit installs the
  // release the panel restarts: wait for it to come back, then reload into it.
  useEffect(() => {
    if (phase === "idle") return;
    const started = Date.now();
    let seenDown = false;
    const timer = window.setInterval(async () => {
      if (phase === "downloading") {
        void load();
        return;
      }
      try {
        const response = await fetch("/api/v8/runtime", { cache: "no-store", credentials: "include" });
        const up = response.ok;
        if (!up) seenDown = true;
        else if (seenDown) window.location.reload();
        else if (Date.now() - started > 15_000) void load();
      } catch { seenDown = true; }
    }, 3000);
    return () => window.clearInterval(timer);
  }, [phase, load]);

  if (!update) return null;
  const run = async (name: string, action: () => Promise<Reply>, done?: string) => {
    setBusy(name);
    try {
      const reply = await action();
      if (!reply.success) throw new Error(reply.message || "failed");
      apply(reply.update);
      if (done) toast(done);
    } catch (error) {
      toast(t("panelUpdate.failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  const changed = draft.channel !== update.config.channel || draft.feedUrl !== update.config.feedUrl;
  const latest = update.latest;
  const upgrade = async () => {
    if (!latest) return;
    const ok = await confirm(t("panelUpdate.thePanelDownloadsOnce", { to: latest.version, size: formatBytes(latest.size) }), { title: t("panelUpdate.upgradeTo", { to: latest.version }), confirmLabel: t("panelUpdate.upgrade") });
    if (ok) await run("upgrade", panelUpdateApi.upgrade, t("panelUpdate.downloading"));
  };
  const download = update.download;
  const last = update.last;
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><CloudDownload className="h-4 w-4" />{t("panelUpdate.panelUpdates")}</CardTitle>
        <CardDescription>{t("panelUpdate.checkTheUpdateSource")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4 text-sm">
        <div className="grid gap-2 sm:grid-cols-[10rem_1fr_auto] sm:items-end">
          <label className="space-y-1">
            <span className="text-xs text-muted-foreground">{t("panelUpdate.channel")}</span>
            <Select value={draft.channel} onChange={(event) => setDraft({ ...draft, channel: event.target.value as UpdateChannel })}>
              <option value="stable">{t("panelUpdate.stable")}</option>
              <option value="test">{t("panelUpdate.test")}</option>
            </Select>
          </label>
          <label className="space-y-1">
            <span className="text-xs text-muted-foreground">{t("panelUpdate.updateSource")}</span>
            <Input value={draft.feedUrl} placeholder="https://updates.example.com/server-panel" onChange={(event) => setDraft({ ...draft, feedUrl: event.target.value })} />
          </label>
          <Button variant="outline" disabled={!changed || !!busy} onClick={() => void run("save", () => panelUpdateApi.save(draft), t("panelUpdate.saved"))}>{busy === "save" && <Loader2 className="h-4 w-4 animate-spin" />}{t("panelUpdate.save")}</Button>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <span>{t("panelUpdate.running")} <span className="font-mono">{update.current || "—"}</span></span>
          {latest && (update.available ? <Badge variant="warning">{t("panelUpdate.new", { v: latest.version })}</Badge> : <Badge variant="success">{t("panelUpdate.upToDate")}</Badge>)}
          <Button variant="outline" size="sm" disabled={!update.config.feedUrl || changed || !!busy || phase !== "idle"} onClick={() => void run("check", panelUpdateApi.check)}>{busy === "check" ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{t("panelUpdate.checkNow")}</Button>
          {update.checkedAt && <span className="text-xs text-muted-foreground">{t("panelUpdate.checked", { at: formatTimestamp(update.checkedAt) })}</span>}
        </div>
        {!update.config.feedUrl && <p className="text-muted-foreground">{t("panelUpdate.noUpdateSourceYet")}</p>}
        {update.checkError && <p className="text-destructive">{t("panelUpdate.checkFailed", { message: update.checkError })}</p>}

        {latest && update.available && latest.notes && latest.notes.length > 0 && (
          <div className="max-h-56 space-y-2 overflow-auto rounded-md border bg-muted/30 p-3">
            {latest.notes.map((note) => (
              <div key={note.release}>
                <p className="text-xs font-medium">r{note.release} · {note.date}</p>
                <ul className="list-disc pl-5 text-xs text-muted-foreground">{note.items.map((item, index) => <li key={index}>{tx(item.zh, item.en || item.zh)}</li>)}</ul>
              </div>
            ))}
          </div>
        )}

        {phase === "downloading" && download ? (
          <div className="space-y-1">
            <p className="flex items-center gap-2"><Loader2 className="h-4 w-4 animate-spin" />{t("panelUpdate.downloadingOf", { v: download.version, got: formatBytes(download.bytes), all: formatBytes(download.size) })}</p>
            <Progress value={download.size ? (download.bytes / download.size) * 100 : 0} />
          </div>
        ) : phase === "installing" ? (
          <p className="flex items-center gap-2"><Loader2 className="h-4 w-4 animate-spin" />{t("panelUpdate.installingThePanelRestarts")}</p>
        ) : (
          <>
            {download?.error && <p className="text-destructive">{t("panelUpdate.downloadingFailed", { v: download.version, message: download.error })}</p>}
            {last && <p className={last.state === "failed" ? "text-destructive" : "text-muted-foreground"}>{last.state === "succeeded" ? t("panelUpdate.lastUpgrade", { from: last.from || "", to: last.to || "", at: formatTimestamp(last.at) }) : t("panelUpdate.theLastUpgradeFailed", { at: formatTimestamp(last.at), message: last.message || "" })}</p>}
            {!update.installed ? (
              <p className="text-muted-foreground">{t("panelUpdate.theUpgradeServiceIs")}</p>
            ) : latest && update.available ? (
              <Button disabled={!!busy} onClick={() => void upgrade()}>{busy === "upgrade" ? <Loader2 className="h-4 w-4 animate-spin" /> : <CloudDownload className="h-4 w-4" />}{t("panelUpdate.upgradeTo2", { v: latest.version })}</Button>
            ) : null}
          </>
        )}
      </CardContent>
    </Card>
  );
}
