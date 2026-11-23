// A code review's result (DA10, review_findings in internal/ai): the
// problems it found, most severe first, each with where and how to fix it.
// Kept free of React for testing.

export type FindingSeverity = "high" | "medium" | "low";

export type ReviewFinding = { severity: FindingSeverity; file?: string; line?: number; title: string; detail?: string; fix?: string };

export type ReviewResult = { scope: string; summary: string; findings: ReviewFinding[]; counts: Record<FindingSeverity, number> };

const RANK: Record<FindingSeverity, number> = { high: 0, medium: 1, low: 2 };

function text(value: unknown): string {
  return typeof value === "string" ? value : "";
}

/** review_findings' result, wherever the card keeps it. */
export function parseReview(raw: unknown): ReviewResult | null {
  const data = raw && typeof raw === "object" ? (raw as Record<string, unknown>) : {};
  const inner = Array.isArray(data.findings) ? data : data.result && typeof data.result === "object" ? (data.result as Record<string, unknown>) : null;
  if (!inner || !Array.isArray(inner.findings)) return null;
  const findings = inner.findings
    .filter((item): item is Record<string, unknown> => Boolean(item) && typeof item === "object")
    .map((item) => ({
      severity: (["high", "medium", "low"].includes(text(item.severity)) ? item.severity : "low") as FindingSeverity,
      file: text(item.file) || undefined,
      line: typeof item.line === "number" && item.line > 0 ? item.line : undefined,
      title: text(item.title),
      detail: text(item.detail) || undefined,
      fix: text(item.fix) || undefined,
    }))
    .filter((item) => item.title)
    .sort((a, b) => RANK[a.severity] - RANK[b.severity]);
  const counts: Record<FindingSeverity, number> = { high: 0, medium: 0, low: 0 };
  for (const item of findings) counts[item.severity] += 1;
  return { scope: text(inner.scope), summary: text(inner.summary), findings, counts };
}

/** Where a finding is, as file:line. */
export function findingPlace(finding: ReviewFinding): string {
  if (!finding.file) return "";
  return finding.line ? `${finding.file}:${finding.line}` : finding.file;
}

/** The words of a "fix this one" message, translated by the caller. */
export type FixWords = { one: string; all: string; severity: Record<FindingSeverity, string> };

function describe(finding: ReviewFinding, words: FixWords): string {
  const place = findingPlace(finding);
  const lines = [`[${words.severity[finding.severity]}] ${place ? place + " " : ""}${finding.title}`];
  if (finding.detail) lines.push(finding.detail);
  if (finding.fix) lines.push("→ " + finding.fix);
  return lines.join("\n");
}

/** The message that asks the assistant to fix one finding. */
export function fixPrompt(finding: ReviewFinding, words: FixWords): string {
  return `${words.one}\n\n${describe(finding, words)}`;
}

/** The message that asks the assistant to fix every high and medium one. */
export function fixAllPrompt(findings: ReviewFinding[], words: FixWords): string {
  const chosen = findings.filter((item) => item.severity !== "low");
  return `${words.all}\n\n${chosen.map((item, index) => `${index + 1}. ${describe(item, words)}`).join("\n\n")}`;
}
