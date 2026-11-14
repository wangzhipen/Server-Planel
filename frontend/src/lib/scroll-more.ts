// Whether a scrolling list has more below what is shown, so its bottom edge
// can fade instead of cutting an item in half without a hint.
import { useEffect, useState, type RefObject } from "react";

export function hasMoreBelow(box: { scrollTop: number; clientHeight: number; scrollHeight: number } | null) {
  return Boolean(box && box.scrollTop + box.clientHeight < box.scrollHeight - 2);
}

export function useMoreBelow(list: RefObject<HTMLElement | null>, key: unknown) {
  const [more, setMore] = useState(false);
  useEffect(() => {
    const node = list.current;
    if (!node) return;
    const update = () => setMore(hasMoreBelow(node));
    update();
    node.addEventListener("scroll", update, { passive: true });
    const observer = typeof ResizeObserver !== "undefined" ? new ResizeObserver(update) : null;
    observer?.observe(node);
    return () => {
      node.removeEventListener("scroll", update);
      observer?.disconnect();
    };
  }, [list, key]);
  return more;
}
