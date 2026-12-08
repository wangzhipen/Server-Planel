import { ErrorNotice } from "@/components/error-notice";
import "@/i18n/pages/security-polish";
import { useMemo, useState } from "react";
import { Ban, Bug, CheckCheck, ChevronDown, FileWarning, Flame, KeyRound, Loader2, PackageCheck, ShieldCheck, Sparkles, Wrench, XOctagon } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { askAI } from "@/lib/ask-ai";
import { useI18n, listSep } from "@/i18n";
import { securityEventTitle } from "@/pages/security-lynis-text";
import { errorMessage } from "@/errors";
import { cn } from "@/lib/utils";
import { TaskProgress } from "@/pages/security-fleet";
import { guardAction } from "@/pages/security-guard";
import { FIREWALL_SAFEGUARDS, HARDENING_SAFEGUARDS, SSH_SAFEGUARDS } from "@/pages/security-policy";
import type { SecurityEvent } from "@/pages/security-center-page";
import "@/i18n/pages/inspection-fixes";
import "@/i18n/pages/batch471";
import "@/i18n/pages/security-fixes";
import "@/i18n/pages/usability-fixes";

type JsonRecord = Record<string, unknown>;

/** How an open problem is fixed. */
export type FixKind = "patch" | "ssh" | "hardening" | "firewall" | "quarantine" | "kill" | "block" | "baseline" | "policy" | "manual" | "record";

/** The latest saved SSH and hardening policies, as far as coverage goes. */
export interface PolicyCoverage { ssh?: { permitRootLogin?: string; passwordAuthentication?: boolean; maxAuthTries?: number; x11Forwarding?: boolean }; hardening?: { items?: string[] } }

/**
 * Whether applying the latest policy would close this event (S-02). The
 * buttons used to promise "apply the hardening policy" for 36 findings while
 * the saved policy held one item, so most events never closed. Unknown
 * policies (not loaded yet) count as covering, as before.
 */
export function policyCovers(event: Pick<SecurityEvent, "rule">, kind: FixKind, policies?: PolicyCoverage): boolean {
  const rule = event.rule || "";
  if (kind === "hardening") {
    if (rule.startsWith("lynis.")) return false;
    const items = policies?.hardening?.items;
    return !items || items.includes(rule.slice("hardening.".length));
  }
  if (kind === "ssh") {
    const ssh = policies?.ssh;
    if (!ssh) return true;
    switch (rule) {
      case "ssh.permitrootlogin": return ssh.permitRootLogin !== undefined && ssh.permitRootLogin !== "yes";
      case "ssh.passwordauthentication": return ssh.passwordAuthentication === false;
      case "ssh.maxauthtries": return typeof ssh.maxAuthTries === "number" && ssh.maxAuthTries <= 6;
      case "ssh.x11forwarding": return ssh.x11Forwarding === false;
      default: return true;
    }
  }
  return true;
}

function latestContent(value: unknown): Record<string, unknown> | undefined {
  const versions = (record(value).versions || []) as Array<{ content?: unknown }>;
  const content = versions[0]?.content;
  return content && typeof content === "object" ? content as Record<string, unknown> : undefined;
}

const RANK: Record<string, number> = { critical: 4, high: 3, medium: 2, low: 1, info: 0 };

function record(value: unknown): JsonRecord {
  const item = value && typeof value === "object" ? (value as JsonRecord) : {};
  if (item.success === false) throw new Error(String(item.message || "request failed"));
  return item;
}

/** Maps a security event to the fix that resolves it. */
export function fixKindOf(event: Pick<SecurityEvent, "rule" | "hostId" | "sourceIp" | "evidence" | "tier">): FixKind {
  const rule = event.rule || "";
  if (event.tier === "record") return "record";
  if (rule === "vuln.advisory" || rule === "vuln.updates" || rule === "vuln.security-repo") return "patch";
  if (event.hostId && BASELINE_RULES.has(rule)) return "baseline";
  if (rule.startsWith("ssh.") && rule !== "ssh.failed_logins" && rule !== "ssh.weak_key" && !rule.startsWith("ssh.known.")) return event.hostId ? "ssh" : "manual";
  if (rule.startsWith("hardening.") || rule.startsWith("lynis.")) return event.hostId ? "hardening" : "manual";
  if (rule.startsWith("fw.")) return event.hostId ? "firewall" : "manual";
  if ((rule === "clamav.detection" || rule === "webshell.file") && !event.evidence?.quarantine) return "quarantine";
  if ((rule === "int.miner" || rule === "int.tmpexe" || rule === "int.revshell") && event.evidence?.pid && !event.evidence?.killed) return "kill";
  // A login that succeeded is most likely the owner from a new address; it is
  // reviewed one by one, never banned in bulk with the attackers.
  if (SUCCESSFUL_LOGIN_RULES.has(rule)) return "manual";
  if (event.hostId && event.sourceIp && rule !== "fail2ban.banned" && rule !== "web.autoblock") return "block";
  return "manual";
}

/** Differences from the accepted integrity baseline: accepting the present state closes them. */
const BASELINE_RULES = new Set(["int.reinstalled", "int.file", "int.service", "int.cron", "int.rc", "int.key", "watch.file"]);

const TIERS = ["must", "advice", "record"] as const;
type Tier = typeof TIERS[number];

async function openEvents(signal: AbortSignal): Promise<SecurityEvent[]> {
  const all: SecurityEvent[] = [];
  for (;;) {
    const page = record(await v8Api.listSecurityEvents({ signal, query: `?status=open&limit=500&offset=${all.length}` })).events;
    if (!Array.isArray(page)) return all;
    all.push(...page as SecurityEvent[]);
    if (page.length < 500) return all;
  }
}

const SUCCESSFUL_LOGIN_RULES = new Set(["host.ssh.newip", "panel.new_ip", "panel.new_device", "panel.new_device_and_ip", "panel.login_after_failures"]);

interface Group { kind: FixKind; events: SecurityEvent[]; hosts: string[]; top: string }

export function FixCenter({ hostLabel, knownHosts, refreshKey, onChanged, onOpenEvent, onOpenPolicies }: { hostLabel: (id: string) => string; knownHosts?: ReadonlyMap<string, string>; refreshKey: number; onChanged: () => void; onOpenEvent: (event: SecurityEvent) => void; onOpenPolicies: () => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [busy, setBusy] = useState<FixKind | "">("");
  const [taskId, setTaskId] = useState("");
  const [open, setOpen] = useState<FixKind | "">("");
  const events = useV8Query((signal) => openEvents(signal), [], { passSignal: true, refresh: refreshKey, dedupKey: "security-fix-center" });
  // Events of removed hosts stay on record but nothing can fix them; the
  // overview leaves them out too, so both counts agree.
  const policies = useV8Query(async () => {
    const [ssh, hardening] = await Promise.all([v8Api.listSecurityPolicies("ssh"), v8Api.listSecurityPolicies("hardening")]);
    return { ssh: latestContent(ssh), hardening: latestContent(hardening) } as PolicyCoverage;
  }, [], { refresh: refreshKey, dedupKey: "security-fix-policies" });
  const actionable = useMemo(() => (events.data || []).filter((event) => !event.hostId || event.hostId === "panel" || !knownHosts || knownHosts.has(event.hostId)), [events.data, knownHosts]);
  const counts = useMemo(() => {
    const sums: Record<Tier, number> = { must: 0, advice: 0, record: 0 };
    for (const event of actionable) sums[event.tier || "advice"]++;
    return sums;
  }, [actionable]);
  const [chosenTier, setTier] = useState<Tier | "">("");
  const tier: Tier = chosenTier || TIERS.find((key) => counts[key]) || "must";
  const listed = useMemo(() => actionable.filter((event) => (event.tier || "advice") === tier), [actionable, tier]);
  const groups = useMemo(() => {
    const byKind = new Map<FixKind, Group>();
    for (const event of listed) {
      const direct = fixKindOf(event);
      const kind: FixKind = (direct === "ssh" || direct === "hardening") && !policyCovers(event, direct, policies.data) ? "policy" : direct;
      const group = byKind.get(kind) || { kind, events: [], hosts: [], top: "info" };
      group.events.push(event);
      if (event.hostId && !group.hosts.includes(event.hostId)) group.hosts.push(event.hostId);
      if ((RANK[event.severity] ?? 0) > (RANK[group.top] ?? 0)) group.top = event.severity;
      byKind.set(kind, group);
    }
    for (const group of byKind.values()) group.events.sort((a, b) => (RANK[b.severity] ?? 0) - (RANK[a.severity] ?? 0));
    // Fixable groups first, the most severe on top; manual items last.
    const late = (kind: FixKind) => (kind === "manual" ? 2 : kind === "policy" ? 1 : 0);
    return [...byKind.values()].sort((a, b) => late(a.kind) - late(b.kind) || (RANK[b.top] ?? 0) - (RANK[a.top] ?? 0) || b.events.length - a.events.length);
  }, [listed, policies.data]);
  const total = listed.length;
  const fixable = groups.filter((group) => group.kind !== "manual" && group.kind !== "policy").reduce((sum, group) => sum + group.events.length, 0);

  const meta: Record<FixKind, { icon: typeof Bug; title: string; how: string; action: string; impact: string }> = {
    patch: { icon: PackageCheck, title: t("securityFixes.vulnerabilitiesAndSecurityUpdates"), how: t("securityFixes.installsSecurityUpdatesOn"), action: t("securityFixes.installSecurityUpdates"), impact: t("securityFixes.upgradesPackagesWithAdvisories") },
    ssh: { icon: KeyRound, title: t("securityFixes.riskySshSettings"), how: t("securityFixes.appliesTheLatestSsh"), action: t("securityFixes.applySshPolicy"), impact: tx(SSH_SAFEGUARDS[0], SSH_SAFEGUARDS[1]) },
    hardening: { icon: ShieldCheck, title: t("securityFixes.hardeningFindings"), how: t("securityFixes.appliesTheLatestHardening"), action: t("securityFixes.applyHardening"), impact: tx(HARDENING_SAFEGUARDS[0], HARDENING_SAFEGUARDS[1]) },
    firewall: { icon: Flame, title: t("securityFixes.exposedPortsAndFirewall"), how: t("securityFixes.appliesTheLatestFirewall"), action: t("securityFixes.applyFirewallPolicy"), impact: tx(FIREWALL_SAFEGUARDS[0], FIREWALL_SAFEGUARDS[1]) },
    quarantine: { icon: FileWarning, title: t("securityFixes.malwareAndBackdoorFiles"), how: t("securityFixes.movesTheDetectedFiles"), action: t("securityFixes.quarantineAll"), impact: t("securityFixes.filesLeaveTheirPlace") },
    kill: { icon: XOctagon, title: t("securityFixes.suspiciousProcesses"), how: t("securityFixes.endsMinersReverseShells"), action: t("securityFixes.endAll"), impact: t("securityFixes.afterwardsFindHowIt") },
    block: { icon: Ban, title: t("securityFixes.attackingAddresses"), how: t("securityFixes.blocksTheSourceIps"), action: t("securityFixes.blockAllSources"), impact: t("securityFixes.blockedAddressesCannotReach") },
    baseline: { icon: ShieldCheck, title: t("securityTier.baselineTitle"), how: t("securityTier.baselineHow"), action: t("securityTier.baselineAction"), impact: t("securityTier.baselineImpact") },
    record: { icon: CheckCheck, title: t("securityTier.recordTitle"), how: t("securityTier.recordHow"), action: t("securityTier.recordAction"), impact: "" },
    policy: { icon: FileWarning, title: t("inspectionFixes.policyGapTitle"), how: t("inspectionFixes.policyGapHow"), action: t("inspectionFixes.policyGapAction"), impact: "" },
    manual: { icon: Wrench, title: t("securityFixes.needsADecision"), how: t("securityFixes.noFixIsSafe"), action: t("securityFixes.askTheAiTo"), impact: "" },
  };

  async function latestPolicy(kind: "ssh" | "hardening" | "firewall") {
    const data = record(await v8Api.listSecurityPolicies(kind));
    const versions = (data.versions || []) as Array<{ version: number }>;
    return versions[0]?.version || 0;
  }

  async function runPerEvent(group: Group, run: (event: SecurityEvent) => Promise<unknown>) {
    let failed = 0;
    const queue = [...group.events];
    await Promise.all([0, 1, 2].map(async () => {
      for (let event = queue.shift(); event; event = queue.shift()) {
        try { await run(event); } catch { failed++; }
      }
    }));
    toast(failed ? t("securityFixes.partlyFailed") : t("securityFixes.done"), failed ? t("securityFixes.itemsFailedOpenThem", { f: failed }) : t("securityFixes.itemsHandled", { n: group.events.length }));
  }

  function aiPrompt(items: SecurityEvent[]) {
    const lines = items.slice(0, 20).map((event, index) => `${index + 1}. [${event.severity}] ${hostLabel(event.hostId)} · ${event.title}${event.detail ? ` — ${event.detail.slice(0, 200)}` : ""} (rule ${event.rule})`);
    return t("securityFixes.theSecurityCenterHas") + lines.join("\n");
  }

  async function fix(group: Group) {
    const { title, impact, action } = meta[group.kind];
    if (group.kind === "policy") {
      onOpenPolicies();
      return;
    }
    if (group.kind === "manual") {
      askAI({ prompt: aiPrompt(group.events), hostId: group.hosts.length === 1 ? group.hosts[0] : undefined });
      return;
    }
    const hosts = group.hosts.map(hostLabel).join(listSep());
    const body = `${t("securityFixes.on", { n: group.events.length, t: title, h: hosts || t("securityFixes.panel") })}\n\n${impact}`;
    if (!await confirm(body, { title: action, confirmLabel: group.kind === "record" || group.kind === "baseline" ? action : t("securityFixes.fixNow"), destructive: group.kind !== "patch" && group.kind !== "record" })) return;
    setBusy(group.kind);
    try {
      if (group.kind === "baseline") {
        const task = record(await v8Api.startSecurityBatch({ action: "integrity-accept", hostIds: group.hosts })).task as JsonRecord;
        setTaskId(String(task.id));
      } else if (group.kind === "record") {
        await runPerEvent(group, (event) => v8Api.setSecurityEventStatus(event.id, { status: "resolved", note: t("securityTier.recordNote") }).then(record));
      } else if (group.kind === "patch") {
        const task = record(await v8Api.startSecurityBatch({ action: "patch", hostIds: group.hosts })).task as JsonRecord;
        setTaskId(String(task.id));
      } else if (group.kind === "ssh" || group.kind === "hardening" || group.kind === "firewall") {
        const version = await latestPolicy(group.kind);
        if (!version) {
          toast(t("securityFixes.noPolicySavedYet"), t("securityFixes.reviewAndSaveA"));
          onOpenPolicies();
          return;
        }
        const task = record(await v8Api.startSecurityBatch({ action: `policy-${group.kind}`, param: String(version), hostIds: group.hosts })).task as JsonRecord;
        setTaskId(String(task.id));
      } else if (group.kind === "quarantine" || group.kind === "kill") {
        await runPerEvent(group, (event) => v8Api.securityFileAction(event.id, { action: group.kind === "kill" ? "kill" : "quarantine" }).then(record));
      } else if (group.kind === "block") {
        await runPerEvent(group, async (event) => {
          const web = event.rule === "web.attack";
          await guardAction(event.hostId, { action: "block", ip: event.sourceIp, ports: web ? "web" : "all", hours: 24, note: event.title.slice(0, 80) });
          record(await v8Api.setSecurityEventStatus(event.id, { status: "resolved", note: t("securityFixes.sourceIpBlockedFor") }));
        });
      }
      onChanged();
    } catch (error) {
      toast(t("securityFixes.couldNotStartThe"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function ignore(event: SecurityEvent) {
    try {
      record(await v8Api.setSecurityEventStatus(event.id, { status: "ignored", note: t("securityFixes.ignoredFromTheFix") }));
      onChanged();
    } catch (error) {
      toast(t("securityFixes.failed"), errorMessage(error, t));
    }
  }

  const severityVariant = (value: string) => (value === "critical" || value === "high" ? "danger" : value === "medium" ? "warning" : "outline") as "danger" | "warning" | "outline";
  const severityLabel = (value: string) => ({ critical: t("securityFixes.critical"), high: t("securityFixes.high"), medium: t("securityFixes.medium"), low: t("securityFixes.low"), info: t("securityFixes.info") } as Record<string, string>)[value] || value;

  return (
    <div className="space-y-4">
      {confirmDialog}
      <Card>
        <CardContent className="flex flex-col gap-3 pt-5 sm:flex-row sm:items-center">
          <div className="min-w-0 flex-1">
            <p className="text-base font-semibold">{events.loading && !events.data ? t("securityFixes.collectingOpenProblems") : events.error && !events.data ? t("usabilityFixes.fixListFailed") : total && tier === "record" ? t("securityPolish.recordsOnly", { n: total }) : total ? t("securityFixes.openProblemsCanBe", { n: total, m: fixable }) : t("securityFixes.nothingToFix")}</p>
            <p className="mt-1 text-sm text-muted-foreground">{t("securityFixes.vulnerabilitiesWeakSettingsExposed")}</p>
          </div>
          {total > 0 ? <Button variant="outline" onClick={() => askAI({ prompt: aiPrompt(groups.flatMap((group) => group.events)) })}><Sparkles className="h-4 w-4" />{t("securityFixes.letTheAiHandle")}</Button> : null}
        </CardContent>
      </Card>
      <div className="flex flex-wrap items-center gap-2" role="group" aria-label={t("securityTier.label")}>
        {TIERS.map((key) => <Button key={key} size="sm" aria-pressed={tier === key} variant={tier === key ? "default" : "outline"} onClick={() => { setTier(key); setOpen(""); }}>{t(`securityTier.${key}`)} <span className="tabular-nums">{counts[key]}</span></Button>)}
        <span className="text-xs text-muted-foreground">{t(`securityTier.${tier}Hint`)}</span>
      </div>
      {taskId ? <TaskProgress taskId={taskId} onFinished={() => { setTaskId(""); onChanged(); }} onStep={onChanged} onReplace={setTaskId} /> : null}
      {events.error ? <ErrorNotice error={events.error} onRetry={events.reload} compact /> : null}
      {!total && !events.loading && !events.error ? (
        <Card><CardContent className="flex flex-col items-center gap-2 py-12 text-center text-sm text-muted-foreground"><ShieldCheck className="h-8 w-8 text-success" />{t("securityFixes.everythingFoundSoFar")}</CardContent></Card>
      ) : null}
      {groups.map((group) => {
        const info = meta[group.kind];
        const Icon = info.icon;
        const expanded = open === group.kind;
        return (
          <Card key={group.kind} className={cn(group.kind === "manual" && "border-dashed")}>
            <CardContent className="space-y-3 pt-5">
              <div className="flex flex-col gap-3 sm:flex-row sm:items-start">
                <span className={cn("grid h-10 w-10 shrink-0 place-items-center rounded-xl", group.kind === "manual" ? "bg-muted text-muted-foreground" : RANK[group.top] >= 3 ? "bg-destructive/10 text-destructive" : "bg-warning/10 text-warning")}><Icon className="h-5 w-5" /></span>
                <div className="min-w-0 flex-1">
                  <p className="flex flex-wrap items-center gap-2 font-medium">{info.title}<Badge variant={severityVariant(group.top)}>{severityLabel(group.top)}</Badge><Badge variant="secondary">{t("securityFixes.text", { n: group.events.length })}</Badge></p>
                  <p className="mt-1 text-sm text-muted-foreground">{info.how}</p>
                  {group.hosts.length ? <p className="mt-1 text-xs text-muted-foreground">{t("securityFixes.hosts")}{group.hosts.map(hostLabel).join(listSep())}</p> : null}
                </div>
                <div className="flex shrink-0 flex-wrap gap-2">
                  <Button size="sm" variant={group.kind === "manual" ? "outline" : "default"} disabled={busy !== "" || (Boolean(taskId) && group.kind !== "manual")} onClick={() => void fix(group)}>
                    {busy === group.kind ? <Loader2 className="h-4 w-4 animate-spin" /> : group.kind === "manual" ? <Sparkles className="h-4 w-4" /> : <Wrench className="h-4 w-4" />}{info.action}
                  </Button>
                  <Button size="sm" variant="ghost" aria-expanded={expanded} onClick={() => setOpen(expanded ? "" : group.kind)}>{t("securityFixes.details")}<ChevronDown className={cn("h-4 w-4 transition-transform", expanded && "rotate-180")} /></Button>
                </div>
              </div>
              {expanded ? (
                <ul className="divide-y rounded-lg border">
                  {group.events.map((event) => (
                    <li key={event.id} className="flex flex-col gap-2 p-3 text-sm sm:flex-row sm:items-center">
                      <div className="min-w-0 flex-1">
                        <p className="flex flex-wrap items-center gap-1.5"><Badge variant={severityVariant(event.severity)}>{severityLabel(event.severity)}</Badge><span className="font-medium" title={event.title}>{securityEventTitle(event, t)}</span></p>
                        <p className="mt-0.5 truncate text-xs text-muted-foreground">{hostLabel(event.hostId)}{event.sourceIp ? ` · ${event.sourceIp}` : ""}{event.count > 1 ? ` · ${t("securityFixes.times", { n: event.count })}` : ""}{event.detail ? ` · ${event.detail}` : ""}</p>
                      </div>
                      <div className="flex shrink-0 gap-1">
                        <Button size="sm" variant="ghost" onClick={() => onOpenEvent(event)}>{t("securityFixes.details2")}</Button>
                        <Button size="sm" variant="ghost" onClick={() => askAI({ prompt: aiPrompt([event]), hostId: event.hostId || undefined })}><Sparkles className="h-3.5 w-3.5" />AI</Button>
                        <Button size="sm" variant="ghost" onClick={() => void ignore(event)}>{t("securityFixes.ignore")}</Button>
                      </div>
                    </li>
                  ))}
                </ul>
              ) : null}
            </CardContent>
          </Card>
        );
      })}
    </div>
  );
}
