// A host's "logins and audit" card (log audit LA1): what the Agent read from
// the host's own logs over the last week, how collection is going and
// whether the stored records are intact.
import { ErrorNotice } from "@/components/error-notice";
import "@/i18n/pages/host-audit";
import { useState } from "react";
import { ShieldCheck } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { pickLanguage, useI18n } from "@/i18n";
import { chineseErrorPhrases } from "@/errors/english-phrases";
import { errorMessage } from "@/errors";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { DeletionCardButton, isDeletionEvent } from "@/components/deletion-card";

export type AuditEvent = {
  id: string;
  source: string;
  kind: string;
  severity: string;
  actor?: string;
  origin?: string;
  target?: string;
  outcome?: string;
  message?: string;
  at: string;
  clockSuspect?: boolean;
  fields?: Record<string, string>;
};

export type AuditSource = {
  source: string;
  mode?: string;
  receivedAt: string;
  bufferBytes: number;
  dropped: number;
  gaps: number;
  error?: string;
};

export type AuditChain = { checked: number; intact: boolean; brokenAt?: number; problem?: string };

export type AuditSummary = {
  loginSuccess: number;
  loginFailure: number;
  privilege: number;
  accountChanges: number;
  containers: number;
  gaps: number;
  failedOrigins: { value: string; count: number }[];
  recent: AuditEvent[];
  sources: AuditSource[];
  chain: AuditChain;
};

type SummaryResponse = { supported: boolean; summary?: AuditSummary };

const severityVariant: Record<string, "secondary" | "outline" | "warning" | "danger"> = {
  info: "secondary",
  notice: "outline",
  warning: "warning",
  critical: "danger",
};

/** The label for a kind or source, falling back to its code. */
export function auditLabel(t: (key: string) => string, prefix: "kind" | "source", value: string) {
  const key = `hostAudit.${prefix}_${value}`;
  const text = t(key);
  return text === key ? value : text;
}

/** Who did what to what, in one line: "alice → root · 203.0.113.9". */
// The panel writes its own findings (gaps, ledger checks) as "Chinese. English"
// in one message; show the half for the active language.
const panelKinds = new Set(["log_gap", "log_source_reset", "ledger_check", "routine_commands", "integrity_change", "bulk_delete", "db_drop", "db_bulk_delete"]);

export function panelMessage(event: Pick<AuditEvent, "kind" | "message">, language: string) {
  const message = event.message || "";
  if (!panelKinds.has(event.kind)) return message;
  const cjk = /[㐀-鿿]/;
  for (const match of message.matchAll(/[。）)] (?=\S)/g)) {
    const at = (match.index ?? 0) + match[0].length;
    const rest = message.slice(at);
    if (!cjk.test(rest)) return language === "en-US" ? rest : message.slice(0, at).trim();
  }
  return message;
}

export function auditLine(event: Pick<AuditEvent, "actor" | "target" | "origin">) {
  const who = event.actor && event.target && event.actor !== event.target ? `${event.actor} → ${event.target}` : event.actor || event.target || "";
  return [who, event.origin].filter(Boolean).join(" · ");
}

function problemText(t: (key: string, values?: Record<string, string | number>) => string, problem?: string) {
  if (problem === "changed") return t("hostAudit.problemChanged");
  if (problem === "missing") return t("hostAudit.problemMissing");
  return t("hostAudit.problemLink");
}

export function HostAuditCard({ hostId, isAdmin }: { hostId: string; isAdmin: boolean }) {
  const { t, language } = useI18n();
  const { toast } = useToast();
  const [checking, setChecking] = useState(false);
  const query = useV8Query<SummaryResponse>(
    (signal) => v8Api.call<SummaryResponse>("GET", `/api/v8/hosts/${encodeURIComponent(hostId)}/log-audit?days=7`, undefined, { signal }),
    [hostId],
    { passSignal: true, enabled: Boolean(hostId) },
  );
  const data = query.data;
  const summary = data?.summary;
  const verify = async () => {
    setChecking(true);
    try {
      const response = await v8Api.call<{ chain: AuditChain }>("POST", `/api/v8/hosts/${encodeURIComponent(hostId)}/log-audit/verify`, {});
      const chain = response.chain;
      toast(chain.intact ? t("hostAudit.verified", { count: chain.checked }) : t("hostAudit.verifyBroken", { seq: chain.brokenAt || 0, problem: problemText(t, chain.problem) }));
      query.reload();
    } catch (failure) {
      toast(errorMessage(failure, t));
    } finally {
      setChecking(false);
    }
  };
  const stats: [string, number, boolean][] = summary
    ? [
        ["loginSuccess", summary.loginSuccess, false],
        ["loginFailure", summary.loginFailure, summary.loginFailure > 0],
        ["privilege", summary.privilege, false],
        ["accountChanges", summary.accountChanges, summary.accountChanges > 0],
        ["containers", summary.containers, false],
        ["gaps", summary.gaps, summary.gaps > 0],
      ]
    : [];
  const empty = summary && !summary.recent.length && !summary.sources.length;
  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div className="min-w-0 space-y-1.5">
            <CardTitle className="flex items-center gap-2"><ShieldCheck className="h-4 w-4" />{t("hostAudit.title")}</CardTitle>
            <CardDescription>{t("hostAudit.description")}</CardDescription>
          </div>
          {summary && (summary.chain.checked > 0 || !summary.chain.intact) && (
            <div className="flex flex-wrap items-center gap-2">
              <Badge variant={summary.chain.intact ? "success" : "danger"}>
                {summary.chain.intact ? t("hostAudit.chainIntact") : t("hostAudit.chainBroken", { seq: summary.chain.brokenAt || 0, problem: problemText(t, summary.chain.problem) })}
              </Badge>
              {isAdmin && <Button size="sm" variant="outline" loading={checking} onClick={() => void verify()}>{t("hostAudit.verify")}</Button>}
            </div>
          )}
          {summary && summary.chain.checked === 0 && summary.chain.intact && summary.recent.length > 0 && isAdmin && (
            <Button size="sm" variant="outline" loading={checking} onClick={() => void verify()}>{t("hostAudit.verify")}</Button>
          )}
        </div>
      </CardHeader>
      <CardContent className="space-y-4">
        {query.loading && !data && <p className="text-sm text-muted-foreground">{t("hostAudit.loading")}</p>}
        {query.error && <ErrorNotice error={query.error} onRetry={query.reload} compact />}
        {data && !data.supported && <p role="status" className="rounded-lg border border-warning/30 bg-warning/10 p-3 text-sm text-warning">{t("hostAudit.unsupported")}</p>}
        {empty && data?.supported && <p className="text-sm text-muted-foreground">{t("hostAudit.empty")}</p>}
        {summary && !empty && (
          <>
            <dl className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-6">
              {stats.map(([key, value, attention]) => (
                <div key={key} className="rounded-lg border border-border/70 bg-muted/30 p-3">
                  <dt className="text-xs text-muted-foreground">{t(`hostAudit.${key}`)}</dt>
                  <dd className={`mt-1 text-lg font-semibold tabular-nums ${attention ? "text-warning" : ""}`}>{value}</dd>
                </div>
              ))}
            </dl>
            {summary.failedOrigins.length > 0 && (
              <div className="space-y-2">
                <h3 className="text-sm font-medium">{t("hostAudit.failedOrigins")}</h3>
                <div className="flex flex-wrap gap-2">
                  {summary.failedOrigins.map((item) => (
                    <Badge key={item.value} variant="outline" className="font-mono">{item.value} · {t("hostAudit.times", { count: item.count })}</Badge>
                  ))}
                </div>
              </div>
            )}
            {summary.recent.length > 0 && (
              <div className="space-y-2">
                <h3 className="text-sm font-medium">{t("hostAudit.recent")}</h3>
                <ul className="divide-y rounded-lg border">
                  {summary.recent.map((event) => (
                    <li key={event.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-sm" title={panelMessage(event, language) || undefined}>
                      <span className="w-36 shrink-0 text-xs text-muted-foreground tabular-nums">{formatTimestamp(event.at)}</span>
                      <Badge variant={severityVariant[event.severity] || "secondary"}>{auditLabel(t, "kind", event.kind)}</Badge>
                      {panelKinds.has(event.kind) ? <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">{panelMessage(event, language)}</span> : <span className="min-w-0 flex-1 truncate font-mono text-xs">{auditLine(event)}</span>}
                      {event.outcome === "failure" && <span className="text-xs text-warning">{t("hostAudit.outcomeFailure")}</span>}
                      {event.clockSuspect && <span className="text-xs text-muted-foreground">{t("hostAudit.clockSuspect")}</span>}
                      {isDeletionEvent(event.kind, event.fields) && <DeletionCardButton request={{ eventId: event.id }} />}
                    </li>
                  ))}
                </ul>
              </div>
            )}
            {summary.sources.length > 0 && (
              <div className="space-y-2">
                <h3 className="text-sm font-medium">{t("hostAudit.sources")}</h3>
                <ul className="grid gap-2 sm:grid-cols-2">
                  {summary.sources.map((source) => (
                    <li key={source.source} className="rounded-lg border p-3 text-xs">
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-medium text-sm">{auditLabel(t, "source", source.source)}</span>
                        <span className="text-muted-foreground">{source.receivedAt && !source.receivedAt.startsWith("0001") ? t("hostAudit.sourceLast", { time: formatTimestamp(source.receivedAt) }) : t("hostAudit.sourceNever")}</span>
                      </div>
                      <div className="mt-1 flex flex-wrap gap-x-3 gap-y-1 text-muted-foreground">
                        {source.mode && <span className="font-mono">{source.mode}</span>}
                        {source.bufferBytes > 0 && <span>{t("hostAudit.sourceBuffer", { size: formatBytes(source.bufferBytes) })}</span>}
                        {source.dropped > 0 && <span className="text-warning">{t("hostAudit.sourceDropped", { count: source.dropped })}</span>}
                        {source.gaps > 0 && <span className="text-warning">{t("hostAudit.sourceGaps", { count: source.gaps })}</span>}
                      </div>
                      {source.error && <p className="mt-1 break-words text-destructive">{pickLanguage(chineseErrorPhrases(source.error), source.error)}</p>}
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}
