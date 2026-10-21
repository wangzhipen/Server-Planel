import { useCallback, useRef, useState, type ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { localize } from "@/i18n";

type ConfirmOptions = {
  title?: string; confirmLabel?: string; destructive?: boolean;
  /** The user must type this text (usually the object's name) to confirm. */
  requireText?: string;
};

/** Promise-based replacement for window.confirm that uses the styled dialog. */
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
  const dialog = (
    <Dialog open={Boolean(state)} onOpenChange={(open) => { if (!open) settle(false); }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{state?.options.title || localize("确认操作", "Confirm")}</DialogTitle>
          <DialogDescription className="whitespace-pre-line">{state?.message}</DialogDescription>
        </DialogHeader>
        {state?.options.requireText && (
          <label className="block space-y-1 text-sm">
            <span>{localize("输入 {text} 确认", "Type {text} to confirm", { text: state.options.requireText })}</span>
            <input className="h-9 w-full rounded-md border bg-background px-3 text-sm" value={typed} onChange={(event) => setTyped(event.target.value)} autoFocus />
          </label>
        )}
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={() => settle(false)}>{localize("取消", "Cancel")}</Button>
          <Button variant={state?.options.destructive ? "destructive" : "default"} disabled={Boolean(state?.options.requireText) && typed !== state?.options.requireText} onClick={() => settle(true)}>{state?.options.confirmLabel || localize("确认", "Confirm")}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
  return [confirm, dialog];
}
