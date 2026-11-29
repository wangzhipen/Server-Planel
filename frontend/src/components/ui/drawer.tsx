import * as DialogPrimitive from "@radix-ui/react-dialog";
import { forwardRef, type ComponentPropsWithoutRef, type ElementRef } from "react";
import { useWorkbenchVisible } from "@/layouts/workbench-context";
import { cn } from "@/lib/utils";

/** A page left in the background keeps its drawer, but out of sight: it
 * must not cover the page that was opened instead. */
export function Drawer({ open, ...props }: ComponentPropsWithoutRef<typeof DialogPrimitive.Root>) {
  const visible = useWorkbenchVisible();
  return <DialogPrimitive.Root {...props} open={open === undefined ? undefined : open && visible} />;
}
export const DrawerTrigger = DialogPrimitive.Trigger;
export const DrawerClose = DialogPrimitive.Close;

type DrawerContentProps = ComponentPropsWithoutRef<typeof DialogPrimitive.Content> & { side?: "left" | "right" };

export const DrawerContent = forwardRef<ElementRef<typeof DialogPrimitive.Content>, DrawerContentProps>(({ className, children, side = "right", ...props }, ref) => (
  <DialogPrimitive.Portal>
    <DialogPrimitive.Overlay className="fixed inset-x-0 bottom-0 top-[var(--panel-viewport-top,0px)] z-50 bg-slate-950/45 backdrop-blur-sm" />
    <DialogPrimitive.Content ref={ref} className={cn("fixed top-[var(--panel-viewport-top,0px)] z-50 h-[var(--panel-viewport-height,100dvh)] overflow-y-auto overscroll-contain w-[min(28rem,calc(100%-1rem))] bg-card p-6 shadow-2xl max-md:bottom-0 max-md:left-0 max-md:right-0 max-md:top-auto max-md:h-[min(92dvh,var(--panel-viewport-height,100dvh))] max-md:w-full max-md:max-w-none max-md:rounded-t-3xl max-md:border-0 max-md:border-t max-md:pb-[calc(env(safe-area-inset-bottom)+1rem)] max-md:mobile-sheet", side === "left" ? "left-0 border-r" : "right-0 border-l", className)} {...props}>{children}</DialogPrimitive.Content>
  </DialogPrimitive.Portal>
));
DrawerContent.displayName = DialogPrimitive.Content.displayName;
