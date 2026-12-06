// A one-line question with a text answer (a new file's name, a new path),
// in the panel's dialog: returns a promise of the answer, or null.
import { useCallback, useRef, useState, type ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ide";

export function usePromptText(): [(title: string, initial?: string) => Promise<string | null>, ReactNode] {
  const { t } = useI18n();
  const [state, setState] = useState<{ title: string } | null>(null);
  const [value, setValue] = useState("");
  const resolver = useRef<((value: string | null) => void) | null>(null);
  const settle = useCallback((answer: string | null) => {
    resolver.current?.(answer);
    resolver.current = null;
    setState(null);
  }, []);
  const ask = useCallback((title: string, initial = "") => new Promise<string | null>((resolve) => {
    resolver.current?.(null);
    resolver.current = resolve;
    setValue(initial);
    setState({ title });
  }), []);
  const dialog = (
    <Dialog open={Boolean(state)} onOpenChange={(open) => { if (!open) settle(null); }}>
      <DialogContent className="max-w-md" aria-describedby={undefined}>
        <form className="grid gap-4" onSubmit={(event) => { event.preventDefault(); if (value.trim()) settle(value.trim()); }}>
          <DialogHeader><DialogTitle className="text-base">{state?.title}</DialogTitle></DialogHeader>
          <Input autoFocus spellCheck={false} className="font-mono" value={value} onChange={(event) => setValue(event.target.value)} aria-label={state?.title} />
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" size="sm" onClick={() => settle(null)}>{t("ide.cancel")}</Button>
            <Button type="submit" size="sm" disabled={!value.trim()}>{t("ide.ok")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
  return [ask, dialog];
}
