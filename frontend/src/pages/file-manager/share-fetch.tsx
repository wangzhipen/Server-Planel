// File share links (internal/web/file_share.go) and downloading a URL to a
// folder on the host (internal/web/file_fetch.go).
import { Fragment, useEffect, useRef, useState } from "react";
import { Copy, History, Loader2, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-messages";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { panelOrigin } from "@/lib/desktop";
import { copyText } from "@/lib/clipboard";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { TableStateRow } from "@/components/ui/states";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import "@/i18n/pages/file-share";

type Share = { token: string; hostId: string; path: string; name: string; size: number; createdAt: string; expiresAt: string; maxDownloads?: number; downloads: number; hasCode: boolean; visits?: { at: string; ip: string; agent?: string; result: string }[] };
type FetchStatus = { state: "running" | "done" | "failed"; bytes: number; total: number; detail?: string };

const field = "h-9 rounded-md border bg-background px-3 text-sm";
const shares = (body: object) => v8Api.call<{ share?: Share; shares?: Share[] }>("POST", "/api/v8/file-shares", body);
export const shareLink = (token: string) => `${panelOrigin()}/share/${token}`;

export function ShareDialog({ hostId, path, name, onClose }: { hostId: string; path: string; name: string; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [hours, setHours] = useState("24");
  const [maxDownloads, setMaxDownloads] = useState("0");
  const [code, setCode] = useState("");
  const [share, setShare] = useState<Share | null>(null);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");

  async function create() {
    setBusy(true); setProblem("");
    try {
      const result = await shares({ action: "create", hostId, path, hours: Number(hours), maxDownloads: Number(maxDownloads) || 0, code: code.trim() });
      setShare(result.share || null);
    } catch (error) {
      setProblem(errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  return <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
    <DialogContent className="max-w-lg">
      <DialogHeader><DialogTitle className="break-all">{t("fileShare.title", { name })}</DialogTitle><DialogDescription>{t("fileShare.description")}</DialogDescription></DialogHeader>
      <DialogBody className="space-y-3 text-sm">
        {!share ? <>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1"><span className="text-muted-foreground">{t("fileShare.hours")}</span><Select className={`${field} w-full`} value={hours} onChange={(event) => setHours(event.target.value)}>{["1", "24", "168", "720"].map((value) => <option key={value} value={value}>{t(`fileShare.hour${value}`)}</option>)}</Select></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("fileShare.maxDownloads")}</span><Input className="h-9" inputMode="numeric" value={maxDownloads} onChange={(event) => setMaxDownloads(event.target.value.replace(/\D/g, ""))} /></label>
          </div>
          <label className="block space-y-1"><span className="text-muted-foreground">{t("fileShare.code")}</span><Input className="h-9 font-mono" autoComplete="off" maxLength={16} value={code} onChange={(event) => setCode(event.target.value)} /></label>
        </> : <>
          <label className="block space-y-1"><span className="text-muted-foreground">{t("fileShare.link")}</span>
            <div className="flex gap-2"><Input readOnly className="h-9 font-mono text-xs" value={shareLink(share.token)} onFocus={(event) => event.target.select()} /><Button size="sm" variant="outline" onClick={() => { void copyText(shareLink(share.token)); toast(t("fileShare.copied")); }}><Copy className="h-3.5 w-3.5" />{t("fileShare.copy")}</Button></div>
          </label>
          <p className="text-xs text-muted-foreground">{formatBytes(share.size)} · {t("fileShare.expires")} {formatTimestamp(share.expiresAt)}{share.hasCode ? ` · ${t("fileShare.code").split("（")[0].split(" (")[0]}: ${code}` : ""}</p>
          <p className="text-xs text-muted-foreground">{t("fileShare.linkHint")}</p>
        </>}
        {problem && <p className="text-destructive">{problem}</p>}
      </DialogBody>
      <DialogFooter>
        <Button variant="outline" disabled={busy} onClick={onClose}>{t("fileShare.close")}</Button>
        {!share && <Button disabled={busy} onClick={() => void create()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("fileShare.create")}</Button>}
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}

export function SharesDialog({ hostName, onClose }: { hostName: (id: string) => string; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [list, setList] = useState<Share[] | null>(null);
  const [problem, setProblem] = useState("");
  useEffect(() => { shares({ action: "list" }).then((result) => setList(result.shares || [])).catch((error) => { setList([]); setProblem(errorMessage(error, t)); }); }, [t]);

  const [openVisits, setOpenVisits] = useState("");
  async function revoke(share: Share) {
    if (!await confirm(t("fileShare.revokeConfirm", { name: share.name }), { destructive: true, confirmLabel: t("fileShare.revoke") })) return;
    try {
      setList((await shares({ action: "revoke", token: share.token })).shares || []);
      toast(t("fileShare.revoked"));
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    }
  }

  const now = Date.now();
  return <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
    <DialogContent className="max-w-4xl">
      <DialogHeader><DialogTitle>{t("fileShare.listTitle")}</DialogTitle></DialogHeader>
      <DialogBody className="text-sm">
        <Table>
          <TableHeader><TableRow><TableHead>{t("fileShare.file")}</TableHead><TableHead>{t("fileShare.expires")}</TableHead><TableHead className="text-right">{t("fileShare.downloads")}</TableHead><TableHead className="text-right" /></TableRow></TableHeader>
          <TableBody>
            {list === null && <TableStateRow colSpan={4} loading />}
            {list?.map((share) => {
              const ended = Date.parse(share.expiresAt) <= now || (Boolean(share.maxDownloads) && share.downloads >= (share.maxDownloads || 0));
              const visits = share.visits || [];
              return <Fragment key={share.token}><TableRow className={ended ? "text-muted-foreground" : undefined}>
                <TableCell><p className="break-all font-mono text-xs">{share.path}</p><p className="text-xs text-muted-foreground">{hostName(share.hostId)} · {formatBytes(share.size)}{share.hasCode ? " · 🔑" : ""}</p></TableCell>
                <TableCell className="whitespace-nowrap text-xs">{ended ? t("fileShare.expired") : formatTimestamp(share.expiresAt)}</TableCell>
                <TableCell className="text-right tabular-nums">{share.downloads}{share.maxDownloads ? ` / ${share.maxDownloads}` : ""}</TableCell>
                <TableCell className="whitespace-nowrap text-right">
                  <Button size="icon" variant="ghost" className="h-7 w-7" disabled={!visits.length} aria-expanded={openVisits === share.token} aria-label={t("fileShare.visits", { n: visits.length })} title={t("fileShare.visits", { n: visits.length })} onClick={() => setOpenVisits(openVisits === share.token ? "" : share.token)}><History className="h-3.5 w-3.5" /></Button>
                  {!ended && <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t("fileShare.copy")} title={t("fileShare.copy")} onClick={() => { void copyText(shareLink(share.token)); toast(t("fileShare.copied")); }}><Copy className="h-3.5 w-3.5" /></Button>}
                  <Button size="icon" variant="ghost" className="h-7 w-7 text-destructive" aria-label={t("fileShare.revoke")} title={t("fileShare.revoke")} onClick={() => void revoke(share)}><Trash2 className="h-3.5 w-3.5" /></Button>
                </TableCell>
              </TableRow>
              {openVisits === share.token && <TableRow data-testid="share-visits"><TableCell colSpan={4} className="bg-muted/40">
                <ul className="space-y-1 text-xs">
                  {visits.map((visit, index) => <li key={index} className="flex flex-wrap gap-x-3">
                    <span className="tabular-nums">{formatTimestamp(visit.at)}</span>
                    <span className={visit.result === "downloaded" ? "text-success" : "text-destructive"}>{t(`fileShare.visit.${visit.result}`)}</span>
                    <span className="font-mono">{visit.ip}</span>
                    {visit.agent && <span className="min-w-0 truncate text-muted-foreground" title={visit.agent}>{visit.agent}</span>}
                  </li>)}
                </ul>
              </TableCell></TableRow>}
              </Fragment>;
            })}
            {list && !list.length && <TableStateRow colSpan={4} title={t("fileShare.noShares")} />}
          </TableBody>
        </Table>
        {problem && <p className="text-destructive">{problem}</p>}
      </DialogBody>
      <DialogFooter><Button variant="outline" onClick={onClose}>{t("fileShare.close")}</Button></DialogFooter>
    </DialogContent>
    {confirmDialog}
  </Dialog>;
}

export function FetchDialog({ hostId, directory, onClose, onDone }: { hostId: string; directory: string; onClose: () => void; onDone: () => void }) {
  const { t, language } = useI18n();
  const [url, setUrl] = useState("");
  const [name, setName] = useState("");
  const [job, setJob] = useState<{ id: string; name: string } | null>(null);
  const [status, setStatus] = useState<FetchStatus | null>(null);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const endpoint = `/api/v8/hosts/${encodeURIComponent(hostId)}/files/fetch`;
  const said = (text: string) => (language === "en-US" ? englishServerMessage(text) || text : text);
  const finished = useRef(onDone);
  finished.current = onDone;

  useEffect(() => {
    if (!job || status?.state === "done" || status?.state === "failed") return;
    const timer = window.setTimeout(() => {
      v8Api.call<{ status: FetchStatus }>("POST", endpoint, { action: "status", id: job.id })
        .then((result) => { setStatus(result.status); if (result.status.state === "done") finished.current(); })
        .catch((error) => setProblem(errorMessage(error, t)));
    }, status ? 1500 : 500);
    return () => window.clearTimeout(timer);
  }, [job, status, endpoint, t]);

  async function start() {
    setBusy(true); setProblem("");
    try {
      const result = await v8Api.call<{ id: string; name: string }>("POST", endpoint, { action: "start", url: url.trim(), directory, name: name.trim() });
      setJob(result);
    } catch (error) {
      setProblem(errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  const percent = status && status.total > 0 ? Math.min(100, Math.round((status.bytes / status.total) * 100)) : null;
  return <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
    <DialogContent className="max-w-lg">
      <DialogHeader><DialogTitle className="break-all">{t("fileShare.fetchTitle", { path: directory })}</DialogTitle><DialogDescription>{t("fileShare.fetchDescription")}</DialogDescription></DialogHeader>
      <DialogBody className="space-y-3 text-sm">
        {!job ? <>
          <label className="block space-y-1"><span className="text-muted-foreground">{t("fileShare.url")}</span><Input className="h-9 font-mono text-xs" value={url} placeholder="https://" onChange={(event) => setUrl(event.target.value)} /></label>
          <label className="block space-y-1"><span className="text-muted-foreground">{t("fileShare.name")}</span><Input className="h-9 font-mono" value={name} onChange={(event) => setName(event.target.value)} /></label>
        </> : <>
          {(!status || status.state === "running") && <>
            <p className="flex items-center gap-2"><Loader2 className="h-4 w-4 animate-spin" />{t("fileShare.downloading", { done: formatBytes(status?.bytes || 0), total: status?.total ? ` / ${formatBytes(status.total)}` : "" })}</p>
            {percent !== null && <div className="h-2 overflow-hidden rounded bg-muted"><div className="h-full bg-primary transition-all" style={{ width: `${percent}%` }} /></div>}
            <p className="text-xs text-muted-foreground">{t("fileShare.background")}</p>
          </>}
          {status?.state === "done" && <p className="rounded-lg bg-success/10 p-2">{t("fileShare.fetchDone", { name: job.name })} · {formatBytes(status.bytes)}</p>}
          {status?.state === "failed" && <div className="rounded-lg bg-destructive/10 p-2 text-destructive"><p>{t("fileShare.fetchFailed")}</p>{status.detail && <pre className="mt-1 whitespace-pre-wrap font-mono text-xs">{said(status.detail)}</pre>}</div>}
        </>}
        {problem && <p className="text-destructive">{problem}</p>}
      </DialogBody>
      <DialogFooter>
        <Button variant="outline" disabled={busy} onClick={onClose}>{t("fileShare.close")}</Button>
        {!job && <Button disabled={busy || !/^https?:\/\/\S+$/i.test(url.trim())} onClick={() => void start()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("fileShare.start")}</Button>}
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}
