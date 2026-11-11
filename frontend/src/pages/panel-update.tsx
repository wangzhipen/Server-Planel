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
        const response = await fetch(appPath("/api/v8/runtime"), { cache: "no-store", credentials: "include" });
        const up = response.status < 500;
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
      toast(tx("操作失败", "Failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  const changed = draft.channel !== update.config.channel || draft.feedUrl !== update.config.feedUrl;
  const latest = update.latest;
  const upgrade = async () => {
    if (!latest) return;
    const ok = await confirm(tx("面板会下载 {to}（{size}），校验签名后由系统服务安装：先备份数据库，新版本自检不通过会自动回滚。安装期间面板重启，约一到两分钟不可用。", "The panel downloads {to} ({size}); once its signature checks out a system service installs it: the database is backed up first and a release that fails its health check is rolled back automatically. The panel restarts and is unavailable for a minute or two.", { to: latest.version, size: formatBytes(latest.size) }), { title: tx("升级到 {to}？", "Upgrade to {to}?", { to: latest.version }), confirmLabel: tx("升级", "Upgrade") });
    if (ok) await run("upgrade", panelUpdateApi.upgrade, tx("已开始下载", "Downloading"));
  };
  const download = update.download;
  const last = update.last;
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><CloudDownload className="h-4 w-4" />{tx("面板更新", "Panel updates")}</CardTitle>
        <CardDescription>{tx("从更新源检查新版本并一键升级。每个版本都带发布方的签名，面板和系统服务各校验一次，签名不对的包不会被安装。", "Check the update source for newer releases and upgrade in one step. Every release carries the publisher's signature, checked by the panel and again by the system service; a package that fails the check is never installed.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4 text-sm">
        <div className="grid gap-2 sm:grid-cols-[10rem_1fr_auto] sm:items-end">
          <label className="space-y-1">
            <span className="text-xs text-muted-foreground">{tx("更新通道", "Channel")}</span>
            <Select value={draft.channel} onChange={(event) => setDraft({ ...draft, channel: event.target.value as UpdateChannel })}>
              <option value="stable">{tx("稳定版", "Stable")}</option>
              <option value="test">{tx("测试版", "Test")}</option>
            </Select>
          </label>
          <label className="space-y-1">
            <span className="text-xs text-muted-foreground">{tx("更新源地址", "Update source")}</span>
            <Input value={draft.feedUrl} placeholder="https://updates.example.com/server-panel" onChange={(event) => setDraft({ ...draft, feedUrl: event.target.value })} />
          </label>
          <Button variant="outline" disabled={!changed || !!busy} onClick={() => void run("save", () => panelUpdateApi.save(draft), tx("已保存", "Saved"))}>{busy === "save" && <Loader2 className="h-4 w-4 animate-spin" />}{tx("保存", "Save")}</Button>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <span>{tx("当前版本", "Running")} <span className="font-mono">{update.current || "—"}</span></span>
          {latest && (update.available ? <Badge variant="warning">{tx("有新版本 {v}", "New: {v}", { v: latest.version })}</Badge> : <Badge variant="success">{tx("已是最新", "Up to date")}</Badge>)}
          <Button variant="outline" size="sm" disabled={!update.config.feedUrl || changed || !!busy || phase !== "idle"} onClick={() => void run("check", panelUpdateApi.check)}>{busy === "check" ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{tx("检查更新", "Check now")}</Button>
          {update.checkedAt && <span className="text-xs text-muted-foreground">{tx("检查于 {at}", "Checked {at}", { at: formatTimestamp(update.checkedAt) })}</span>}
        </div>
        {!update.config.feedUrl && <p className="text-muted-foreground">{tx("还没有设置更新源。填写发布方提供的地址后保存。", "No update source yet: enter the address your publisher gave you and save.")}</p>}
        {update.checkError && <p className="text-destructive">{tx("检查失败：{message}", "Check failed: {message}", { message: update.checkError })}</p>}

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
            <p className="flex items-center gap-2"><Loader2 className="h-4 w-4 animate-spin" />{tx("正在下载 {v}：{got} / {all}", "Downloading {v}: {got} of {all}", { v: download.version, got: formatBytes(download.bytes), all: formatBytes(download.size) })}</p>
            <Progress value={download.size ? (download.bytes / download.size) * 100 : 0} />
          </div>
        ) : phase === "installing" ? (
          <p className="flex items-center gap-2"><Loader2 className="h-4 w-4 animate-spin" />{tx("正在安装，面板会重启，恢复后页面自动刷新…", "Installing; the panel restarts and this page reloads once it is back…")}</p>
        ) : (
          <>
            {download?.error && <p className="text-destructive">{tx("下载 {v} 失败：{message}", "Downloading {v} failed: {message}", { v: download.version, message: download.error })}</p>}
            {last && <p className={last.state === "failed" ? "text-destructive" : "text-muted-foreground"}>{last.state === "succeeded" ? tx("上次升级：{from} → {to}，{at}", "Last upgrade: {from} → {to}, {at}", { from: last.from || "", to: last.to || "", at: formatTimestamp(last.at) }) : tx("上次升级失败（{at}），仍在运行原版本：{message}", "The last upgrade failed ({at}); the previous release is still running: {message}", { at: formatTimestamp(last.at), message: last.message || "" })}</p>}
            {!update.installed ? (
              <p className="text-muted-foreground">{tx("这台服务器还没有安装升级服务，下次手动升级时会自动装上。", "The upgrade service is not installed yet; the next manual upgrade installs it.")}</p>
            ) : latest && update.available ? (
              <Button disabled={!!busy} onClick={() => void upgrade()}>{busy === "upgrade" ? <Loader2 className="h-4 w-4 animate-spin" /> : <CloudDownload className="h-4 w-4" />}{tx("升级到 {v}", "Upgrade to {v}", { v: latest.version })}</Button>
            ) : null}
          </>
        )}
      </CardContent>
    </Card>
  );
}
