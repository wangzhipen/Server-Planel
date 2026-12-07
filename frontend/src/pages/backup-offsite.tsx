import { ErrorNotice } from "@/components/error-notice";
import "@/i18n/pages/backup-polish";
import { EmptyState } from "@/components/ui/states";
import "@/i18n/pages/backup-offsite";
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
import "@/i18n/pages/pages-backup-offsite";

const inputClass = "h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring";
const base = "/api/v8/backups/offsite";

export function useOffsite(refresh: number) {
  const targets = useV8Query<V8BackupOffsiteTargetList>((signal) => v8Api.call("GET", `${base}/targets`, undefined, { signal }), [refresh], { passSignal: true, dedupKey: "backup-offsite-targets" });
  const copies = useV8Query<V8BackupOffsiteCopyList>((signal) => v8Api.call("GET", `${base}/copies`, undefined, { signal }), [refresh], { passSignal: true, dedupKey: "backup-offsite-copies" });
  return { targets, copies };
}

/** The 3-2-1 hint on the overview: backups that exist only on this server. */
export function OffsiteHint({ summary, onNavigate }: { summary?: V8BackupOffsiteSummary; onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  if (!summary) return null;
  const warnings = summary.warnings || [];
  const none = warnings.includes("no_offsite");
  const panel = warnings.includes("panel_not_offsite");
  const failed = warnings.includes("copies_failed");
  const targetErrors = warnings.filter((item) => item.startsWith("target_error:")).map((item) => item.slice("target_error:".length));
  if (!warnings.length && summary.uploaded > 0 && summary.panelCovered) {
    return <Card className="border-success/30 bg-success/5"><CardContent className="flex flex-wrap items-center gap-2 px-4 py-3 text-sm"><CloudUpload className="h-4 w-4 text-success" />{t("pagesBackupOffsite.offsiteCopiesLast", { n: summary.uploaded, time: formatTimestamp(summary.lastUploadAt) })}</CardContent></Card>;
  }
  return <Card className="border-warning/40 bg-warning/10"><CardContent className="flex flex-col gap-3 px-4 py-3 text-sm md:flex-row md:items-center">
    <ShieldAlert className="h-5 w-5 shrink-0 text-warning" />
    <div className="min-w-0 flex-1 space-y-1">
      {warnings.includes("status_unavailable") && <p>{t("pagesBackupOffsite.offsiteBackupStatusIs")}</p>}
      {warnings.includes("no_recent_copy") && <p>{t("pagesBackupOffsite.noCopyHasBeen")}</p>}
      {none && <p>{t("pagesBackupOffsite.backupsExistOnlyOn")}</p>}
      {panel && <p>{t("pagesBackupOffsite.thePanelSOwn")}</p>}
      {failed && <p>{t("pagesBackupOffsite.someOffsiteCopiesFailed")}</p>}
      {targetErrors.length > 0 && <p>{t("pagesBackupOffsite.offsiteStorageUnreachable", { names: targetErrors.join(listSep()) })}</p>}
    </div>
    <Button size="sm" variant="outline" onClick={() => onNavigate("/backups/storage")}>{none ? t("pagesBackupOffsite.addOffsiteStorage") : t("pagesBackupOffsite.view")}</Button>
  </CardContent></Card>;
}

const emptyDraft: V8BackupOffsiteTargetInput = { name: "", kind: "s3", encrypt: true, scope: "all", panelBackups: true, keepDays: 0, lockDays: 0, enabled: true, pathStyle: false, port: 22 };

function kindLabel(kind: string, t: (key: string) => string) {
  return ({ s3: "S3", sftp: "SFTP", webdav: "WebDAV", onedrive: "OneDrive" } as Record<string, string>)[kind] || kind || t("backupOffsite.unknown");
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
  const { t } = useI18n();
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
    {state === "done" ? <p className="text-sm text-success">{t("backupOffsite.signedAccountChooseTest",  { account: account || "OneDrive" })}</p> : null}
    {state === "pending" && login ? <div className="space-y-1 text-sm">
      <p>{t("backupOffsite.anyDeviceOpenAddress")}</p>
      <p className="flex flex-wrap items-center gap-2"><a className="text-primary underline" href={login.verificationUri} target="_blank" rel="noreferrer noopener">{login.verificationUri}</a><code className="rounded bg-muted px-2 py-1 font-mono text-base tracking-widest">{login.userCode}</code></p>
      <p className="flex items-center gap-1 text-xs text-muted-foreground"><RefreshCw className="h-3 w-3 animate-spin" />{t("backupOffsite.waitingYouApproveMicrosoft")}</p>
    </div> : null}
    {state === "expired" || state === "declined" ? <p className="text-sm text-warning">{state === "expired" ? t("backupOffsite.codeExpiredSignAgain") : t("backupOffsite.signWasDeclined")}</p> : null}
    {error ? <p role="alert" className="break-all text-sm text-destructive">{error}</p> : null}
    {state !== "pending" && state !== "done" ? <Button size="sm" variant="outline" disabled={starting || !draft.clientId} onClick={() => void start()}>{starting ? <RefreshCw className="h-3.5 w-3.5 animate-spin" /> : <CloudUpload className="h-3.5 w-3.5" />}{draft.id ? t("backupOffsite.signOnedriveAgain") : t("backupOffsite.signOnedrive")}</Button> : null}
    <p className="text-xs text-muted-foreground">{t("backupOffsite.panelKeepsOnlyMicrosoft")}</p>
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
      toast(t("pagesBackupOffsite.offsiteStorageSaved"), t("pagesBackupOffsite.testWriteSucceeded"));
      setDraft(undefined);
      reload();
    } catch (error) {
      toast(t("pagesBackupOffsite.saveFailed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  async function test(target: V8BackupOffsiteTarget) {
    setActing(target.id);
    try {
      const result = await v8Api.call<{ target: V8BackupOffsiteTarget }>("POST", `${base}/targets/${encodeURIComponent(target.id)}/test`);
      if (result.target.lastError) toast(t("pagesBackupOffsite.connectionFailed"), result.target.lastError);
      else toast(t("pagesBackupOffsite.connectionWorks"), target.name);
      reload();
    } catch (error) {
      toast(t("pagesBackupOffsite.testFailed"), errorMessage(error, t));
    } finally {
      setActing("");
    }
  }

  async function remove(target: V8BackupOffsiteTarget) {
    // No uploaded copies there: asking whether to delete "0 copies" is a
    // question with no answer. While the list has not loaded, ask anyway.
    const uploaded = copyItems.filter((item) => item.targetId === target.id && item.state === "uploaded").length;
    const none = Boolean(copies.data) && !uploaded;
    const ok = await confirm(none ? t("backupPolish.offsiteRemoveEmpty", { name: target.name }) : t("pagesBackupOffsite.removeOffsiteStorageUploaded", { name: target.name }), { destructive: true, confirmLabel: t("pagesBackupOffsite.remove") });
    if (!ok) return;
    const removeCopies = none ? false : await confirm(t("pagesBackupOffsite.alsoDeleteTheCopies", { n: uploaded }), { destructive: true, confirmLabel: t("pagesBackupOffsite.deleteCopies") });
    setActing(target.id);
    try {
      await v8Api.call("DELETE", `${base}/targets/${encodeURIComponent(target.id)}`, { removeCopies });
      toast(t("pagesBackupOffsite.removed"), target.name);
      reload();
    } catch (error) {
      toast(t("pagesBackupOffsite.removeFailed"), errorMessage(error, t));
    } finally {
      setActing("");
    }
  }

  async function retry(item: V8BackupOffsiteCopy) {
    setActing(item.id);
    try {
      await v8Api.call("POST", `${base}/copies/${encodeURIComponent(item.id)}/retry`);
      toast(t("pagesBackupOffsite.queuedAgain"), item.name);
      reload();
    } catch (error) {
      toast(t("pagesBackupOffsite.retryFailed"), errorMessage(error, t));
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
      toast(t("pagesBackupOffsite.fetchedBack"), t("pagesBackupOffsite.checksumMatchesTheArchive"));
      reload();
    } catch (error) {
      if ((error as { body?: { code?: string } })?.body?.code === "OFFSITE_PASSPHRASE_REQUIRED") {
        setRecoveryCopy(item);
        setOldPassphrase("");
      }
      toast(t("pagesBackupOffsite.fetchFailed"), errorMessage(error, t));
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
          <CardTitle className="flex items-center gap-2"><CloudUpload className="h-4 w-4 text-primary" />{t("pagesBackupOffsite.offsiteStorage")}</CardTitle>
          <CardDescription>{t("backupOffsite.finishedBackupsAreCopied")}</CardDescription>
        </div>
        <Button size="sm" onClick={() => setDraft({ ...emptyDraft })}><Plus className="h-4 w-4" />{t("pagesBackupOffsite.add")}</Button>
      </CardHeader>
      <CardContent className="space-y-3">
        {targets.error && <ErrorNotice error={targets.error} onRetry={targets.reload} compact />}
        {items.map((target) => <div key={target.id} className="flex flex-col gap-2 rounded-lg border p-3 md:flex-row md:items-center">
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2"><span className="font-medium">{target.name}</span><Badge variant="secondary">{kindLabel(target.kind, t)}</Badge>{target.encrypt && <Badge variant="secondary">{t("pagesBackupOffsite.encrypted")}</Badge>}{target.panelBackups && <Badge variant="secondary">{t("pagesBackupOffsite.panelBundles")}</Badge>}{!target.enabled && <Badge variant="warning">{t("pagesBackupOffsite.disabled")}</Badge>}{target.lastError ? <Badge variant="danger">{t("pagesBackupOffsite.unreachable")}</Badge> : <Badge variant="success">{t("pagesBackupOffsite.ok")}</Badge>}</div>
            <p className="mt-1 truncate text-xs text-muted-foreground">{targetWhere(target)} · {target.scope === "all" ? t("pagesBackupOffsite.everyNewBackup") : target.scope === "policies" ? t("pagesBackupOffsite.backupsOfChosenPolicies") : t("pagesBackupOffsite.manualOnly")} · {target.keepDays ? t("pagesBackupOffsite.keepDays", { n: target.keepDays }) : t("pagesBackupOffsite.followsLocalRetention")}{target.lockDays ? ` · ${target.lockMode === "compliance" ? t("pagesBackupOffsite.complianceLockDays", { n: target.lockDays }) : t("pagesBackupOffsite.governanceLockDays", { n: target.lockDays })}` : ""}</p>
            {target.lastError && <p className="mt-1 break-all text-xs text-destructive">{target.lastError}</p>}
            {target.kind === "sftp" && target.hostKey && <p className="mt-1 break-all font-mono text-micro text-muted-foreground">{t("pagesBackupOffsite.serverKey")} {target.hostKey}</p>}
          </div>
          <div className="flex flex-wrap gap-1">
            <Button size="sm" variant="ghost" onClick={() => void test(target)} disabled={acting === target.id}><RefreshCw className={`h-3.5 w-3.5 ${acting === target.id ? "animate-spin" : ""}`} />{t("pagesBackupOffsite.test")}</Button>
            <Button size="sm" variant="ghost" onClick={() => setDraft({ ...target, id: target.id })}><Pencil className="h-3.5 w-3.5" />{t("pagesBackupOffsite.edit")}</Button>
            <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" aria-label={t("pagesBackupOffsite.remove")} onClick={() => void remove(target)} disabled={acting === target.id}><Trash2 className="h-3.5 w-3.5" /></Button>
          </div>
        </div>)}
        {!items.length && !targets.loading && <EmptyState title={t("pagesBackupOffsite.noOffsiteStorageYet")} className="py-6" />}
      </CardContent>
    </Card>

    <Card>
      <CardHeader><CardTitle className="text-base">{t("pagesBackupOffsite.copies")}</CardTitle><CardDescription>{t("pagesBackupOffsite.failedCopiesAreRetried")}</CardDescription></CardHeader>
      <CardContent>
        {copyItems.length ? <ul className="divide-y rounded-xl border">{copyItems.slice(0, 50).map((item) => <li key={item.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-sm">
          <div className="min-w-0 flex-1 basis-60">
            <div className="flex flex-wrap items-center gap-2"><span className="truncate font-medium" title={item.remoteKey}>{item.kind === "panel" ? t("pagesBackupOffsite.panelBundle") : item.name}</span><Badge variant={item.state === "uploaded" && item.error ? "warning" : copyVariant(item.state)}>{item.state === "uploaded" && item.error ? t("pagesBackupOffsite.remoteVerificationFailed") : copyState(item.state, tx)}</Badge></div>
            <p className="truncate text-xs text-muted-foreground">{targetName(item.targetId)} · {item.remoteKey}{item.size ? ` · ${formatBytes(item.size)}` : ""} · {formatTimestamp(item.uploadedAt || item.updatedAt)}</p>
            {item.error && <p className="break-all text-xs text-destructive">{item.error}{item.nextAttemptAt ? ` · ${t("pagesBackupOffsite.nextRetry")} ${formatTimestamp(item.nextAttemptAt)}` : ""}</p>}
          </div>
          <div className="flex gap-1">
            {(item.state !== "uploaded" || item.error) && <Button size="sm" variant="ghost" onClick={() => void retry(item)} disabled={acting === item.id || item.state === "uploading" || item.state === "deleting"}><RefreshCw className="h-3.5 w-3.5" />{t("pagesBackupOffsite.retry")}</Button>}
            {item.state === "uploaded" && item.kind === "artifact" && <Button size="sm" variant="ghost" onClick={() => void fetchBack(item)} disabled={acting === item.id}><Download className="h-3.5 w-3.5" />{t("pagesBackupOffsite.fetch")}</Button>}
          </div>
        </li>)}</ul> : <EmptyState title={t("pagesBackupOffsite.noCopiesYet")} className="py-6" />}
      </CardContent>
    </Card>

    <Dialog open={Boolean(recoveryCopy)} onOpenChange={(open) => { if (!open && !acting) { setRecoveryCopy(undefined); setOldPassphrase(""); } }}>
      <DialogContent className="max-w-md">
        <DialogHeader><DialogTitle>{t("pagesBackupOffsite.fetchWithAHistorical")}</DialogTitle><DialogDescription>{recoveryCopy?.name}</DialogDescription></DialogHeader>
        <DialogBody><label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("pagesBackupOffsite.passphraseUsedForThis")}</span><Input className={`w-auto ${inputClass}`} type="password" value={oldPassphrase} onChange={(event) => setOldPassphrase(event.target.value)} autoComplete="off" /></label></DialogBody>
        <DialogFooter><Button variant="outline" disabled={Boolean(acting)} onClick={() => { setRecoveryCopy(undefined); setOldPassphrase(""); }}>{t("pagesBackupOffsite.cancel")}</Button><Button disabled={!oldPassphrase || Boolean(acting)} onClick={() => recoveryCopy && void fetchBack(recoveryCopy, oldPassphrase)}>{t("pagesBackupOffsite.fetch")}</Button></DialogFooter>
      </DialogContent>
    </Dialog>

    <Dialog open={Boolean(draft)} onOpenChange={(open) => { if (!open && !saving) setDraft(undefined); }}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{editing ? t("pagesBackupOffsite.editOffsiteStorage") : t("pagesBackupOffsite.addOffsiteStorage")}</DialogTitle>
          <DialogDescription>{t("pagesBackupOffsite.aTestFileIs")}</DialogDescription>
        </DialogHeader>
        {draft && <DialogBody className="space-y-3 text-sm">
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1"><span className="text-muted-foreground">{t("pagesBackupOffsite.name")}</span><Input className={`w-auto ${inputClass}`} value={draft.name} onChange={(event) => set({ name: event.target.value })} placeholder={t("pagesBackupOffsite.eGTencentCos")} /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("pagesBackupOffsite.type")}</span><Select className={`w-auto ${inputClass}`} value={draft.kind} disabled={editing} onChange={(event) => set({ kind: event.target.value, ...(event.target.value === "s3" ? {} : { lockDays: 0, lockMode: undefined }), ...(event.target.value === "onedrive" ? { tenant: draft.tenant || "consumers", cloud: draft.cloud || "global" } : {}) })}><option value="s3">{t("pagesBackupOffsite.objectStorageS3Compatible")}</option><option value="sftp">{t("pagesBackupOffsite.anotherMachineSftp")}</option><option value="webdav">{t("backupOffsite.webdavCloudDriveNas")}</option><option value="onedrive">OneDrive</option></Select></label>
          </div>
          {kind === "webdav" && <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{t("backupOffsite.webdavFolderAddress")}</span><Input className={`w-auto ${inputClass}`} value={draft.endpoint || ""} onChange={(event) => set({ endpoint: event.target.value })} placeholder="https://dav.jianguoyun.com/dav/server-panel" /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("backupOffsite.userName")}</span><Input className={`w-auto ${inputClass}`} value={draft.username || ""} onChange={(event) => set({ username: event.target.value })} autoComplete="off" /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("backupOffsite.passwordAppPassword")}</span><Input className={`w-auto ${inputClass}`} type="password" value={draft.password || ""} onChange={(event) => set({ password: event.target.value })} autoComplete="new-password" placeholder={editing ? t("pagesBackupOffsite.leaveEmptyToKeep") : ""} /></label>
            <p className="text-xs text-muted-foreground sm:col-span-2">{t("backupOffsite.nextcloudSimilarServicesUse")}</p>
          </div>}
          {kind === "onedrive" && <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1"><span className="text-muted-foreground">{t("backupOffsite.accountType")}</span><Select className={`w-auto ${inputClass}`} value={draft.tenant || "consumers"} onChange={(event) => set({ tenant: event.target.value, authorization: undefined })}><option value="consumers">{t("backupOffsite.personalMicrosoftAccount")}</option><option value="organizations">{t("backupOffsite.workSchoolAccountMicrosoft")}</option></Select></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("backupOffsite.cloud")}</span><Select className={`w-auto ${inputClass}`} value={draft.cloud || "global"} onChange={(event) => set({ cloud: event.target.value, authorization: undefined })}><option value="global">{t("backupOffsite.global")}</option><option value="china">{t("backupOffsite.n21vianetChina")}</option></Select></label>
            <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{t("backupOffsite.applicationClientId")}</span><Input className={`w-auto ${inputClass} font-mono`} value={draft.clientId || ""} onChange={(event) => set({ clientId: event.target.value.trim(), authorization: undefined })} placeholder="00000000-0000-0000-0000-000000000000" autoComplete="off" /></label>
            <p className="text-xs text-muted-foreground sm:col-span-2">{t("backupOffsite.registerAppAzurePortal")}</p>
            <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{t("backupOffsite.folderOnedrive")}</span><Input className={`w-auto ${inputClass}`} value={draft.path || ""} onChange={(event) => set({ path: event.target.value })} placeholder="/Apps/ServerPanel" /></label>
            <OneDriveSignIn draft={draft} onSignedIn={onSignedIn} />
            <p className="text-xs text-muted-foreground sm:col-span-2">{t("backupOffsite.onedriveNeedsSizeUp")}</p>
          </div>}
          {kind === "s3" ? <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{t("pagesBackupOffsite.endpoint")}</span><Input className={`w-auto ${inputClass}`} value={draft.endpoint || ""} onChange={(event) => set({ endpoint: event.target.value })} placeholder="https://cos.ap-shanghai.myqcloud.com" /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("pagesBackupOffsite.bucket")}</span><Input className={`w-auto ${inputClass}`} value={draft.bucket || ""} onChange={(event) => set({ bucket: event.target.value })} /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("pagesBackupOffsite.regionOptional")}</span><Input className={`w-auto ${inputClass}`} value={draft.region || ""} onChange={(event) => set({ region: event.target.value })} placeholder="ap-shanghai" /></label>
            <label className="space-y-1"><span className="text-muted-foreground">Access Key</span><Input className={`w-auto ${inputClass}`} value={draft.accessKey || ""} onChange={(event) => set({ accessKey: event.target.value })} autoComplete="off" /></label>
            <label className="space-y-1"><span className="text-muted-foreground">Secret Key</span><Input className={`w-auto ${inputClass}`} type="password" value={draft.secretKey || ""} onChange={(event) => set({ secretKey: event.target.value })} autoComplete="new-password" placeholder={editing ? t("pagesBackupOffsite.leaveEmptyToKeep") : ""} /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("pagesBackupOffsite.prefixOptional")}</span><Input className={`w-auto ${inputClass}`} value={draft.prefix || ""} onChange={(event) => set({ prefix: event.target.value })} placeholder="server-panel" /></label>
            <label className="flex items-center gap-2 pt-6"><Checkbox checked={Boolean(draft.pathStyle)} onChange={(event) => set({ pathStyle: event.target.checked })} />{t("pagesBackupOffsite.pathStyleMinioUsually")}</label>
          </div> : kind === "sftp" ? <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1"><span className="text-muted-foreground">{t("pagesBackupOffsite.host")}</span><Input className={`w-auto ${inputClass}`} value={draft.host || ""} onChange={(event) => set({ host: event.target.value })} placeholder="backup.example.com" /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("pagesBackupOffsite.port")}</span><Input className={`w-auto ${inputClass}`} type="number" min={1} max={65535} value={draft.port || 22} onChange={(event) => set({ port: Number(event.target.value) })} /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("pagesBackupOffsite.user")}</span><Input className={`w-auto ${inputClass}`} value={draft.username || ""} onChange={(event) => set({ username: event.target.value })} /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("pagesBackupOffsite.folder")}</span><Input className={`w-auto ${inputClass}`} value={draft.path || ""} onChange={(event) => set({ path: event.target.value })} placeholder="/backup/server-panel" /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("pagesBackupOffsite.password")}</span><Input className={`w-auto ${inputClass}`} type="password" value={draft.password || ""} onChange={(event) => set({ password: event.target.value })} autoComplete="new-password" placeholder={editing ? t("pagesBackupOffsite.leaveEmptyToKeep") : ""} /></label>
            <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{t("pagesBackupOffsite.orAPrivateKey")}</span><Textarea className="min-h-20 w-full rounded-md border bg-background px-3 py-2 font-mono text-xs" value={draft.privateKey || ""} onChange={(event) => set({ privateKey: event.target.value })} placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" /></label>
            <p className="text-xs text-muted-foreground sm:col-span-2">{t("pagesBackupOffsite.theServerSKey")}</p>
          </div> : null}
          <div className="space-y-2 rounded-lg border p-3">
            <label className="flex items-center gap-2"><Checkbox checked={draft.encrypt} onChange={(event) => set({ encrypt: event.target.checked })} />{t("pagesBackupOffsite.encryptCopiesRecommended")}</label>
            {draft.encrypt && <><Input className={`w-auto ${inputClass}`} type="password" value={draft.passphrase || ""} onChange={(event) => set({ passphrase: event.target.value })} autoComplete="new-password" placeholder={editing && (draft as V8BackupOffsiteTarget).hasPassphrase ? t("pagesBackupOffsite.passphraseSetLeaveEmpty") : t("pagesBackupOffsite.passphraseAtLeast8")} />
            <p className="text-xs text-warning">{t("pagesBackupOffsite.keepThePassphraseSomewhere")}</p>
            {draft.passphrase ? <label className="flex items-start gap-2 rounded-md border border-warning/40 bg-warning/10 p-2 text-xs"><Checkbox className="mt-0.5" checked={passphraseKept} onChange={(event) => setKeptPassphrase(event.target.checked ? draft.passphrase || "" : "")} /><span>{t("pagesBackupOffsite.iHaveStoredThis")}</span></label> : null}</>}
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1"><span className="text-muted-foreground">{t("pagesBackupOffsite.copyAutomatically")}</span><Select className={`w-auto ${inputClass}`} value={draft.scope || "all"} onChange={(event) => set({ scope: event.target.value })}><option value="all">{t("pagesBackupOffsite.everyNewBackup2")}</option><option value="policies">{t("pagesBackupOffsite.backupsOfChosenPolicies2")}</option><option value="manual">{t("pagesBackupOffsite.manualOnly2")}</option></Select></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("pagesBackupOffsite.keepDays0Follow")}</span><Input className={`w-auto ${inputClass}`} type="number" min={0} max={3650} value={draft.keepDays || 0} onChange={(event) => set({ keepDays: Number(event.target.value) })} /></label>
          </div>
          {draft.kind === "s3" && <div className="space-y-2 rounded-lg border p-3">
            <label className="flex items-center gap-2"><Checkbox checked={(draft.lockDays || 0) > 0} onChange={(event) => set({ lockDays: event.target.checked ? 30 : 0, lockMode: event.target.checked ? draft.lockMode || "governance" : undefined })} />{t("pagesBackupOffsite.undeletableObjectLockAgainst")}</label>
            {(draft.lockDays || 0) > 0 && <><div className="grid gap-3 sm:grid-cols-2">
              <label className="space-y-1"><span className="text-muted-foreground">{t("pagesBackupOffsite.lockDays")}</span><Input className={`w-auto ${inputClass}`} type="number" min={1} max={3650} value={draft.lockDays || 1} onChange={(event) => set({ lockDays: Math.max(1, Number(event.target.value) || 1) })} /></label>
              <label className="space-y-1"><span className="text-muted-foreground">{t("pagesBackupOffsite.mode")}</span><Select className={`w-auto ${inputClass}`} value={draft.lockMode || "governance"} onChange={(event) => set({ lockMode: event.target.value })}><option value="governance">{t("pagesBackupOffsite.governanceAccountsWithThe")}</option><option value="compliance">{t("pagesBackupOffsite.complianceNobodyCanDelete")}</option></Select></label>
            </div>
            <p className="text-xs text-muted-foreground">{t("pagesBackupOffsite.eachCopyCannotBe")}</p>
            {draft.lockMode === "compliance" && <p className="text-xs text-warning">{t("pagesBackupOffsite.complianceModeCannotBe")}</p>}</>}
          </div>}
          {draft.scope === "policies" && <div className="space-y-1 rounded-lg border p-3">{policies.length ? policies.map((policy) => { const id = String(policy.id); const checked = (draft.policyIds || []).includes(id); return <label key={id} className="flex items-center gap-2"><Checkbox checked={checked} onChange={(event) => set({ policyIds: event.target.checked ? [...(draft.policyIds || []), id] : (draft.policyIds || []).filter((item) => item !== id) })} />{String(policy.name)}</label>; }) : <p className="text-xs text-muted-foreground">{t("pagesBackupOffsite.noBackupPoliciesYet")}</p>}</div>}
          <label className="flex items-center gap-2"><Checkbox checked={draft.panelBackups} onChange={(event) => set({ panelBackups: event.target.checked })} />{t("pagesBackupOffsite.alsoCopyThePanel")}</label>
          <label className="flex items-center gap-2"><Checkbox checked={draft.enabled} onChange={(event) => set({ enabled: event.target.checked })} />{t("pagesBackupOffsite.enabled")}</label>
        </DialogBody>}
        <DialogFooter>
          <Button variant="outline" onClick={() => setDraft(undefined)} disabled={saving}>{t("pagesBackupOffsite.cancel")}</Button>
          <Button onClick={() => void save()} disabled={saving || !draft?.name || passphraseUnconfirmed || (kind === "onedrive" && !signedIn)} title={passphraseUnconfirmed ? t("pagesBackupOffsite.confirmThePassphraseIs") : undefined}>{saving ? <RefreshCw className="h-4 w-4 animate-spin" /> : null}{t("pagesBackupOffsite.testAndSave")}</Button>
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
      toast(t("pagesBackupOffsite.queuedForCopying"), items.find((item) => item.id === chosen)?.name || chosen);
      reload();
    } catch (error) {
      toast(t("pagesBackupOffsite.copyFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  return <div className="space-y-2 sm:col-span-2 lg:col-span-3">
    <p className="text-xs text-muted-foreground">{t("pagesBackupOffsite.offsiteCopies")}</p>
    {mine.length ? <div className="flex flex-wrap gap-2">{mine.map((item) => <Badge key={item.id} variant={copyVariant(item.state)}>{items.find((target) => target.id === item.targetId)?.name || item.targetId} · {copyState(item.state, tx)}</Badge>)}</div> : <p className="text-sm text-muted-foreground">{t("pagesBackupOffsite.noOffsiteCopyYet")}</p>}
    <div className="flex flex-wrap gap-2"><Select className={`${inputClass} w-auto`} value={targetId || items[0]?.id} onChange={(event) => setTargetId(event.target.value)}>{items.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}</Select><Button size="sm" variant="outline" onClick={() => void send()} disabled={busy}><CloudUpload className="h-3.5 w-3.5" />{t("pagesBackupOffsite.copyOffsite")}</Button></div>
  </div>;
}
