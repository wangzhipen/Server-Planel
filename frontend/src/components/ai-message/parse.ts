// Reading assistant output: markdown blocks, fenced results and links.
import { type AIEvidence, type AIRecommendation, type MarkdownBlock, type MarkdownListBlock, type MarkdownListItem, type StructuredAIResult, type ToolResult } from "@/components/ai-message/shared";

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
