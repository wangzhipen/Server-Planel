// The one question before unsaved edits would go: save, don't save, or
// cancel, as desktop editors ask it. Used for closing a tab, switching the
// project, closing the code editor's page and removing a file.
import { useCallback, useRef, useState, type ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ide";

export type UnsavedChoice = "save" | "discard" | "cancel";

export function useUnsavedChoice(): [(paths: string[], note?: string) => Promise<UnsavedChoice>, ReactNode] {
  const { t } = useI18n();
  const [state, setState] = useState<{ paths: string[]; note?: string } | null>(null);
  const resolver = useRef<((choice: UnsavedChoice) => void) | null>(null);
  const settle = useCallback((choice: UnsavedChoice) => {
    resolver.current?.(choice);
    resolver.current = null;
    setState(null);
  }, []);
  const ask = useCallback((paths: string[], note?: string) => new Promise<UnsavedChoice>((resolve) => {
    resolver.current?.("cancel");
    resolver.current = resolve;
    setState({ paths, note });
  }), []);
  const paths = state?.paths || [];
  const dialog = (
    <Dialog open={Boolean(state)} onOpenChange={(open) => { if (!open) settle("cancel"); }}>
      <DialogContent className="max-w-md" data-testid="ide-unsaved">
        <DialogHeader>
          <DialogTitle>{paths.length === 1 ? t("ide.unsavedOne", { name: paths[0].split("/").pop() || paths[0] }) : t("ide.unsavedMany", { n: paths.length })}</DialogTitle>
          <DialogDescription>{t("ide.unsavedHint")}{state?.note ? ` ${state.note}` : ""}</DialogDescription>
        </DialogHeader>
        {paths.length > 1 && (
          <ul className="max-h-40 overflow-y-auto rounded-md border bg-muted/40 px-3 py-2 font-mono text-xs">
            {paths.map((path) => <li key={path} className="truncate" title={path}>{path}</li>)}
          </ul>
        )}
        <div className="flex flex-wrap justify-end gap-2">
          <Button type="button" variant="ghost" onClick={() => settle("cancel")}>{t("ide.cancel")}</Button>
          <Button type="button" variant="outline" onClick={() => settle("discard")} data-testid="ide-unsaved-discard">{t("ide.dontSave")}</Button>
          <Button type="button" autoFocus onClick={() => settle("save")} data-testid="ide-unsaved-save">{paths.length > 1 ? t("ide.saveAll") : t("ide.save")}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
  return [ask, dialog];
}
