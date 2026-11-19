// The deletion card (log audit LA8): for a bulk delete in a guarded
// directory, a K8s object, container or volume deleted, or a delete made in
// the panel — who did it, ranked by how strong the evidence is, what
// evidence is missing, and every way back sorted by how much data it loses.
import "@/i18n/pages/deletion-card";
import { useState } from "react";
import { FileX2, Loader2, RotateCcw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { ErrorNotice } from "@/components/error-notice";
import { RestoreDialog, type RecoveryPoint } from "@/components/recycle-bin-dialog";
import { PITRRestoreDialog } from "@/pages/database/pitr";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { openAppPath } from "@/lib/app-navigate";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { formatBytes, formatDuration, formatTimestamp } from "@/lib/formatters";

/** A host event or a panel delete the card is about. */
export type DeletionRequest = { eventId: string } | { hostId: string; target: string; at: string; actor?: string; action?: string };

type Subject = { kind: string; hostId?: string; host?: string; target: string; at: string; since?: string; files?: number; bytes?: number; sample?: string[]; actor?: string; engine?: string; database?: string; table?: string; statement?: string; rows?: number; drop?: boolean };
type Clue = { strength: string; source: string; who?: string; at?: string; params?: Record<string, string>; link?: string };
type Missing = { code: string; detail?: string };
// roundSpan drops the seconds from spans of two minutes or more.
function roundSpan(seconds: number) {
  return seconds >= 120 ? Math.round(seconds / 60) * 60 : seconds;
}

type Candidate = { id: string; kind: string; label: string; at: string; lossSeconds: number; size?: number; files?: number; estimateSeconds: number; pointId?: string; keep?: boolean; link?: string; engine?: string; database?: string };
type Card = { subject: Subject; attribution: Clue[]; missing: Missing[]; candidates: Candidate[] };

const SUBJECTS = ["bulk_delete", "k8s_delete", "container", "volume", "panel", "db_delete"];
const SOURCES = ["panel", "auditd", "k8s_audit", "session", "system", "outside", "login", "privilege", "task", "panel_activity", "history", "db_log", "db_session"];
const MISSING = ["auditd_off", "auditd_failed", "no_log_audit", "db_no_account"];
const STRENGTHS = ["certain", "likely", "clue"];
const strengthTone: Record<string, "success" | "warning" | "outline"> = { certain: "success", likely: "warning", clue: "outline" };
const candidateKind: Record<string, string> = { recycle: "file", guard: "guard", k8s_export: "k8s", backup: "file" };

/** isDeletionEvent: a host event the card can explain. */
export function isDeletionEvent(kind: string, fields?: Record<string, string>) {
  if (kind === "bulk_delete" || kind === "k8s_delete" || kind === "volume_removed" || kind === "db_drop" || kind === "db_bulk_delete") return true;
  return kind === "container_lifecycle" && ["destroy", "remove", "delete"].includes(fields?.action || "");
}

/** isDeleteAction: a panel audit action that deleted something on a host. */
export function isDeleteAction(action: string) {
  return /(^|[._])(delete|remove|destroy|purge|uninstall|drop)([._]|$)/.test(action) && !/^recovery\./.test(action);
}

function query(request: DeletionRequest) {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(request)) if (value) params.set(key, String(value));
  return params.toString();
}

export function DeletionCardButton({ request, size = "sm" }: { request: DeletionRequest; size?: "sm" | "default" }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button size={size} variant="outline" onClick={() => setOpen(true)}><FileX2 className="h-3.5 w-3.5" />{t("deletionCard.open")}</Button>
      {open && <DeletionCardDialog request={request} onClose={() => setOpen(false)} />}
    </>
  );
}

export function DeletionCardDialog({ request, onClose }: { request: DeletionRequest; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const key = query(request);
  const card = useV8Query((signal) => v8Api.call<{ card: Card }>("GET", `/api/v8/deletion-card?${key}`, undefined, { signal }), [key], { passSignal: true });
  const [restoring, setRestoring] = useState<RecoveryPoint | null>(null);
  const [pitr, setPitr] = useState<Candidate | null>(null);
  const [keeping, setKeeping] = useState("");
  const [error, setError] = useState("");
  const data = card.data?.card;
  const subject = data?.subject;

  const kindLabel = (kind: string) => t(`recycleBin.kind_${kind}`);
  const restoreFrom = (candidate: Candidate) => {
    if (!candidate.pointId) return;
    setRestoring({ id: candidate.pointId, kind: candidateKind[candidate.kind] || "file", object: candidate.label, label: candidate.label, source: "panel", storage: "host", size: candidate.size || 0, encrypted: false, state: "kept", createdAt: candidate.at, expiresAt: candidate.at });
  };
  const keep = async (candidate: Candidate) => {
    setKeeping(candidate.id);
    setError("");
    try {
      const body = "eventId" in request ? { eventId: request.eventId, candidateId: candidate.id } : { hostId: request.hostId, target: request.target, at: request.at, candidateId: candidate.id };
      const response = await v8Api.call<{ point: RecoveryPoint }>("POST", "/api/v8/deletion-card/keep", body);
      toast(t("deletionCard.kept"));
      setRestoring(response.point);
      card.reload();
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setKeeping("");
    }
  };

  const clueText = (clue: Clue) => {
    const p = clue.params || {};
    const source = SOURCES.includes(clue.source) ? clue.source : "outside";
    return t(`deletionCard.src_${source}`, {
      who: clue.who || "—",
      action: p.action ? ` · ${p.action}` : "",
      uid: p.uid || "—",
      comm: p.comm || "—",
      exe: p.exe || "—",
      count: p.count || "0",
      verb: p.verb || "delete",
      origin: p.origin ? t("deletionCard.fromOrigin", { origin: p.origin }) : "",
      target: source === "privilege" ? (p.target ? ` · ${p.target}` : "") : p.target || "",
      line: p.line || "",
      client: p.client ? t("deletionCard.fromClient", { client: p.client }) : "",
    });
  };
  const subjectText = (item: Subject) => t(`deletionCard.subject_${item.kind === "db_delete" && !item.drop ? "db_rows" : SUBJECTS.includes(item.kind) ? item.kind : "panel"}`, {
    host: item.host || item.hostId || "—",
    target: item.target,
    files: item.files || 0,
    size: formatBytes(item.bytes || 0),
    since: item.since ? formatTimestamp(item.since) : "—",
    at: formatTimestamp(item.at),
    actor: item.actor || "—",
    statement: item.statement || "—",
    rows: item.rows || 0,
  });

  return (
    <>
      <Dialog open onOpenChange={(open) => { if (!open && !keeping) onClose(); }}>
        <DialogContent className="max-w-2xl">
          <DialogHeader>
            <DialogTitle>{t("deletionCard.title")}</DialogTitle>
            <DialogDescription className="break-words">{subject ? subjectText(subject) : t("deletionCard.loading")}</DialogDescription>
          </DialogHeader>
          <DialogBody className="space-y-5">
            {card.error ? <ErrorNotice error={card.error} onRetry={card.reload} compact />
              : !data ? <Loader2 className="mx-auto my-8 h-5 w-5 animate-spin text-muted-foreground" />
              : (
                <>
                  {subject?.sample && subject.sample.length > 0 && (
                    <section className="space-y-1.5">
                      <h3 className="text-xs font-medium text-muted-foreground">{t("deletionCard.sample")}</h3>
                      <ul className="max-h-32 overflow-y-auto rounded-lg border p-2 font-mono text-xs">
                        {subject.sample.map((name) => <li key={name} className="truncate" title={name}>{name}</li>)}
                      </ul>
                    </section>
                  )}
                  <section className="space-y-2">
                    <h3 className="text-sm font-medium">{t("deletionCard.who")}</h3>
                    {data.attribution.length === 0 ? <p className="text-sm text-muted-foreground">{t("deletionCard.whoNone")}</p> : (
                      <ul className="space-y-1.5">
                        {data.attribution.map((clue, index) => (
                          <li key={`${clue.source}-${index}`} className="flex flex-wrap items-start gap-2 text-sm">
                            <Badge variant={strengthTone[clue.strength] || "outline"}>{t(`deletionCard.strength_${STRENGTHS.includes(clue.strength) ? clue.strength : "clue"}`)}</Badge>
                            <span className="min-w-0 flex-1 break-words">{clueText(clue)}</span>
                            {clue.at && !clue.at.startsWith("0001") && <span className="text-xs tabular-nums text-muted-foreground">{formatTimestamp(clue.at)}</span>}
                          </li>
                        ))}
                      </ul>
                    )}
                    <p className="text-xs text-muted-foreground">{t("deletionCard.strengthHint")}</p>
                  </section>
                  {data.missing.length > 0 && (
                    <section className="space-y-1.5 rounded-lg border border-warning/30 bg-warning/10 p-3">
                      <h3 className="text-sm font-medium text-warning">{t("deletionCard.missing")}</h3>
                      {data.missing.filter((item) => MISSING.includes(item.code)).map((item) => <p key={item.code} className="text-sm">{t(`deletionCard.missing_${item.code === "db_no_account" ? `db_no_account_${item.detail === "postgresql" ? "postgresql" : "mysql"}` : item.code}`, { detail: item.detail || "" })}</p>)}
                    </section>
                  )}
                  <section className="space-y-2">
                    <h3 className="text-sm font-medium">{t("deletionCard.ways")}</h3>
                    {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
                    {data.candidates.length === 0 ? <p className="text-sm text-muted-foreground">{t("deletionCard.waysNone")}</p> : (
                      <ul className="space-y-2">
                        {data.candidates.map((candidate) => (
                          <li key={candidate.id} className="flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2 text-sm">
                            <div className="min-w-48 flex-1 space-y-1">
                              <div className="flex min-w-0 flex-wrap items-center gap-2">
                                <Badge variant="outline">{t(`deletionCard.from_${candidate.kind}`)}</Badge>
                                <span className="truncate font-mono text-xs" title={candidate.label}>{candidate.label}</span>
                              </div>
                              <p className="text-xs text-muted-foreground">
                                {formatTimestamp(candidate.at)}
                                {" · "}<span className={candidate.lossSeconds > 0 ? "text-warning" : "text-success"}>{candidate.lossSeconds > 0 ? t("deletionCard.loss", { span: formatDuration(roundSpan(candidate.lossSeconds)) }) : t("deletionCard.lossNone")}</span>
                                {candidate.size ? ` · ${formatBytes(candidate.size)}` : ""}
                                {candidate.files ? ` · ${t(candidate.kind === "k8s_export" ? "deletionCard.objects" : "deletionCard.files", { n: candidate.files })}` : ""}
                                {" · "}{t("deletionCard.estimate", { span: formatDuration(roundSpan(candidate.estimateSeconds)) })}
                              </p>
                            </div>
                            {candidate.pointId && <Button size="sm" variant="outline" onClick={() => restoreFrom(candidate)}><RotateCcw className="h-3.5 w-3.5" />{t("deletionCard.restore")}</Button>}
                            {candidate.keep && <Button size="sm" variant="outline" loading={keeping === candidate.id} disabled={Boolean(keeping)} onClick={() => void keep(candidate)}><RotateCcw className="h-3.5 w-3.5" />{t("deletionCard.keep")}</Button>}
                            {candidate.kind === "pitr" && subject?.hostId && <Button size="sm" variant="outline" onClick={() => setPitr(candidate)}><RotateCcw className="h-3.5 w-3.5" />{t("deletionCard.pitrRestore")}</Button>}
                            {candidate.link && <Button size="sm" variant="ghost" onClick={() => openAppPath(candidate.link || "")}>{t("deletionCard.openBackup")}</Button>}
                          </li>
                        ))}
                      </ul>
                    )}
                    <p className="text-xs text-muted-foreground">{t("deletionCard.waysHint")}</p>
                  </section>
                </>
              )}
          </DialogBody>
          <DialogFooter><Button variant="outline" disabled={Boolean(keeping)} onClick={onClose}>{t("deletionCard.close")}</Button></DialogFooter>
        </DialogContent>
      </Dialog>
      {pitr && subject?.hostId && <PITRRestoreDialog hostId={subject.hostId} engine={pitr.engine || subject.engine || ""} database={pitr.database || subject.database} at={pitr.at} onClose={() => setPitr(null)} onStarted={() => setPitr(null)} />}
      <RestoreDialog point={restoring} kindLabel={kindLabel} onClose={() => setRestoring(null)} onRestored={() => { setRestoring(null); card.reload(); }} />
    </>
  );
}
