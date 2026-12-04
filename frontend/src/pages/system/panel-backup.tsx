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

/* ---------------- Panel data backup ---------------- */

export interface PanelBackupState { scheduled: boolean; pending: boolean; bundles: PanelBundle[]; files?: PanelBundle[]; filesLast?: { ok: boolean; time: string; message: string }; copies?: ComputerCopy[]; last?: { ok: boolean; time: string; reason: string; file: string; message: string }; drill?: { ok: boolean; time: string; file: string; message: string } }

export const panelBackupApi = {
  list: () => v8Api.call<PanelBackupState & { success: boolean }>("GET", "/api/v8/settings/panel-backups"),
  run: () => v8Api.call<{ success: boolean }>("POST", "/api/v8/settings/panel-backups"),
};

export function PanelBackupCard() {
  const { t, tx, language } = useI18n();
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
  const reasonLabel = (reason?: string) => reason === "manual" ? tx("手动", "manual") : reason === "pre-restore" ? tx("恢复前", "before restore") : reason === "pre-upgrade" ? tx("升级前", "before upgrade") : tx("每日自动", "daily");
  const weak = passphrase.length > 0 && passphrase.length < 8;
  const mismatch = again.length > 0 && again !== passphrase;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ArchiveRestore className="h-4 w-4" />{tx("面板数据备份", "Panel data backup")}</CardTitle>
        <CardDescription>{tx("每天凌晨自动备份面板数据库、凭据加密密钥、Relay 设置和证书，保留最近 7 份每日备份，另保留最近 3 份手动、升级前和恢复前的备份。服务器损坏时，用备份即可在新服务器上恢复整个面板。", "Every night the panel database, the credential encryption key, Relay settings and certificates are backed up; the newest 7 dailies and the newest 3 manual, pre-upgrade or pre-restore backups are kept. If the server is lost, a backup rebuilds the whole panel on a new one.")} {tx("这些备份保存在本机；要异地保存一份，请在", "These stay on this server; for an off-site copy use ")}<a className="text-primary hover:underline" href={appPath("/backups")}>{tx("备份中心", "Backups")}</a>{tx("新建「面板数据」备份。", " and create a Panel data backup.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {failed && <p className="text-sm text-destructive">{failed}</p>}
        {!state && !failed && <LoadingState className="py-4" />}
        {state && <>
          {!state.scheduled && <p className="rounded-lg border border-amber-500/40 bg-amber-500/10 p-3 text-sm">{tx("本机还没有安装每日备份服务，升级面板后会自动安装。", "The daily backup service is not installed here yet; the next panel upgrade installs it.")}</p>}
          {state.last && <p className={`text-sm ${state.last.ok ? "text-muted-foreground" : "text-destructive"}`}>
            {state.last.ok ? tx("最近一次备份成功：{time}（{reason}）", "Last backup succeeded: {time} ({reason})", { time: formatTimestamp(state.last.time), reason: reasonLabel(state.last.reason) })
              : tx("最近一次备份失败：{time}，原因：{message}。可查看 journalctl -u server-panel-backup。", "Last backup failed at {time}: {message}. See journalctl -u server-panel-backup.", { time: formatTimestamp(state.last.time), message: state.last.message })}
          </p>}
          {state.scheduled && <p className={`text-sm ${state.drill && !state.drill.ok ? "text-destructive" : "text-muted-foreground"}`}>
            {!state.drill ? tx("每周会自动把一份每日备份恢复到临时数据库做演练，确认备份真的能用；第一次演练在下一次每日备份后进行。", "Once a week a daily backup is restored into a throwaway database to prove it works; the first drill runs after the next daily backup.")
              : state.drill.ok ? tx("最近一次恢复演练通过：{time}（{file}）。每周自动演练一次。", "Last restore drill passed: {time} ({file}). A drill runs every week.", { time: formatTimestamp(state.drill.time), file: state.drill.file })
              : tx("最近一次恢复演练失败：{time}，{file} 无法恢复：{message}", "Last restore drill failed at {time}: {file} could not be restored: {message}", { time: formatTimestamp(state.drill.time), file: state.drill.file, message: state.drill.message })}
          </p>}
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" disabled={busy !== "" || state.pending || !state.scheduled} onClick={() => {
              setBusy("run");
              panelBackupApi.run().then(() => load()).catch((e) => toast(tx("操作失败", "Operation failed"), text(e))).finally(() => setBusy(""));
            }}>{state.pending ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{state.pending ? tx("正在备份…", "Backing up…") : tx("立即备份", "Back up now")}</Button>
          </div>
          {state.bundles.length === 0 ? <p className="text-sm text-muted-foreground">{tx("还没有备份。", "No backups yet.")}</p> : <div className="overflow-x-auto">
            <Table>
              <TableHeader><TableRow><TableHead>{tx("时间", "Time")}</TableHead><TableHead>{tx("类型", "Kind")}</TableHead><TableHead>{tx("面板版本", "Panel version")}</TableHead><TableHead>{tx("大小", "Size")}</TableHead><TableHead /></TableRow></TableHeader>
              <TableBody>{state.bundles.map((bundle) => <TableRow key={bundle.name}>
                <TableCell>{formatTimestamp(bundle.createdAt)}</TableCell>
                <TableCell><Badge variant="outline">{reasonLabel(bundle.reason)}</Badge></TableCell>
                <TableCell className="font-mono text-xs">{bundle.version || "—"}</TableCell>
                <TableCell>{formatBytes(bundle.size)}</TableCell>
                <TableCell className="text-right"><Button size="sm" variant="ghost" onClick={() => { setSelected(bundle.name); setPassphrase(""); setAgain(""); }}><Download className="h-4 w-4" />{tx("下载", "Download")}</Button></TableCell>
              </TableRow>)}</TableBody>
            </Table>
          </div>}
          {(state.files?.[0] || state.filesLast || state.scheduled) && <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border p-3 text-sm">
            <div className="min-w-0 space-y-1">
              <p className="font-medium">{t("panelFiles.title")}</p>
              <p className="text-muted-foreground">{state.files?.[0] ? t("panelFiles.have", { time: formatTimestamp(state.files[0].createdAt), size: formatBytes(state.files[0].size) }) : t("panelFiles.none")}</p>
              {state.filesLast && !state.filesLast.ok && <p className="text-destructive">{t("panelFiles.failed", { time: formatTimestamp(state.filesLast.time), reason: reasonText(state.filesLast.message) })}</p>}
            </div>
            {state.files?.[0] && <Button size="sm" variant="ghost" onClick={() => { setSelected(state.files![0].name); setPassphrase(""); setAgain(""); }}><Download className="h-4 w-4" />{tx("下载", "Download")}</Button>}
          </div>}
          {selected && <div className="space-y-3 rounded-lg border p-3">
            <p className="text-sm">{tx("备份包含解密全部已保存密码的密钥，下载前必须设置口令加密。恢复时需要这个口令，面板不保存它，请记好。", "The backup holds the key to every stored password, so it is encrypted with a passphrase before download. Restoring needs this passphrase; the panel does not keep it.")}</p>
            <p className="font-mono text-xs text-muted-foreground">{selected}</p>
            <div className="grid gap-3 md:grid-cols-2">
              <Field label={tx("加密口令（至少 8 位）", "Passphrase (8+ characters)")}><Input className={`${field}`} type="password" autoComplete="new-password" value={passphrase} onChange={(e) => setPassphrase(e.target.value)} /></Field>
              <Field label={tx("再输入一次", "Repeat")}><Input className={`${field}`} type="password" autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} /></Field>
            </div>
            {(weak || mismatch) && <p className="text-xs text-destructive">{weak ? tx("口令至少 8 位", "At least 8 characters") : tx("两次输入不一致", "The two entries differ")}</p>}
            <div className="flex flex-wrap gap-2">
              <Button disabled={busy !== "" || passphrase.length < 8 || again !== passphrase} onClick={() => {
                setBusy("download");
                downloadPanelBackup(selected, passphrase).then(() => { toast(tx("已下载加密备份", "Encrypted backup downloaded")); setSelected(""); setPassphrase(""); setAgain(""); }).catch((e) => toast(tx("下载失败", "Download failed"), text(e))).finally(() => setBusy(""));
              }}>{busy === "download" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Download className="h-4 w-4" />}{tx("加密并下载", "Encrypt and download")}</Button>
              <Button variant="outline" onClick={() => { setSelected(""); setPassphrase(""); setAgain(""); }}>{tx("取消", "Cancel")}</Button>
            </div>
          </div>}
          <ComputerBackup copies={state.copies || []} onChanged={load} />
          <details className="rounded-lg border p-3 text-sm">
            <summary className="cursor-pointer font-medium">{tx("如何在新服务器上恢复", "How to restore on a new server")}</summary>
            <ol className="mt-2 list-decimal space-y-1 pl-5 text-muted-foreground">
              <li>{tx("新服务器：把下载的 .enc 备份文件和同版本或更新版本的安装包复制过去，在安装包目录以 root 运行，一步装好并恢复（会提示输入口令）：", "A new server: copy the downloaded .enc file and the same or a newer panel package there, and in the package folder run as root to install and restore in one go (asks for the passphrase):")}<code className="mt-1 block break-all rounded bg-muted px-2 py-1 font-mono text-xs">bash install.sh --restore panel-backup-….tar.gz.enc</code></li>
              <li>{tx("已经装好面板的服务器：把 .enc 备份文件复制过去，以 root 运行（会提示输入口令）：", "A server that already runs the panel: copy the .enc file there and run as root (asks for the passphrase):")}<code className="mt-1 block break-all rounded bg-muted px-2 py-1 font-mono text-xs">/opt/server-panel/current/deploy/panel-restore.sh panel-backup-….tar.gz.enc</code></li>
              <li>{tx("把面板的域名或 IP 指向新服务器，Agent 会自动重新连上。", "Point the panel's domain or IP at the new server; Agents reconnect on their own.")}</li>
            </ol>
            <p className="mt-2 text-muted-foreground">{t("panelFiles.restore")}</p>
            <p className="mt-2 text-muted-foreground">{tx("只想确认备份可用、不改动面板时，加 --verify-only：会把数据库恢复到临时库检查后删除。", "To only check a backup without changing anything, add --verify-only: the database is restored into a temporary database, checked and dropped.")}</p>
          </details>
        </>}
      </CardContent>
    </Card>
  );
}
