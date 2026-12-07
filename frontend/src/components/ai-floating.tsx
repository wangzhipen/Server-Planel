import { lazyPage } from "@/lib/stale-bundle";
import { Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Maximize2, Minus, Network, Sparkles } from "lucide-react";
import { localize, translate } from "@/i18n";
import "@/i18n/pages/ai-floating";
import { APP_ROUTES, hostIdFromPath, type RouteKey } from "@/app/routes";
import { setPageRoute } from "@/lib/page-context";
import { askAI } from "@/lib/ask-ai";
import { usePanelModules } from "@/lib/panel-modules";
import { AIAgentInsights } from "@/components/ai-agent-insights";
import { AIWorkflowBar } from "@/components/ai-workflow-bar";
import { WorkbenchVisibilityProvider } from "@/layouts/workbench-context";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/components-ai-floating";

const AIAssistantPage = lazyPage(() => import("@/pages/ai-assistant-page").then((module) => ({ default: module.AIAssistantPage })));

const storageKey = "server-panel-ai-floating-v3";
const LAUNCHER = 52;
const MARGIN = 12;
const DRAG_THRESHOLD = 4;

interface Point { x: number; y: number }
interface Stored { launcher?: Point; window?: Point }

function readStored(): Stored {
  try { return JSON.parse(window.localStorage.getItem(storageKey) || "{}") as Stored; } catch { return {}; }
}
function writeStored(value: Stored) {
  try { window.localStorage.setItem(storageKey, JSON.stringify(value)); } catch { /* position memory is optional */ }
}
const phone = () => window.innerWidth < 768;
function windowSize() {
  // Phones get a sheet across the full width, below the top bar.
  if (phone()) return { width: window.innerWidth - MARGIN * 2, height: Math.round(window.innerHeight * 0.82) };
  const width = Math.min(460, window.innerWidth - MARGIN * 2);
  const height = Math.min(680, window.innerHeight - MARGIN * 2);
  return { width, height };
}
function clamp(point: Point, width: number, height: number): Point {
  return {
    x: Math.min(Math.max(MARGIN, point.x), Math.max(MARGIN, window.innerWidth - width - MARGIN)),
    y: Math.min(Math.max(MARGIN, point.y), Math.max(MARGIN, window.innerHeight - height - MARGIN)),
  };
}
// The launcher rests against the nearer side edge so it never covers content
// in the middle of the page.
function snap(point: Point): Point {
  // Phones: the top holds the back arrow and page tabs and the bottom the
  // tab bar, so the button stays on the right in the lower half.
  if (window.innerWidth < 768) {
    return { x: window.innerWidth - LAUNCHER - MARGIN, y: Math.min(Math.max(point.y, window.innerHeight * 0.45), window.innerHeight - LAUNCHER - 76) };
  }
  const x = point.x + LAUNCHER / 2 < window.innerWidth / 2 ? MARGIN : window.innerWidth - LAUNCHER - MARGIN;
  return clamp({ x, y: point.y }, LAUNCHER, LAUNCHER);
}

const CONTROLS = "button, a[href], input, select, textarea, [role=button], [role=tab], [role=switch], [role=checkbox], [role=radio], label";
// Whether the launcher at point would cover a control of the page.
function coversControl(point: Point, own: (node: Element) => boolean) {
  return [[0.5, 0.5], [0.12, 0.5], [0.88, 0.5], [0.5, 0.12], [0.5, 0.88]].some(([fx, fy]) =>
    document.elementsFromPoint(point.x + LAUNCHER * fx, point.y + LAUNCHER * fy).some((node) => !own(node) && node.closest(CONTROLS) !== null));
}

/**
 * Moves an element with pointer events. Position updates go straight to the
 * element's transform inside requestAnimationFrame, so dragging never
 * re-renders React and stays smooth even while a conversation is streaming.
 */
function useDraggable(ref: React.RefObject<HTMLElement | null>, position: React.MutableRefObject<Point>, sizeOf: () => { width: number; height: number }, dropped: (point: Point, moved: boolean) => void) {
  const frame = useRef(0);
  // Callbacks change every render; read the latest through refs so the
  // returned handlers stay stable.
  const size = useRef(sizeOf);
  const onDrop = useRef(dropped);
  size.current = sizeOf;
  onDrop.current = dropped;
  const apply = useCallback((point: Point, animate = false) => {
    const element = ref.current;
    if (!element) return;
    element.style.transition = animate ? "transform 180ms cubic-bezier(.2,.8,.2,1)" : "none";
    element.style.transform = `translate3d(${point.x}px, ${point.y}px, 0)`;
  }, [ref]);
  const start = useCallback((event: React.PointerEvent) => {
    if (event.button !== 0) return;
    const origin = { x: event.clientX, y: event.clientY };
    const from = position.current;
    let moved = false;
    const target = event.currentTarget as HTMLElement;
    target.setPointerCapture(event.pointerId);
    const move = (next: PointerEvent) => {
      const dx = next.clientX - origin.x;
      const dy = next.clientY - origin.y;
      if (!moved && Math.hypot(dx, dy) < DRAG_THRESHOLD) return;
      moved = true;
      const { width, height } = size.current();
      position.current = clamp({ x: from.x + dx, y: from.y + dy }, width, height);
      cancelAnimationFrame(frame.current);
      frame.current = requestAnimationFrame(() => apply(position.current));
    };
    const end = () => {
      target.removeEventListener("pointermove", move);
      target.removeEventListener("pointerup", end);
      target.removeEventListener("pointercancel", end);
      cancelAnimationFrame(frame.current);
      onDrop.current(position.current, moved);
    };
    target.addEventListener("pointermove", move);
    target.addEventListener("pointerup", end);
    target.addEventListener("pointercancel", end);
  }, [apply, position]);
  return useMemo(() => ({ start, apply }), [start, apply]);
}

/** The page the assistant was opened from, in words ("总览", not "dashboard"). */
function contextLabel(context: RouteKey) {
  const route = APP_ROUTES.find((item) => item.key === context);
  if (!route) return context;
  const label = translate(route.labelKey);
  return label === route.labelKey ? context : label;
}

export function AIFloating({ open, onOpenChange, context, source, onOpenPage, hidden }: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  context: RouteKey;
  source: string;
  onOpenPage: () => void;
  hidden?: boolean;
}) {
  // The assistant reads which page and host a question comes from.
  useEffect(() => {
    setPageRoute({ route: source, title: context, hostId: hostIdFromPath(source) || source.match(/\/hosts\/([^/?]+)/)?.[1] || undefined });
  }, [source, context]);
  const stored = useRef(readStored());
  const launcherRef = useRef<HTMLButtonElement | null>(null);
  const windowRef = useRef<HTMLDivElement | null>(null);
  const launcher = useRef<Point>(stored.current.launcher || { x: 0, y: 0 });
  // Where the user put the launcher; it shows elsewhere only while that spot
  // covers a control of the page.
  const home = useRef<Point>(launcher.current);
  const panel = useRef<Point>(stored.current.window || { x: 0, y: 0 });
  // Mount the conversation on first open and keep it, so closing the window
  // does not drop the chat or an answer that is still streaming.
  const [mounted, setMounted] = useState(open);
  const [showInsights, setShowInsights] = useState(false);
  useEffect(() => { if (open) setMounted(true); }, [open]);

  const save = () => writeStored({ launcher: home.current, window: panel.current });
  const launcherDrag = useDraggable(launcherRef, launcher, () => ({ width: LAUNCHER, height: LAUNCHER }), (point, moved) => {
    if (!moved) { onOpenChange(!open); return; }
    launcher.current = home.current = snap(point);
    launcherDrag.apply(launcher.current, true);
    save();
  });
  const windowDrag = useDraggable(windowRef, panel, windowSize, (_point, moved) => { if (moved) save(); });

  // Place both elements on first layout and keep them on screen on resize.
  useLayoutEffect(() => {
    const place = () => {
      const { width, height } = windowSize();
      launcher.current = home.current = stored.current.launcher ? snap(home.current) : snap({ x: window.innerWidth, y: window.innerHeight - LAUNCHER - 96 });
      panel.current = stored.current.window ? clamp(panel.current, width, height) : clamp({ x: window.innerWidth - width - 24, y: window.innerHeight - height - 24 }, width, height);
      launcherDrag.apply(launcher.current);
      windowDrag.apply(panel.current);
      if (windowRef.current) { windowRef.current.style.width = `${width}px`; windowRef.current.style.height = `${height}px`; }
    };
    place();
    stored.current = { launcher: launcher.current, window: panel.current };
    window.addEventListener("resize", place);
    return () => window.removeEventListener("resize", place);
  }, [launcherDrag, windowDrag]);
  // On a narrow page a button at the right edge (such as "Create token")
  // can sit under the launcher: after scrolling or a page change the
  // launcher steps up or down to the nearest spot that covers nothing.
  useEffect(() => {
    if (hidden) return;
    let timer = 0;
    const own = (node: Element) => Boolean(launcherRef.current?.contains(node) || windowRef.current?.contains(node));
    const dodge = () => {
      const candidates = [0, -1, 1, -2, 2, -3, 3].map((step) => snap({ x: home.current.x, y: home.current.y + step * (LAUNCHER + MARGIN) }));
      const next = candidates.find((point) => !coversControl(point, own)) || home.current;
      if (next.x === launcher.current.x && next.y === launcher.current.y) return;
      launcher.current = next;
      launcherDrag.apply(next, true);
    };
    const later = () => { window.clearTimeout(timer); timer = window.setTimeout(dodge, 150); };
    later();
    window.addEventListener("scroll", later, { capture: true, passive: true });
    window.addEventListener("resize", later);
    // Content that loads or changes under the launcher (a list arriving, a
    // form growing) moves the controls without any scroll.
    const content = typeof MutationObserver === "undefined" ? null : new MutationObserver((records) => {
      if (records.some((record) => !launcherRef.current?.contains(record.target) && !windowRef.current?.contains(record.target))) later();
    });
    content?.observe(document.body, { childList: true, subtree: true });
    return () => { window.clearTimeout(timer); content?.disconnect(); window.removeEventListener("scroll", later, { capture: true }); window.removeEventListener("resize", later); };
  }, [context, hidden, launcherDrag]);
  useLayoutEffect(() => {
    // Open next to the launcher when the window has no remembered position.
    if (!open) return;
    if (phone()) {
      const { height } = windowSize();
      panel.current = { x: MARGIN, y: window.innerHeight - height - MARGIN };
      windowDrag.apply(panel.current);
      return;
    }
    if (readStored().window) return;
    const { width, height } = windowSize();
    const nearLeft = launcher.current.x < window.innerWidth / 2;
    panel.current = clamp({ x: nearLeft ? launcher.current.x + LAUNCHER + 8 : launcher.current.x - width - 8, y: launcher.current.y + LAUNCHER - height }, width, height);
    windowDrag.apply(panel.current);
  }, [open, windowDrag]);
  useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => { if (event.key === "Escape" && windowRef.current?.contains(document.activeElement)) onOpenChange(false); };
    // The phone's back gesture closes the window (see MobileShell).
    const onDismiss = () => onOpenChange(false);
    window.addEventListener("keydown", onKey);
    window.addEventListener("server-panel:dismiss-ai", onDismiss);
    return () => { window.removeEventListener("keydown", onKey); window.removeEventListener("server-panel:dismiss-ai", onDismiss); };
  }, [open, onOpenChange]);

  // Global Alt+A shortcut toggles the floating AI assistant from anywhere.
  useEffect(() => {
    if (hidden) return;
    const onToggleShortcut = (event: KeyboardEvent) => {
      if (event.altKey && !event.ctrlKey && !event.metaKey && event.key.toLowerCase() === "a") {
        event.preventDefault();
        onOpenChange(!open);
      }
    };
    window.addEventListener("keydown", onToggleShortcut);
    return () => window.removeEventListener("keydown", onToggleShortcut);
  }, [hidden, open, onOpenChange]);

  const showK8s = usePanelModules().modules.k8s;
  const quickAutomations = useMemo(() => [
    {
      id: "health",
      label: translate("ai-floating.fleetAudit"),
      prompt: translate("ai-floating.runPanelAutomationPlan"),
    },
    {
      id: "triage",
      label: translate("ai-floating.incidentTriage"),
      prompt: translate("ai-floating.runPanelAutomationPlan2"),
    },
    {
      id: "security",
      label: translate("ai-floating.securityHarden"),
      prompt: translate("ai-floating.runPanelAutomationPlan3"),
    },
    // Kubernetes is an optional module; its check is offered while it is on.
    ...(showK8s ? [{
      id: "k8s",
      label: translate("ai-floating.k8sCheck"),
      prompt: translate("ai-floating.runPanelAutomationPlan4"),
    }] : []),
  ], [showK8s]);

  return <>
    <PlainButton
      ref={launcherRef}
      type="button"
      data-testid="ai-floating-launcher"
      aria-label={translate("ai-floating.aiAssistantDragTo")}
      title={translate("ai-floating.aiAssistantAltA")}
      aria-expanded={open}
      onPointerDown={launcherDrag.start}
      onKeyDown={(event) => { if (event.key === "Enter" || event.key === " ") { event.preventDefault(); onOpenChange(!open); } }}
      style={{ width: LAUNCHER, height: LAUNCHER, visibility: hidden ? "hidden" : "visible" }}
      className={`fixed left-0 top-0 z-[60] grid touch-none select-none place-items-center rounded-full bg-primary text-primary-foreground shadow-elev3 ring-4 ring-primary/15 will-change-transform hover:brightness-110 active:scale-95 ${open ? "opacity-80" : ""}`}
    >
      <Sparkles className="h-6 w-6" />
    </PlainButton>
    <div
      ref={windowRef}
      role="dialog"
      aria-label={translate("componentsAiFloating.aiAssistant")}
      aria-hidden={!open}
      data-testid="ai-floating-window"
      data-state={open && !hidden ? "open" : "closed"}
      style={{ visibility: open && !hidden ? "visible" : "hidden", pointerEvents: open && !hidden ? "auto" : "none" }}
      className="fixed left-0 top-0 z-[61] flex flex-col overflow-hidden rounded-2xl border border-border/80 bg-background shadow-elev3 will-change-transform"
    >
      <div onPointerDown={windowDrag.start} className="flex h-10 shrink-0 cursor-grab touch-none select-none items-center gap-2 border-b border-border/70 bg-muted/50 px-3 active:cursor-grabbing">
        <span className="grid h-6 w-6 place-items-center rounded-md bg-primary text-primary-foreground"><Sparkles className="h-3.5 w-3.5" /></span>
        <span className="text-sm font-semibold">{translate("componentsAiFloating.aiAssistant")}</span>
        <span className="rounded bg-primary/10 px-1.5 py-0.5 text-micro font-medium text-primary">{contextLabel(context)}</span>
        <span className="hidden text-micro text-muted-foreground sm:inline">Alt+A</span>
        <PlainButton type="button" onPointerDown={(event) => event.stopPropagation()} onClick={() => setShowInsights((v) => !v)} className={`ml-auto grid h-7 w-7 place-items-center rounded hover:bg-muted ${showInsights ? "bg-primary/15 text-primary" : "text-muted-foreground hover:text-foreground"}`} title={translate("ai-floating.worldModelIncidentLoop")} aria-label={translate("ai-floating.worldModelIncidentLoop")}><Network className="h-3.5 w-3.5" /></PlainButton>
        <PlainButton type="button" onPointerDown={(event) => event.stopPropagation()} onClick={() => { onOpenChange(false); onOpenPage(); }} className="grid h-7 w-7 place-items-center rounded text-muted-foreground hover:bg-muted hover:text-foreground" title={translate("componentsAiFloating.openAsAPage")} aria-label={translate("componentsAiFloating.openAsAPage")}><Maximize2 className="h-3.5 w-3.5" /></PlainButton>
        <PlainButton type="button" onPointerDown={(event) => event.stopPropagation()} onClick={() => onOpenChange(false)} className="grid h-7 w-7 place-items-center rounded text-muted-foreground hover:bg-muted hover:text-foreground" title={translate("componentsAiFloating.minimize")} aria-label={translate("componentsAiFloating.minimize")}><Minus className="h-4 w-4" /></PlainButton>
      </div>
      {open && !hidden && showInsights && <AIAgentInsights />}
      <div className="flex shrink-0 items-center gap-1.5 overflow-x-auto border-b border-border/50 bg-muted/20 px-3 py-1.5">
        <span className="shrink-0 text-micro text-muted-foreground">{translate("ai-floating.automate")}</span>
        {quickAutomations.map((item) => (
          <PlainButton
            key={item.id}
            type="button"
            onClick={() => askAI({ prompt: item.prompt, hostId: hostIdFromPath(source) || undefined })}
            className="shrink-0 rounded-full border border-border/70 bg-background px-2 py-0.5 text-micro text-foreground transition hover:border-primary/50 hover:bg-primary/5"
          >
            {item.label}
          </PlainButton>
        ))}
      </div>
      {open && !hidden && <AIWorkflowBar />}
      <div className="min-h-0 flex-1">
        {mounted && <WorkbenchVisibilityProvider active={open && !hidden}><Suspense fallback={<div className="p-4 text-xs text-muted-foreground">{translate("componentsAiFloating.loading")}</div>}><AIAssistantPage mode="docked" initialContext={context} initialSource={source} /></Suspense></WorkbenchVisibilityProvider>}
      </div>
    </div>
  </>;
}
