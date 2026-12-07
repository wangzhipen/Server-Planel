// Backing up the panel's own data.
import { LoadingState } from "@/components/ui/states";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { appPath } from "@/app/routes";
import { useCallback, useEffect, useState } from "react";
import { ArchiveRestore, Download, Loader2, RefreshCw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { downloadPanelBackup, type PanelBundle } from "@/lib/panel-backup";
import { ComputerBackup, type ComputerCopy } from "@/pages/system/computer-backup";
import { englishServerMessage } from "@/errors/server-messages";
import "@/i18n/pages/panel-files";
import { field, text } from "@/pages/system/shared";
import { Field } from "@/components/ui/field";
import "@/i18n/pages/panel-backup";

/* ---------------- Panel data backup ---------------- */

export interface PanelBackupState { scheduled: boolean; pending: boolean; bundles: PanelBundle[]; files?: PanelBundle[]; filesLast?: { ok: boolean; time: string; message: string }; copies?: ComputerCopy[]; last?: { ok: boolean; time: string; reason: string; file: string; message: string }; drill?: { ok: boolean; time: string; file: string; message: string } }

export const panelBackupApi = {
  list: () => v8Api.call<PanelBackupState & { success: boolean }>("GET", "/api/v8/settings/panel-backups"),
  run: () => v8Api.call<{ success: boolean }>("POST", "/api/v8/settings/panel-backups"),
};

export function PanelBackupCard() {
  const { t, language } = useI18n();
  const { toast } = useToast();
  const reasonText = (message: string) => (language.startsWith("zh") ? message : englishServerMessage(message) || message);
  const [state, setState] = useState<PanelBackupState | null>(null);
  const [failed, setFailed] = useState("");
  const [busy, setBusy] = useState("");
  const [selected, setSelected] = useState("");
  const [passphrase, setPassphrase] = useState("");
  const [again, setAgain] = useState("");
  const load = useCallback(() => panelBackupApi.list().then((r) => { setState(r); setFailed(""); }).catch((e) => setFailed(text(e))), []);
  useEffect(() => { void load(); }, [load]);
  useEffect(() => {
    if (!state?.pending) return;
    const timer = window.setInterval(() => void load(), 3000);
    return () => window.clearInterval(timer);
  }, [state?.pending]);
  const reasonLabel = (reason?: string) => reason === "manual" ? t("panelBackup.manual") : reason === "pre-restore" ? t("panelBackup.beforeRestore") : reason === "pre-upgrade" ? t("panelBackup.beforeUpgrade") : t("panelBackup.daily");
  const weak = passphrase.length > 0 && passphrase.length < 8;
  const mismatch = again.length > 0 && again !== passphrase;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ArchiveRestore className="h-4 w-4" />{t("panelBackup.panelDataBackup")}</CardTitle>
        <CardDescription>{t("panelBackup.everyNightThePanel")} {t("panelBackup.theseStayOnThis")}<a className="text-primary hover:underline" href={appPath("/backups")}>{t("panelBackup.backups")}</a>{t("panelBackup.andCreateAPanel")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {failed && <p className="text-sm text-destructive">{failed}</p>}
        {!state && !failed && <LoadingState className="py-4" />}
        {state && <>
          {!state.scheduled && <p className="rounded-lg border border-amber-500/40 bg-amber-500/10 p-3 text-sm">{t("panelBackup.theDailyBackupService")}</p>}
          {state.last && <p className={`text-sm ${state.last.ok ? "text-muted-foreground" : "text-destructive"}`}>
            {state.last.ok ? t("panelBackup.lastBackupSucceeded", { time: formatTimestamp(state.last.time), reason: reasonLabel(state.last.reason) })
              : t("panelBackup.lastBackupFailedAt", { time: formatTimestamp(state.last.time), message: state.last.message })}
          </p>}
          {state.scheduled && <p className={`text-sm ${state.drill && !state.drill.ok ? "text-destructive" : "text-muted-foreground"}`}>
            {!state.drill ? t("panelBackup.onceAWeekA")
              : state.drill.ok ? t("panelBackup.lastRestoreDrillPassed", { time: formatTimestamp(state.drill.time), file: state.drill.file })
              : t("panelBackup.lastRestoreDrillFailed", { time: formatTimestamp(state.drill.time), file: state.drill.file, message: state.drill.message })}
          </p>}
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" disabled={busy !== "" || state.pending || !state.scheduled} onClick={() => {
              setBusy("run");
              panelBackupApi.run().then(() => load()).catch((e) => toast(t("panelBackup.operationFailed"), text(e))).finally(() => setBusy(""));
            }}>{state.pending ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{state.pending ? t("panelBackup.backingUp") : t("panelBackup.backUpNow")}</Button>
          </div>
          {state.bundles.length === 0 ? <p className="text-sm text-muted-foreground">{t("panelBackup.noBackupsYet")}</p> : <div className="overflow-x-auto">
            <Table>
              <TableHeader><TableRow><TableHead>{t("panelBackup.time")}</TableHead><TableHead>{t("panelBackup.kind")}</TableHead><TableHead>{t("panelBackup.panelVersion")}</TableHead><TableHead>{t("panelBackup.size")}</TableHead><TableHead /></TableRow></TableHeader>
              <TableBody>{state.bundles.map((bundle) => <TableRow key={bundle.name}>
                <TableCell>{formatTimestamp(bundle.createdAt)}</TableCell>
                <TableCell><Badge variant="outline">{reasonLabel(bundle.reason)}</Badge></TableCell>
                <TableCell className="font-mono text-xs">{bundle.version || "—"}</TableCell>
                <TableCell>{formatBytes(bundle.size)}</TableCell>
                <TableCell className="text-right"><Button size="sm" variant="ghost" onClick={() => { setSelected(bundle.name); setPassphrase(""); setAgain(""); }}><Download className="h-4 w-4" />{t("panelBackup.download")}</Button></TableCell>
              </TableRow>)}</TableBody>
            </Table>
          </div>}
          {(state.files?.[0] || state.filesLast || state.scheduled) && <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border p-3 text-sm">
            <div className="min-w-0 space-y-1">
              <p className="font-medium">{t("panelFiles.title")}</p>
              <p className="text-muted-foreground">{state.files?.[0] ? t("panelFiles.have", { time: formatTimestamp(state.files[0].createdAt), size: formatBytes(state.files[0].size) }) : t("panelFiles.none")}</p>
              {state.filesLast && !state.filesLast.ok && <p className="text-destructive">{t("panelFiles.failed", { time: formatTimestamp(state.filesLast.time), reason: reasonText(state.filesLast.message) })}</p>}
            </div>
            {state.files?.[0] && <Button size="sm" variant="ghost" onClick={() => { setSelected(state.files![0].name); setPassphrase(""); setAgain(""); }}><Download className="h-4 w-4" />{t("panelBackup.download")}</Button>}
          </div>}
          {selected && <div className="space-y-3 rounded-lg border p-3">
            <p className="text-sm">{t("panelBackup.theBackupHoldsThe")}</p>
            <p className="font-mono text-xs text-muted-foreground">{selected}</p>
            <div className="grid gap-3 md:grid-cols-2">
              <Field label={t("panelBackup.passphrase8Characters")}><Input className={`${field}`} type="password" autoComplete="new-password" value={passphrase} onChange={(e) => setPassphrase(e.target.value)} /></Field>
              <Field label={t("panelBackup.repeat")}><Input className={`${field}`} type="password" autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} /></Field>
            </div>
            {(weak || mismatch) && <p className="text-xs text-destructive">{weak ? t("panelBackup.atLeast8Characters") : t("panelBackup.theTwoEntriesDiffer")}</p>}
            <div className="flex flex-wrap gap-2">
              <Button disabled={busy !== "" || passphrase.length < 8 || again !== passphrase} onClick={() => {
                setBusy("download");
                downloadPanelBackup(selected, passphrase).then(() => { toast(t("panelBackup.encryptedBackupDownloaded")); setSelected(""); setPassphrase(""); setAgain(""); }).catch((e) => toast(t("panelBackup.downloadFailed"), text(e))).finally(() => setBusy(""));
              }}>{busy === "download" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}{t("panelBackup.encryptAndDownload")}</Button>
              <Button variant="outline" onClick={() => { setSelected(""); setPassphrase(""); setAgain(""); }}>{t("panelBackup.cancel")}</Button>
            </div>
          </div>}
          <ComputerBackup copies={state.copies || []} onChanged={load} />
          <details className="rounded-lg border p-3 text-sm">
            <summary className="cursor-pointer font-medium">{t("panelBackup.howToRestoreOn")}</summary>
            <ol className="mt-2 list-decimal space-y-1 pl-5 text-muted-foreground">
              <li>{t("panelBackup.aNewServerCopy")}<code className="mt-1 block break-all rounded bg-muted px-2 py-1 font-mono text-xs">bash install.sh --restore panel-backup-….tar.gz.enc</code></li>
              <li>{t("panelBackup.aServerThatAlready")}<code className="mt-1 block break-all rounded bg-muted px-2 py-1 font-mono text-xs">/opt/server-panel/current/deploy/panel-restore.sh panel-backup-….tar.gz.enc</code></li>
              <li>{t("panelBackup.pointThePanelS")}</li>
            </ol>
            <p className="mt-2 text-muted-foreground">{t("panelFiles.restore")}</p>
            <p className="mt-2 text-muted-foreground">{t("panelBackup.toOnlyCheckA")}</p>
          </details>
        </>}
      </CardContent>
    </Card>
  );
}
