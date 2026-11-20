// Audit protection (log audit LA5): audit health, daily signed seals with
// their offsite copies, legal holds, export to a SIEM and the log archive,
// with the boundary of what the panel can promise.
import "@/i18n/pages/audit-keep";
import { useRef, useState, type ReactNode } from "react";
import { Archive, Download, FileCheck2, Info, Loader2, Lock, LockOpen, Plus, Send, ShieldAlert, ShieldCheck, Stamp } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n, listSep } from "@/i18n";
import "@/i18n/pages/inspection-fixes";
import { errorMessage } from "@/errors";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { toLocalInput } from "@/pages/audit-detect";

type HostRef = { hostId: string; name: string };
type HostCount = HostRef & { count: number };
type SealCopy = { targetId: string; targetName: string; at?: string; error?: string };
/** A host the chain still covers but the panel no longer has shows as a
 * deleted host with a short ID, not its 43-character ID (B8-05). */
function chainHostName(item: { name?: string; hostId: string }, t: (key: string, values?: Record<string, string | number>) => string) {
  if (item.name && item.name !== item.hostId) return item.name;
  return t("inspectionFixes.deletedHost", { id: item.hostId.length > 10 ? `${item.hostId.slice(0, 8)}…` : item.hostId });
}

export type Seal = { day: string; sealedAt: string; digest: string; hosts: number; segments: number; panelSeq: number; copies: SealCopy[] | null };
type SealProblem = { day: string; kind: string; hostId?: string; ref?: string; detail?: string };
type SealCheck = { checkedAt: string; seals: number; compared: number; removed: number; problems: SealProblem[] | null };
type ExportStatus = { enabled: boolean; sent: number; lastSentAt?: string; lastError?: string; lastErrorAt?: string; buffered: number; dropped: number };
export type AuditHealth = {
  checkedAt: string;
  intact: boolean;
  problems: string[] | null;
  panel?: { intact: boolean; checked: number; unchained?: number; brokenAt?: number; reason?: string };
  hosts: Array<HostRef & { intact: boolean; checked: number; problem?: string }> | null;
  seals: { last?: Seal; lastOffsiteAt?: string; targets: number; missing: string[] | null; check?: SealCheck };
  gaps: HostCount[] | null;
  ledger: HostCount[] | null;
  retention: { auditDays: number; panelDays: number; opsDays: number; required: number; meets: boolean };
  notCollecting: HostRef[] | null;
  holds: number;
  export: Record<string, ExportStatus> | null;
  archive: { enabled: boolean; failures: number; lastError?: string };
};
type Hold = { id: string; name: string; reason?: string; hostIds: string[] | null; from: string; to?: string; createdBy: string; createdAt: string; releasedAt?: string; releasedBy?: string; releaseNote?: string; investigation?: string; hosts: Array<{ id: string; name: string }>; active: boolean };
type ExportSettings = {
  syslog: { enabled: boolean; address: string; tls: boolean; ca?: string; skipVerify: boolean; auditOnly: boolean };
  webhook: { enabled: boolean; url: string; secret?: string; hasSecret: boolean; auditOnly: boolean };
  pushEvents: boolean;
  archive: { enabled: boolean; targetId: string; importDays: number };
};
type ExportResponse = { settings: ExportSettings; status: Record<string, ExportStatus>; targets: Array<{ id: string; name: string }> };
type Archived = { segmentId: string; hostId: string; host: string; source: string; from: string; to: string; lines: number; bytes: number; sha256: string; archivedAt: string; importedAt?: string; importUntil?: string };

/** A zero time from Go means "not set". */
function realTime(value?: string) {
  return value && !value.startsWith("0001-") ? value : "";
}

/** problemText is one health problem in words. */
export function problemText(t: (key: string, values?: Record<string, string | number>) => string, problem: string, hostName: (id: string) => string) {
  const [kind, ref = ""] = problem.split(/:(.*)/s);
  switch (kind) {
    case "host_chain":
      return t("auditKeep.problem_host_chain", { host: hostName(ref) });
    case "export":
      return t("auditKeep.problem_export", { name: ref });
    case "panel_chain":
      return t("auditKeep.problem_panel_chain");
    case "seals":
      return t("auditKeep.problem_seals");
    case "seals_missing":
      return t("auditKeep.problem_seals_missing");
    case "seal_offsite":
      return t("auditKeep.problem_seal_offsite");
    case "retention":
      return t("auditKeep.problem_retention");
    default:
      return problem;
  }
}

function sealProblemText(t: (key: string) => string, kind: string) {
  switch (kind) {
    case "signature": return t("auditKeep.sealProblem_signature");
    case "link": return t("auditKeep.sealProblem_link");
    case "panel": return t("auditKeep.sealProblem_panel");
    case "host": return t("auditKeep.sealProblem_host");
    case "segment": return t("auditKeep.sealProblem_segment");
    case "offsite": return t("auditKeep.sealProblem_offsite");
    case "offsite_missing": return t("auditKeep.sealProblem_offsite_missing");
    default: return kind;
  }
}

/** useAuditHealth reads the last health result (cheap; the full check runs daily). */
export function useAuditHealth(enabled: boolean) {
  return useV8Query((signal) => (enabled ? v8Api.call<{ health: AuditHealth }>("GET", "/api/v8/audit/health", undefined, { signal }).then((value) => value.health) : Promise.resolve(undefined)), [enabled], { passSignal: true, dedupKey: `audit-health:${enabled}`, cacheTtlMs: 60_000 });
}

/** AuditHealthLine is the audit page's one-line status: the chain and the last offsite seal. */
export function AuditHealthLine({ onOpen }: { onOpen: () => void }) {
  const { t } = useI18n();
  const health = useAuditHealth(true);
  const value = health.data;
  if (!value) return null;
  const chainOk = value.panel ? value.panel.intact : true;
  const offsite = realTime(value.seals?.lastOffsiteAt);
  return (
    <PlainButton type="button" onClick={onOpen} className="flex flex-wrap items-center gap-x-3 gap-y-1 text-left text-xs text-muted-foreground hover:text-foreground" data-testid="audit-health-line">
      <span className={cn("flex items-center gap-1", chainOk ? "text-success" : "text-destructive")}>{chainOk ? <ShieldCheck className="h-3.5 w-3.5" /> : <ShieldAlert className="h-3.5 w-3.5" />}{t(chainOk ? "auditKeep.chainIntact" : "auditKeep.chainBroken")}</span>
      <span className={cn(!offsite && "text-warning")}>{offsite ? t("auditKeep.lastOffsite", { time: formatTimestamp(offsite) }) : t("auditKeep.noOffsite")}</span>
      {!value.intact && <span className="text-destructive">{t("auditKeep.healthBad", { n: value.problems?.length || 0 })}</span>}
    </PlainButton>
  );
}

/** AuditHealthCard is the security center's 审计健康 card. */
export function AuditHealthCard({ onOpen }: { onOpen: () => void }) {
  const { t } = useI18n();
  const health = useAuditHealth(true);
  const value = health.data;
  if (health.error || (!value && !health.loading)) return null;
  const problems = value?.problems || [];
  const offsite = realTime(value?.seals?.lastOffsiteAt);
  return (
    <Card data-testid="audit-health-card">
      <CardContent className="flex flex-col gap-3 pt-5 sm:flex-row sm:items-center">
        <div className={cn("grid h-10 w-10 shrink-0 place-items-center rounded-xl", !value ? "bg-muted" : value.intact ? "bg-success/12 text-success" : "bg-destructive/12 text-destructive")}>
          {!value ? <Loader2 className="h-5 w-5 animate-spin" /> : value.intact ? <ShieldCheck className="h-5 w-5" /> : <ShieldAlert className="h-5 w-5" />}
        </div>
        <div className="min-w-0 flex-1">
          <p className="text-sm font-medium">{t("auditKeep.health")} · {value ? (value.intact ? t("auditKeep.healthOk") : t("auditKeep.healthBad", { n: problems.length })) : "…"}</p>
          {value && (
            <p className="mt-0.5 text-xs text-muted-foreground">
              {[offsite ? t("auditKeep.lastOffsite", { time: formatTimestamp(offsite) }) : t("auditKeep.noOffsite"), value.holds ? `${t("auditKeep.holdsActive")} ${value.holds}` : "", problems.slice(0, 2).map((problem) => problemText(t, problem, (id) => id)).join("；")].filter(Boolean).join(" · ")}
            </p>
          )}
        </div>
        <Button variant="outline" size="sm" onClick={onOpen}>{t("auditKeep.view")}</Button>
      </CardContent>
    </Card>
  );
}

function Section({ icon, title, hint, actions, children }: { icon: ReactNode; title: string; hint?: string; actions?: ReactNode; children: ReactNode }) {
  return (
    <Card>
      <CardContent className="space-y-4 pt-5">
        <div className="flex flex-col justify-between gap-2 sm:flex-row sm:items-start">
          <div className="min-w-0">
            <p className="flex items-center gap-2 text-sm font-semibold">{icon}{title}</p>
            {hint && <p className="mt-1 max-w-3xl text-xs text-muted-foreground">{hint}</p>}
          </div>
          {actions && <div className="flex shrink-0 flex-wrap gap-2">{actions}</div>}
        </div>
        {children}
      </CardContent>
    </Card>
  );
}

function Fact({ label, children, tone }: { label: string; children: ReactNode; tone?: string }) {
  return (
    <div className="rounded-lg border bg-card px-3 py-2">
      <p className="text-xs text-muted-foreground">{label}</p>
      <div className={cn("mt-0.5 text-sm", tone)}>{children}</div>
    </div>
  );
}

function statusLine(t: (key: string, values?: Record<string, string | number>) => string, status?: ExportStatus) {
  if (!status?.enabled) return t("auditKeep.off");
  return [t("auditKeep.statusSent", { n: status.sent }), realTime(status.lastSentAt) ? t("auditKeep.statusLast", { time: formatTimestamp(status.lastSentAt) }) : "", status.buffered ? t("auditKeep.statusBuffered", { size: formatBytes(status.buffered) }) : "", status.dropped ? t("auditKeep.statusDropped", { n: status.dropped }) : "", status.lastError ? t("auditKeep.statusError", { error: status.lastError }) : ""].filter(Boolean).join(" · ");
}

function HealthSection({ hostName }: { hostName: (id: string) => string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const health = useAuditHealth(true);
  const [running, setRunning] = useState(false);
  const [fresh, setFresh] = useState<AuditHealth | null>(null);
  const value = fresh || health.data;
  const run = async () => {
    setRunning(true);
    try {
      setFresh((await v8Api.call<{ health: AuditHealth }>("POST", "/api/v8/audit/health")).health);
    } catch (error) {
      toast(t("auditKeep.healthRun"), errorMessage(error, t));
    } finally {
      setRunning(false);
    }
  };
  const problems = value?.problems || [];
  const hosts = value?.hosts || [];
  const check = value?.seals?.check;
  const retentionDays = (days: number) => (days > 0 ? t("auditKeep.retentionDays", { n: days }) : t("auditKeep.retentionForever"));
  return (
    <Section
      icon={value && !value.intact ? <ShieldAlert className="h-4 w-4 text-destructive" /> : <ShieldCheck className="h-4 w-4 text-success" />}
      title={t("auditKeep.health")}
      hint={value ? t("auditKeep.checkedAt", { time: formatTimestamp(value.checkedAt) }) : undefined}
      actions={<Button variant="outline" size="sm" loading={running} onClick={() => void run()}>{running ? t("auditKeep.healthRunning") : t("auditKeep.healthRun")}</Button>}
    >
      {health.error && !value ? <ErrorNotice error={health.error} /> : !value ? <Loader2 className="mx-auto h-5 w-5 animate-spin text-muted-foreground" /> : (
        <>
          {problems.length > 0 ? (
            <div role="alert" className="space-y-1 rounded-lg border border-destructive/40 bg-destructive/5 p-3 text-sm text-destructive">
              <p className="font-medium">{t("auditKeep.healthBad", { n: problems.length })}</p>
              <ul className="list-disc space-y-0.5 pl-5">{problems.map((problem) => <li key={problem}>{problemText(t, problem, hostName)}</li>)}</ul>
            </div>
          ) : <p role="status" className="flex items-center gap-2 text-sm text-success"><ShieldCheck className="h-4 w-4" />{t("auditKeep.healthOk")}</p>}
          <div className="grid gap-2 [grid-template-columns:repeat(auto-fit,minmax(220px,1fr))]">
            <Fact label={t("auditKeep.panelChain")} tone={value.panel && !value.panel.intact ? "text-destructive" : ""}>{value.panel ? `${t(value.panel.intact ? "auditKeep.chainIntact" : "auditKeep.chainBroken")} · ${t("auditKeep.panelChainValue", { n: value.panel.checked })}` : t("auditKeep.none")}</Fact>
            <Fact label={t("auditKeep.hostChains")} tone={hosts.some((host) => !host.intact) ? "text-destructive" : ""}>{hosts.length ? t("auditKeep.hostChainsValue", { ok: hosts.filter((host) => host.intact).length, n: hosts.length }) : t("auditKeep.none")}</Fact>
            <Fact label={t("auditKeep.seals")} tone={realTime(value.seals.lastOffsiteAt) ? "" : "text-warning"}>{realTime(value.seals.lastOffsiteAt) ? t("auditKeep.lastOffsite", { time: formatTimestamp(value.seals.lastOffsiteAt) }) : t("auditKeep.noOffsite")}</Fact>
            <Fact label={t("auditKeep.retention")} tone={value.retention.meets ? "" : "text-warning"}>
              {t("auditKeep.retentionValue", { panel: retentionDays(value.retention.panelDays), audit: retentionDays(value.retention.auditDays), ops: retentionDays(value.retention.opsDays) })}
              {!value.retention.meets && <span className="block text-xs">{t("auditKeep.retentionShort", { n: value.retention.required })}</span>}
            </Fact>
            <Fact label={t("auditKeep.notCollecting")} tone={value.notCollecting?.length ? "text-warning" : ""}>{value.notCollecting?.length ? value.notCollecting.map((host) => host.name || host.hostId).join(listSep()) : t("auditKeep.none")}</Fact>
            <Fact label={t("auditKeep.gaps")} tone={value.gaps?.length ? "text-warning" : ""}>{value.gaps?.length ? value.gaps.map((item) => t("auditKeep.gapsValue", { host: chainHostName(item, t), n: item.count })).join("；") : t("auditKeep.none")}</Fact>
            <Fact label={t("auditKeep.ledger")} tone={value.ledger?.length ? "text-warning" : ""}>{value.ledger?.length ? value.ledger.map((item) => t("auditKeep.gapsValue", { host: chainHostName(item, t), n: item.count })).join("；") : t("auditKeep.none")}</Fact>
            <Fact label={t("auditKeep.holdsActive")}>{value.holds || t("auditKeep.none")}</Fact>
            <Fact label={t("auditKeep.exportStatus")}>{["syslog", "webhook"].map((name) => `${name}: ${statusLine(t, value.export?.[name])}`).join(" · ")}</Fact>
            <Fact label={t("auditKeep.archiveStatus")} tone={value.archive.failures ? "text-warning" : ""}>{value.archive.enabled ? (value.archive.failures ? t("auditKeep.archiveFailing", { n: value.archive.failures, error: value.archive.lastError || "" }) : t("auditKeep.on")) : t("auditKeep.off")}</Fact>
          </div>
          {check && check.seals > 0 && (
            <p className={cn("text-xs", check.problems?.length ? "text-destructive" : "text-muted-foreground")}>
              {check.problems?.length
                ? t("auditKeep.sealCheckProblems", { n: check.seals, problems: [...new Set(check.problems.map((problem) => `${problem.day} ${sealProblemText(t, problem.kind)}`))].slice(0, 6).join("；") })
                : t("auditKeep.sealCheckClean", { n: check.seals })}
            </p>
          )}
          {value.seals.targets === 0 && <p className="text-xs text-warning">{t("auditKeep.noTargets")}</p>}
        </>
      )}
    </Section>
  );
}

function SealsSection({ isAdmin }: { isAdmin: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const seals = useV8Query((signal) => v8Api.call<{ seals: Seal[] }>("GET", "/api/v8/audit/seals?limit=30", undefined, { signal }).then((value) => value.seals || []), [], { passSignal: true, dedupKey: "audit-seals" });
  const [sealing, setSealing] = useState(false);
  const [checking, setChecking] = useState(false);
  const [check, setCheck] = useState<{ day: string; signature: string; stored: boolean; matches: boolean; hosts: number; segments: number; sealedAt: string } | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const sealNow = async () => {
    setSealing(true);
    try {
      await v8Api.call("POST", "/api/v8/audit/seals");
      seals.reload();
    } catch (error) {
      toast(t("auditKeep.sealNow"), errorMessage(error, t));
    } finally {
      setSealing(false);
    }
  };
  const verify = async (file?: File) => {
    if (!file) return;
    setChecking(true);
    try {
      const form = new FormData();
      form.append("file", file);
      const response = await fetch("/api/v8/audit/seals/verify", { method: "POST", credentials: "include", body: form });
      const body = (await response.json()) as { check?: typeof check; message?: string };
      if (!response.ok || !body.check) throw new Error(body.message || `HTTP ${response.status}`);
      setCheck(body.check);
    } catch (error) {
      toast(t("auditKeep.sealVerify"), errorMessage(error, t));
    } finally {
      setChecking(false);
      if (fileInput.current) fileInput.current.value = "";
    }
  };
  const list = seals.data || [];
  return (
    <Section
      icon={<Stamp className="h-4 w-4 text-primary" />}
      title={t("auditKeep.seals")}
      hint={t("auditKeep.sealsHint")}
      actions={<>
        {isAdmin && <Button variant="outline" size="sm" loading={sealing} onClick={() => void sealNow()}><Stamp className="h-4 w-4" />{t("auditKeep.sealNow")}</Button>}
        <Button variant="outline" size="sm" loading={checking} onClick={() => fileInput.current?.click()}><FileCheck2 className="h-4 w-4" />{t("auditKeep.sealVerify")}</Button>
        <Input ref={fileInput} type="file" accept=".json,application/json" className="hidden" aria-label={t("auditKeep.sealPick")} onChange={(event) => void verify(event.target.files?.[0])} />
      </>}
    >
      {seals.error ? <ErrorNotice error={seals.error} /> : seals.loading && !seals.data ? <Loader2 className="mx-auto h-5 w-5 animate-spin text-muted-foreground" /> : list.length === 0 ? <p className="text-sm text-muted-foreground">{t("auditKeep.sealEmpty")}</p> : (
        <div className="overflow-x-auto">
          <table className="w-full min-w-[560px] text-sm">
            <thead className="text-left text-xs text-muted-foreground">
              <tr><th className="py-2 pr-3 font-normal">{t("auditKeep.sealDay")}</th><th className="py-2 pr-3 font-normal">{t("auditKeep.sealHosts")}</th><th className="py-2 pr-3 font-normal">{t("auditKeep.sealSegments")}</th><th className="py-2 pr-3 font-normal">{t("auditKeep.sealCopies")}</th><th className="py-2 font-normal" /></tr>
            </thead>
            <tbody className="divide-y">
              {list.map((seal) => (
                <tr key={seal.day}>
                  <td className="py-2 pr-3"><span className="font-medium tabular-nums">{seal.day}</span><span className="block font-mono text-micro text-muted-foreground" title={seal.digest}>{seal.digest.slice(0, 16)}…</span></td>
                  <td className="py-2 pr-3 tabular-nums">{seal.hosts}</td>
                  <td className="py-2 pr-3 tabular-nums">{seal.segments}</td>
                  <td className="py-2 pr-3">
                    {(seal.copies || []).length === 0 ? <Badge variant="warning">{t("auditKeep.sealNotCopied")}</Badge> : (seal.copies || []).map((copy) => (
                      <Badge key={copy.targetId} variant={copy.error && !realTime(copy.at) ? "danger" : "success"} className="mr-1" title={copy.error ? t("auditKeep.sealCopyFailed", { error: copy.error }) : realTime(copy.at) ? formatTimestamp(copy.at) : ""}>{copy.targetName || copy.targetId}</Badge>
                    ))}
                  </td>
                  <td className="py-2 text-right"><Button variant="ghost" size="sm" onClick={() => { window.location.href = `/api/v8/audit/seals/${encodeURIComponent(seal.day)}`; }}><Download className="h-4 w-4" />{t("auditKeep.sealDownload")}</Button></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {check && (
        <Dialog open onOpenChange={(open) => !open && setCheck(null)}>
          <DialogContent className="max-w-lg">
            <DialogHeader><DialogTitle>{t("auditKeep.sealCheckTitle")}</DialogTitle><DialogDescription>{check.day}</DialogDescription></DialogHeader>
            <div className="space-y-2 text-sm">
              <p className={check.signature === "valid" ? "text-success" : "text-destructive"}>{t(check.signature === "valid" ? "auditKeep.sealCheckValid" : "auditKeep.sealCheckInvalid")}</p>
              <p className={!check.stored ? "text-muted-foreground" : check.matches ? "text-success" : "text-destructive"}>{t(!check.stored ? "auditKeep.sealCheckMissing" : check.matches ? "auditKeep.sealCheckStored" : "auditKeep.sealCheckDiffers", { day: check.day })}</p>
              <p className="text-xs text-muted-foreground">{t("auditKeep.sealCheckMeta", { hosts: check.hosts, segments: check.segments, time: formatTimestamp(check.sealedAt) })}</p>
            </div>
          </DialogContent>
        </Dialog>
      )}
    </Section>
  );
}

function HoldDialog({ hostNames, onClose, onCreated }: { hostNames: Map<string, string>; onClose: () => void; onCreated: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [name, setName] = useState("");
  const [reason, setReason] = useState("");
  const [from, setFrom] = useState(() => toLocalInput(new Date(Date.now() - 7 * 86_400_000).toISOString()));
  const [to, setTo] = useState("");
  const [hosts, setHosts] = useState<string[]>([]);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const submit = async () => {
    const fromDate = new Date(from);
    const toDate = to ? new Date(to) : null;
    if (!name.trim() || Number.isNaN(fromDate.getTime()) || (toDate && (Number.isNaN(toDate.getTime()) || toDate <= fromDate))) {
      setError(t("auditKeep.holdInvalid"));
      return;
    }
    setSaving(true);
    try {
      await v8Api.call("POST", "/api/v8/audit/holds", { name: name.trim(), reason: reason.trim(), hostIds: hosts, from: fromDate.toISOString(), ...(toDate ? { to: toDate.toISOString() } : {}) });
      toast(t("auditKeep.holdCreated"));
      onCreated();
      onClose();
    } catch (failure) {
      setError(errorMessage(failure, t));
    } finally {
      setSaving(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader><DialogTitle>{t("auditKeep.holdNew")}</DialogTitle><DialogDescription>{t("auditKeep.holdsHint")}</DialogDescription></DialogHeader>
        <DialogBody className="space-y-3">
          <Field label={t("auditKeep.holdName")} required><Input value={name} maxLength={120} onChange={(event) => setName(event.target.value)} /></Field>
          <Field label={t("auditKeep.holdReason")} optional={t("auditKeep.holdReasonOptional")}><Textarea rows={2} value={reason} maxLength={2000} onChange={(event) => setReason(event.target.value)} /></Field>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t("auditKeep.holdFrom")} required><Input type="datetime-local" value={from} onChange={(event) => setFrom(event.target.value)} /></Field>
            <Field label={t("auditKeep.holdTo")} hint={t("auditKeep.holdToHint")}><Input type="datetime-local" value={to} onChange={(event) => setTo(event.target.value)} /></Field>
          </div>
          <fieldset className="space-y-1 text-sm">
            <legend className="text-muted-foreground">{t("auditKeep.holdHosts")}</legend>
            <p className="text-xs text-muted-foreground">{t("auditKeep.holdHostsHint")}</p>
            <div className="grid max-h-40 gap-1 overflow-y-auto sm:grid-cols-2">
              {[...hostNames.entries()].map(([id, label]) => (
                <label key={id} className="flex items-center gap-2"><Checkbox checked={hosts.includes(id)} onChange={(event) => setHosts(event.target.checked ? [...hosts, id] : hosts.filter((item) => item !== id))} /><span className="truncate">{label}</span></label>
              ))}
            </div>
          </fieldset>
          {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter><Button variant="outline" onClick={onClose}>{t("common.cancel")}</Button><Button loading={saving} onClick={() => void submit()}><Lock className="h-4 w-4" />{t("auditKeep.holdNew")}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ReleaseDialog({ hold, onClose, onReleased }: { hold: Hold; onClose: () => void; onReleased: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [note, setNote] = useState("");
  const [saving, setSaving] = useState(false);
  const release = async () => {
    setSaving(true);
    try {
      await v8Api.call("POST", `/api/v8/audit/holds/${encodeURIComponent(hold.id)}/release`, { note: note.trim() });
      toast(t("auditKeep.holdReleased"));
      onReleased();
      onClose();
    } catch (error) {
      toast(t("auditKeep.holdRelease"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader><DialogTitle>{t("auditKeep.holdReleaseTitle", { name: hold.name })}</DialogTitle><DialogDescription>{t("auditKeep.holdReleaseHint")}</DialogDescription></DialogHeader>
        <Field label={t("auditKeep.holdReleaseNote")} optional={t("auditKeep.holdReasonOptional")}><Textarea rows={2} value={note} maxLength={2000} onChange={(event) => setNote(event.target.value)} /></Field>
        <DialogFooter><Button variant="outline" onClick={onClose}>{t("common.cancel")}</Button><Button variant="destructive" loading={saving} onClick={() => void release()}><LockOpen className="h-4 w-4" />{t("auditKeep.holdRelease")}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function HoldsSection({ isAdmin, hostNames }: { isAdmin: boolean; hostNames: Map<string, string> }) {
  const { t } = useI18n();
  const [showReleased, setShowReleased] = useState(false);
  const [creating, setCreating] = useState(false);
  const [releasing, setReleasing] = useState<Hold | null>(null);
  const holds = useV8Query((signal) => v8Api.call<{ holds: Hold[] }>("GET", `/api/v8/audit/holds${showReleased ? "?released=1" : ""}`, undefined, { signal }).then((value) => value.holds || []), [showReleased], { passSignal: true, dedupKey: `audit-holds:${showReleased}` });
  const list = holds.data || [];
  const span = (hold: Hold) => `${formatTimestamp(hold.from)} – ${realTime(hold.to) ? formatTimestamp(hold.to) : t("auditKeep.holdUntilReleased")}`;
  return (
    <Section
      icon={<Lock className="h-4 w-4 text-primary" />}
      title={t("auditKeep.holds")}
      hint={t("auditKeep.holdsHint")}
      actions={<>
        <label className="flex items-center gap-2 text-xs text-muted-foreground"><Switch size="sm" checked={showReleased} onCheckedChange={setShowReleased} aria-label={t("auditKeep.holdShowReleased")} />{t("auditKeep.holdShowReleased")}</label>
        {isAdmin && <Button size="sm" onClick={() => setCreating(true)}><Plus className="h-4 w-4" />{t("auditKeep.holdNew")}</Button>}
      </>}
    >
      {holds.error ? <ErrorNotice error={holds.error} /> : holds.loading && !holds.data ? <Loader2 className="mx-auto h-5 w-5 animate-spin text-muted-foreground" /> : list.length === 0 ? <p className="text-sm text-muted-foreground">{t("auditKeep.holdEmpty")}</p> : (
        <ul className="divide-y">
          {list.map((hold) => (
            <li key={hold.id} className="flex flex-col gap-2 py-3 sm:flex-row sm:items-start" data-testid="audit-hold">
              <div className="min-w-0 flex-1 space-y-0.5">
                <p className="flex flex-wrap items-center gap-2 text-sm font-medium">{hold.active ? <Lock className="h-3.5 w-3.5 text-primary" /> : <LockOpen className="h-3.5 w-3.5 text-muted-foreground" />}{hold.investigation ? t("auditKeep.holdFromCase", { name: hold.name }) : hold.name}{!hold.active && <Badge variant="secondary">{t("auditKeep.holdReleasedBadge")}</Badge>}</p>
                <p className="text-xs text-muted-foreground">{span(hold)} · {hold.hosts?.length ? hold.hosts.map((host) => host.name || host.id).join(listSep()) : t("auditKeep.holdAllHosts")}</p>
                {hold.reason && <p className="text-xs">{hold.reason}</p>}
                <p className="text-micro text-muted-foreground">{t("auditKeep.holdCreatedBy", { by: hold.createdBy, time: formatTimestamp(hold.createdAt) })}{realTime(hold.releasedAt) ? ` · ${t("auditKeep.holdReleasedBy", { by: hold.releasedBy || "", time: formatTimestamp(hold.releasedAt) })}${hold.releaseNote ? `：${hold.releaseNote}` : ""}` : ""}</p>
              </div>
              {hold.active && (hold.investigation ? <span className="text-xs text-muted-foreground">{t("auditKeep.holdCaseNote")}</span> : isAdmin && <Button variant="outline" size="sm" onClick={() => setReleasing(hold)}><LockOpen className="h-4 w-4" />{t("auditKeep.holdRelease")}</Button>)}
            </li>
          ))}
        </ul>
      )}
      {creating && <HoldDialog hostNames={hostNames} onClose={() => setCreating(false)} onCreated={holds.reload} />}
      {releasing && <ReleaseDialog hold={releasing} onClose={() => setReleasing(null)} onReleased={holds.reload} />}
    </Section>
  );
}

function ExportSection({ isAdmin }: { isAdmin: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const loaded = useV8Query((signal) => v8Api.call<ExportResponse>("GET", "/api/v8/audit/export", undefined, { signal }), [], { passSignal: true, dedupKey: "audit-export" });
  const [draft, setDraft] = useState<ExportSettings | null>(null);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState("");
  const settings = draft || loaded.data?.settings;
  if (loaded.error) return <Section icon={<Send className="h-4 w-4 text-primary" />} title={t("auditKeep.export")}><ErrorNotice error={loaded.error} /></Section>;
  if (!settings) return null;
  const change = (next: Partial<ExportSettings>) => setDraft({ ...settings, ...next });
  const save = async () => {
    setSaving(true);
    try {
      const value = await v8Api.call<ExportResponse>("PUT", "/api/v8/audit/export", { ...settings, webhook: { ...settings.webhook, secret: settings.webhook.secret || "" } });
      setDraft(null);
      loaded.reload();
      toast(t("auditKeep.saved"), value.settings?.webhook?.hasSecret ? "" : undefined);
    } catch (error) {
      toast(t("auditKeep.save"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  };
  const test = async (destination: string) => {
    setTesting(destination);
    try {
      await v8Api.call("POST", "/api/v8/audit/export/test", { destination });
      toast(t("auditKeep.tested"));
    } catch (error) {
      toast(t("auditKeep.test"), errorMessage(error, t));
    } finally {
      setTesting("");
    }
  };
  const status = loaded.data?.status || {};
  const targets = loaded.data?.targets || [];
  const disabled = !isAdmin;
  return (
    <Section
      icon={<Send className="h-4 w-4 text-primary" />}
      title={t("auditKeep.export")}
      hint={t("auditKeep.exportHint")}
      actions={isAdmin ? <Button size="sm" disabled={!draft} loading={saving} onClick={() => void save()}>{t("auditKeep.save")}</Button> : undefined}
    >
      <div className="grid gap-4 lg:grid-cols-2">
        <div className="space-y-3 rounded-lg border p-3">
          <div className="flex items-center justify-between gap-2">
            <p className="text-sm font-medium">{t("auditKeep.syslog")}</p>
            <Switch size="sm" disabled={disabled} checked={settings.syslog.enabled} onCheckedChange={(enabled) => change({ syslog: { ...settings.syslog, enabled } })} aria-label={t("auditKeep.syslog")} />
          </div>
          <p className="text-xs text-muted-foreground">{statusLine(t, status.syslog)}</p>
          <Field label={t("auditKeep.syslogAddress")} hint={t("auditKeep.syslogAddressHint")}><Input disabled={disabled} value={settings.syslog.address} placeholder="siem.example.com:6514" onChange={(event) => change({ syslog: { ...settings.syslog, address: event.target.value } })} /></Field>
          <label className="flex items-center gap-2 text-sm"><Checkbox disabled={disabled} checked={settings.syslog.tls} onChange={(event) => change({ syslog: { ...settings.syslog, tls: event.target.checked } })} />{t("auditKeep.syslogTls")}</label>
          {settings.syslog.tls && (
            <>
              <Field label={t("auditKeep.syslogCa")} optional={t("auditKeep.holdReasonOptional")}><Textarea disabled={disabled} rows={3} className="font-mono text-xs" value={settings.syslog.ca || ""} onChange={(event) => change({ syslog: { ...settings.syslog, ca: event.target.value } })} /></Field>
              <label className="flex items-center gap-2 text-sm"><Checkbox disabled={disabled} checked={settings.syslog.skipVerify} onChange={(event) => change({ syslog: { ...settings.syslog, skipVerify: event.target.checked } })} />{t("auditKeep.syslogSkipVerify")}</label>
            </>
          )}
          <label className="flex items-center gap-2 text-sm" title={t("auditKeep.auditOnlyHint")}><Checkbox disabled={disabled} checked={settings.syslog.auditOnly} onChange={(event) => change({ syslog: { ...settings.syslog, auditOnly: event.target.checked } })} />{t("auditKeep.auditOnly")}</label>
          {isAdmin && <Button variant="outline" size="sm" disabled={!!draft || !settings.syslog.enabled} loading={testing === "syslog"} onClick={() => void test("syslog")}>{t("auditKeep.test")}</Button>}
        </div>
        <div className="space-y-3 rounded-lg border p-3">
          <div className="flex items-center justify-between gap-2">
            <p className="text-sm font-medium">{t("auditKeep.webhook")}</p>
            <Switch size="sm" disabled={disabled} checked={settings.webhook.enabled} onCheckedChange={(enabled) => change({ webhook: { ...settings.webhook, enabled } })} aria-label={t("auditKeep.webhook")} />
          </div>
          <p className="text-xs text-muted-foreground">{statusLine(t, status.webhook)}</p>
          <Field label={t("auditKeep.webhookUrl")}><Input disabled={disabled} value={settings.webhook.url} placeholder="https://siem.example.com/ingest" onChange={(event) => change({ webhook: { ...settings.webhook, url: event.target.value } })} /></Field>
          <Field label={t("auditKeep.webhookSecret")} hint={t("auditKeep.webhookSecretHint")}><Input disabled={disabled} type="password" autoComplete="new-password" value={settings.webhook.secret || ""} placeholder={settings.webhook.hasSecret ? t("auditKeep.webhookSecretKept") : ""} onChange={(event) => change({ webhook: { ...settings.webhook, secret: event.target.value } })} /></Field>
          <label className="flex items-center gap-2 text-sm" title={t("auditKeep.auditOnlyHint")}><Checkbox disabled={disabled} checked={settings.webhook.auditOnly} onChange={(event) => change({ webhook: { ...settings.webhook, auditOnly: event.target.checked } })} />{t("auditKeep.auditOnly")}</label>
          {isAdmin && <Button variant="outline" size="sm" disabled={!!draft || !settings.webhook.enabled} loading={testing === "webhook"} onClick={() => void test("webhook")}>{t("auditKeep.test")}</Button>}
        </div>
      </div>
      <div className="space-y-3 rounded-lg border p-3">
        <label className="flex items-center gap-2 text-sm"><Checkbox disabled={disabled} checked={settings.pushEvents} onChange={(event) => change({ pushEvents: event.target.checked })} />{t("auditKeep.pushEvents")}</label>
        <div className="flex items-center justify-between gap-2">
          <div><p className="text-sm font-medium">{t("auditKeep.archive")}</p><p className="text-xs text-muted-foreground">{t("auditKeep.archiveHint")}</p></div>
          <Switch size="sm" disabled={disabled} checked={settings.archive.enabled} onCheckedChange={(enabled) => change({ archive: { ...settings.archive, enabled } })} aria-label={t("auditKeep.archive")} />
        </div>
        {settings.archive.enabled && (
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t("auditKeep.archiveTarget")}>
              <Select disabled={disabled} value={settings.archive.targetId} onChange={(event) => change({ archive: { ...settings.archive, targetId: event.target.value } })}>
                <option value="">{t("auditKeep.archiveTargetNone")}</option>
                {targets.map((target) => <option key={target.id} value={target.id}>{target.name}</option>)}
              </Select>
            </Field>
            <Field label={t("auditKeep.archiveImportDays")}><Input disabled={disabled} type="number" min={1} max={90} value={settings.archive.importDays || 7} onChange={(event) => change({ archive: { ...settings.archive, importDays: Number(event.target.value) || 7 } })} /></Field>
          </div>
        )}
        {settings.archive.enabled && targets.length === 0 && <p className="text-xs text-warning">{t("auditKeep.noTargets")}</p>}
      </div>
    </Section>
  );
}

function ArchivesSection({ isAdmin }: { isAdmin: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const archives = useV8Query((signal) => v8Api.call<{ archives: Archived[]; failures: number; lastError?: string }>("GET", "/api/v8/audit/archives", undefined, { signal }), [], { passSignal: true, dedupKey: "audit-archives" });
  const [importing, setImporting] = useState("");
  const importBack = async (item: Archived) => {
    setImporting(item.segmentId);
    try {
      await v8Api.call("POST", `/api/v8/audit/archives/${encodeURIComponent(item.segmentId)}/import`);
      toast(t("auditKeep.archiveImportDone"));
      archives.reload();
    } catch (error) {
      const code = (error as { code?: string }).code;
      toast(t("auditKeep.archiveImport"), code === "archive_damaged" ? t("auditKeep.archiveDamaged") : errorMessage(error, t));
    } finally {
      setImporting("");
    }
  };
  const list = archives.data?.archives || [];
  if (!archives.error && !list.length && !archives.data?.failures) return null;
  return (
    <Section icon={<Archive className="h-4 w-4 text-primary" />} title={t("auditKeep.archives")}>
      {archives.error ? <ErrorNotice error={archives.error} /> : (
        <>
          {archives.data?.failures ? <p className="text-xs text-warning">{t("auditKeep.archiveFailing", { n: archives.data.failures, error: archives.data.lastError || "" })}</p> : null}
          {list.length === 0 ? <p className="text-sm text-muted-foreground">{t("auditKeep.archivesEmpty")}</p> : (
            <div className="overflow-x-auto">
              <table className="w-full min-w-[620px] text-sm">
                <thead className="text-left text-xs text-muted-foreground"><tr><th className="py-2 pr-3 font-normal">{t("auditKeep.archiveHost")}</th><th className="py-2 pr-3 font-normal">{t("auditKeep.archiveSource")}</th><th className="py-2 pr-3 font-normal">{t("auditKeep.archiveSpan")}</th><th className="py-2 pr-3 font-normal">{t("auditKeep.archiveSize")}</th><th className="py-2 font-normal" /></tr></thead>
                <tbody className="divide-y">
                  {list.map((item) => (
                    <tr key={item.segmentId}>
                      <td className="py-2 pr-3">{item.host || item.hostId}</td>
                      <td className="py-2 pr-3 font-mono text-xs">{item.source}</td>
                      <td className="py-2 pr-3 text-xs">{formatTimestamp(item.from)} – {formatTimestamp(item.to)}</td>
                      <td className="py-2 pr-3 text-xs tabular-nums" title={item.sha256}>{formatBytes(item.bytes)}</td>
                      <td className="py-2 text-right">{realTime(item.importUntil) ? <span className="text-xs text-muted-foreground">{t("auditKeep.archiveImported", { time: formatTimestamp(item.importUntil) })}</span> : isAdmin && <Button variant="outline" size="sm" loading={importing === item.segmentId} onClick={() => void importBack(item)}>{t("auditKeep.archiveImport")}</Button>}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}
    </Section>
  );
}

/** AuditKeep is the audit page's 保全 view. */
export function AuditKeep({ hostNames, isAdmin }: { hostNames: Map<string, string>; isAdmin: boolean }) {
  const { t } = useI18n();
  const hostName = (id: string) => hostNames.get(id) || id;
  return (
    <div className="space-y-5" data-testid="audit-keep">
      <p className="max-w-3xl text-sm text-muted-foreground">{t("auditKeep.intro")}</p>
      {!isAdmin && <p className="flex items-center gap-2 text-xs text-muted-foreground"><Info className="h-3.5 w-3.5" />{t("auditKeep.auditorNote")}</p>}
      <HealthSection hostName={hostName} />
      <HoldsSection isAdmin={isAdmin} hostNames={hostNames} />
      <SealsSection isAdmin={isAdmin} />
      <ExportSection isAdmin={isAdmin} />
      <ArchivesSection isAdmin={isAdmin} />
      <div className="rounded-lg border border-dashed p-4 text-sm" data-testid="audit-boundary">
        <p className="flex items-center gap-2 font-medium"><Info className="h-4 w-4 text-muted-foreground" />{t("auditKeep.boundaryTitle")}</p>
        <p className="mt-1 text-muted-foreground">{t("auditKeep.boundary")}</p>
      </div>
    </div>
  );
}
