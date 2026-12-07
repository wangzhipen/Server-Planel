// The menu over a terminal selection: copy it, ask the AI about it, or open a
// path in it in the file manager.
import "@/i18n/pages/ai-hand-off";
import { Copy, FolderOpen, Sparkles, SquareArrowRight } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { askAI, handToAgent } from "@/lib/ask-ai";
import { askPrompts } from "@/lib/ask-prompts";
import { copyText } from "@/lib/clipboard";
import { isLocalShell } from "@/lib/local-shell";
import "@/i18n/pages/selection-menu";

const itemClass = "h-auto w-full justify-start gap-2 rounded-md px-2 py-1.5 font-normal";

export function SelectionMenu({ menu, path, hostId, onDismiss, onClose, onClearSelection, onOpenPath }: {
  menu: { x: number; y: number; text: string };
  /** The first path in the selection, when the file manager can open it. */
  path?: string;
  hostId: string;
  /** Closes the menu where the pointer went elsewhere. */
  onDismiss: () => void;
  /** Closes the menu and gives the terminal its focus back. */
  onClose: () => void;
  onClearSelection: () => void;
  onOpenPath?: (path: string) => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  return (
    <div className="fixed inset-0 z-[70]" onMouseDown={onDismiss} onContextMenu={(event) => { event.preventDefault(); onDismiss(); }} onKeyDown={(event) => { if (event.key === "Escape") onClose(); }}>
      <div
        role="menu"
        aria-label={t("selectionMenu.selection")}
        className="fixed min-w-44 rounded-lg border bg-popover p-1 text-sm text-popover-foreground shadow-lg"
        style={{ left: Math.min(menu.x, window.innerWidth - 200), top: Math.min(menu.y, window.innerHeight - 200) }}
        onMouseDown={(event) => event.stopPropagation()}
      >
        <Button variant="ghost" role="menuitem" autoFocus className={itemClass} onClick={() => { const text = menu.text; onClose(); onClearSelection(); void copyText(text).then(() => toast(t("selectionMenu.selectionCopied")), () => toast(t("selectionMenu.copyFailedUseCtrl"))); }}><Copy className="h-4 w-4" />{t("selectionMenu.copy")}</Button>
        <Button variant="ghost" role="menuitem" className={itemClass} onClick={() => { const text = menu.text; onClose(); askAI({ prompt: askPrompts.terminal(text), hostId: isLocalShell(hostId) ? undefined : hostId || undefined }); }}><Sparkles className="h-4 w-4" />{t("selectionMenu.askAi")}</Button>
        <Button variant="ghost" role="menuitem" className={itemClass} title={t("aiHandOff.title")} onClick={() => { const text = menu.text; onClose(); handToAgent(t("aiHandOff.terminal"), text); }}><SquareArrowRight className="h-4 w-4" />{t("aiHandOff.action")}</Button>
        {path && <Button variant="ghost" role="menuitem" className={itemClass} onClick={() => { onClose(); onOpenPath?.(path); }}><FolderOpen className="h-4 w-4" /><span className="min-w-0 truncate">{t("selectionMenu.openInFileManager")} <code className="text-xs text-muted-foreground">{path}</code></span></Button>}
      </div>
    </div>
  );
}
