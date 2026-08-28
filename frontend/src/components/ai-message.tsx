import { useState } from "react";
import { Check, Copy } from "lucide-react";
import { Button } from "@/components/ui/button";

export type ToolResult = {
  toolName?: string;
  status?: string;
  time?: string;
  host?: string;
  result?: unknown;
  detail?: unknown;
};

type MarkdownBlock =
  | { kind: "heading"; level: number; text: string }
  | { kind: "paragraph"; text: string }
  | { kind: "list"; ordered: boolean; items: string[] }
  | { kind: "quote"; text: string }
  | { kind: "code"; language: string; text: string }
  | { kind: "table"; headers: string[]; rows: string[][] };

export function parseMarkdownBlocks(markdown: string): MarkdownBlock[] {
  const lines = markdown.replace(/\r\n/g, "\n").split("\n");
  const blocks: MarkdownBlock[] = [];
  let paragraph: string[] = [];
  let index = 0;
  const flushParagraph = () => { if (paragraph.length) { blocks.push({ kind: "paragraph", text: paragraph.join(" ").trim() }); paragraph = []; } };
  while (index < lines.length) {
    const line = lines[index];
    const fence = line.match(/^\s*```\s*([\w+-]*)\s*$/);
    if (fence) {
      flushParagraph(); const code: string[] = []; index += 1;
      while (index < lines.length && !/^\s*```\s*$/.test(lines[index])) { code.push(lines[index]); index += 1; }
      blocks.push({ kind: "code", language: fence[1] || "text", text: code.join("\n") }); index += 1; continue;
    }
    const heading = line.match(/^\s*(#{1,6})\s+(.+?)\s*#*\s*$/);
    if (heading) { flushParagraph(); blocks.push({ kind: "heading", level: heading[1].length, text: heading[2] }); index += 1; continue; }
    if (/^\s*>/.test(line)) { flushParagraph(); const quote: string[] = []; while (index < lines.length && /^\s*>/.test(lines[index])) { quote.push(lines[index].replace(/^\s*>\s?/, "")); index += 1; } blocks.push({ kind: "quote", text: quote.join(" ") }); continue; }
    const list = line.match(/^\s*([-*+] |\d+[.)] )(.+)$/);
    if (list) { flushParagraph(); const ordered = /^\d/.test(list[1]); const items: string[] = []; while (index < lines.length) { const item = lines[index].match(ordered ? /^\s*\d+[.)] (.+)$/ : /^\s*[-*+] (.+)$/); if (!item) break; items.push(item[1]); index += 1; } blocks.push({ kind: "list", ordered, items }); continue; }
    if (line.includes("|") && index + 1 < lines.length && /^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$/.test(lines[index + 1])) {
      flushParagraph(); const split = (value: string) => value.trim().replace(/^\|/, "").replace(/\|$/, "").split("|").map((item) => item.trim()); const headers = split(line); index += 2; const tableRows: string[][] = []; while (index < lines.length && lines[index].includes("|")) { tableRows.push(split(lines[index])); index += 1; } blocks.push({ kind: "table", headers, rows: tableRows }); continue;
    }
    if (!line.trim()) flushParagraph(); else paragraph.push(line.trim()); index += 1;
  }
  flushParagraph(); return blocks;
}

function inline(value: string) {
  const tokens = value.split(/(`[^`\n]+`|\*\*[^*\n]+\*\*|__[^_\n]+__|\*[^*\n]+\*|_[^_\n]+_)/g).filter(Boolean);
  return tokens.map((token, index) => token.startsWith("`") && token.endsWith("`") ? <code key={index} className="rounded bg-muted px-1.5 py-0.5 font-mono text-[.9em]">{token.slice(1, -1)}</code> : token.startsWith("**") || token.startsWith("__") ? <strong key={index}>{token.slice(2, -2)}</strong> : token.startsWith("*") || token.startsWith("_") ? <em key={index}>{token.slice(1, -1)}</em> : <span key={index}>{token}</span>);
}

function CodeBlock({ language, text }: { language: string; text: string }) {
  const [copied, setCopied] = useState(false);
  async function copy() { try { await navigator.clipboard.writeText(text); setCopied(true); window.setTimeout(() => setCopied(false), 1200); } catch { setCopied(false); } }
  return <div className="my-3 overflow-hidden rounded-lg border bg-slate-950 text-slate-100"><div className="flex items-center justify-between border-b border-slate-800 px-3 py-1.5 text-xs text-slate-400"><span>{language}</span><Button type="button" size="sm" variant="ghost" className="h-7 text-slate-300 hover:text-white" onClick={() => void copy()}>{copied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}{copied ? "已复制" : "复制"}</Button></div><pre className="max-h-96 overflow-auto p-4 text-xs leading-6"><code>{text}</code></pre></div>;
}

export function ToolResultCard({ value }: { value: ToolResult }) {
  const detail = value.detail ?? value.result;
  return <div className="my-2 rounded-lg border bg-muted/30 p-3 text-sm"><div className="flex flex-wrap items-center gap-2"><strong>工具结果</strong><span className="font-mono text-xs">{value.toolName || "未命名工具"}</span><span className="rounded-full bg-background px-2 py-0.5 text-xs">{value.status || "完成"}</span></div><div className="mt-1 text-xs text-muted-foreground">主机：{value.host || "—"} · 时间：{value.time || "—"}</div>{detail !== undefined && <pre className="mt-3 max-h-48 overflow-auto whitespace-pre-wrap rounded bg-background p-3 text-xs">{typeof detail === "string" ? detail : JSON.stringify(detail, null, 2)}</pre>}</div>;
}

export function AIMessageContent({ content, tool }: { content: string; tool?: ToolResult }) {
  if (tool) return <ToolResultCard value={tool} />;
  return <div className="ai-markdown">{parseMarkdownBlocks(content).map((block, index) => {
    if (block.kind === "heading") { const Heading = (`h${Math.min(block.level, 4)}`) as keyof JSX.IntrinsicElements; return <Heading key={index} className="mb-2 mt-3 text-base font-semibold first:mt-0">{inline(block.text)}</Heading>; }
    if (block.kind === "code") return <CodeBlock key={index} language={block.language} text={block.text} />;
    if (block.kind === "quote") return <blockquote key={index} className="my-2 border-l-2 border-primary/40 pl-3 text-muted-foreground">{inline(block.text)}</blockquote>;
    if (block.kind === "list") { const List = block.ordered ? "ol" : "ul"; return <List key={index} className={block.ordered ? "my-2 list-decimal space-y-1 pl-5" : "my-2 list-disc space-y-1 pl-5"}>{block.items.map((item, itemIndex) => <li key={itemIndex}>{inline(item)}</li>)}</List>; }
    if (block.kind === "table") return <div key={index} className="my-3 overflow-x-auto"><table className="min-w-full border-collapse text-left text-xs"><thead><tr>{block.headers.map((cell, cellIndex) => <th key={cellIndex} className="border-b px-2 py-1.5 font-semibold">{inline(cell)}</th>)}</tr></thead><tbody>{block.rows.map((row, rowIndex) => <tr key={rowIndex}>{block.headers.map((_, cellIndex) => <td key={cellIndex} className="border-b px-2 py-1.5">{inline(row[cellIndex] || "")}</td>)}</tr>)}</tbody></table></div>;
    return <p key={index} className="my-2 whitespace-pre-wrap leading-6">{inline(block.text)}</p>;
  })}</div>;
}
