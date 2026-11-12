// The card for a structured result and for a tool's output.
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { ToolResultRenderer } from "@/components/tool-result";
import { type StructuredAIResult, type ToolResult } from "@/components/ai-message/shared";

function severityClass(value?: string) {
  const severity = String(value || "").toUpperCase();
  return severity === "P0"
    ? "border-red-500 bg-red-50 text-red-800"
    : severity === "P1"
      ? "border-orange-400 bg-orange-50 text-orange-800"
      : severity === "P2"
        ? "border-amber-300 bg-amber-50 text-amber-800"
        : "border-slate-200 bg-slate-50 text-slate-800";
}

function severityLabel(value: string, t: ReturnType<typeof useI18n>["t"]) {
  const key = String(value || "").toUpperCase();
  return t(
    (
      {
        P0: "ai.severityP0",
        P1: "ai.severityP1",
        P2: "ai.severityP2",
        P3: "ai.severityP3",
      } as Record<string, string>
    )[key] || "ai.severityUnknown",
  );
}

export function StructuredResultCard({ result }: { result: StructuredAIResult }) {
  const { t } = useI18n();
  const section = (title: string, values?: string[]) =>
    values?.length ? (
      <details className="mt-3 rounded border p-2">
        <summary className="cursor-pointer text-xs font-semibold uppercase tracking-wide text-muted-foreground">
          {title}
        </summary>
        <ul className="mt-1 list-disc space-y-1 pl-5">
          {values.map((item, index) => (
            <li key={index}>{item}</li>
          ))}
        </ul>
      </details>
    ) : null;
  return (
    <div className="space-y-3">
      <div
        className={`rounded-lg border p-3 ${severityClass(result.severity)}`}
      >
        <div className="flex flex-wrap items-center gap-2">
          <strong>{result.summary || t("ai.structuredResult")}</strong>
          {result.severity && (
            <span className="rounded-full border px-2 py-0.5 text-xs font-semibold">
              {severityLabel(result.severity, t)} ({result.severity})
            </span>
          )}
        </div>
        {result.impact && <p className="mt-2 text-sm">{result.impact}</p>}
      </div>
      {section(t("ai.facts"), result.facts)}
      {result.evidence?.length ? (
        <details className="rounded border p-2">
          <summary className="cursor-pointer text-xs font-semibold uppercase tracking-wide text-muted-foreground">
            {t("ai.evidence")}
          </summary>
          <div className="mt-2 overflow-x-auto">
            <table className="min-w-full text-left text-xs">
              <thead>
                <tr>
                  <th className="border-b px-2 py-1">{t("ai.source")}</th>
                  <th className="border-b px-2 py-1">{t("ai.metric")}</th>
                  <th className="border-b px-2 py-1">{t("ai.value")}</th>
                  <th className="border-b px-2 py-1">{t("ai.collectedAt")}</th>
                </tr>
              </thead>
              <tbody>
                {result.evidence.map((item, index) => (
                  <tr key={index}>
                    <td className="border-b px-2 py-1">
                      {item.source || item.hostId || "—"}
                    </td>
                    <td className="border-b px-2 py-1">{item.metric || "—"}</td>
                    <td className="border-b px-2 py-1">
                      {item.value === undefined
                        ? "—"
                        : `${String(item.value)}${item.unit ? ` ${item.unit}` : ""}`}
                    </td>
                    <td className="border-b px-2 py-1">
                      {formatTimestamp(item.collectedAt)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </details>
      ) : null}
      {section(t("ai.causes"), result.causes)}
      {section(t("ai.checks"), result.checks)}
      {result.recommendations?.length ? (
        <details className="rounded border p-2">
          <summary className="cursor-pointer text-xs font-semibold uppercase tracking-wide text-muted-foreground">
            {t("ai.recommendations")}
          </summary>
          <div className="mt-2 space-y-2">
            {result.recommendations.map((item, index) => (
              <div key={index} className="rounded border p-3">
                <div className="flex flex-wrap items-center gap-2 font-medium">
                  <span>{item.title || t("ai.recommendation")}</span>
                  {item.priority && (
                    <span className="text-xs text-muted-foreground">
                      {item.priority}
                    </span>
                  )}
                  {item.readOnly && (
                    <span className="text-xs text-muted-foreground">
                      {t("ai.readOnly")}
                    </span>
                  )}
                  {item.requiresConfirmation && (
                    <span className="text-xs text-orange-700">
                      {t("ai.requiresConfirmation")}
                    </span>
                  )}
                </div>
                {item.risk && (
                  <p className="mt-1 text-xs text-muted-foreground">
                    {t("ai.risk")}: {item.risk}
                  </p>
                )}
                {item.impact && (
                  <p className="mt-1 text-xs text-muted-foreground">
                    {t("ai.impact")}: {item.impact}
                  </p>
                )}
                {item.steps?.length ? (
                  <ol className="mt-2 list-decimal space-y-1 pl-5 text-sm">
                    {item.steps.map((step, stepIndex) => (
                      <li key={stepIndex}>{step}</li>
                    ))}
                  </ol>
                ) : null}
                {item.rollback && (
                  <p className="mt-2 text-xs text-muted-foreground">
                    {t("ai.rollback")}: {item.rollback}
                  </p>
                )}
              </div>
            ))}
          </div>
        </details>
      ) : null}
      {result.toolCalls?.length ? (
        <details className="rounded border p-2">
          <summary className="cursor-pointer text-xs font-semibold uppercase tracking-wide text-muted-foreground">
            {t("ai.toolTimeline")}
          </summary>
          <div className="mt-2 space-y-2">
            {result.toolCalls.map((item, index) => (
              <ToolResultCard key={index} value={item} />
            ))}
          </div>
        </details>
      ) : null}
      {result.rawReport && (
        <details className="rounded border p-2">
          <summary className="cursor-pointer text-xs font-semibold uppercase tracking-wide text-muted-foreground">
            {t("ai.rawReport")}
          </summary>
          <pre className="mt-2 max-h-96 overflow-auto whitespace-pre-wrap rounded bg-muted/40 p-3 text-xs">
            {result.rawReport}
          </pre>
        </details>
      )}
    </div>
  );
}

export function ToolResultCard({ value, onConfirm }: { value: ToolResult; onConfirm?: (token: string, tool: string, risk?: string, hostId?: string) => void }) {
  return <ToolResultRenderer value={value} onConfirm={onConfirm} />;
}
