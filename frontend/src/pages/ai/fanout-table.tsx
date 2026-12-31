// The result of task_fanout (plan A4): one row per host, so a check of
// twenty hosts reads as a table rather than twenty tool cards.
import { HostLink } from "@/components/host-link";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import "@/i18n/pages/ai-fanout";
import { Badge } from "@/components/ui/badge";
import { useI18n } from "@/i18n";
import { record } from "@/pages/ai/transcript";
import { bilingualText } from "@/pages/task-format";

export type FanoutRow = { hostId: string; status: string; summary?: string; error?: string; proposedChanges?: unknown[]; omittedChanges: number; truncated: boolean; tokens?: number };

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
    truncated: row.truncated === true,
    omittedChanges: typeof row.omittedChanges === "number" && Number.isSafeInteger(row.omittedChanges) && row.omittedChanges > 0 ? row.omittedChanges : 0,
    proposedChanges: Array.isArray(row.proposedChanges) ? row.proposedChanges : [],
    tokens: typeof row.tokens === "number" ? row.tokens : 0,
  }));
}

export function FanoutTable({ result, hostName }: { result: unknown; hostName: (id?: string) => string }) {
  const { t } = useI18n();
  const rows = fanoutRows(result);
  if (!rows.length) return null;
  const proposed = rows.reduce((sum, row) => sum + (row.proposedChanges?.length || 0) + row.omittedChanges, 0);
  const tokens = rows.reduce((sum, row) => sum + (row.tokens || 0), 0);
  return (
    <div className="space-y-1.5 border-t border-border/60 px-3 py-2">
      <p className="flex flex-wrap items-center gap-2 text-muted-foreground">
        <span className="font-medium text-foreground">{t("aiFanout.title", { total: rows.length })}</span>
        {proposed > 0 && <Badge variant="warning">{t("aiFanout.proposed", { n: proposed })}</Badge>}
        {rows.some((row) => row.truncated) && <Badge variant="secondary">{t("aiFanout.shortened")}</Badge>}
        <span className="ml-auto">{t("aiFanout.tokens", { tokens })}</span>
      </p>
      <div className="max-h-80 overflow-auto">
        <Table>
          <TableHeader><TableRow><TableHead>{t("aiFanout.host")}</TableHead><TableHead>{t("aiFanout.status")}</TableHead><TableHead>{t("aiFanout.summary")}</TableHead></TableRow></TableHeader>
          <TableBody>
            {rows.map((row) => (
              <TableRow key={row.hostId} className="align-top">
                <TableCell className="whitespace-nowrap"><HostLink hostId={row.hostId} name={hostName(row.hostId) || row.hostId} /></TableCell>
                <TableCell className="whitespace-nowrap"><Badge variant={statusVariant[row.status] || "secondary"}>{t(`aiFanout.statuses.${row.status}`)}</Badge></TableCell>
                <TableCell className="break-words">{row.summary || (row.error ? bilingualText(row.error) : "—")}{row.summary && row.error ? <span className="block text-muted-foreground">{bilingualText(row.error)}</span> : null}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
    </div>
  );
}
