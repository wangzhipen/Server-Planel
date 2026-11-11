import { useCallback, useRef, useState, type ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { localize } from "@/i18n";

export type ConfirmOptions = {
  title?: string;
  confirmLabel?: string;
  /** A red confirm button: the action removes or stops something. */
  destructive?: boolean;
  /** High risk: the user must type this text (the object's name) to
   * confirm. Implies destructive. */
  requireText?: string;
  /** What will happen, one line each, listed under the message. */
  consequences?: string[];
};

/** Whether the confirm button may be pressed: always, unless a name must be
 * typed, in which case it must match (surrounding spaces ignored). */
export function confirmAllowed(options: ConfirmOptions, typed: string): boolean {
  return !options.requireText || typed.trim() === options.requireText.trim();
}

/**
 * The one confirmation for the panel, instead of window.confirm: returns a
 * promise of the answer and the dialog to render. Enter confirms once it is
 * allowed; Escape and clicking outside cancel.
 *
 *   const [confirm, dialog] = useConfirm();
 *   if (!(await confirm(tx("删除站点 {name}？", …), { requireText: name, consequences: [...] }))) return;
 */
export function useConfirm(): [(message: string, options?: ConfirmOptions) => Promise<boolean>, ReactNode] {
  const [state, setState] = useState<{ message: string; options: ConfirmOptions } | null>(null);
  const [typed, setTyped] = useState("");
  const resolver = useRef<((value: boolean) => void) | null>(null);
  const settle = useCallback((value: boolean) => {
    resolver.current?.(value);
    resolver.current = null;
    setState(null);
  }, []);
  const confirm = useCallback((message: string, options: ConfirmOptions = {}) => new Promise<boolean>((resolve) => {
    resolver.current?.(false);
    resolver.current = resolve;
    setTyped("");
    setState({ message, options });
  }), []);
  const options = state?.options ?? {};
  const allowed = confirmAllowed(options, typed);
  const destructive = Boolean(options.destructive || options.requireText);
  const dialog = (
    <Dialog open={Boolean(state)} onOpenChange={(open) => { if (!open) settle(false); }}>
      <DialogContent>
        <form onSubmit={(event) => { event.preventDefault(); if (allowed) settle(true); }} className="grid gap-4">
          <DialogHeader>
            <DialogTitle>{options.title || localize("确认操作", "Confirm")}</DialogTitle>
            <DialogDescription className="whitespace-pre-line">{state?.message}</DialogDescription>
          </DialogHeader>
          {options.consequences && options.consequences.length > 0 && (
            <ul className="list-disc space-y-1 rounded-lg border border-destructive/20 bg-destructive/5 py-2.5 pl-8 pr-3 text-sm">
              {options.consequences.map((line, index) => <li key={index}>{line}</li>)}
            </ul>
          )}
          {options.requireText && (
            <label className="block space-y-1.5 text-sm">
              <span>{localize("这个操作不能撤销。输入 {text} 确认：", "This cannot be undone. Type {text} to confirm:", { text: options.requireText })}</span>
              <Input value={typed} onChange={(event) => setTyped(event.target.value)} autoFocus autoComplete="off" spellCheck={false} className="font-mono" aria-invalid={typed !== "" && !allowed ? true : undefined} />
            </label>
          )}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" onClick={() => settle(false)}>{localize("取消", "Cancel")}</Button>
            <Button type="submit" variant={destructive ? "destructive" : "default"} disabled={!allowed} autoFocus={!options.requireText}>{options.confirmLabel || localize("确认", "Confirm")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
  return [confirm, dialog];
}
