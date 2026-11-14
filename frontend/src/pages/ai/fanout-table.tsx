// The result of task_fanout (plan A4): one row per host, so a check of
// twenty hosts reads as a table rather than twenty tool cards.
import "@/i18n/pages/ai-fanout";
import { Badge } from "@/components/ui/badge";
import { useI18n } from "@/i18n";
import { record } from "@/pages/ai/transcript";
import { bilingualText } from "@/pages/task-format";

export type FanoutRow = { hostId: string; status: string; summary?: string; error?: string; proposedChanges?: unknown[]; tokens?: number };

const statusVariant: Record<string, "success" | "warning" | "danger" | "secondary"> = { ok: "success", issues: "warning", failed: "danger", over_budget: "warning", timeout: "danger" };
const known = new Set(["ok", "issues", "failed", "over_budget", "timeout", "skipped", "cancelled"]);

/** The rows of a task_fanout result, wherever the card keeps them. */
export function fanoutRows(result: unknown): FanoutRow[] {
  const data = record(result);
  const inner = Array.isArray(data.hosts) ? data : record(data.result);
  return (Array.isArray(inner.hosts) ? inner.hosts : []).map(record).filter((row) => typeof row.hostId === "string").map((row) => ({
    hostId: String(row.hostId),
    status: known.has(String(row.status)) ? String(row.status) : "failed",
    summary: typeof row.summary === "string" ? row.summary : undefined,
    error: typeof row.error === "string" ? row.error : undefined,
    proposedChanges: Array.isArray(row.proposedChanges) ? row.proposedChanges : [],
    tokens: typeof row.tokens === "number" ? row.tokens : 0,
  }));
}

export function FanoutTable({ result, hostName }: { result: unknown; hostName: (id?: string) => string }) {
  const { t } = useI18n();
  const rows = fanoutRows(result);
  if (!rows.length) return null;
  const proposed = rows.reduce((sum, row) => sum + (row.proposedChanges?.length || 0), 0);
  const tokens = rows.reduce((sum, row) => sum + (row.tokens || 0), 0);
  return (
    <div className="space-y-1.5 border-t border-border/60 px-3 py-2">
      <p className="flex flex-wrap items-center gap-2 text-muted-foreground">
        <span className="font-medium text-foreground">{t("aiFanout.title", { total: rows.length })}</span>
        {proposed > 0 && <Badge variant="warning">{t("aiFanout.proposed", { n: proposed })}</Badge>}
        <span className="ml-auto">{t("aiFanout.tokens", { tokens })}</span>
      </p>
      <div className="max-h-80 overflow-auto">
        <table className="w-full text-left">
          <thead className="text-muted-foreground"><tr><th className="py-1 pr-2 font-medium">{t("aiFanout.host")}</th><th className="py-1 pr-2 font-medium">{t("aiFanout.status")}</th><th className="py-1 font-medium">{t("aiFanout.summary")}</th></tr></thead>
          <tbody>
            {rows.map((row) => (
              <tr key={row.hostId} className="border-t border-border/40 align-top">
                <td className="py-1 pr-2 whitespace-nowrap">{hostName(row.hostId) || row.hostId}</td>
                <td className="py-1 pr-2 whitespace-nowrap"><Badge variant={statusVariant[row.status] || "secondary"}>{t(`aiFanout.statuses.${row.status}`)}</Badge></td>
                <td className="py-1 break-words">{row.summary || (row.error ? bilingualText(row.error) : "—")}{row.summary && row.error ? <span className="block text-muted-foreground">{bilingualText(row.error)}</span> : null}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
