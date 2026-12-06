// Drawing markdown: inline text, lists and code blocks.
import { useState } from "react";
import "@/i18n/pages/ai-terminal-insert";
import { ArrowUpRight, BookOpen, Check, Copy, Download, Eye, FileCode2, SquareTerminal } from "lucide-react";
import { useToast } from "@/components/ui/toast";
import { isShellBlock, useTerminalTarget } from "@/lib/terminal-target";
import { insertableCode, useEditorTarget } from "@/lib/ide-target";
import { PlainButton } from "@/components/ui/plain-button";
import { entityTarget, panelLinkPath } from "@/lib/panel-links";
import { EntityTag } from "@/components/ai-message/entity-tag";
import { openAppPath } from "@/lib/app-navigate";
import { manualTopic, openHelp } from "@/lib/help-open";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { copyText as copyToClipboard } from "@/lib/clipboard";
import { HtmlPreview } from "@/components/ai-project";
import { inlineTokens, safeHref } from "@/components/ai-message/parse";
import { type MarkdownListBlock } from "@/components/ai-message/shared";

export function inline(value: string) {
  return inlineTokens(value).map((token, index) => {
    const link = token.match(/^\[([^\]]+)\]\(([^)]+)\)$/);
    if (link && link[2].startsWith("entity:")) {
      // An object named in the answer (plan I3).
      const target = entityTarget(link[2]);
      return target ? <EntityTag key={index} target={target}>{link[1]}</EntityTag> : <span key={index}>{link[1]}</span>;
    }
    if (link && link[2].startsWith("manual:")) {
      // A source in the manual (plan A9): opens the help drawer at that section.
      const topic = manualTopic(link[2]);
      return topic ? (
        <PlainButton key={index} type="button" title={`${topic.doc}#${topic.anchor}`} onClick={() => openHelp(topic)} className="mx-0.5 inline-flex items-center gap-1 rounded-md bg-muted px-1.5 py-0.5 align-baseline text-[.92em] text-muted-foreground hover:bg-accent hover:text-primary">
          <BookOpen className="h-3 w-3" />{link[1]}
        </PlainButton>
      ) : <span key={index}>{link[1]}</span>;
    }
    if (link && link[2].startsWith("panel:")) {
      // A place in the panel (plan I2): a button that only opens it.
      const path = panelLinkPath(link[2]);
      return path ? (
        <PlainButton key={index} type="button" title={path} onClick={() => openAppPath(path)} className="mx-0.5 inline-flex items-center gap-1 rounded-md border border-primary/30 bg-primary/5 px-1.5 py-0.5 align-baseline text-[.92em] font-medium text-primary hover:bg-primary/10">
          {link[1]}<ArrowUpRight className="h-3 w-3" />
        </PlainButton>
      ) : (
        <span key={index}>{link[1]}</span>
      );
    }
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

export function MarkdownList({ block }: { block: MarkdownListBlock }) {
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

/** "Insert into terminal" (plan CA5): the command goes to the prompt of the
 * terminal the user last worked in, and is not run. */
function InsertIntoTerminal({ text }: { text: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const target = useTerminalTarget();
  if (!target) return null;
  return (
    <Button
      type="button"
      size="sm"
      variant="ghost"
      className="h-7 text-slate-300 hover:text-white"
      title={t("aiTerminalInsert.insertTitle", { label: target.label })}
      onClick={() => {
        const outcome = target.insert(text);
        toast(outcome === "inserted" ? t("aiTerminalInsert.inserted", { label: target.label }) : t(outcome === "multiline" ? "aiTerminalInsert.multiline" : "aiTerminalInsert.offline"));
      }}
    >
      <SquareTerminal className="h-3.5 w-3.5" />
      {t("aiTerminalInsert.insert")}
    </Button>
  );
}

/** "Insert into editor": the code goes to the cursor of the file open in the
 * code editor (IDE), unsaved. */
function InsertIntoEditor({ text }: { text: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const target = useEditorTarget();
  if (!target) return null;
  return (
    <Button
      type="button"
      size="sm"
      variant="ghost"
      className="h-7 text-slate-300 hover:text-white"
      title={t("aiTerminalInsert.editorInsertTitle", { label: target.label })}
      onClick={() => toast(target.insert(insertableCode(text)) ? t("aiTerminalInsert.editorInserted", { label: target.label }) : t("aiTerminalInsert.editorGone"))}
    >
      <FileCode2 className="h-3.5 w-3.5" />
      {t("aiTerminalInsert.editorInsert")}
    </Button>
  );
}

export function CodeBlock({ language, text }: { language: string; text: string }) {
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
          {isShellBlock(language, text) && <InsertIntoTerminal text={text} />}
          <InsertIntoEditor text={text} />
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
