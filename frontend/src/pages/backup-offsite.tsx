import { useCallback, useEffect, useState } from "react";
import { CloudUpload, Download, Pencil, Plus, RefreshCw, ShieldAlert, Trash2 } from "lucide-react";

import { v8Api } from "@/api/v8";
import type { V8BackupOffsiteCopy, V8BackupOffsiteCopyList, V8BackupOffsiteSummary, V8BackupOffsiteTarget, V8BackupOffsiteTargetInput, V8BackupOffsiteTargetList } from "@/api/generated/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { errorMessage } from "@/errors";
import { useI18n, listSep } from "@/i18n";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";

const inputClass = "h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring";
const base = "/api/v8/backups/offsite";

export function useOffsite(refresh: number) {
  const targets = useV8Query<V8BackupOffsiteTargetList>((signal) => v8Api.call("GET", `${base}/targets`, undefined, { signal }), [refresh], { passSignal: true, dedupKey: "backup-offsite-targets" });
  const copies = useV8Query<V8BackupOffsiteCopyList>((signal) => v8Api.call("GET", `${base}/copies`, undefined, { signal }), [refresh], { passSignal: true, dedupKey: "backup-offsite-copies" });
  return { targets, copies };
}

/** The 3-2-1 hint on the overview: backups that exist only on this server. */
export function OffsiteHint({ summary, onNavigate }: { summary?: V8BackupOffsiteSummary; onNavigate: (path: string) => void }) {
  const { tx } = useI18n();
  if (!summary) return null;
  const warnings = summary.warnings || [];
  const none = warnings.includes("no_offsite");
  const panel = warnings.includes("panel_not_offsite");
  const failed = warnings.includes("copies_failed");
  const targetErrors = warnings.filter((item) => item.startsWith("target_error:")).map((item) => item.slice("target_error:".length));
  if (!warnings.length && summary.uploaded > 0 && summary.panelCovered) {
    return <Card className="border-success/30 bg-success/5"><CardContent className="flex flex-wrap items-center gap-2 px-4 py-3 text-sm"><CloudUpload className="h-4 w-4 text-success" />{tx("异地副本 {n} 份，最近一次 {time}", "{n} offsite copies, last {time}", { n: summary.uploaded, time: formatTimestamp(summary.lastUploadAt) })}</CardContent></Card>;
  }
  return <Card className="border-warning/40 bg-warning/10"><CardContent className="flex flex-col gap-3 px-4 py-3 text-sm md:flex-row md:items-center">
    <ShieldAlert className="h-5 w-5 shrink-0 text-warning" />
    <div className="min-w-0 flex-1 space-y-1">
      {warnings.includes("status_unavailable") && <p>{tx("无法读取异地备份状态，请稍后重试。", "Offsite backup status is unavailable; try again.")}</p>}
      {warnings.includes("no_recent_copy") && <p>{tx("尚无最近 24 小时内成功上传到可用目标的副本。", "No copy has been uploaded to an available target in the last 24 hours.")}</p>}
      {none && <p>{tx("备份只保存在面板服务器上：服务器损坏或被入侵时，备份会和它一起丢失。建议添加一个异地存储（对象存储或另一台机器）。", "Backups exist only on the panel server: if it fails or is compromised, they go with it. Add offsite storage (an object store or another machine).")}</p>}
      {panel && <p>{tx("面板自身的灾备包还没有异地副本：重装面板时需要它恢复所有配置。", "The panel's own recovery bundles have no offsite copy yet; reinstalling the panel needs them.")}</p>}
      {failed && <p>{tx("有异地复制失败，请查看「存储」页的复制记录。", "Some offsite copies failed; see the copy list on the Storage page.")}</p>}
      {targetErrors.length > 0 && <p>{tx("异地存储连接失败：{names}", "Offsite storage unreachable: {names}", { names: targetErrors.join(listSep()) })}</p>}
    </div>
    <Button size="sm" variant="outline" onClick={() => onNavigate("/backups/storage")}>{none ? tx("添加异地存储", "Add offsite storage") : tx("查看", "View")}</Button>
  </CardContent></Card>;
}

const emptyDraft: V8BackupOffsiteTargetInput = { name: "", kind: "s3", encrypt: true, scope: "all", panelBackups: true, keepDays: 0, lockDays: 0, enabled: true, pathStyle: false, port: 22 };

function kindLabel(kind: string, tx: (zh: string, en: string) => string) {
  return ({ s3: "S3", sftp: "SFTP", webdav: "WebDAV", onedrive: "OneDrive" } as Record<string, string>)[kind] || kind || tx("未知", "Unknown");
}

function targetWhere(target: V8BackupOffsiteTarget) {
  switch (target.kind) {
    case "s3": return `${target.endpoint} / ${target.bucket}${target.prefix ? `/${target.prefix}` : ""}`;
    case "sftp": return `${target.username}@${target.host}:${target.port || 22} ${target.path}`;
    case "webdav": return `${target.username ? `${target.username} @ ` : ""}${target.endpoint}`;
    case "onedrive": return `${target.account || "OneDrive"} · ${target.path || "/Apps/ServerPanel"}`;
    default: return target.endpoint || target.host || "";
  }
}

type OneDriveLogin = { id: string; userCode: string; verificationUri: string; expiresIn: number; interval: number };

/** Device-code sign-in: the person types the code at Microsoft and approves. */
function OneDriveSignIn({ draft, onSignedIn }: { draft: V8BackupOffsiteTargetInput; onSignedIn: (authorization: string) => void }) {
  const { tx, t } = useI18n();
  const [login, setLogin] = useState<OneDriveLogin>();
  const [state, setState] = useState("");
  const [account, setAccount] = useState("");
  const [error, setError] = useState("");
  const [starting, setStarting] = useState(false);
  useEffect(() => {
    if (!login || state !== "pending") return;
    let stopped = false;
    const timer = window.setInterval(async () => {
      try {
        const result = await v8Api.call<{ state: string; account?: string }>("POST", `${base}/onedrive/login/${encodeURIComponent(login.id)}`);
        if (stopped) return;
        setState(result.state);
        if (result.state === "done") {
          setAccount(result.account || "");
          onSignedIn(login.id);
        }
      } catch (failure) {
        if (!stopped) { setState("failed"); setError(errorMessage(failure, t)); }
      }
    }, Math.max(3, login.interval || 5) * 1000);
    return () => { stopped = true; window.clearInterval(timer); };
  }, [login, state, onSignedIn, t]);
  async function start() {
    setStarting(true);
    setError("");
    try {
      const result = await v8Api.call<{ login: OneDriveLogin }>("POST", `${base}/onedrive/login`, { cloud: draft.cloud || "global", tenant: draft.tenant || "consumers", clientId: draft.clientId || "" });
      setLogin(result.login);
      setState("pending");
      setAccount("");
    } catch (failure) {
      setError(errorMessage(failure, t));
    } finally {
      setStarting(false);
    }
  }
  return <div className="space-y-2 rounded-lg border p-3 sm:col-span-2">
    {state === "done" ? <p className="text-sm text-success">{tx("已登录：{account}。点「测试并保存」完成。", "Signed in as {account}. Choose Test and save to finish.", { account: account || "OneDrive" })}</p> : null}
    {state === "pending" && login ? <div className="space-y-1 text-sm">
      <p>{tx("在任意设备上打开下面的网址，输入代码并同意访问：", "On any device, open the address below, enter the code and approve access:")}</p>
      <p className="flex flex-wrap items-center gap-2"><a className="text-primary underline" href={login.verificationUri} target="_blank" rel="noreferrer noopener">{login.verificationUri}</a><code className="rounded bg-muted px-2 py-1 font-mono text-base tracking-widest">{login.userCode}</code></p>
      <p className="flex items-center gap-1 text-xs text-muted-foreground"><RefreshCw className="h-3 w-3 animate-spin" />{tx("等待你在微软页面确认…", "Waiting for you to approve at Microsoft...")}</p>
    </div> : null}
    {state === "expired" || state === "declined" ? <p className="text-sm text-warning">{state === "expired" ? tx("代码已过期，请重新登录。", "The code expired; sign in again.") : tx("登录被拒绝。", "The sign-in was declined.")}</p> : null}
    {error ? <p role="alert" className="break-all text-sm text-destructive">{error}</p> : null}
    {state !== "pending" && state !== "done" ? <Button size="sm" variant="outline" disabled={starting || !draft.clientId} onClick={() => void start()}>{starting ? <RefreshCw className="h-3.5 w-3.5 animate-spin" /> : <CloudUpload className="h-3.5 w-3.5" />}{draft.id ? tx("重新登录 OneDrive", "Sign in to OneDrive again") : tx("登录 OneDrive", "Sign in to OneDrive")}</Button> : null}
    <p className="text-xs text-muted-foreground">{tx("面板只保存微软给的刷新令牌（加密保存），不经过浏览器，也拿不到你的密码。90 天内没有任何上传会让登录失效，需要重新登录。", "The panel keeps only Microsoft's refresh token (sealed), never through the browser and never your password. If nothing is uploaded for 90 days the sign-in lapses and you sign in again.")}</p>
  </div>;
}

function copyState(state: string, tx: (zh: string, en: string) => string) {
  return ({ pending: tx("等待上传", "Waiting"), uploading: tx("上传中", "Uploading"), deleting: tx("清理中", "Cleaning up"), uploaded: tx("已上传", "Uploaded"), failed: tx("失败", "Failed") } as Record<string, string>)[state] || state;
}

function copyVariant(state: string) {
  return state === "uploaded" ? "success" : state === "failed" ? "danger" : "warning";
}

/** Offsite targets and copies, on the backup center's Storage page. */
export function OffsiteTargets({ refresh, reload, policies }: { refresh: number; reload: () => void; policies: Array<Record<string, unknown>> }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const { targets, copies } = useOffsite(refresh);
  const [draft, setDraft] = useState<V8BackupOffsiteTargetInput | undefined>();
  // A new passphrase is only saved once the person says it is kept outside
  // the panel: losing the panel server would otherwise lose every copy.
  // The confirmation belongs to the passphrase it was given for.
  const [keptPassphrase, setKeptPassphrase] = useState("");
  const passphraseKept = Boolean(draft?.passphrase) && keptPassphrase === draft?.passphrase;
  const passphraseUnconfirmed = Boolean(draft?.encrypt && draft.passphrase && !passphraseKept);
  const [saving, setSaving] = useState(false);
  const [acting, setActing] = useState("");
  const [recoveryCopy, setRecoveryCopy] = useState<V8BackupOffsiteCopy>();
  const [oldPassphrase, setOldPassphrase] = useState("");
  const items = targets.data?.targets || [];
  const copyItems = copies.data?.copies || [];
  const targetName = (id: string) => items.find((item) => item.id === id)?.name || id;

  async function save() {
    if (!draft) return;
    setSaving(true);
    try {
      await v8Api.call("POST", `${base}/targets`, draft);
      toast(tx("异地存储已保存", "Offsite storage saved"), tx("测试写入成功", "Test write succeeded"));
      setDraft(undefined);
      reload();
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  async function test(target: V8BackupOffsiteTarget) {
    setActing(target.id);
    try {
      const result = await v8Api.call<{ target: V8BackupOffsiteTarget }>("POST", `${base}/targets/${encodeURIComponent(target.id)}/test`);
      if (result.target.lastError) toast(tx("连接失败", "Connection failed"), result.target.lastError);
      else toast(tx("连接正常", "Connection works"), target.name);
      reload();
    } catch (error) {
      toast(tx("测试失败", "Test failed"), errorMessage(error, t));
    } finally {
      setActing("");
    }
  }

  async function remove(target: V8BackupOffsiteTarget) {
    const ok = await confirm(tx("移除异地存储「{name}」？已上传的副本会保留在对方存储中（如需一并删除，请在下一步确认）。", "Remove offsite storage \"{name}\"? Uploaded copies stay there (you can delete them in the next step).", { name: target.name }), { destructive: true, confirmLabel: tx("移除", "Remove") });
    if (!ok) return;
    const removeCopies = await confirm(tx("同时删除它上面由面板上传的 {n} 份副本吗？选择「取消」则保留副本。", "Also delete the {n} copies the panel uploaded there? Cancel keeps them.", { n: copyItems.filter((item) => item.targetId === target.id && item.state === "uploaded").length }), { destructive: true, confirmLabel: tx("删除副本", "Delete copies") });
    setActing(target.id);
    try {
      await v8Api.call("DELETE", `${base}/targets/${encodeURIComponent(target.id)}`, { removeCopies });
      toast(tx("已移除", "Removed"), target.name);
      reload();
    } catch (error) {
      toast(tx("移除失败", "Remove failed"), errorMessage(error, t));
    } finally {
      setActing("");
    }
  }

  async function retry(item: V8BackupOffsiteCopy) {
    setActing(item.id);
    try {
      await v8Api.call("POST", `${base}/copies/${encodeURIComponent(item.id)}/retry`);
      toast(tx("已重新排队", "Queued again"), item.name);
      reload();
    } catch (error) {
      toast(tx("重试失败", "Retry failed"), errorMessage(error, t));
    } finally {
      setActing("");
    }
  }

  async function fetchBack(item: V8BackupOffsiteCopy, passphrase?: string) {
    setActing(item.id);
    try {
      await v8Api.call("POST", `${base}/copies/${encodeURIComponent(item.id)}/fetch`, passphrase ? { passphrase } : undefined);
      setRecoveryCopy(undefined);
      setOldPassphrase("");
      toast(tx("已从异地取回", "Fetched back"), tx("校验通过，归档可以恢复了", "Checksum matches; the archive can be restored"));
      reload();
    } catch (error) {
      if ((error as { body?: { code?: string } })?.body?.code === "OFFSITE_PASSPHRASE_REQUIRED") {
        setRecoveryCopy(item);
        setOldPassphrase("");
      }
      toast(tx("取回失败", "Fetch failed"), errorMessage(error, t));
    } finally {
      setActing("");
    }
  }

  const set = (patch: Partial<V8BackupOffsiteTargetInput>) => setDraft((value) => ({ ...(value || emptyDraft), ...patch }));
  const editing = Boolean(draft?.id);
  const kind = draft?.kind || "s3";
  const signedIn = Boolean(draft?.authorization) || Boolean(editing && (draft as V8BackupOffsiteTarget | undefined)?.hasSecret);
  const onSignedIn = useCallback((authorization: string) => setDraft((value) => value ? { ...value, authorization } : value), []);

  return <>
    {confirmDialog}
    <Card>
      <CardHeader className="flex flex-row items-start justify-between gap-3 space-y-0">
        <div>
          <CardTitle className="flex items-center gap-2"><CloudUpload className="h-4 w-4 text-primary" />{tx("异地存储", "Offsite storage")}</CardTitle>
          <CardDescription>{tx("备份完成后自动复制一份到对象存储（腾讯云 COS、阿里云 OSS、MinIO、Cloudflare R2 等 S3 兼容服务）、另一台机器（SFTP）、WebDAV 网盘或 NAS（坚果云、Nextcloud、群晖等）或 OneDrive。面板服务器损坏时，可以从这里取回。", "Finished backups are copied to an S3-compatible object store (Tencent COS, Aliyun OSS, MinIO, Cloudflare R2 ...), another machine over SFTP, a WebDAV drive or NAS (Nextcloud, Synology ...) or OneDrive, so they survive the panel server.")}</CardDescription>
        </div>
        <Button size="sm" onClick={() => setDraft({ ...emptyDraft })}><Plus className="h-4 w-4" />{tx("添加", "Add")}</Button>
      </CardHeader>
      <CardContent className="space-y-3">
        {targets.error && <p role="alert" className="text-sm text-destructive">{errorMessage(targets.error, t)}</p>}
        {items.map((target) => <div key={target.id} className="flex flex-col gap-2 rounded-lg border p-3 md:flex-row md:items-center">
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2"><span className="font-medium">{target.name}</span><Badge variant="secondary">{kindLabel(target.kind, tx)}</Badge>{target.encrypt && <Badge variant="secondary">{tx("加密", "Encrypted")}</Badge>}{target.panelBackups && <Badge variant="secondary">{tx("含面板灾备包", "Panel bundles")}</Badge>}{!target.enabled && <Badge variant="warning">{tx("已停用", "Disabled")}</Badge>}{target.lastError ? <Badge variant="danger">{tx("连接失败", "Unreachable")}</Badge> : <Badge variant="success">{tx("正常", "OK")}</Badge>}</div>
            <p className="mt-1 truncate text-xs text-muted-foreground">{targetWhere(target)} · {target.scope === "all" ? tx("复制所有新备份", "every new backup") : target.scope === "policies" ? tx("复制所选策略的备份", "backups of chosen policies") : tx("仅手动复制", "manual only")} · {target.keepDays ? tx("保留 {n} 天", "keep {n} days", { n: target.keepDays }) : tx("随本地保留策略", "follows local retention")}{target.lockDays ? ` · ${target.lockMode === "compliance" ? tx("合规锁定 {n} 天", "compliance lock {n} days", { n: target.lockDays }) : tx("治理锁定 {n} 天", "governance lock {n} days", { n: target.lockDays })}` : ""}</p>
            {target.lastError && <p className="mt-1 break-all text-xs text-destructive">{target.lastError}</p>}
            {target.kind === "sftp" && target.hostKey && <p className="mt-1 break-all font-mono text-micro text-muted-foreground">{tx("服务器指纹", "Server key")} {target.hostKey}</p>}
          </div>
          <div className="flex flex-wrap gap-1">
            <Button size="sm" variant="ghost" onClick={() => void test(target)} disabled={acting === target.id}><RefreshCw className={`h-3.5 w-3.5 ${acting === target.id ? "animate-spin" : ""}`} />{tx("测试", "Test")}</Button>
            <Button size="sm" variant="ghost" onClick={() => setDraft({ ...target, id: target.id })}><Pencil className="h-3.5 w-3.5" />{tx("编辑", "Edit")}</Button>
            <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" aria-label={tx("移除", "Remove")} onClick={() => void remove(target)} disabled={acting === target.id}><Trash2 className="h-3.5 w-3.5" /></Button>
          </div>
        </div>)}
        {!items.length && !targets.loading && <p className="py-6 text-center text-sm text-muted-foreground">{tx("还没有异地存储。", "No offsite storage yet.")}</p>}
      </CardContent>
    </Card>

    <Card>
      <CardHeader><CardTitle className="text-base">{tx("复制记录", "Copies")}</CardTitle><CardDescription>{tx("失败的复制会自动重试（间隔逐渐拉长），连续失败后会通知你。本地归档丢失时可以「取回」。", "Failed copies are retried with growing intervals and you are notified when they keep failing. Fetch a copy back when the local archive is lost.")}</CardDescription></CardHeader>
      <CardContent>
        {copyItems.length ? <ul className="divide-y rounded-xl border">{copyItems.slice(0, 50).map((item) => <li key={item.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-sm">
          <div className="min-w-0 flex-1 basis-60">
            <div className="flex flex-wrap items-center gap-2"><span className="truncate font-medium" title={item.remoteKey}>{item.kind === "panel" ? tx("面板灾备包", "Panel bundle") : item.name}</span><Badge variant={item.state === "uploaded" && item.error ? "warning" : copyVariant(item.state)}>{item.state === "uploaded" && item.error ? tx("远端复核未通过", "Remote verification failed") : copyState(item.state, tx)}</Badge></div>
            <p className="truncate text-xs text-muted-foreground">{targetName(item.targetId)} · {item.remoteKey}{item.size ? ` · ${formatBytes(item.size)}` : ""} · {formatTimestamp(item.uploadedAt || item.updatedAt)}</p>
            {item.error && <p className="break-all text-xs text-destructive">{item.error}{item.nextAttemptAt ? ` · ${tx("下次重试", "next retry")} ${formatTimestamp(item.nextAttemptAt)}` : ""}</p>}
          </div>
          <div className="flex gap-1">
            {(item.state !== "uploaded" || item.error) && <Button size="sm" variant="ghost" onClick={() => void retry(item)} disabled={acting === item.id || item.state === "uploading" || item.state === "deleting"}><RefreshCw className="h-3.5 w-3.5" />{tx("重试", "Retry")}</Button>}
            {item.state === "uploaded" && item.kind === "artifact" && <Button size="sm" variant="ghost" onClick={() => void fetchBack(item)} disabled={acting === item.id}><Download className="h-3.5 w-3.5" />{tx("取回", "Fetch")}</Button>}
          </div>
        </li>)}</ul> : <p className="py-6 text-center text-sm text-muted-foreground">{tx("暂无复制记录", "No copies yet")}</p>}
      </CardContent>
    </Card>

    <Dialog open={Boolean(recoveryCopy)} onOpenChange={(open) => { if (!open && !acting) { setRecoveryCopy(undefined); setOldPassphrase(""); } }}>
      <DialogContent className="max-w-md">
        <DialogHeader><DialogTitle>{tx("使用旧口令取回", "Fetch with a historical passphrase")}</DialogTitle><DialogDescription>{recoveryCopy?.name}</DialogDescription></DialogHeader>
        <DialogBody><label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("备份加密时的口令", "Passphrase used for this backup")}</span><Input className={`w-auto ${inputClass}`} type="password" value={oldPassphrase} onChange={(event) => setOldPassphrase(event.target.value)} autoComplete="off" /></label></DialogBody>
        <DialogFooter><Button variant="outline" disabled={Boolean(acting)} onClick={() => { setRecoveryCopy(undefined); setOldPassphrase(""); }}>{tx("取消", "Cancel")}</Button><Button disabled={!oldPassphrase || Boolean(acting)} onClick={() => recoveryCopy && void fetchBack(recoveryCopy, oldPassphrase)}>{tx("取回", "Fetch")}</Button></DialogFooter>
      </DialogContent>
    </Dialog>

    <Dialog open={Boolean(draft)} onOpenChange={(open) => { if (!open && !saving) setDraft(undefined); }}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{editing ? tx("编辑异地存储", "Edit offsite storage") : tx("添加异地存储", "Add offsite storage")}</DialogTitle>
          <DialogDescription>{tx("保存前会写入并删除一个测试文件，确认设置可用。密钥加密保存，不会再显示；留空表示不修改。", "A test file is written and deleted before saving. Secrets are stored encrypted and never shown again; leave them empty to keep them.")}</DialogDescription>
        </DialogHeader>
        {draft && <DialogBody className="space-y-3 text-sm">
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1"><span className="text-muted-foreground">{tx("名称", "Name")}</span><Input className={`w-auto ${inputClass}`} value={draft.name} onChange={(event) => set({ name: event.target.value })} placeholder={tx("例如 腾讯云 COS", "e.g. Tencent COS")} /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("类型", "Type")}</span><Select className={`w-auto ${inputClass}`} value={draft.kind} disabled={editing} onChange={(event) => set({ kind: event.target.value, ...(event.target.value === "s3" ? {} : { lockDays: 0, lockMode: undefined }), ...(event.target.value === "onedrive" ? { tenant: draft.tenant || "consumers", cloud: draft.cloud || "global" } : {}) })}><option value="s3">{tx("对象存储（S3 兼容）", "Object storage (S3-compatible)")}</option><option value="sftp">{tx("另一台机器（SFTP）", "Another machine (SFTP)")}</option><option value="webdav">{tx("WebDAV（网盘、NAS）", "WebDAV (cloud drive, NAS)")}</option><option value="onedrive">OneDrive</option></Select></label>
          </div>
          {kind === "webdav" && <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{tx("WebDAV 文件夹地址", "WebDAV folder address")}</span><Input className={`w-auto ${inputClass}`} value={draft.endpoint || ""} onChange={(event) => set({ endpoint: event.target.value })} placeholder="https://dav.jianguoyun.com/dav/server-panel" /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("用户名", "User name")}</span><Input className={`w-auto ${inputClass}`} value={draft.username || ""} onChange={(event) => set({ username: event.target.value })} autoComplete="off" /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("密码或应用密码", "Password or app password")}</span><Input className={`w-auto ${inputClass}`} type="password" value={draft.password || ""} onChange={(event) => set({ password: event.target.value })} autoComplete="new-password" placeholder={editing ? tx("留空不修改", "Leave empty to keep") : ""} /></label>
            <p className="text-xs text-muted-foreground sm:col-span-2">{tx("坚果云、Nextcloud 等请使用「应用密码」。带密码时地址必须是 https。上传先写临时文件，完成后才改成正式文件名。", "For Nextcloud and similar services use an app password. With a password the address must be https. Uploads go to a temporary name and are renamed only when complete.")}</p>
          </div>}
          {kind === "onedrive" && <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1"><span className="text-muted-foreground">{tx("账号类型", "Account type")}</span><Select className={`w-auto ${inputClass}`} value={draft.tenant || "consumers"} onChange={(event) => set({ tenant: event.target.value, authorization: undefined })}><option value="consumers">{tx("个人 Microsoft 账号", "Personal Microsoft account")}</option><option value="organizations">{tx("工作或学校账号（Microsoft 365）", "Work or school account (Microsoft 365)")}</option></Select></label>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("区域", "Cloud")}</span><Select className={`w-auto ${inputClass}`} value={draft.cloud || "global"} onChange={(event) => set({ cloud: event.target.value, authorization: undefined })}><option value="global">{tx("国际版", "Global")}</option><option value="china">{tx("世纪互联（中国）", "21Vianet (China)")}</option></Select></label>
            <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{tx("应用（客户端）ID", "Application (client) ID")}</span><Input className={`w-auto ${inputClass} font-mono`} value={draft.clientId || ""} onChange={(event) => set({ clientId: event.target.value.trim(), authorization: undefined })} placeholder="00000000-0000-0000-0000-000000000000" autoComplete="off" /></label>
            <p className="text-xs text-muted-foreground sm:col-span-2">{tx("在 Azure 门户「应用注册」里新建一个应用：支持的账户类型选包含个人账号的那项，在「身份验证」里打开「允许公共客户端流」，API 权限加 Microsoft Graph 委托权限 Files.ReadWrite 和 offline_access。不需要客户端密码。", "Register an app in the Azure portal (App registrations): pick an account type that includes personal accounts, turn on \"Allow public client flows\" under Authentication, and add the Microsoft Graph delegated permissions Files.ReadWrite and offline_access. No client secret is needed.")}</p>
            <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{tx("OneDrive 里的文件夹", "Folder in OneDrive")}</span><Input className={`w-auto ${inputClass}`} value={draft.path || ""} onChange={(event) => set({ path: event.target.value })} placeholder="/Apps/ServerPanel" /></label>
            <OneDriveSignIn draft={draft} onSignedIn={onSignedIn} />
            <p className="text-xs text-muted-foreground sm:col-span-2">{tx("OneDrive 需要先知道文件大小，所以每份副本会先在面板服务器上暂存一份再上传，请留出与最大备份相当的空间。", "OneDrive needs the size up front, so each copy is staged on the panel server before upload; leave room for your largest backup.")}</p>
          </div>}
          {kind === "s3" ? <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{tx("服务地址（Endpoint）", "Endpoint")}</span><Input className={`w-auto ${inputClass}`} value={draft.endpoint || ""} onChange={(event) => set({ endpoint: event.target.value })} placeholder="https://cos.ap-shanghai.myqcloud.com" /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("存储桶", "Bucket")}</span><Input className={`w-auto ${inputClass}`} value={draft.bucket || ""} onChange={(event) => set({ bucket: event.target.value })} /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("地域（可选）", "Region (optional)")}</span><Input className={`w-auto ${inputClass}`} value={draft.region || ""} onChange={(event) => set({ region: event.target.value })} placeholder="ap-shanghai" /></label>
            <label className="space-y-1"><span className="text-muted-foreground">Access Key</span><Input className={`w-auto ${inputClass}`} value={draft.accessKey || ""} onChange={(event) => set({ accessKey: event.target.value })} autoComplete="off" /></label>
            <label className="space-y-1"><span className="text-muted-foreground">Secret Key</span><Input className={`w-auto ${inputClass}`} type="password" value={draft.secretKey || ""} onChange={(event) => set({ secretKey: event.target.value })} autoComplete="new-password" placeholder={editing ? tx("留空不修改", "Leave empty to keep") : ""} /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("目录前缀（可选）", "Prefix (optional)")}</span><Input className={`w-auto ${inputClass}`} value={draft.prefix || ""} onChange={(event) => set({ prefix: event.target.value })} placeholder="server-panel" /></label>
            <label className="flex items-center gap-2 pt-6"><Checkbox checked={Boolean(draft.pathStyle)} onChange={(event) => set({ pathStyle: event.target.checked })} />{tx("路径风格（MinIO 通常需要）", "Path-style (MinIO usually needs it)")}</label>
          </div> : kind === "sftp" ? <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1"><span className="text-muted-foreground">{tx("主机", "Host")}</span><Input className={`w-auto ${inputClass}`} value={draft.host || ""} onChange={(event) => set({ host: event.target.value })} placeholder="backup.example.com" /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("端口", "Port")}</span><Input className={`w-auto ${inputClass}`} type="number" min={1} max={65535} value={draft.port || 22} onChange={(event) => set({ port: Number(event.target.value) })} /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("用户", "User")}</span><Input className={`w-auto ${inputClass}`} value={draft.username || ""} onChange={(event) => set({ username: event.target.value })} /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("目录", "Folder")}</span><Input className={`w-auto ${inputClass}`} value={draft.path || ""} onChange={(event) => set({ path: event.target.value })} placeholder="/backup/server-panel" /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("密码", "Password")}</span><Input className={`w-auto ${inputClass}`} type="password" value={draft.password || ""} onChange={(event) => set({ password: event.target.value })} autoComplete="new-password" placeholder={editing ? tx("留空不修改", "Leave empty to keep") : ""} /></label>
            <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{tx("或私钥（不支持带口令的私钥）", "Or a private key (no passphrase)")}</span><Textarea className="min-h-20 w-full rounded-md border bg-background px-3 py-2 font-mono text-xs" value={draft.privateKey || ""} onChange={(event) => set({ privateKey: event.target.value })} placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" /></label>
            <p className="text-xs text-muted-foreground sm:col-span-2">{tx("首次保存时记录服务器指纹，之后指纹变化会拒绝连接，防止备份被发到冒充的服务器。", "The server's key is recorded on first save; later connections to a different key are refused.")}</p>
          </div> : null}
          <div className="space-y-2 rounded-lg border p-3">
            <label className="flex items-center gap-2"><Checkbox checked={draft.encrypt} onChange={(event) => set({ encrypt: event.target.checked })} />{tx("加密副本（推荐）", "Encrypt copies (recommended)")}</label>
            {draft.encrypt && <><Input className={`w-auto ${inputClass}`} type="password" value={draft.passphrase || ""} onChange={(event) => set({ passphrase: event.target.value })} autoComplete="new-password" placeholder={editing && (draft as V8BackupOffsiteTarget).hasPassphrase ? tx("已设置口令，留空不修改", "Passphrase set; leave empty to keep") : tx("加密口令，至少 8 个字符", "Passphrase, at least 8 characters")} />
            <p className="text-xs text-warning">{tx("请另外妥善保存口令：面板服务器丢失后，只能用它解密副本（server-panelctl backup decrypt 或 panel-restore.sh）。", "Keep the passphrase somewhere else: after losing the panel server it is the only way to decrypt the copies (server-panelctl backup decrypt or panel-restore.sh).")}</p>
            {draft.passphrase ? <label className="flex items-start gap-2 rounded-md border border-warning/40 bg-warning/10 p-2 text-xs"><Checkbox className="mt-0.5" checked={passphraseKept} onChange={(event) => setKeptPassphrase(event.target.checked ? draft.passphrase || "" : "")} /><span>{tx("我已把这个口令记在面板以外的地方（密码管理器或纸面）。面板找不回它，丢了口令，异地副本就无法恢复。", "I have stored this passphrase outside the panel (a password manager or on paper). The panel cannot recover it; without it the off-site copies cannot be restored.")}</span></label> : null}</>}
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1"><span className="text-muted-foreground">{tx("自动复制", "Copy automatically")}</span><Select className={`w-auto ${inputClass}`} value={draft.scope || "all"} onChange={(event) => set({ scope: event.target.value })}><option value="all">{tx("所有新备份", "Every new backup")}</option><option value="policies">{tx("所选策略的备份", "Backups of chosen policies")}</option><option value="manual">{tx("不自动，仅手动", "Manual only")}</option></Select></label>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("异地保留天数（0 = 随本地）", "Keep days (0 = follow local)")}</span><Input className={`w-auto ${inputClass}`} type="number" min={0} max={3650} value={draft.keepDays || 0} onChange={(event) => set({ keepDays: Number(event.target.value) })} /></label>
          </div>
          {draft.kind === "s3" && <div className="space-y-2 rounded-lg border p-3">
            <label className="flex items-center gap-2"><Checkbox checked={(draft.lockDays || 0) > 0} onChange={(event) => set({ lockDays: event.target.checked ? 30 : 0, lockMode: event.target.checked ? draft.lockMode || "governance" : undefined })} />{tx("不可删除（对象锁定，防勒索）", "Undeletable (Object Lock, against ransomware)")}</label>
            {(draft.lockDays || 0) > 0 && <><div className="grid gap-3 sm:grid-cols-2">
              <label className="space-y-1"><span className="text-muted-foreground">{tx("锁定天数", "Lock days")}</span><Input className={`w-auto ${inputClass}`} type="number" min={1} max={3650} value={draft.lockDays || 1} onChange={(event) => set({ lockDays: Math.max(1, Number(event.target.value) || 1) })} /></label>
              <label className="space-y-1"><span className="text-muted-foreground">{tx("模式", "Mode")}</span><Select className={`w-auto ${inputClass}`} value={draft.lockMode || "governance"} onChange={(event) => set({ lockMode: event.target.value })}><option value="governance">{tx("治理：有特殊权限的账号仍可删除", "Governance: accounts with the bypass permission can still delete")}</option><option value="compliance">{tx("合规：到期前任何人都删不掉", "Compliance: nobody can delete before it ends")}</option></Select></label>
            </div>
            <p className="text-xs text-muted-foreground">{tx("每个副本上传后在这段时间内不能被删除或覆盖，即使面板或存储密钥被盗也一样；到期前面板也不会清理它（存储费用照算）。存储桶必须在创建时开启对象锁定（会同时开启版本控制），保存时会检查。只影响之后上传的副本。", "Each copy cannot be deleted or overwritten for this long after upload, even with a stolen panel or storage key; the panel does not clean it up before then (it is still billed). The bucket must have Object Lock turned on when it was created (which also turns on versioning); saving checks it. Only copies uploaded from now on are locked.")}</p>
            {draft.lockMode === "compliance" && <p className="text-xs text-warning">{tx("合规模式无法提前解除，连云账号的主账号也不行；建议先用治理模式和较短天数试用。", "Compliance mode cannot be lifted early, not even by the cloud account's root user; try governance mode with a few days first.")}</p>}</>}
          </div>}
          {draft.scope === "policies" && <div className="space-y-1 rounded-lg border p-3">{policies.length ? policies.map((policy) => { const id = String(policy.id); const checked = (draft.policyIds || []).includes(id); return <label key={id} className="flex items-center gap-2"><Checkbox checked={checked} onChange={(event) => set({ policyIds: event.target.checked ? [...(draft.policyIds || []), id] : (draft.policyIds || []).filter((item) => item !== id) })} />{String(policy.name)}</label>; }) : <p className="text-xs text-muted-foreground">{tx("还没有备份策略", "No backup policies yet")}</p>}</div>}
          <label className="flex items-center gap-2"><Checkbox checked={draft.panelBackups} onChange={(event) => set({ panelBackups: event.target.checked })} />{tx("同时复制面板自身的每日灾备包（重装面板时用它恢复全部配置）", "Also copy the panel's daily recovery bundles (used to restore everything after a reinstall)")}</label>
          <label className="flex items-center gap-2"><Checkbox checked={draft.enabled} onChange={(event) => set({ enabled: event.target.checked })} />{tx("启用", "Enabled")}</label>
        </DialogBody>}
        <DialogFooter>
          <Button variant="outline" onClick={() => setDraft(undefined)} disabled={saving}>{tx("取消", "Cancel")}</Button>
          <Button onClick={() => void save()} disabled={saving || !draft?.name || passphraseUnconfirmed || (kind === "onedrive" && !signedIn)} title={passphraseUnconfirmed ? tx("请先确认口令已另外保存", "Confirm the passphrase is stored elsewhere first") : undefined}>{saving ? <RefreshCw className="h-4 w-4 animate-spin" /> : null}{tx("测试并保存", "Test and save")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </>;
}

/** Copies of one archive, and sending it to a target by hand. */
export function ArtifactOffsite({ artifactId, refresh, reload }: { artifactId: string; refresh: number; reload: () => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const { targets, copies } = useOffsite(refresh);
  const [targetId, setTargetId] = useState("");
  const [busy, setBusy] = useState(false);
  const items = targets.data?.targets || [];
  const mine = (copies.data?.copies || []).filter((item) => item.kind === "artifact" && item.ref === artifactId);
  if (!items.length) return null;
  async function send() {
    const chosen = targetId || items[0]?.id;
    if (!chosen) return;
    setBusy(true);
    try {
      await v8Api.call("POST", `/api/v8/backups/artifacts/${encodeURIComponent(artifactId)}/offsite`, { targetId: chosen });
      toast(tx("已加入复制队列", "Queued for copying"), items.find((item) => item.id === chosen)?.name || chosen);
      reload();
    } catch (error) {
      toast(tx("复制失败", "Copy failed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  return <div className="space-y-2 sm:col-span-2 lg:col-span-3">
    <p className="text-xs text-muted-foreground">{tx("异地副本", "Offsite copies")}</p>
    {mine.length ? <div className="flex flex-wrap gap-2">{mine.map((item) => <Badge key={item.id} variant={copyVariant(item.state)}>{items.find((target) => target.id === item.targetId)?.name || item.targetId} · {copyState(item.state, tx)}</Badge>)}</div> : <p className="text-sm text-muted-foreground">{tx("还没有异地副本", "No offsite copy yet")}</p>}
    <div className="flex flex-wrap gap-2"><Select className={`${inputClass} w-auto`} value={targetId || items[0]?.id} onChange={(event) => setTargetId(event.target.value)}>{items.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}</Select><Button size="sm" variant="outline" onClick={() => void send()} disabled={busy}><CloudUpload className="h-3.5 w-3.5" />{tx("复制到异地", "Copy offsite")}</Button></div>
  </div>;
}
