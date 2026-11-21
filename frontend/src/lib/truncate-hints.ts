// Text cut off with an ellipsis shows its full content on hover (U-13).
// The inspection found truncated commands, notifications, host names and
// descriptions across many pages with no way to read the rest; one listener
// covers every `truncate` / `line-clamp-*` element instead of a title on each.
const clamped = (element: HTMLElement) =>
  element.scrollWidth > element.clientWidth + 1 || element.scrollHeight > element.clientHeight + 2;

function hinted(element: HTMLElement): boolean {
  let node: HTMLElement | null = element;
  for (let depth = 0; node && depth < 4; node = node.parentElement, depth++) {
    if (node.dataset.truncateHint === "auto") continue;
    if (node.getAttribute("title") || node.dataset.noTruncateHint !== undefined) return true;
  }
  return false;
}

export function installTruncateHints(root: Document = document) {
  root.addEventListener("mouseover", (event) => {
    const target = event.target instanceof HTMLElement ? event.target.closest<HTMLElement>(".truncate, [class*='line-clamp-']") : null;
    if (!target) return;
    if (target.dataset.truncateHint === "auto") {
      // Refresh or drop a hint added earlier: the text or width may have changed.
      if (clamped(target)) target.title = (target.textContent || "").trim();
      else { target.removeAttribute("title"); delete target.dataset.truncateHint; }
      return;
    }
    if (hinted(target) || !clamped(target)) return;
    const text = (target.textContent || "").trim();
    if (!text) return;
    target.title = text;
    target.dataset.truncateHint = "auto";
  }, { passive: true });
}
