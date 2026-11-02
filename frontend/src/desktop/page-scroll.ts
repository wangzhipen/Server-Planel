// Where each tab was scrolled to, kept across reloads and restarts. Tabs stay
// mounted, so within a run the browser already keeps it.

const WAIT_MS = 6_000;

type Positions = Record<string, number>;

function storeKey(windowId: string) {
  return `sp.desktop.scroll.${windowId}`;
}

function load(windowId: string): Positions {
  try {
    const value = JSON.parse(window.localStorage.getItem(storeKey(windowId)) || "{}") as Positions;
    return value && typeof value === "object" ? value : {};
  } catch {
    return {};
  }
}

function save(windowId: string, positions: Positions) {
  try {
    window.localStorage.setItem(storeKey(windowId), JSON.stringify(positions));
  } catch {
    /* Storage is full or blocked; the page just opens at the top next time. */
  }
}

/** Whether a page has loaded far enough to scroll to this position. */
export function canReach(position: number, scrollHeight: number, clientHeight: number) {
  return scrollHeight - clientHeight >= position;
}

export function installScrollMemory(root: HTMLElement, windowId: string) {
  const positions = load(windowId);
  const pending = new Map(Object.entries(positions).filter(([, top]) => top > 0));
  const page = (target: EventTarget | null) => (target as Element | null)?.closest?.<HTMLElement>("[data-workbench-page]") || null;
  const find = (path: string) => root.querySelector<HTMLElement>(`[data-workbench-page="${CSS.escape(path)}"]`);

  let writer = 0;
  const onScroll = (event: Event) => {
    const element = event.target as HTMLElement;
    const path = element.dataset?.workbenchPage;
    if (!path) return;
    positions[path] = Math.round(element.scrollTop);
    if (!writer) writer = window.setTimeout(() => {
      writer = 0;
      // Only what is open, plus what is still waiting to come back.
      const kept: Positions = {};
      for (const [key, top] of Object.entries(positions)) if (top > 0 && (pending.has(key) || find(key))) kept[key] = top;
      save(windowId, kept);
    }, 400);
  };
  // Someone already using the page outranks where it used to be.
  const onUse = (event: Event) => {
    const path = page(event.target)?.dataset.workbenchPage;
    if (path) pending.delete(path);
  };

  const deadline = Date.now() + WAIT_MS;
  const restore = () => {
    const last = Date.now() >= deadline;
    for (const [path, top] of pending) {
      const element = find(path);
      if (!element) continue;
      if (last || canReach(top, element.scrollHeight, element.clientHeight)) {
        element.scrollTop = top;
        pending.delete(path);
      }
    }
    if (last || pending.size === 0) {
      window.clearInterval(restorer);
      pending.clear();
    }
  };
  const restorer = window.setInterval(restore, 250);

  root.addEventListener("scroll", onScroll, true);
  root.addEventListener("wheel", onUse, { capture: true, passive: true });
  root.addEventListener("pointerdown", onUse, true);
  root.addEventListener("keydown", onUse, true);
  return () => {
    window.clearInterval(restorer);
    window.clearTimeout(writer);
    root.removeEventListener("scroll", onScroll, true);
    root.removeEventListener("wheel", onUse, true);
    root.removeEventListener("pointerdown", onUse, true);
    root.removeEventListener("keydown", onUse, true);
  };
}
