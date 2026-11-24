import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";

export type VirtualRange = {
  start: number;
  end: number;
  paddingTop: number;
  paddingBottom: number;
};

/** Computes the visible slice and top/bottom spacer heights for a fixed-row virtual list. */
export function computeVirtualRange(
  total: number,
  itemHeight: number,
  scrollTop: number,
  viewportHeight: number,
  overscan = 12,
): VirtualRange {
  if (total <= 0 || itemHeight <= 0) {
    return { start: 0, end: 0, paddingTop: 0, paddingBottom: 0 };
  }
  const safeHeight = Math.max(viewportHeight, itemHeight);
  const safeScroll = Math.max(0, scrollTop);
  const rawStart = Math.floor(safeScroll / itemHeight) - overscan;
  const start = Math.max(0, Math.min(total - 1, rawStart));
  const visibleCount = Math.ceil(safeHeight / itemHeight) + overscan * 2;
  const end = Math.min(total, start + Math.max(1, visibleCount));
  return {
    start,
    end,
    paddingTop: start * itemHeight,
    paddingBottom: Math.max(0, (total - end) * itemHeight),
  };
}

/**
 * Lightweight virtualized scroll container for high-volume lists (logs, events,
 * timelines). Below `threshold`, items render directly without spacer overhead;
 * above `threshold`, only the visible window plus overscan is mounted.
 */
export function VirtualList<T>({
  items,
  itemHeight,
  overscan = 12,
  threshold = 120,
  followBottom = false,
  className,
  renderItem,
  footer,
}: {
  items: readonly T[];
  itemHeight: number;
  overscan?: number;
  threshold?: number;
  followBottom?: boolean;
  className?: string;
  renderItem: (item: T, index: number) => ReactNode;
  footer?: ReactNode;
}) {
  const containerRef = useRef<HTMLDivElement>(null);
  const pinnedRef = useRef(followBottom);
  const [scrollTop, setScrollTop] = useState(0);
  const [viewportHeight, setViewportHeight] = useState(480);

  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    const measure = () => setViewportHeight(el.clientHeight || 480);
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    const el = containerRef.current;
    if (followBottom && el && pinnedRef.current) {
      el.scrollTop = el.scrollHeight;
      setScrollTop(el.scrollTop);
    }
  }, [items.length, followBottom]);

  const handleScroll = useCallback(() => {
    const el = containerRef.current;
    if (!el) return;
    pinnedRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
    setScrollTop(el.scrollTop);
  }, []);

  const virtualized = items.length > threshold;
  const range = virtualized
    ? computeVirtualRange(items.length, itemHeight, scrollTop, viewportHeight, overscan)
    : { start: 0, end: items.length, paddingTop: 0, paddingBottom: 0 };

  return (
    <div ref={containerRef} onScroll={handleScroll} className={className}>
      {range.paddingTop > 0 && <div style={{ height: range.paddingTop }} aria-hidden="true" />}
      {items.slice(range.start, range.end).map((item, offset) => renderItem(item, range.start + offset))}
      {range.paddingBottom > 0 && <div style={{ height: range.paddingBottom }} aria-hidden="true" />}
      {footer}
    </div>
  );
}
