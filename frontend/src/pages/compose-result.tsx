// What a Compose action did, in words: whether the file is valid, the
// services and their state, the logs, or how its task ended. The raw fields
// stay one click away. The workbench used to show only raw dumps, with a
// host's id and a misleading "installed: false" (found in acceptance, r390).
import "@/i18n/pages/compose-result";
import { statusText } from "@/i18n/status";
import { ToolResultRenderer } from "@/components/tool-result";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useI18n } from "@/i18n";

type Translate = (key: string, values?: Record<string, string>) => string;
export type ComposeRow = { service: string; state: string; ports: string };
export type ComposeOutcome = { tone: "ok" | "error" | "pending"; text: string; rows?: ComposeRow[]; lines?: string[] };

const record = (value: unknown): Record<string, unknown> => (value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : {});

/** docker compose ps --format json prints an array or one object per line. */
export function composeRows(output: string): ComposeRow[] {
  const text = output.trim();
  if (!text) return [];
  let items: unknown[] = [];
  try {
    const parsed = JSON.parse(text);
    items = Array.isArray(parsed) ? parsed : [parsed];
  } catch {
    items = text.split("\n").flatMap((line) => { try { return [JSON.parse(line)]; } catch { return []; } });
  }
  return items.map(record).filter((item) => item.Service || item.Name).map((item) => {
    const publishers = Array.isArray(item.Publishers) ? item.Publishers.map(record).filter((port) => Number(port.PublishedPort) > 0).map((port) => `${port.PublishedPort}→${port.TargetPort}/${port.Protocol || "tcp"}`) : [];
    return { service: String(item.Service || item.Name), state: String(item.Status || item.State || ""), ports: publishers.length ? [...new Set(publishers)].join(", ") : String(item.Ports || "") };
  });
}

export function composeOutcome(action: string, value: unknown, t: Translate): ComposeOutcome {
  const item = record(value);
  const verb = action.replace(/^(compose|project)_/, "");
  // A task: save, up, stop, restart, down and delete run in the task center.
  if (typeof item.status === "string" && "id" in item && !("docker" in item)) {
    if (item.status === "success") return { tone: "ok", text: verb === "save" ? t("composeResult.saved") : verb === "delete" ? t("composeResult.deleted") : t("composeResult.done") };
    if (["failed", "cancelled", "interrupted"].includes(item.status)) return { tone: "error", text: t("composeResult.failed", { error: String(item.errorMessage || item.message || "") }) };
    return { tone: "pending", text: item.status === "queued" || item.status === "pending" ? t("composeResult.queued") : t("composeResult.running") };
  }
  const docker = record(item.docker ?? item);
  const output = String(docker.output || "");
  if (docker.success === false) {
    const error = String(docker.error || output);
    return { tone: "error", text: verb === "validate" ? t("composeResult.invalid", { error }) : t("composeResult.failed", { error }) };
  }
  const lines = (text: string) => text.split("\n").filter((line) => line.trim());
  switch (verb) {
    case "validate": return { tone: "ok", text: t("composeResult.valid") };
    case "ps": {
      const rows = composeRows(output);
      return rows.length ? { tone: "ok", text: "", rows } : { tone: "ok", text: t("composeResult.noContainers") };
    }
    case "logs": {
      const logged = Array.isArray(docker.logs) && docker.logs.length ? docker.logs.map(String) : lines(output);
      return logged.length ? { tone: "ok", text: t("composeResult.logs"), lines: logged } : { tone: "ok", text: t("composeResult.noLogs") };
    }
    case "services": return { tone: "ok", text: t("composeResult.services"), lines: lines(output) };
    case "delete": return { tone: "ok", text: t("composeResult.deleted") };
    case "read": case "save": case "policy_get": case "policy_set": return { tone: "ok", text: t("composeResult.done") };
    default: return { tone: "ok", text: t("composeResult.done"), lines: lines(output).length ? lines(output) : undefined };
  }
}

export function ComposeResult({ action, value, host }: { action: string; value: unknown; host: string }) {
  const { t } = useI18n();
  const outcome = composeOutcome(action, value, t);
  const tone = outcome.tone === "error" ? "text-destructive" : outcome.tone === "pending" ? "text-muted-foreground" : "";
  return (
    <div className="space-y-2 rounded-lg border p-3 text-sm" role="status">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span className={`font-medium ${tone}`}>{outcome.text || t("composeResult.title")}</span>
        {host && <span className="text-xs text-muted-foreground">{t("composeResult.onHost", { host })}</span>}
      </div>
      {outcome.rows && (
        <Table>
          <TableHeader><TableRow><TableHead>{t("composeResult.service")}</TableHead><TableHead>{t("composeResult.state")}</TableHead><TableHead>{t("composeResult.ports")}</TableHead></TableRow></TableHeader>
          <TableBody>{outcome.rows.map((row) => <TableRow key={row.service}><TableCell className="font-medium">{row.service}</TableCell><TableCell>{statusText(row.state, t)}</TableCell><TableCell className="text-muted-foreground">{row.ports || "—"}</TableCell></TableRow>)}</TableBody>
        </Table>
      )}
      {outcome.lines && <pre className="max-h-72 overflow-auto whitespace-pre-wrap break-all rounded-md bg-muted/40 p-2 font-mono text-xs">{outcome.lines.join("\n")}</pre>}
      <details>
        <summary className="cursor-pointer text-xs text-muted-foreground">{t("composeResult.details")}</summary>
        <ToolResultRenderer value={value} />
      </details>
    </div>
  );
}
