import { useEffect, useRef, useState } from "react";
import { Sparkles } from "lucide-react";
import { useI18n } from "@/i18n";
import { askAI, clip } from "@/lib/ask-ai";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/selection-ask-ai";

const MIN = 2;
const MAX = 8000;

/** Where a selection should not offer the button: fields, the terminal and the assistant itself. */
export function ignoredSelectionTarget(element: Element | null) {
  return Boolean(element?.closest("input, textarea, [contenteditable='true'], .xterm, .cm-editor, .monaco-editor, [data-ai-assistant], [data-no-ask-ai]"));
}

export function selectionPrompt(text: string, page: string, tx: ReturnType<typeof useI18n>["tx"]) {
  return tx("这是我在面板「{page}」页面上选中的内容，请解释它的含义；如果是报错、告警或异常数据，说明可能的原因和下一步怎么做：", "This is what I selected on the panel page \"{page}\". Explain what it means; if it is an error, an alert or unusual data, give the likely cause and what to do next:", { page }) + "\n```\n" + clip(text, MAX) + "\n```";
}

/** Select any text on a page and ask the AI about it from a small button next to it. */
export function SelectionAskAI({ hostId, page }: { hostId?: string; page: string }) {
  const { t, tx } = useI18n();
  const [spot, setSpot] = useState<{ x: number; y: number; text: string } | null>(null);
  const button = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    function update(event: MouseEvent | KeyboardEvent) {
      if (button.current && event.target instanceof Node && button.current.contains(event.target)) return;
      // Let the browser finish the selection first.
      window.setTimeout(() => {
        const selection = window.getSelection();
        const text = selection?.toString().trim() || "";
        if (!selection || selection.rangeCount === 0 || text.length < MIN || text.length > MAX * 4) return setSpot(null);
        const range = selection.getRangeAt(0);
        const anchor = range.commonAncestorContainer instanceof Element ? range.commonAncestorContainer : range.commonAncestorContainer.parentElement;
        if (ignoredSelectionTarget(anchor)) return setSpot(null);
        const rect = range.getBoundingClientRect();
        if (!rect.width && !rect.height) return setSpot(null);
        const x = Math.min(window.innerWidth - 96, Math.max(8, rect.right - 40));
        const y = rect.bottom + 36 > window.innerHeight ? Math.max(8, rect.top - 34) : rect.bottom + 6;
        setSpot({ x, y, text });
      }, 0);
    }
    function hide() { setSpot(null); }
    function key(event: KeyboardEvent) {
      if (event.key === "Escape") hide();
      else if (event.shiftKey) update(event);
    }
    document.addEventListener("mouseup", update);
    document.addEventListener("keyup", key);
    window.addEventListener("scroll", hide, true);
    window.addEventListener("resize", hide);
    return () => {
      document.removeEventListener("mouseup", update);
      document.removeEventListener("keyup", key);
      window.removeEventListener("scroll", hide, true);
      window.removeEventListener("resize", hide);
    };
  }, []);

  if (!spot) return null;
  return (
    <PlainButton
      ref={button}
      type="button"
      data-no-ask-ai
      style={{ left: spot.x, top: spot.y }}
      className="fixed z-[60] inline-flex h-7 items-center gap-1 rounded-full border bg-card px-2.5 text-xs font-medium text-primary shadow-elev2 hover:bg-primary/10"
      onMouseDown={(event) => event.preventDefault()}
      onClick={() => {
        askAI({ prompt: selectionPrompt(spot.text, page, tx), hostId });
        window.getSelection()?.removeAllRanges();
        setSpot(null);
      }}
    >
      <Sparkles className="h-3.5 w-3.5" />{t("selectionAskAi.askAi")}
    </PlainButton>
  );
}
