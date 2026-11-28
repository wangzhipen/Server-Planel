import type {
  CSSProperties,
  HTMLAttributes,
  Ref,
  UIEventHandler,
  TableHTMLAttributes,
  TdHTMLAttributes,
  ThHTMLAttributes,
} from "react";
import { cn } from "@/lib/utils";

/** The scrolling box around a table, for long lists drawn as a window. */
export type TableWrapper = { className?: string; style?: CSSProperties; ref?: Ref<HTMLDivElement>; onScroll?: UIEventHandler<HTMLDivElement> };

export function Table({ className, wrapper, dense, ...props }: TableHTMLAttributes<HTMLTableElement> & { wrapper?: TableWrapper; /** Small text and low rows, for a table inside a card or dialog. */ dense?: boolean }) {
  return <div ref={wrapper?.ref} style={wrapper?.style} onScroll={wrapper?.onScroll} className={cn("w-full overflow-auto rounded-lg border border-border/70", wrapper?.className)}><table className={cn("w-full caption-bottom border-collapse text-sm", dense && "text-xs [&_td]:py-1.5 [&_th]:h-8", className)} {...props} /></div>;
}
export function TableHeader({ className, ...props }: HTMLAttributes<HTMLTableSectionElement>) {
  return <thead className={cn("bg-muted/60 [&_tr]:border-b [&_tr]:hover:bg-transparent", className)} {...props} />;
}
export function TableBody({ className, ...props }: HTMLAttributes<HTMLTableSectionElement>) {
  return <tbody className={cn("[&_tr:last-child]:border-0", className)} {...props} />;
}
export function TableRow({ className, ...props }: HTMLAttributes<HTMLTableRowElement>) {
  return <tr className={cn("border-b border-border/70 transition-colors hover:bg-accent/40", className)} {...props} />;
}
export function TableHead({ className, ...props }: ThHTMLAttributes<HTMLTableCellElement>) {
  return <th className={cn("h-10 whitespace-nowrap px-3 text-left align-middle text-xs font-semibold tracking-wide text-muted-foreground", className)} {...props} />;
}
export function TableCell({ className, ...props }: TdHTMLAttributes<HTMLTableCellElement>) {
  return <td className={cn("px-3 py-2.5 align-middle", className)} {...props} />;
}
