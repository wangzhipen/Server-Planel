// The Agent panel at the right of the Windows client (plan CA1): beside the
// tabs and belonging to none of them, so switching tabs keeps the
// conversation. It follows the active tab's page context, can pin one, can be
// resized, and can move to its own window.
import "@/i18n/pages/agent-dock";
import "@/i18n/pages/ai-hand-off";
import { Suspense, useCallback, useEffect, useRef, useState } from "react";
import { ExternalLink, Maximize2, Pin, PinOff, Sparkles, X } from "lucide-react";
import { lazyPage } from "@/lib/stale-bundle";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { desktopPost } from "@/lib/desktop";
import { PlainButton } from "@/components/ui/plain-button";
import { WorkbenchVisibilityProvider } from "@/layouts/workbench-context";
import { AgentRuns } from "@/desktop/shell/agent-runs";
import { AgentOffline } from "@/desktop/shell/agent-offline";
import { hostIdFromPath, type RouteKey } from "@/app/routes";
import { handToAgent, openAIConversation } from "@/lib/ask-ai";
import { REMOTE_DRAG, fromThisPanel, type RemoteDrag } from "@/lib/local-files";
import { useToast } from "@/components/ui/toast";
import { handedFiles } from "@/pages/file-manager/hand-off";
import { livePageContext, pageChips, pinPageContext, setPageRoute, usePageContext, usePinnedPageContext, type PageContext } from "@/lib/page-context";

const AIAssistantPage = lazyPage(() => import("@/pages/ai-assistant-page").then((module) => ({ default: module.AIAssistantPage })));

const widthKey = "server-panel:agent-dock-width";
export const DOCK_MIN = 320;
export const DOCK_MAX = 760;

export function clampDockWidth(value: number, viewport = typeof window === "undefined" ? 1600 : window.innerWidth) {
  // The tabs keep at least half of the window.
  const max = Math.max(DOCK_MIN, Math.min(DOCK_MAX, Math.floor(viewport / 2)));
  return Math.round(Math.min(max, Math.max(DOCK_MIN, Number.isFinite(value) ? value : 400)));
}

function storedWidth() {
  try {
    return clampDockWidth(Number(window.localStorage.getItem(widthKey) || 400));
  } catch {
    return 400;
  }
}

/** One short line naming what the panel follows. */
export function contextLabel(page: PageContext, hostName: (id?: string) => string) {
  return pageChips(page, hostName).map((chip) => chip.label).filter(Boolean).slice(0, 2).join(" · ");
}

/** What a drop on the panel hands to the Agent (plan CA5): files dragged from
 * the file manager, or dragged text. Files from this computer are left to the
 * composer, which takes pictures. */
export function droppedForAgent(data: { types: readonly string[]; getData(type: string): string }, origin = window.location.origin): { kind: "files" | "text" | "foreign"; text: string } | null {
  if (data.types.includes(REMOTE_DRAG)) {
    // Files of another panel never go into this panel's conversation (plan CA9).
    if (!fromThisPanel(data, origin)) return { kind: "foreign", text: "" };
    try {
      const files = JSON.parse(data.getData(REMOTE_DRAG)) as RemoteDrag[];
      const text = handedFiles(Array.isArray(files) ? files.map((file) => ({ path: String(file.path || ""), size: typeof file.size === "number" ? file.size : undefined })) : []);
      return text ? { kind: "files", text } : null;
    } catch {
      return null;
    }
  }
  if (data.types.includes("Files")) return null;
  const text = data.types.includes("text/plain") ? data.getData("text/plain").trim() : "";
  return text ? { kind: "text", text } : null;
}

/** Where the panel goes when it moves to its own window. */
export function detachedPath(conversationId: string) {
  return conversationId ? `/ai?conversation=${encodeURIComponent(conversationId)}` : "/ai";
}

export function AgentDock({ open, onOpenChange, context, source, hidden, hostName, onOpenPage, offline = false, user = "" }: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  context: RouteKey;
  source: string;
  /** On the AI page itself the panel steps aside. */
  hidden?: boolean;
  hostName: (id?: string) => string;
  onOpenPage: () => void;
  /** The panel server cannot be reached (plan CA8). */
  offline?: boolean;
  user?: string;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  // The assistant reads which page and host a question comes from.
  useEffect(() => {
    setPageRoute({ route: source, title: context, hostId: hostIdFromPath(source) || source.match(/\/hosts\/([^/?]+)/)?.[1] || undefined });
  }, [source, context]);
  const page = usePageContext();
  const pinned = usePinnedPageContext();
  const [width, setWidth] = useState(storedWidth);
  const [dragging, setDragging] = useState(false);
  const [dropping, setDropping] = useState(false);
  // Mounted on first open and kept, so closing or switching tabs keeps the
  // conversation and an answer still streaming.
  const [mounted, setMounted] = useState(open);
  useEffect(() => { if (open) setMounted(true); }, [open]);
  // The assistant's code comes from the panel: it is first loaded only while the panel answers.
  const [loadable, setLoadable] = useState(!offline);
  useEffect(() => { if (!offline) setLoadable(true); }, [offline]);
  useEffect(() => {
    try { window.localStorage.setItem(widthKey, String(width)); } catch { /* Layout is a convenience. */ }
  }, [width]);
  useEffect(() => {
    const fit = () => setWidth((value) => clampDockWidth(value));
    window.addEventListener("resize", fit);
    return () => window.removeEventListener("resize", fit);
  }, []);
  const conversation = useRef("");
  const onConversation = useCallback((id: string) => { conversation.current = id; }, []);
  const origin = useRef({ x: 0, width: 0 });
  const dragCleanupRef = useRef<(() => void) | null>(null);
  useEffect(() => () => { dragCleanupRef.current?.(); }, []);
  const beginDrag = (event: React.PointerEvent<HTMLDivElement>) => {
    event.preventDefault();
    dragCleanupRef.current?.();
    origin.current = { x: event.clientX, width };
    setDragging(true);
    const move = (next: PointerEvent) => setWidth(clampDockWidth(origin.current.width + origin.current.x - next.clientX));
    const end = () => {
      dragCleanupRef.current = null;
      setDragging(false);
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", end);
      window.removeEventListener("pointercancel", end);
    };
    dragCleanupRef.current = end;
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", end);
    window.addEventListener("pointercancel", end);
  };
  const shown = open && !hidden;
  const label = contextLabel(page, hostName);
  function detach() {
    desktopPost({ t: "window", path: detachedPath(conversation.current) });
    onOpenChange(false);
  }
  // The AI page takes over the panel's conversation. A page already open in
  // a tab kept showing its own one; it now opens this one once it is in front.
  function openPage() {
    const id = conversation.current;
    onOpenChange(false);
    onOpenPage();
    if (id) window.setTimeout(() => openAIConversation(id), 0);
  }
  const takes = (types: readonly string[]) => types.includes(REMOTE_DRAG) || (types.includes("text/plain") && !types.includes("Files"));
  function drop(event: React.DragEvent<HTMLElement>) {
    setDropping(false);
    const handed = droppedForAgent(event.dataTransfer);
    if (!handed) return;
    event.preventDefault();
    event.stopPropagation();
    if (handed.kind === "foreign") {
      toast(t("aiHandOff.foreign"));
      return;
    }
    const host = hostName(hostIdFromPath(source) || undefined);
    handToAgent(handed.kind === "files" ? (host ? t("aiHandOff.filesOn", { host }) : t("aiHandOff.files")) : label || t("agentDock.title"), handed.text);
  }
  if (!mounted) return null;
  return (
    <aside data-testid="agent-dock" aria-label={t("agentDock.label")} aria-hidden={!shown} className={cn("dt-agent-dock relative flex min-h-0 shrink-0 flex-col", !shown && "hidden", dragging && "select-none")} style={{ width }} onDragOver={(event) => { if (!takes(event.dataTransfer.types)) return; event.preventDefault(); event.dataTransfer.dropEffect = "copy"; setDropping(true); }} onDragLeave={(event) => { if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDropping(false); }} onDrop={drop}>
      {dropping && <div className="pointer-events-none absolute inset-1 z-20 grid place-items-center rounded-[14px] border-2 border-dashed border-primary bg-primary/10 text-sm font-medium text-primary">{t("aiHandOff.dropHere")}</div>}
      <div role="separator" aria-orientation="vertical" aria-label={t("agentDock.resize")} aria-valuenow={width} aria-valuemin={DOCK_MIN} aria-valuemax={DOCK_MAX} tabIndex={0} className="dt-sash-v" onPointerDown={beginDrag} onKeyDown={(event) => { if (event.key === "ArrowLeft" || event.key === "ArrowRight") { event.preventDefault(); setWidth((value) => clampDockWidth(value + (event.key === "ArrowLeft" ? 24 : -24))); } }} />
      <div className="flex h-10 shrink-0 items-center gap-2 rounded-t-[14px] border-b border-border/70 bg-muted/40 px-2.5">
        <span className="grid h-6 w-6 shrink-0 place-items-center rounded-md bg-primary text-primary-foreground"><Sparkles className="h-3.5 w-3.5" /></span>
        <span className="shrink-0 text-sm font-semibold">{t("agentDock.title")}</span>
        <span className={cn("min-w-0 flex-1 truncate text-micro", pinned ? "text-primary" : "text-muted-foreground")} title={label}>
          {pinned ? t("agentDock.pinnedTo", { label }) : label ? t("agentDock.following", { label }) : t("agentDock.followingNothing")}
        </span>
        <PlainButton type="button" className={cn("dt-bar-button", pinned && "dt-bar-button-on")} aria-pressed={Boolean(pinned)} title={pinned ? t("agentDock.unpin") : t("agentDock.pin")} aria-label={pinned ? t("agentDock.unpin") : t("agentDock.pin")} onClick={() => pinPageContext(pinned ? null : livePageContext())}>{pinned ? <PinOff className="h-3.5 w-3.5" /> : <Pin className="h-3.5 w-3.5" />}</PlainButton>
        <PlainButton type="button" className="dt-bar-button" title={t("agentDock.openPage")} aria-label={t("agentDock.openPage")} onClick={openPage}><Maximize2 className="h-3.5 w-3.5" /></PlainButton>
        <PlainButton type="button" className="dt-bar-button" title={t("agentDock.detach")} aria-label={t("agentDock.detach")} onClick={detach}><ExternalLink className="h-3.5 w-3.5" /></PlainButton>
        <PlainButton type="button" className="dt-bar-button" title={t("agentDock.close")} aria-label={t("agentDock.close")} onClick={() => onOpenChange(false)}><X className="h-3.5 w-3.5" /></PlainButton>
      </div>
      {offline && <AgentOffline user={user} />}
      {!offline && <AgentRuns active={shown} user={user} />}
      <div className={cn("dt-agent-dock-sheet min-h-0 flex-1", offline && "hidden")}>
        <WorkbenchVisibilityProvider active={shown}>
          <Suspense fallback={<div className="p-4 text-xs text-muted-foreground">{t("agentDock.loading")}</div>}>
            {loadable && <AIAssistantPage mode="docked" initialContext={context} initialSource={source} onConversation={onConversation} />}
          </Suspense>
        </WorkbenchVisibilityProvider>
      </div>
    </aside>
  );
}
