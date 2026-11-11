import type { HTMLAttributes } from "react";
import { cn } from "@/lib/utils";

export { SkeletonRows } from "./states";

/** A placeholder block with the size of the content that is loading. Size
 * it with classes (h-4 w-32, h-24 w-full…). Hidden from screen readers: the
 * surrounding loading state announces itself. */
export function Skeleton({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div aria-hidden data-skeleton className={cn("animate-pulse rounded-md bg-muted", className)} {...props} />;
}

/** Placeholder for a card of label/value pairs. */
export function SkeletonCard({ lines = 3, className }: { lines?: number; className?: string }) {
  return (
    <div aria-hidden className={cn("space-y-3 rounded-lg border p-card", className)}>
      <Skeleton className="h-4 w-1/3" />
      {Array.from({ length: lines }, (_, index) => <Skeleton key={index} className="h-3" style={{ width: `${[72, 58, 64, 49][index % 4]}%` }} />)}
    </div>
  );
}
