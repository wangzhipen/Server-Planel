// Detection and investigations (log audit LA4): the rule hits, the rule
// settings, investigations with their evidence packages, the weekly audit
// report and the MLPS evidence pack.
import "@/i18n/pages/audit-detect";
import { useMemo, useRef, useState } from "react";
import { Ban, Download, FileCheck2, FileText, FolderOpen, FolderPlus, Loader2, Send, Settings, ShieldAlert, Trash2, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useConfirm } from "@/components/confirm-dialog";
import { ErrorNotice } from "@/components/error-notice";
import { HostLink } from "@/components/host-link";
import { FilterBar } from "@/components/page-shell";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Drawer, DrawerContent } from "@/components/ui/drawer";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Segmented } from "@/components/ui/segmented";
import { Select } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { formatTimestamp } from "@/lib/formatters";
import { useRemembered } from "@/lib/remembered";
import { cn } from "@/lib/utils";
import { AddToCaseButton, type Investigation } from "@/pages/audit-add-to-case";
import { DeletionCardButton } from "@/components/deletion-card";

type Finding = { id: string; rule: string; hostId?: string; subject?: string; route: string; level: string; params: Record<string, string>; eventIds: string[]; count: number; firstAt: string; lastAt: string; state: string };
type Rule = { id: string; route: string; level: string; tunable: string[] | null; default: Setting };
type Setting = { enabled: boolean; threshold?: number; window?: number; factor?: number };
type RulesResponse = { rules: Rule[]; config: { rules: Record<string, Setting>; weeklyReport: boolean } };
type Check = { intact: boolean; signature: string; kind?: string; title?: string; createdAt?: string; createdBy?: string; files: number; changed: string[]; missing: string[]; extra: string[] };

const levelTone: Record<string, string> = { critical: "bg-destructive", warning: "bg-warning", info: "bg-sky-500" };

/** toLocalInput formats a time for a datetime-local field. */
export function toLocalInput(value: string) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function fromLocalInput(value: string) {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "" : date.toISOString();
}

/** findingSummary is a rule hit in one line. */
export function findingSummary(t: (key: string, values?: Record<string, string | number>) => string, finding: Pick<Finding, "rule" | "subject" | "params">) {
  const p = finding.params || {};
  const what = p.origin || p.client || p.item || p.target || p.source || (finding.subject || "").split("|")[0];
  return [t(`auditDetect.rule_${finding.rule}`), what].filter(Boolean).join(" · ");
}

export function blockable(finding: Pick<Finding, "rule" | "hostId" | "params">) {
  const ip = finding.params?.client || finding.params?.origin || "";
  return (finding.rule === "web_attack" || finding.rule === "brute_force") && !!finding.hostId && /^[0-9a-fA-F:.]+$/.test(ip) ? ip : "";
}

/** download fetches a file with the session cookie through a link. */
function download(url: string) {
  const link = document.createElement("a");
  link.href = url;
  link.download = "";
  document.body.appendChild(link);
  link.click();
  link.remove();
}

/** isAdmin changes things; canRead (administrators and auditors) reads investigations and reports. */
export function AuditDetect({ hostNames, isAdmin, canRead = isAdmin }: { hostNames: Map<string, string>; isAdmin: boolean; canRead?: boolean }) {
  const { t, language } = useI18n();
  const { toast } = useToast();
  const [route, setRoute] = useRemembered("auditDetect.route", "");
  const [days, setDays] = useRemembered("auditDetect.days", "7");
  const [selected, setSelected] = useState<Finding | null>(null);
  const [rulesOpen, setRulesOpen] = useState(false);
  const [openCase, setOpenCase] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);
  const [check, setCheck] = useState<Check | null>(null);
  const [checking, setChecking] = useState(false);
  const [sending, setSending] = useState(false);
  const fileInput = useRef<HTMLInputElement>(null);
  const params = new URLSearchParams({ days });
  if (route) params.set("route", route);
  const findings = useV8Query(() => v8Api.call<{ findings: Finding[] }>("GET", `/api/v8/audit/findings?${params}`), [route, days]);
  const cases = useV8Query(() => (canRead ? v8Api.call<{ investigations: Investigation[] }>("GET", "/api/v8/audit/investigations") : Promise.resolve({ investigations: [] as Investigation[] })), [canRead]);
  const sendReport = async () => {
    setSending(true);
    try {
      await v8Api.call("POST", "/api/v8/audit/report/send");
      toast(t("auditDetect.reportSent"));
    } catch (error) {
      toast(t("auditDetect.reportSend"), errorMessage(error, t));
    } finally {
      setSending(false);
    }
  };
  const verifyPackage = async (file?: File) => {
    if (!file) return;
    setChecking(true);
    try {
      const form = new FormData();
      form.append("file", file);
      const response = await fetch("/api/v8/audit/evidence/verify", { method: "POST", credentials: "include", body: form });
      const body = (await response.json()) as { success: boolean; check?: Check; message?: string };
      if (!response.ok || !body.check) throw new Error(body.message || `HTTP ${response.status}`);
      setCheck(body.check);
    } catch (error) {
      toast(t("auditDetect.verifyPackage"), errorMessage(error, t));
    } finally {
      setChecking(false);
      if (fileInput.current) fileInput.current.value = "";
    }
  };
  const list = findings.data?.findings || [];
  return (
    <div className="space-y-5">
      <div className="flex flex-col justify-between gap-3 lg:flex-row lg:items-start">
        <p className="max-w-3xl text-sm text-muted-foreground">{t("auditDetect.intro")}</p>
        {canRead && (
          <div className="flex flex-wrap gap-2">
            {isAdmin && <Button variant="outline" size="sm" onClick={() => setRulesOpen(true)}><Settings className="h-4 w-4" />{t("auditDetect.rules")}</Button>}
            <Button variant="outline" size="sm" onClick={() => download(`/api/v8/audit/report/html?lang=${language === "en-US" ? "en" : "zh"}`)}><FileText className="h-4 w-4" />{t("auditDetect.report")}</Button>
            {isAdmin && <Button variant="outline" size="sm" loading={sending} onClick={() => void sendReport()}><Send className="h-4 w-4" />{t("auditDetect.reportSend")}</Button>}
            <Button variant="outline" size="sm" title={t("auditDetect.complianceHint")} onClick={() => download("/api/v8/audit/compliance-pack")}><Download className="h-4 w-4" />{t("auditDetect.compliance")}</Button>
            <Button variant="outline" size="sm" loading={checking} onClick={() => fileInput.current?.click()}><FileCheck2 className="h-4 w-4" />{t("auditDetect.verifyPackage")}</Button>
            <Input ref={fileInput} type="file" accept=".zip,application/zip" className="hidden" aria-label={t("auditDetect.verifyPick")} onChange={(event) => void verifyPackage(event.target.files?.[0])} />
          </div>
        )}
      </div>

      <Card>
        <CardContent className="space-y-3 pt-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="flex items-center gap-2 text-sm font-medium"><ShieldAlert className="h-4 w-4 text-warning" />{t("auditDetect.findings")}</h3>
            <FilterBar label={t("auditDetect.findings")}>
              <Segmented label={t("auditDetect.findings")} value={route} onValueChange={setRoute} options={[{ value: "", label: t("auditDetect.routeAll") }, { value: "alert", label: t("auditDetect.route_alert") }, { value: "decide", label: t("auditDetect.route_decide") }, { value: "watch", label: t("auditDetect.route_watch") }]} />
              <Select className="h-8 w-28" value={days} onChange={(event) => setDays(event.target.value)} aria-label={t("auditDetect.days")}>
                {["7", "30", "90"].map((value) => <option key={value} value={value}>{t(`auditDetect.days_${value}`)}</option>)}
              </Select>
            </FilterBar>
          </div>
          {findings.error ? <ErrorNotice error={findings.error} onRetry={findings.reload} compact />
            : findings.loading && !findings.data ? <Loader2 className="mx-auto my-8 h-5 w-5 animate-spin text-muted-foreground" />
            : !list.length ? <p className="py-6 text-center text-sm text-muted-foreground">{t("auditDetect.findingsEmpty")}</p>
            : (
              <ol className="divide-y divide-border/50 rounded-xl border border-border/70 text-sm">
                {list.map((finding) => (
                  <li key={finding.id}>
                    <PlainButton className="flex w-full flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5 text-left hover:bg-muted/50" onClick={() => setSelected(finding)}>
                      <span className={cn("h-2 w-2 shrink-0 rounded-full", levelTone[finding.level] || "bg-muted-foreground")} aria-label={t(`auditDetect.level_${finding.level}`)} />
                      <span className="min-w-0 basis-[calc(100%-1.5rem)] truncate font-medium sm:flex-1 sm:basis-0">{findingSummary(t, finding)}</span>
                      <Badge variant="secondary">{t(`auditDetect.route_${finding.route}`)}</Badge>
                      {finding.state === "resolved" && <Badge variant="success">{t("auditDetect.resolved")}</Badge>}
                      {finding.hostId && <span className="text-xs text-muted-foreground">{hostNames.get(finding.hostId) || finding.hostId.slice(0, 13)}</span>}
                      <span className="text-xs tabular-nums text-muted-foreground">{finding.count > 1 ? t("auditDetect.times", { n: finding.count }) + " · " : ""}{formatTimestamp(finding.lastAt)}</span>
                    </PlainButton>
                  </li>
                ))}
              </ol>
            )}
        </CardContent>
      </Card>

      {canRead && (
        <Card>
          <CardContent className="space-y-3 pt-5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h3 className="flex items-center gap-2 text-sm font-medium"><FolderOpen className="h-4 w-4 text-primary" />{t("auditDetect.investigations")}</h3>
              {isAdmin && <Button size="sm" variant="outline" onClick={() => setCreating(true)}><FolderPlus className="h-4 w-4" />{t("auditDetect.newCase")}</Button>}
            </div>
            {cases.error ? <ErrorNotice error={cases.error} onRetry={cases.reload} compact />
              : !(cases.data?.investigations || []).length ? <p className="py-4 text-center text-sm text-muted-foreground">{t("auditDetect.investigationsEmpty")}</p>
              : (
                <ol className="divide-y divide-border/50 rounded-xl border border-border/70 text-sm">
                  {(cases.data?.investigations || []).map((item) => (
                    <li key={item.id}>
                      <PlainButton className="flex w-full flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5 text-left hover:bg-muted/50" onClick={() => setOpenCase(item.id)}>
                        <span className="min-w-0 basis-[calc(100%-1.5rem)] truncate font-medium sm:flex-1 sm:basis-0">{item.name}</span>
                        <Badge variant={item.closedAt ? "secondary" : "default"}>{item.closedAt ? t("auditDetect.closed") : t("auditDetect.open")}</Badge>
                        <span className="text-xs text-muted-foreground">{t("auditDetect.itemCount", { n: item.itemCount })}</span>
                        <span className="text-xs tabular-nums text-muted-foreground">{formatTimestamp(item.from)} – {formatTimestamp(item.to)}</span>
                      </PlainButton>
                    </li>
                  ))}
                </ol>
              )}
          </CardContent>
        </Card>
      )}

      {selected && <FindingDrawer finding={selected} hostNames={hostNames} isAdmin={isAdmin} onClose={() => setSelected(null)} />}
      {rulesOpen && <RulesDialog onClose={() => setRulesOpen(false)} />}
      {creating && <CaseDialog hostNames={hostNames} onClose={(id) => { setCreating(false); cases.reload(); if (id) setOpenCase(id); }} />}
      {openCase && <CaseDetail id={openCase} hostNames={hostNames} readOnly={!isAdmin} onClose={() => { setOpenCase(null); cases.reload(); }} />}
      {check && <CheckDialog check={check} onClose={() => setCheck(null)} />}
    </div>
  );
}

/** BlockButton blocks a client on a host's firewall for a day. */
export function BlockButton({ hostId, ip, hostName, ports = "web" }: { hostId: string; ip: string; hostName: string; ports?: "web" | "all" }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, dialog] = useConfirm();
  const [busy, setBusy] = useState(false);
  const block = async () => {
    if (!(await confirm(t(ports === "all" ? "auditDetect.blockConfirmAll" : "auditDetect.blockConfirm", { ip, host: hostName }), { title: t("auditDetect.blockIp"), confirmLabel: t("auditDetect.blockIp"), destructive: true }))) return;
    setBusy(true);
    try {
      await v8Api.call("POST", `/api/v8/security/hosts/${encodeURIComponent(hostId)}/guard`, { action: "block", ip, ports, hours: 24, note: "audit" });
      toast(t("auditDetect.blocked", { ip }));
    } catch (error) {
      toast(t("auditDetect.blockIp"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <Button size="sm" variant="outline" loading={busy} onClick={() => void block()}><Ban className="h-3.5 w-3.5" />{t("auditDetect.blockIp")}</Button>
      {dialog}
    </>
  );
}

function FindingDrawer({ finding, hostNames, isAdmin, onClose }: { finding: Finding; hostNames: Map<string, string>; isAdmin: boolean; onClose: () => void }) {
  const { t } = useI18n();
  const hostName = finding.hostId ? hostNames.get(finding.hostId) || finding.hostId : "";
  const ip = blockable(finding);
  const params = Object.entries(finding.params || {}).filter(([key, value]) => value && key !== "event");
  const deletionEvent = finding.rule === "bulk_delete" || finding.rule === "db_delete" ? finding.params?.event || "" : "";
  return (
    <Drawer open onOpenChange={(open) => !open && onClose()}>
      <DrawerContent className="w-full max-w-lg overflow-y-auto">
        <div className="flex items-start gap-3">
          <div className="min-w-0 flex-1">
            <p className="text-base font-semibold leading-snug">{t(`auditDetect.rule_${finding.rule}`)}</p>
            <p className="mt-0.5 text-xs text-muted-foreground">{t(`auditDetect.hint_${finding.rule}`)}</p>
          </div>
          <PlainButton type="button" onClick={onClose} className="rounded p-1 text-muted-foreground hover:bg-muted" aria-label={t("common.close")}><X className="h-4 w-4" /></PlainButton>
        </div>
        <dl className="mt-5 divide-y divide-border/60 rounded-xl border border-border/70 text-sm">
          {[
            [t(`auditDetect.route_${finding.route}`), <span key="level" className="flex items-center gap-2"><span className={cn("h-2 w-2 rounded-full", levelTone[finding.level])} />{t(`auditDetect.level_${finding.level}`)}{finding.state === "resolved" ? " · " + t("auditDetect.resolved") : ""}</span>],
            ...(finding.hostId ? [[t("auditDetect.caseHosts"), <HostLink key="host" hostId={finding.hostId} name={hostName} />]] : []),
            [t("auditDetect.first"), formatTimestamp(finding.firstAt)],
            [t("auditDetect.last"), `${formatTimestamp(finding.lastAt)}${finding.count > 1 ? " · " + t("auditDetect.times", { n: finding.count }) : ""}`],
            ...params.map(([key, value]) => [t(`auditDetect.p_${key}`), <span key={key} className="whitespace-pre-wrap break-all font-mono text-xs">{value}</span>]),
          ].map(([label, value]) => (
            <div key={String(label)} className="grid grid-cols-[7rem_1fr] gap-3 px-3.5 py-2.5">
              <dt className="text-xs text-muted-foreground">{label}</dt>
              <dd className="min-w-0 break-words">{value}</dd>
            </div>
          ))}
        </dl>
        {deletionEvent && <div className="mt-4"><DeletionCardButton request={{ eventId: deletionEvent }} /></div>}
        {isAdmin && (
          <div className="mt-4 flex flex-wrap gap-2">
            <AddToCaseButton item={{ layer: "finding", refId: finding.id, hostId: finding.hostId, at: finding.lastAt, summary: findingSummary(t, finding) }} />
            {ip && finding.hostId && <BlockButton hostId={finding.hostId} ip={ip} hostName={hostName} ports={finding.rule === "brute_force" ? "all" : "web"} />}
          </div>
        )}
      </DrawerContent>
    </Drawer>
  );
}

function RulesDialog({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const rules = useV8Query(() => v8Api.call<RulesResponse>("GET", "/api/v8/audit/rules"), []);
  const [draft, setDraft] = useState<RulesResponse["config"] | null>(null);
  const [saving, setSaving] = useState(false);
  const config = draft || rules.data?.config;
  const set = (id: string, patch: Partial<Setting>) => config && setDraft({ ...config, rules: { ...config.rules, [id]: { ...config.rules[id], ...patch } } });
  const save = async () => {
    if (!config) return;
    setSaving(true);
    try {
      await v8Api.call("PUT", "/api/v8/audit/rules", config);
      toast(t("auditDetect.rulesSaved"));
      onClose();
    } catch (error) {
      toast(t("auditDetect.saveRules"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("auditDetect.ruleSettings")}</DialogTitle>
          <DialogDescription>{t("auditDetect.ruleSettingsHint")}</DialogDescription>
        </DialogHeader>
        {rules.error ? <ErrorNotice error={rules.error} onRetry={rules.reload} compact />
          : !config || !rules.data ? <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin text-muted-foreground" />
          : (
            <div className="max-h-[60dvh] space-y-1 overflow-y-auto pr-1">
              <label className="flex items-center gap-3 rounded-lg bg-muted/40 px-3 py-2.5 text-sm">
                <Switch size="sm" checked={config.weeklyReport} onCheckedChange={(value) => setDraft({ ...config, weeklyReport: value })} aria-label={t("auditDetect.weeklyReport")} />
                {t("auditDetect.weeklyReport")}
              </label>
              {rules.data.rules.map((rule) => {
                const setting = config.rules[rule.id] || rule.default;
                return (
                  <div key={rule.id} className="flex flex-wrap items-center gap-x-3 gap-y-2 border-b border-border/50 px-1 py-2.5 last:border-0">
                    <Switch size="sm" checked={setting.enabled} onCheckedChange={(value) => set(rule.id, { enabled: value })} aria-label={t(`auditDetect.rule_${rule.id}`)} />
                    <div className="min-w-0 flex-1 basis-56">
                      <p className="flex items-center gap-2 text-sm font-medium"><span className={cn("h-2 w-2 rounded-full", levelTone[rule.level])} />{t(`auditDetect.rule_${rule.id}`)}<span className="text-micro font-normal text-muted-foreground">{t(`auditDetect.route_${rule.route}`)}</span></p>
                      <p className="text-xs text-muted-foreground">{t(`auditDetect.hint_${rule.id}`)}</p>
                    </div>
                    {(rule.tunable || []).map((name) => (
                      <label key={name} className="flex items-center gap-1.5 text-xs text-muted-foreground">
                        {t(`auditDetect.${name}`)}
                        <Input className="h-8 w-20" type="number" min={1} disabled={!setting.enabled} value={setting[name as "threshold" | "window" | "factor"] ?? ""} onChange={(event) => set(rule.id, { [name]: Number(event.target.value) })} />
                      </label>
                    ))}
                  </div>
                );
              })}
            </div>
          )}
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={onClose}>{t("common.cancel")}</Button>
          <Button loading={saving} disabled={!config} onClick={() => void save()}>{t("auditDetect.saveRules")}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function CaseForm({ initial, hostNames, busy, submitLabel, onSubmit, onCancel }: { initial: Pick<Investigation, "name" | "note" | "hostIds" | "from" | "to">; hostNames: Map<string, string>; busy: boolean; submitLabel: string; onSubmit: (value: Pick<Investigation, "name" | "note" | "hostIds" | "from" | "to">) => void; onCancel: () => void }) {
  const { t } = useI18n();
  const [name, setName] = useState(initial.name);
  const [note, setNote] = useState(initial.note);
  const [hosts, setHosts] = useState<string[]>(initial.hostIds);
  const [from, setFrom] = useState(toLocalInput(initial.from));
  const [to, setTo] = useState(toLocalInput(initial.to));
  const valid = !!name.trim() && !!from && !!to && new Date(to) > new Date(from);
  const choices = useMemo(() => [...new Set([...hostNames.keys(), ...hosts])], [hostNames, hosts]);
  return (
    <div className="space-y-3">
      <Field label={t("auditDetect.caseName")} required><Input value={name} maxLength={120} onChange={(event) => setName(event.target.value)} /></Field>
      <Field label={t("auditDetect.caseNote")}><Textarea rows={3} value={note} maxLength={4000} onChange={(event) => setNote(event.target.value)} /></Field>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={t("auditDetect.caseFrom")} required><Input type="datetime-local" value={from} onChange={(event) => setFrom(event.target.value)} /></Field>
        <Field label={t("auditDetect.caseTo")} required><Input type="datetime-local" value={to} onChange={(event) => setTo(event.target.value)} /></Field>
      </div>
      <fieldset className="space-y-1.5">
        <legend className="text-sm font-medium">{t("auditDetect.caseHosts")}</legend>
        <div className="flex max-h-40 flex-wrap gap-x-4 gap-y-1.5 overflow-y-auto rounded-lg border border-border/70 p-2.5">
          {choices.map((id) => (
            <label key={id} className="flex items-center gap-2 text-sm">
              <Checkbox checked={hosts.includes(id)} onChange={(event) => setHosts(event.target.checked ? [...hosts, id] : hosts.filter((item) => item !== id))} />
              {hostNames.get(id) || id}
            </label>
          ))}
        </div>
      </fieldset>
      {!valid && (name || from || to) ? <p className="text-xs text-muted-foreground">{t("auditDetect.invalidCase")}</p> : null}
      <div className="flex justify-end gap-2">
        <Button variant="outline" onClick={onCancel}>{t("common.cancel")}</Button>
        <Button loading={busy} disabled={!valid} onClick={() => onSubmit({ name: name.trim(), note, hostIds: hosts, from: fromLocalInput(from), to: fromLocalInput(to) })}>{submitLabel}</Button>
      </div>
    </div>
  );
}

function CaseDialog({ hostNames, onClose }: { hostNames: Map<string, string>; onClose: (id?: string) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  const now = Date.now();
  const initial = { name: "", note: "", hostIds: [], from: new Date(now - 24 * 3600e3).toISOString(), to: new Date(now).toISOString() };
  const create = async (value: Pick<Investigation, "name" | "note" | "hostIds" | "from" | "to">) => {
    setBusy(true);
    try {
      const result = await v8Api.call<{ investigation: Investigation }>("POST", "/api/v8/audit/investigations", value);
      onClose(result.investigation.id);
    } catch (error) {
      toast(t("auditDetect.newCase"), errorMessage(error, t));
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("auditDetect.newCase")}</DialogTitle>
          <DialogDescription>{t("auditDetect.exportHint")}</DialogDescription>
        </DialogHeader>
        <CaseForm initial={initial} hostNames={hostNames} busy={busy} submitLabel={t("auditDetect.caseCreate")} onSubmit={(value) => void create(value)} onCancel={() => onClose()} />
      </DialogContent>
    </Dialog>
  );
}

function CaseDetail({ id, hostNames, readOnly = false, onClose }: { id: string; hostNames: Map<string, string>; readOnly?: boolean; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const detail = useV8Query(() => v8Api.call<{ investigation: Investigation }>("GET", `/api/v8/audit/investigations/${encodeURIComponent(id)}`), [id]);
  const [editing, setEditing] = useState(false);
  const [busy, setBusy] = useState(false);
  const item = detail.data?.investigation;
  const update = async (value: Partial<Investigation> & { closed?: boolean }) => {
    if (!item) return;
    setBusy(true);
    try {
      await v8Api.call("PUT", `/api/v8/audit/investigations/${encodeURIComponent(id)}`, { name: item.name, note: item.note, hostIds: item.hostIds, from: item.from, to: item.to, ...value });
      setEditing(false);
      detail.reload();
    } catch (error) {
      toast(t("auditDetect.caseSave"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  const remove = async (itemId: string) => {
    try {
      await v8Api.call("DELETE", `/api/v8/audit/investigations/${encodeURIComponent(id)}/items/${encodeURIComponent(itemId)}`);
      detail.reload();
    } catch (error) {
      toast(t("auditDetect.removeItem"), errorMessage(error, t));
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">{item?.name || t("auditDetect.investigations")}{item && <Badge variant={item.closedAt ? "secondary" : "default"}>{item.closedAt ? t("auditDetect.closed") : t("auditDetect.open")}</Badge>}</DialogTitle>
          <DialogDescription>{item ? `${formatTimestamp(item.from)} – ${formatTimestamp(item.to)} · ${item.createdBy}` : ""}</DialogDescription>
        </DialogHeader>
        {detail.error ? <ErrorNotice error={detail.error} onRetry={detail.reload} compact />
          : !item ? <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin text-muted-foreground" />
          : editing ? <CaseForm initial={item} hostNames={hostNames} busy={busy} submitLabel={t("auditDetect.caseSave")} onSubmit={(value) => void update(value)} onCancel={() => setEditing(false)} />
          : (
            <div className="max-h-[65dvh] space-y-4 overflow-y-auto pr-1">
              {item.note && <p className="whitespace-pre-wrap text-sm">{item.note}</p>}
              {item.hostIds.length > 0 && <p className="flex flex-wrap gap-x-3 gap-y-1 text-sm">{item.hostIds.map((hostId) => <HostLink key={hostId} hostId={hostId} name={hostNames.get(hostId) || hostId} />)}</p>}
              <section className="space-y-1.5">
                <h3 className="text-xs font-medium text-muted-foreground">{t("auditDetect.caseItems")}</h3>
                {!item.items?.length ? <p className="text-sm text-muted-foreground">{t("auditDetect.caseItemsEmpty")}</p> : (
                  <ol className="divide-y divide-border/50 rounded-xl border border-border/70 text-sm">
                    {item.items.map((entry) => (
                      <li key={entry.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
                        <span className="text-xs tabular-nums text-muted-foreground">{formatTimestamp(entry.at)}</span>
                        <Badge variant="secondary">{t(`auditDetect.layer_${entry.layer}`)}</Badge>
                        <span className="min-w-0 flex-1 break-words">{entry.summary || entry.refId}</span>
                        {!item.closedAt && !readOnly && <PlainButton className="rounded p-1 text-muted-foreground hover:bg-muted hover:text-destructive" onClick={() => void remove(entry.id)} aria-label={t("auditDetect.removeItem")}><Trash2 className="h-3.5 w-3.5" /></PlainButton>}
                      </li>
                    ))}
                  </ol>
                )}
              </section>
              <p className="text-xs text-muted-foreground">{t("auditDetect.exportHint")}</p>
            </div>
          )}
        {item && !editing && (
          <div className="flex flex-wrap justify-end gap-2">
            {!readOnly && <Button variant="outline" disabled={busy} onClick={() => void update({ closed: !item.closedAt })}>{item.closedAt ? t("auditDetect.caseReopen") : t("auditDetect.caseClose")}</Button>}
            {!item.closedAt && !readOnly && <Button variant="outline" onClick={() => setEditing(true)}>{t("common.edit")}</Button>}
            <Button onClick={() => download(`/api/v8/audit/investigations/${encodeURIComponent(item.id)}/evidence`)}><Download className="h-4 w-4" />{t("auditDetect.exportEvidence")}</Button>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

function CheckDialog({ check, onClose }: { check: Check; onClose: () => void }) {
  const { t } = useI18n();
  const good = check.intact && check.signature === "valid";
  const lines = [
    check.changed.length ? t("auditDetect.verifyChanged", { list: check.changed.join(", ") }) : "",
    check.missing.length ? t("auditDetect.verifyMissing", { list: check.missing.join(", ") }) : "",
    check.extra.length ? t("auditDetect.verifyExtra", { list: check.extra.join(", ") }) : "",
  ].filter(Boolean);
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("auditDetect.verifyTitle")}</DialogTitle>
          <DialogDescription>{check.kind ? t("auditDetect.verifyMeta", { kind: t(`auditDetect.kind_${check.kind}`), title: check.title || "", by: check.createdBy || "—", time: check.createdAt ? formatTimestamp(check.createdAt) : "—" }) : ""}</DialogDescription>
        </DialogHeader>
        <div role="status" className={cn("space-y-1.5 rounded-lg border p-3 text-sm", good ? "border-success/30 bg-success/5" : "border-destructive/40 bg-destructive/5")}>
          <p className={check.intact ? "text-success" : "font-medium text-destructive"}>{check.intact ? t("auditDetect.verifyIntact", { n: check.files }) : t("auditDetect.verifyBroken")}</p>
          {lines.map((line) => <p key={line} className="break-all text-xs text-destructive">{line}</p>)}
          <p className={check.signature === "valid" ? "text-success" : check.signature === "invalid" ? "font-medium text-destructive" : "text-muted-foreground"}>{t(`auditDetect.sig_${check.signature}`)}</p>
        </div>
        <div className="flex justify-end"><Button onClick={onClose}>{t("common.close")}</Button></div>
      </DialogContent>
    </Dialog>
  );
}
