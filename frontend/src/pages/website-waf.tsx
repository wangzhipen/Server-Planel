// Site protection beyond the rule list: observe mode, the per-IP rate limit
// and the report of what the rules and the limit hit lately.
import { useState } from "react";
import { Loader2, ShieldAlert } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioGroup } from "@/components/ui/radio-group";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import "@/i18n/pages/site-waf";

export type WafMode = "block" | "observe";
export type CCLimit = { rate: number; burst: number };

type Count = { key: string; count: number };
type Entry = { time: string; ip: string; rule: string; method: string; path: string; status: number; blocked: boolean };
export type WafReport = { mode: string; total: number; blocked: number; byRule: Record<string, number>; byDay: Count[]; topIps: Count[]; topPaths: Count[]; recent: Entry[]; noLog?: boolean };

const RULE_KEYS: Record<string, string> = { sqli: "siteWaf.ruleSqli", xss: "siteWaf.ruleXss", traversal: "siteWaf.ruleTraversal", scanners: "siteWaf.ruleScanners", methods: "siteWaf.ruleMethods", cc: "siteWaf.ruleCc" };

/** The rate limit sent to the server: rate 0 switches it off. */
export function ccPayload(cc: CCLimit) {
  return cc.rate > 0 ? { rate: Math.round(cc.rate), burst: Math.max(0, Math.round(cc.burst)) } : null;
}

export function WafExtras({ hostId, domain, mode, onModeChange, cc, onCCChange }: { hostId: string; domain: string; mode: WafMode; onModeChange: (mode: WafMode) => void; cc: CCLimit; onCCChange: (cc: CCLimit) => void }) {
  const { t } = useI18n();
  return (
    <div className="space-y-3">
      <RadioGroup<WafMode>
        label={t("siteWaf.mode")}
        value={mode}
        onValueChange={onModeChange}
        options={[
          { value: "block", label: t("siteWaf.modeBlock"), description: t("siteWaf.modeBlockHint") },
          { value: "observe", label: t("siteWaf.modeObserve"), description: t("siteWaf.modeObserveHint") },
        ]}
      />
      <div className="space-y-2 rounded-lg border p-2.5">
        <div className="font-medium">{t("siteWaf.cc")}</div>
        <p className="text-xs text-muted-foreground">{t("siteWaf.ccHint")}</p>
        <div className="flex flex-wrap gap-3">
          <Field label={t("siteWaf.ccRate")}><Input type="number" min={0} max={1000} value={cc.rate} onChange={(event) => onCCChange({ ...cc, rate: Number(event.target.value) || 0 })} className="w-28" /></Field>
          <Field label={t("siteWaf.ccBurst")} hint={t("siteWaf.ccBurstHint")}><Input type="number" min={0} max={1000} value={cc.burst} disabled={cc.rate <= 0} onChange={(event) => onCCChange({ ...cc, burst: Number(event.target.value) || 0 })} className="w-28" /></Field>
        </div>
      </div>
      <p className="text-xs text-muted-foreground">{t("siteWaf.region")}</p>
      <WafReportPanel hostId={hostId} domain={domain} />
    </div>
  );
}

function WafReportPanel({ hostId, domain }: { hostId: string; domain: string }) {
  const { t } = useI18n();
  const [report, setReport] = useState<WafReport | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");

  async function load() {
    setLoading(true);
    setError("");
    try {
      setReport((await v8Api.call<{ report: WafReport }>("POST", "/api/v8/site-ssl/waf/report", { hostId, domain })).report);
    } catch (failure) {
      setError(errorMessage(failure, t));
    } finally {
      setLoading(false);
    }
  }

  const rule = (key: string) => t(RULE_KEYS[key] ?? "siteWaf.ruleOther");
  const peak = Math.max(1, ...(report?.byDay ?? []).map((day) => day.count));
  return (
    <div className="space-y-2 rounded-lg border p-2.5">
      <div className="flex items-center gap-2">
        <ShieldAlert className="h-4 w-4 text-muted-foreground" />
        <span className="font-medium">{t("siteWaf.report")}</span>
        <Button size="sm" variant="outline" className="ml-auto" disabled={loading} onClick={() => void load()}>
          {loading && <Loader2 className="h-4 w-4 animate-spin" />}
          {report ? t("siteWaf.reportReload") : t("siteWaf.reportLoad")}
        </Button>
      </div>
      {error && <p className="text-xs text-destructive">{t("siteWaf.reportFailed")}: {error}</p>}
      {report?.noLog && <p className="text-xs text-warning">{t("siteWaf.noLog")}</p>}
      {report && report.total === 0 && !report.noLog && <p className="text-xs text-muted-foreground">{t("siteWaf.reportEmpty")}</p>}
      {report && report.total > 0 && (
        <div className="space-y-3 text-xs">
          <p className="text-sm">{t("siteWaf.total", { count: report.total })} · {t("siteWaf.blocked", { count: report.blocked })}</p>
          <div>
            <div className="mb-1 text-muted-foreground">{t("siteWaf.last7")}</div>
            <div className="flex h-12 items-end gap-1">
              {report.byDay.map((day) => (
                <div key={day.key} className="flex flex-1 flex-col items-center gap-0.5" title={`${day.key}: ${day.count}`}>
                  <div className="w-full rounded-sm bg-primary/70" style={{ height: `${Math.max(2, (day.count / peak) * 40)}px` }} />
                  <span className="text-xs text-muted-foreground">{day.key.slice(5)}</span>
                </div>
              ))}
            </div>
          </div>
          <div className="grid gap-3 sm:grid-cols-3">
            <Ranking title={t("siteWaf.byRule")} rows={Object.entries(report.byRule).sort((a, b) => b[1] - a[1]).map(([key, count]) => ({ key: rule(key), count }))} />
            <Ranking title={t("siteWaf.topIps")} rows={report.topIps} mono />
            <Ranking title={t("siteWaf.topPaths")} rows={report.topPaths} mono />
          </div>
          <div>
            <div className="mb-1 text-muted-foreground">{t("siteWaf.recent")}</div>
            <ul className="max-h-56 space-y-1 overflow-auto">
              {report.recent.map((entry, index) => (
                <li key={index} className="flex flex-wrap gap-x-2 rounded bg-muted/50 px-2 py-1 font-mono">
                  <span className="text-muted-foreground">{entry.time.replace("T", " ").replace("Z", "")}</span>
                  <span>{entry.ip}</span>
                  <span className="font-sans">{rule(entry.rule)}</span>
                  <span className="min-w-0 break-all">{entry.method} {entry.path}</span>
                  <span className={entry.blocked ? "text-destructive" : "text-muted-foreground"}>{entry.blocked ? entry.status : t("siteWaf.observed")}</span>
                </li>
              ))}
            </ul>
          </div>
        </div>
      )}
    </div>
  );
}

function Ranking({ title, rows, mono }: { title: string; rows: Count[]; mono?: boolean }) {
  return (
    <div>
      <div className="mb-1 text-muted-foreground">{title}</div>
      <ul className="space-y-0.5">
        {rows.slice(0, 8).map((row) => (
          <li key={row.key} className="flex gap-2"><span className={mono ? "min-w-0 flex-1 truncate font-mono" : "min-w-0 flex-1 truncate"} title={row.key}>{row.key}</span><span className="tabular-nums">{row.count}</span></li>
        ))}
      </ul>
    </div>
  );
}
