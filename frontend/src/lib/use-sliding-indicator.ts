// A highlight that slides to the selected item of a list (the sidebar, tab
// lists) instead of jumping there: the list draws one shared highlight and
// moves it, so a click reads as motion from where you were to where you went.
import { useLayoutEffect, useRef, useState, type CSSProperties, type RefObject } from "react";

export type IndicatorBox = { left: number; top: number; width: number; height: number };

/** Where the highlight goes: the selected element's box relative to the list,
 * or null when nothing in the list is selected (the highlight then hides). */
export function indicatorBox(list: HTMLElement | null, selector: string): IndicatorBox | null {
  const target = list?.querySelector<HTMLElement>(selector);
  if (!list || !target || target.offsetParent === null) return null;
  return { left: target.offsetLeft, top: target.offsetTop, width: target.offsetWidth, height: target.offsetHeight };
}

/** The highlight's style. It does not animate the first time it is placed, so
 * opening a page does not show it flying in from the corner. */
export function indicatorStyle(box: IndicatorBox | null, animate: boolean): CSSProperties {
  if (!box) return { opacity: 0, transition: "opacity 120ms ease-out" };
  return {
    width: box.width,
    height: box.height,
    transform: `translate3d(${box.left}px, ${box.top}px, 0)`,
    opacity: 1,
    transition: animate ? undefined : "none",
  };
}

/**
 * Tracks `selector` inside the list and returns the style for its highlight.
 * `key` changes when the selection changes; the list's size is watched too,
 * so a sidebar resized or a tab label that grows keeps the highlight on it.
 */
export function useSlidingIndicator(list: RefObject<HTMLElement | null>, selector: string, key: unknown) {
  const [box, setBox] = useState<IndicatorBox | null>(null);
  const placed = useRef(false);
  const [animate, setAnimate] = useState(false);
  useLayoutEffect(() => {
    const node = list.current;
    const measure = () => {
      const next = indicatorBox(list.current, selector);
      setBox((current) => current && next && current.left === next.left && current.top === next.top && current.width === next.width && current.height === next.height ? current : next);
    };
    measure();
    let frame = 0;
    if (!placed.current) {
      placed.current = true;
      // From the next frame on, moves slide.
      frame = window.requestAnimationFrame(() => setAnimate(true));
    }
    const observer = node && typeof ResizeObserver !== "undefined" ? new ResizeObserver(measure) : null;
    if (node && observer) {
      observer.observe(node);
      for (const child of Array.from(node.children)) observer.observe(child);
    }
    // A selection made inside the list (a tab picked) moves it too.
    const selection = node && typeof MutationObserver !== "undefined" ? new MutationObserver(measure) : null;
    selection?.observe(node!, { subtree: true, childList: true, attributes: true, attributeFilter: ["data-state", "aria-selected", "aria-current", "aria-checked"] });
    return () => {
      window.cancelAnimationFrame(frame);
      observer?.disconnect();
      selection?.disconnect();
    };
  }, [list, selector, key]);
  return indicatorStyle(box, animate);
}
