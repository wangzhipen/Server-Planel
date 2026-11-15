import { useState } from "react";
import { Check, ChevronDown, Copy, Download } from "lucide-react";
import { statusText } from "@/i18n/status";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { copyText as copyToClipboard } from "@/lib/clipboard";

const SENSITIVE_KEY = /(password|token|secret|api[_-]?key|authorization|credential|private[_-]?key|access[_-]?key)/i;
const SENSITIVE_TEXT =
  /((?:["']?)(?:password|token|secret|api[_-]?key|authorization|credential|private[_-]?key|access[_-]?key)(?:["']?)[\s]*[:=][\s]*)(?:"[^"]*"|'[^']*'|[^,\s}]+)/gi;

function redactText(value: string) {
  return value
    .replace(SENSITIVE_TEXT, "$1[redacted]")
    .replace(/\b(?:sk|pk)-[A-Za-z0-9_-]{12,}\b/g, "[redacted]");
}

export type ToolResultViewModel = {
  title: string;
  status: string;
  summary: string;
  target: string;
  duration: string;
  metrics: Array<[string, string]>;
  fields: Array<[string, string]>;
  warnings: string[];
  errors: string[];
  raw: string;
  confirmationToken?: string;
  hostId?: string;
  risk?: string;
};

export function redactSensitive(value: unknown, key = ""): unknown {
  if (SENSITIVE_KEY.test(key)) return "[redacted]";
  if (Array.isArray(value)) return value.map((item) => redactSensitive(item));
  if (value && typeof value === "object") {
    return Object.fromEntries(Object.entries(value).map(([name, item]) => [name, redactSensitive(item, name)]));
  }
  return value;
}

export function safeJson(value: unknown) {
  try {
    return JSON.stringify(redactSensitive(value), null, 2);
  } catch {
    return String(value ?? "");
  }
}

function stringValue(value: unknown) {
  if (value === undefined || value === null || value === "") return "—";
  if (typeof value === "string") return redactText(value);
  return safeJson(value);
}

function listValue(value: unknown) {
  if (!Array.isArray(value)) return [];
  return value.map(stringValue).filter((item) => item !== "—");
}

export function toToolResultViewModel(value: unknown): ToolResultViewModel {
  const source = value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : { result: value };
  const detail = source.detail ?? source.result ?? source.response ?? source.task ?? source;
  const detailRecord = detail && typeof detail === "object" && !Array.isArray(detail) ? detail as Record<string, unknown> : {};
  const status = stringValue(source.status ?? detailRecord.status ?? (source.success === false || detailRecord.success === false ? "failed" : "completed"));
  const summary = stringValue(source.summary ?? detailRecord.summary ?? source.message ?? detailRecord.message ?? source.error ?? detailRecord.error);
  const target = stringValue(source.host ?? source.hostId ?? detailRecord.host ?? detailRecord.hostId ?? detailRecord.target);
  const duration = stringValue(source.duration ?? source.durationMs ?? source.time ?? detailRecord.duration ?? detailRecord.durationMs);
  const metricsSource = source.metrics ?? detailRecord.metrics;
  const metrics = Array.isArray(metricsSource)
    ? metricsSource.flatMap((item) => {
        if (!item || typeof item !== "object") return [];
        const record = item as Record<string, unknown>;
        return [[stringValue(record.name ?? record.metric ?? "metric"), stringValue(record.value ?? record.current)]] as Array<[string, string]>;
      })
    : metricsSource && typeof metricsSource === "object"
      ? Object.entries(metricsSource).map(([name, item]) => [name, stringValue(item)] as [string, string])
      : [];
  const warnings = listValue(source.warnings ?? detailRecord.warnings);
  const errors = listValue(source.errors ?? detailRecord.errors);
  const confirmationToken = typeof source.confirmationToken === "string"
    ? source.confirmationToken
    : typeof detailRecord.confirmationToken === "string" ? detailRecord.confirmationToken : undefined;
  const fields = Object.entries(detailRecord)
    .filter(([key]) => !/^(summary|status|success|message|error|warnings|errors|metrics|output|raw|duration|durationMs)$/i.test(key))
    .map(([key, item]) => [key, stringValue(redactSensitive(item, key))] as [string, string]);
  return {
    title: stringValue(source.toolName ?? source.name),
    status,
    summary,
    target,
    duration,
    metrics,
    fields,
    warnings,
    errors,
    raw: typeof detail === "string" ? redactText(detail) : safeJson(detail),
    confirmationToken,
    hostId: typeof source.hostId === "string" ? source.hostId : typeof detailRecord.hostId === "string" ? detailRecord.hostId : undefined,
    risk: typeof source.risk === "string" ? source.risk : typeof detailRecord.risk === "string" ? detailRecord.risk : undefined,
  };
}

export function ToolResultRenderer({ value, onConfirm }: { value: unknown; onConfirm?: (token: string, tool: string, risk?: string, hostId?: string) => void }) {
  const { t } = useI18n();
  const model = toToolResultViewModel(value);
  const [copied, setCopied] = useState(false);
  async function copyRaw() {
    try {
      await copyToClipboard(model.raw);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1200);
    } catch {
      setCopied(false);
    }
  }
  function downloadRaw() {
    const url = URL.createObjectURL(new Blob([model.raw], { type: "application/json;charset=utf-8" }));
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = "tool-result.json";
    anchor.click();
    URL.revokeObjectURL(url);
  }
  return (
    <details className="my-2 rounded-lg border bg-muted/30 p-3" open>
      <summary className="flex cursor-pointer list-none flex-wrap items-center gap-2">
        <ChevronDown className="h-4 w-4" />
        <strong>{model.title !== "—" ? model.title : t("ai.toolResult")}</strong>
        <span className="rounded-full bg-background px-2 py-0.5 text-xs">{statusText(model.status, t)}</span>
      </summary>
      <div className="mt-3 grid gap-3 text-sm md:grid-cols-3">
        <div><p className="text-xs text-muted-foreground">{t("ai.target")}</p><p className="mt-1 break-words">{model.target}</p></div>
        <div><p className="text-xs text-muted-foreground">{t("ai.duration")}</p><p className="mt-1 break-words">{model.duration}</p></div>
        <div><p className="text-xs text-muted-foreground">{t("ai.resultSummary")}</p><p className="mt-1 break-words">{model.summary}</p></div>
      </div>
      {model.metrics.length > 0 && <section className="mt-3"><p className="text-xs font-semibold text-muted-foreground">{t("ai.metrics")}</p><div className="mt-1 grid gap-2 sm:grid-cols-2">{model.metrics.map(([key, item]) => <div key={key} className="rounded border bg-background px-2 py-1"><span className="text-muted-foreground">{key}: </span>{item}</div>)}</div></section>}
      {model.fields.length > 0 && <section className="mt-3"><p className="text-xs font-semibold text-muted-foreground">{t("ai.details")}</p><dl className="mt-1 grid gap-1 sm:grid-cols-2">{model.fields.map(([key, item]) => <div key={key} className="rounded border bg-background px-2 py-1"><dt className="text-xs text-muted-foreground">{key}</dt><dd className="mt-1 break-words whitespace-pre-wrap text-xs">{item}</dd></div>)}</dl></section>}
      {model.warnings.length > 0 && <section className="mt-3 rounded border border-amber-300 bg-amber-50 p-2 text-xs text-amber-900"><p className="font-semibold">{t("ai.warnings")}</p><ul className="mt-1 list-disc pl-4">{model.warnings.map((item, index) => <li key={index}>{item}</li>)}</ul></section>}
      {model.errors.length > 0 && <section className="mt-3 rounded border border-red-300 bg-red-50 p-2 text-xs text-red-900"><p className="font-semibold">{t("ai.errors")}</p><ul className="mt-1 list-disc pl-4">{model.errors.map((item, index) => <li key={index}>{item}</li>)}</ul></section>}
      {model.confirmationToken && model.status.toLowerCase() === "confirmation_required" && onConfirm && (
        <div className="mt-3 flex items-center justify-between gap-2 rounded border border-amber-300 bg-amber-50 p-2 text-xs text-amber-900">
          <span>{t("ai.confirmationPending")}</span>
          <Button type="button" size="sm" onClick={() => onConfirm(model.confirmationToken!, model.title, model.risk, model.hostId)}>{t("ai.confirmOperation")}</Button>
        </div>
      )}
      <details className="mt-3 rounded border bg-background p-2">
        <summary className="cursor-pointer text-xs font-semibold text-muted-foreground">{t("ai.rawOutput")}</summary>
        <div className="mt-2 flex gap-1">
          <Button type="button" size="sm" variant="ghost" className="h-7" onClick={() => void copyRaw()}>{copied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}{copied ? t("ai.copied") : t("common.copy")}</Button>
          <Button type="button" size="sm" variant="ghost" className="h-7" onClick={downloadRaw}><Download className="h-3.5 w-3.5" />{t("common.download")}</Button>
        </div>
        <pre className="mt-2 max-h-96 overflow-auto whitespace-pre-wrap break-words rounded bg-muted/40 p-3 text-xs">{model.raw}</pre>
      </details>
    </details>
  );
}
