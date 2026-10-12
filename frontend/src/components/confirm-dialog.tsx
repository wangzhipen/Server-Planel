import { useCallback, useRef, useState, type ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";

type ConfirmOptions = { title?: string; confirmLabel?: string; destructive?: boolean };

/** Promise-based replacement for window.confirm that uses the styled dialog. */
export function useConfirm(): [(message: string, options?: ConfirmOptions) => Promise<boolean>, ReactNode] {
  const [state, setState] = useState<{ message: string; options: ConfirmOptions } | null>(null);
  const resolver = useRef<((value: boolean) => void) | null>(null);
  const settle = useCallback((value: boolean) => {
    resolver.current?.(value);
    resolver.current = null;
    setState(null);
  }, []);
  const confirm = useCallback((message: string, options: ConfirmOptions = {}) => new Promise<boolean>((resolve) => {
    resolver.current?.(false);
    resolver.current = resolve;
    setState({ message, options });
  }), []);
  const dialog = (
    <Dialog open={Boolean(state)} onOpenChange={(open) => { if (!open) settle(false); }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{state?.options.title || "确认操作"}</DialogTitle>
          <DialogDescription>{state?.message}</DialogDescription>
        </DialogHeader>
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={() => settle(false)}>取消</Button>
          <Button variant={state?.options.destructive ? "destructive" : "default"} onClick={() => settle(true)}>{state?.options.confirmLabel || "确认"}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
  return [confirm, dialog];
}
