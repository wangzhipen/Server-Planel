import { useState } from "react";
import { Check, Copy, Download, Eye } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { ToolResultRenderer } from "@/components/tool-result";
import { copyText as copyToClipboard } from "@/lib/clipboard";
import { HtmlPreview } from "@/components/ai-project";

export type ToolResult = {
  toolName?: string;
  status?: string;
  time?: string;
  host?: string;
  result?: unknown;
  detail?: unknown;
};

export interface AIEvidence {
  source?: string;
  hostId?: string;
  metric?: string;
  value?: unknown;
  unit?: string;
  collectedAt?: string;
}
export interface AIRecommendation {
  title?: string;
  priority?: string;
  risk?: string;
  readOnly?: boolean;
  requiresConfirmation?: boolean;
  impact?: string;
  steps?: string[];
  rollback?: string;
}
export interface StructuredAIResult {
  summary?: string;
  severity?: string;
  impact?: string;
  facts?: string[];
  evidence?: AIEvidence[];
  causes?: string[];
  checks?: string[];
  recommendations?: AIRecommendation[];
  toolCalls?: ToolResult[];
  rawReport?: string;
}

export interface MarkdownListItem {
  text: string;
  children?: MarkdownListBlock[];
}

export interface MarkdownListBlock {
  kind: "list";
  ordered: boolean;
  items: MarkdownListItem[];
  start?: number;
}

export type MarkdownBlock =
  | { kind: "heading"; level: number; text: string }
  | { kind: "paragraph"; text: string }
  | MarkdownListBlock
  | { kind: "quote"; text: string }
  | { kind: "code"; language: string; text: string }
  | { kind: "table"; headers: string[]; rows: string[][] }
  | { kind: "thematicBreak" };

function splitTableRow(value: string) {
  const trimmed = value.trim();
  const source = trimmed.startsWith("|") ? trimmed.slice(1) : trimmed;
  const withoutTrailing =
    source.endsWith("|") && !source.endsWith("\\|")
      ? source.slice(0, -1)
      : source;
  const cells: string[] = [];
  let cell = "";
  for (let index = 0; index < withoutTrailing.length; index += 1) {
    const character = withoutTrailing[index];
    if (character === "\\" && withoutTrailing[index + 1] === "|") {
      cell += "|";
      index += 1;
      continue;
    }
    if (character === "|") {
      cells.push(cell.trim());
      cell = "";
      continue;
    }
    cell += character;
  }
  cells.push(cell.trim());
  return cells;
}

export function parseStructuredResult(
  content: string,
): StructuredAIResult | undefined {
  try {
    const value = JSON.parse(content) as Record<string, unknown>;
    if (
      !value ||
      typeof value !== "object" ||
      (!value.summary &&
        !value.severity &&
        !Array.isArray(value.evidence) &&
        !Array.isArray(value.recommendations))
    )
      return undefined;
    const strings = (key: string) =>
      Array.isArray(value[key])
        ? value[key].filter((item): item is string => typeof item === "string")
        : [];
    const records = (key: string) =>
      Array.isArray(value[key])
        ? value[key].filter((item): item is Record<string, unknown> =>
            Boolean(item && typeof item === "object" && !Array.isArray(item)),
          )
        : [];
    return {
      summary: typeof value.summary === "string" ? value.summary : undefined,
      severity: typeof value.severity === "string" ? value.severity : undefined,
      impact: typeof value.impact === "string" ? value.impact : undefined,
      facts: strings("facts"),
      causes: strings("causes"),
      checks: strings("checks"),
      evidence: records("evidence") as AIEvidence[],
      recommendations: records("recommendations") as AIRecommendation[],
      toolCalls: records("toolCalls") as ToolResult[],
      rawReport:
        typeof value.rawReport === "string" ? value.rawReport : undefined,
    };
  } catch {
    return undefined;
  }
}

/** An opening code fence: its marker, language and indentation. */
export function fenceMatch(line: string) {
  const match = line.match(/^(\s*)(`{3,}|~{3,})\s*([^\s`{]*)[^`]*$/);
  if (!match) return undefined;
  return { indent: match[1].replace(/\t/g, "    ").length, marker: match[2], language: match[3].replace(/^\./, "").replace(/[,;]+$/, "") };
}

/** Terminal colour codes in command output show up as garbage on a page. */
export function stripAnsi(value: string) {
  // eslint-disable-next-line no-control-regex
  return value.replace(/\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[()][A-Za-z0-9]/g, "");
}

export function parseMarkdownBlocks(markdown: string): MarkdownBlock[] {
  const lines = markdown.replace(/\r\n/g, "\n").split("\n");
  const blocks: MarkdownBlock[] = [];
  let paragraph: string[] = [];
  let index = 0;
  const flushParagraph = () => {
    if (paragraph.length) {
      blocks.push({ kind: "paragraph", text: paragraph.join(" ").trim() });
      paragraph = [];
    }
  };
  const listMatch = (value: string) => {
    const match = value.match(/^(\s*)([-*+]|\d+[.)])\s+(.+)$/);
    if (!match) return undefined;
    return {
      indent: match[1].replace(/\t/g, "  ").length,
      ordered: /^\d/.test(match[2]),
      number: parseInt(match[2], 10),
      text: match[3].trim(),
    };
  };
  const parseList = (
    start: number,
    indent: number,
  ): [MarkdownListBlock, number] => {
    const first = listMatch(lines[start]);
    if (!first) return [{ kind: "list", ordered: false, items: [] }, start];
    const block: MarkdownListBlock = {
      kind: "list",
      ordered: first.ordered,
      items: [],
      ...(first.ordered && first.number > 1 ? { start: first.number } : {}),
    };
    let cursor = start;
    while (cursor < lines.length) {
      const item = listMatch(lines[cursor]);
      if (!item || item.indent !== indent || item.ordered !== block.ordered)
        break;
      const current: MarkdownListItem = { text: item.text };
      block.items.push(current);
      cursor += 1;
      while (cursor < lines.length) {
        if (fenceMatch(lines[cursor])) break;
        const nested = listMatch(lines[cursor]);
        if (nested && nested.indent > indent) {
          const [nestedBlock, next] = parseList(cursor, nested.indent);
          current.children = [...(current.children || []), nestedBlock];
          cursor = next;
          continue;
        }
        if (nested && nested.indent <= indent) break;
        if (!lines[cursor].trim()) {
          cursor += 1;
          continue;
        }
        if (/^\s+/.test(lines[cursor])) {
          current.text += ` ${lines[cursor].trim()}`;
          cursor += 1;
          continue;
        }
        break;
      }
    }
    return [block, cursor];
  };
  while (index < lines.length) {
    const line = lines[index];
    const fence = fenceMatch(line);
    if (fence) {
      flushParagraph();
      const code: string[] = [];
      index += 1;
      const closeFence = new RegExp(
        `^\\s*${fence.marker[0]}{${fence.marker.length},}\\s*$`,
      );
      while (index < lines.length && !closeFence.test(lines[index])) {
        // A fence indented under a list item indents its code too.
        const raw = lines[index];
        const lead = raw.length - raw.trimStart().length;
        code.push(raw.slice(Math.min(lead, fence.indent)));
        index += 1;
      }
      blocks.push({
        kind: "code",
        language: fence.language || "text",
        text: stripAnsi(code.join("\n")),
      });
      index += 1;
      continue;
    }
    const heading = line.match(/^\s*(#{1,6})\s+(.+?)\s*#*\s*$/);
    if (heading) {
      flushParagraph();
      blocks.push({
        kind: "heading",
        level: heading[1].length,
        text: heading[2],
      });
      index += 1;
      continue;
    }
    if (/^\s*>/.test(line)) {
      flushParagraph();
      const quote: string[] = [];
      while (index < lines.length && /^\s*>/.test(lines[index])) {
        quote.push(lines[index].replace(/^\s*>\s?/, ""));
        index += 1;
      }
      blocks.push({ kind: "quote", text: quote.join(" ") });
      continue;
    }
    const list = listMatch(line);
    if (list) {
      flushParagraph();
      const [listBlock, next] = parseList(index, list.indent);
      blocks.push(listBlock);
      index = next;
      continue;
    }
    if (/^\s{0,3}((\*\s*){3,}|(-\s*){3,}|(_\s*){3,})$/.test(line)) {
      flushParagraph();
      blocks.push({ kind: "thematicBreak" });
      index += 1;
      continue;
    }
    if (
      line.includes("|") &&
      index + 1 < lines.length &&
      /^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$/.test(lines[index + 1])
    ) {
      flushParagraph();
      const headers = splitTableRow(line);
      index += 2;
      const tableRows: string[][] = [];
      while (index < lines.length && lines[index].includes("|")) {
        tableRows.push(splitTableRow(lines[index]));
        index += 1;
      }
      blocks.push({ kind: "table", headers, rows: tableRows });
      continue;
    }
    if (!line.trim()) flushParagraph();
    else paragraph.push(line.trim());
    index += 1;
  }
  flushParagraph();
  return blocks;
}

export function safeHref(value: string) {
  try {
    const base =
      typeof window === "undefined" ? "http://localhost" : window.location.origin;
    const url = new URL(value, base);
    return ["http:", "https:"].includes(url.protocol)
      ? url.href
      : undefined;
  } catch {
    return undefined;
  }
}

export function inlineTokens(value: string) {
  return value
    .split(
      // Underscore emphasis never starts or ends inside a word, so names
      // like host_job_start keep their underscores (as in GitHub Markdown).
      /(\[[^\]\n]+\]\([^\)\n]+\)|`[^`\n]+`|\*\*[^*\n]+\*\*|(?<![\p{L}\p{N}_])__[^_\n]+__(?![\p{L}\p{N}_])|\*[^*\n]+\*|(?<![\p{L}\p{N}_])_[^_\n]+_(?![\p{L}\p{N}_]))/gu,
    )
    .filter(Boolean);
}

function inline(value: string) {
  return inlineTokens(value).map((token, index) => {
    const link = token.match(/^\[([^\]]+)\]\(([^)]+)\)$/);
    if (link) {
      const href = safeHref(link[2]);
      return href ? (
        <a
          key={index}
          href={href}
          target="_blank"
          rel="noreferrer noopener"
          className="underline"
        >
          {link[1]}
        </a>
      ) : (
        <span key={index}>{link[1]}</span>
      );
    }
    if (token.startsWith("`") && token.endsWith("`"))
      return (
        <code
          key={index}
          className="rounded bg-muted px-1.5 py-0.5 font-mono text-[.9em] [overflow-wrap:anywhere]"
        >
          {token.slice(1, -1)}
        </code>
      );
    if (token.startsWith("**") || token.startsWith("__"))
      return <strong key={index}>{token.slice(2, -2)}</strong>;
    if (token.startsWith("*") || token.startsWith("_"))
      return <em key={index}>{token.slice(1, -1)}</em>;
    return <span key={index}>{token}</span>;
  });
}

function MarkdownList({ block }: { block: MarkdownListBlock }) {
  const List = block.ordered ? "ol" : "ul";
  return (
    <List
      start={block.start}
      className={
        block.ordered
          ? "my-2 list-decimal space-y-1 pl-5"
          : "my-2 list-disc space-y-1 pl-5"
      }
    >
      {block.items.map((item, index) => (
        <li key={index}>
          {inline(item.text)}
          {item.children?.map((child, childIndex) => (
            <MarkdownList key={childIndex} block={child} />
          ))}
        </li>
      ))}
    </List>
  );
}

function CodeBlock({ language, text }: { language: string; text: string }) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  const [previewing, setPreviewing] = useState(false);
  const canPreview = /^(html?|svg)$/i.test(language.trim());
  function save() {
    const extension = /^[a-z0-9+#-]{1,12}$/i.test(language.trim()) ? language.trim().toLowerCase() : "txt";
    const url = URL.createObjectURL(new Blob([text], { type: "text/plain;charset=utf-8" }));
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = `code.${extension}`;
    anchor.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 10000);
  }
  async function copy() {
    try {
      await copyToClipboard(text);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1200);
    } catch {
      setCopied(false);
    }
  }
  return (
    <div className="my-3 overflow-hidden rounded-lg border bg-slate-950 text-slate-100">
      <div className="flex items-center justify-between border-b border-slate-800 px-3 py-1.5 text-xs text-slate-400">
        <span>{language}</span>
        <span className="flex items-center gap-1">
          {canPreview && (
            <Button
              type="button"
              size="sm"
              variant="ghost"
              className="h-7 text-slate-300 hover:text-white"
              onClick={() => setPreviewing(true)}
            >
              <Eye className="h-3.5 w-3.5" />
              {t("ai.previewCode")}
            </Button>
          )}
          <Button
            type="button"
            size="sm"
            variant="ghost"
            className="h-7 text-slate-300 hover:text-white"
            onClick={save}
          >
            <Download className="h-3.5 w-3.5" />
            {t("ai.downloadCode")}
          </Button>
          <Button
            type="button"
            size="sm"
            variant="ghost"
            className="h-7 text-slate-300 hover:text-white"
            aria-label={t("ai.copyCode")}
            onClick={() => void copy()}
          >
            {copied ? (
              <Check className="h-3.5 w-3.5" />
            ) : (
              <Copy className="h-3.5 w-3.5" />
            )}
            {copied ? t("ai.copied") : t("ai.copyCode")}
          </Button>
        </span>
      </div>
      {canPreview && <HtmlPreview html={text} open={previewing} onClose={() => setPreviewing(false)} />}
      <pre className="max-h-96 overflow-auto p-4 text-xs leading-6">
        <code>{text}</code>
      </pre>
    </div>
  );
}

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

function StructuredResultCard({ result }: { result: StructuredAIResult }) {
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

export function AIMessageContent({
  content,
  tool,
  onConfirm,
  bare = false,
}: {
  content: string;
  tool?: ToolResult;
  onConfirm?: (token: string, tool: string, risk?: string, hostId?: string) => void;
  /** Hide the copy/download toolbar (the chat page has its own actions). */
  bare?: boolean;
}) {
  const { t } = useI18n();
  const [showRaw, setShowRaw] = useState(false);
  const structured = parseStructuredResult(content);
  async function copy() {
    try {
      await copyToClipboard(content);
    } catch {
      /* clipboard may be unavailable in an embedded browser */
    }
  }
  function download() {
    const url = URL.createObjectURL(
      new Blob([content], { type: "text/markdown;charset=utf-8" }),
    );
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = "ai-report.md";
    anchor.click();
    URL.revokeObjectURL(url);
  }
  if (tool) return <ToolResultCard value={tool} onConfirm={onConfirm} />;
  return (
    <div className="ai-markdown min-w-0 max-w-5xl [overflow-wrap:anywhere]">
      {!bare && <div className="mb-2 flex flex-wrap justify-end gap-1 border-b pb-2">
        <Button
          type="button"
          size="sm"
          variant="ghost"
          className="h-7"
          aria-label={t("ai.copy")}
          onClick={() => void copy()}
        >
          <Copy className="h-3.5 w-3.5" />
          {t("ai.copy")}
        </Button>
        <Button
          type="button"
          size="sm"
          variant="ghost"
          className="h-7"
          aria-label={t("ai.download")}
          onClick={download}
        >
          <Download className="h-3.5 w-3.5" />
          {t("ai.download")}
        </Button>
        {structured && (
          <Button
            type="button"
            size="sm"
            variant="ghost"
            className="h-7"
            onClick={() => setShowRaw((value) => !value)}
          >
            {showRaw ? t("ai.structuredView") : t("ai.rawView")}
          </Button>
        )}
      </div>}
      {showRaw || !structured ? (
        <div>
          {parseMarkdownBlocks(content).map((block, index) => {
            if (block.kind === "heading") {
              const Heading =
                `h${Math.min(block.level, 4)}` as keyof JSX.IntrinsicElements;
              return (
                <Heading
                  key={index}
                  className="mb-2 mt-3 text-base font-semibold first:mt-0"
                >
                  {inline(block.text)}
                </Heading>
              );
            }
            if (block.kind === "code")
              return (
                <CodeBlock
                  key={index}
                  language={block.language}
                  text={block.text}
                />
              );
            if (block.kind === "quote")
              return (
                <blockquote
                  key={index}
                  className="my-2 border-l-2 border-primary/40 pl-3 text-muted-foreground"
                >
                  {inline(block.text)}
                </blockquote>
              );
            if (block.kind === "list") {
              return <MarkdownList key={index} block={block} />;
            }
            if (block.kind === "thematicBreak")
              return <hr key={index} className="my-4 border-border" />;
            if (block.kind === "table")
              return (
                <div key={index} className="my-3 overflow-x-auto">
                  <table className="min-w-full border-collapse text-left text-xs">
                    <thead>
                      <tr>
                        {block.headers.map((cell, cellIndex) => (
                          <th
                            key={cellIndex}
                            className="border-b px-2 py-1.5 font-semibold"
                          >
                            {inline(cell)}
                          </th>
                        ))}
                      </tr>
                    </thead>
                    <tbody>
                      {block.rows.map((row, rowIndex) => (
                        <tr key={rowIndex}>
                          {block.headers.map((_, cellIndex) => (
                            <td
                              key={cellIndex}
                              className="border-b px-2 py-1.5"
                            >
                              {inline(row[cellIndex] || "")}
                            </td>
                          ))}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              );
            return (
              <p key={index} className="my-2 whitespace-pre-wrap leading-6">
                {inline(block.text)}
              </p>
            );
          })}
        </div>
      ) : (
        <StructuredResultCard result={structured} />
      )}
    </div>
  );
}
