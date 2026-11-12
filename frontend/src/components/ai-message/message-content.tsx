// An assistant message's content.
import { useState } from "react";
import { Copy, Download } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { copyText as copyToClipboard } from "@/lib/clipboard";
import { type ToolResult } from "@/components/ai-message/shared";
import { parseMarkdownBlocks, parseStructuredResult } from "@/components/ai-message/parse";
import { StructuredResultCard, ToolResultCard } from "@/components/ai-message/result-card";
import { CodeBlock, inline, MarkdownList } from "@/components/ai-message/markdown";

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
