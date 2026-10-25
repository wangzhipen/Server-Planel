import { useEffect, useState } from "react";
import { ChevronLeft, ChevronRight } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";

/** Previous / next paging for a list the server pages (offset + limit). */
export function Pager({ offset, limit, total, onChange }: { offset: number; limit: number; total: number; onChange: (offset: number) => void }) {
  const { tx } = useI18n();
  if (total <= limit && offset === 0) return null;
  const page = Math.floor(offset / limit) + 1;
  const pages = Math.max(1, Math.ceil(total / limit));
  return (
    <div className="flex items-center justify-end gap-2 pt-3 text-sm text-muted-foreground">
      <span className="num">{tx("第 {page} / {pages} 页，共 {total} 条", "Page {page} of {pages}, {total} items", { page, pages, total })}</span>
      <Button size="sm" variant="outline" aria-label={tx("上一页", "Previous page")} disabled={offset <= 0} onClick={() => onChange(Math.max(0, offset - limit))}><ChevronLeft className="h-4 w-4" /></Button>
      <Button size="sm" variant="outline" aria-label={tx("下一页", "Next page")} disabled={offset + limit >= total} onClick={() => onChange(offset + limit)}><ChevronRight className="h-4 w-4" /></Button>
    </div>
  );
}

/**
 * Pages a list already in memory. The page goes back to the first when
 * resetKey (a filter or search) changes, and stays in range when the list
 * shrinks.
 */
export function useClientPage<T>(items: T[], limit = 50, resetKey?: unknown) {
  const [offset, setOffset] = useState(0);
  useEffect(() => setOffset(0), [resetKey]);
  const start = offset >= items.length ? Math.max(0, Math.floor((items.length - 1) / limit) * limit) : offset;
  return { page: items.slice(start, start + limit), pager: { offset: start, limit, total: items.length, onChange: setOffset } };
}
