import { AnimatePresence, motion } from "framer-motion";
import { Bot } from "lucide-react";
import { useCallback, useEffect, useRef, useState, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { Sidebar, MobileSidebar } from "@/components/sidebar";
import { Header } from "@/components/header";
import { RuntimeContractBanner } from "@/components/runtime-contract-banner";
import { appRelativePath, routeFromPath, type RouteKey } from "@/app/routes";
import { Drawer, DrawerContent } from "@/components/ui/drawer";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";

const aiLauncherStorageKey = "server-panel-ai-window-position-v2";

function aiContextFromPath(pathname: string, fallback: RouteKey): RouteKey {
  const relative = appRelativePath(pathname).split("?", 1)[0] || "/";
  const workspaceMatch = relative.match(/^\/hosts\/[^/]+(?:\/([^/]+))?/);
  if (!workspaceMatch) return routeFromPath(relative) || fallback;
  const section = workspaceMatch[1] || "dashboard";
  const normalized = section === "overview" ? "dashboard" : section === "monitoring" ? "monitor" : section;
  const valid: RouteKey[] = ["dashboard", "monitor", "terminal", "files", "transfers", "services", "processes", "ports", "software", "cron", "network", "docker", "compose", "websites", "database", "backups", "apps", "diagnostic"];
  return valid.includes(normalized as RouteKey) ? normalized as RouteKey : fallback;
}

type LauncherPosition = { x: number; y: number };

function AIGlobalLauncher({ activeRoute, onNavigate }: { activeRoute: RouteKey; onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const [position, setPosition] = useState<LauncherPosition>({ x: 24, y: 88 });
  const dragRef = useRef<{ pointerId: number; startX: number; startY: number; origin: LauncherPosition; moved: boolean } | null>(null);
  const draggedRef = useRef(false);
  const clamp = useCallback((candidate: LauncherPosition): LauncherPosition => {
    if (typeof window === "undefined") return candidate;
    return {
      x: Math.min(Math.max(candidate.x, 12), Math.max(12, window.innerWidth - 68)),
      y: Math.min(Math.max(candidate.y, 64), Math.max(64, window.innerHeight - 68)),
    };
  }, []);
  const defaultPosition = useCallback(
    () =>
      typeof window === "undefined"
        ? { x: 24, y: 88 }
        : clamp({ x: window.innerWidth - 72, y: window.innerHeight - 144 }),
    [clamp],
  );
  useEffect(() => {
    try {
      const raw = window.localStorage.getItem(aiLauncherStorageKey);
      if (raw) {
        const parsed = JSON.parse(raw) as Partial<LauncherPosition>;
        if (typeof parsed.x === "number" && typeof parsed.y === "number") {
          setPosition(clamp({ x: parsed.x, y: parsed.y }));
          return;
        }
      }
    } catch {
      // Position storage is optional.
    }
    setPosition(defaultPosition());
  }, [activeRoute, clamp, defaultPosition]);
  useEffect(() => {
    try {
      window.localStorage.setItem(aiLauncherStorageKey, JSON.stringify(position));
    } catch {
      // Position storage is optional.
    }
  }, [position]);
  useEffect(() => {
    const onResize = () => setPosition((current) => clamp(current));
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, [clamp]);
  function onPointerDown(event: ReactPointerEvent<HTMLElement>) {
    if (event.button !== 0) return;
    draggedRef.current = false;
    dragRef.current = { pointerId: event.pointerId, startX: event.clientX, startY: event.clientY, origin: position, moved: false };
    event.currentTarget.setPointerCapture(event.pointerId);
  }
  function onPointerMove(event: ReactPointerEvent<HTMLElement>) {
    const drag = dragRef.current;
    if (!drag || drag.pointerId !== event.pointerId) return;
    if (!drag.moved && Math.hypot(event.clientX - drag.startX, event.clientY - drag.startY) >= 4) {
      drag.moved = true;
      draggedRef.current = true;
    }
    setPosition(clamp({ x: drag.origin.x + event.clientX - drag.startX, y: drag.origin.y + event.clientY - drag.startY }));
  }
  function onPointerUp(event: ReactPointerEvent<HTMLElement>) {
    if (dragRef.current?.pointerId !== event.pointerId) return;
    dragRef.current = null;
  }
  return (
    <div className="fixed z-50" style={{ left: position.x, top: position.y }}>
      <Button
        type="button"
        size="icon"
        className="relative h-14 w-14 rounded-full shadow-xl ring-4 ring-primary/15 transition-transform hover:scale-105"
        aria-label={t("ai.openWindow")}
        title={t("ai.openWindow")}
        onClick={(event) => {
          if (draggedRef.current) {
            draggedRef.current = false;
            event.preventDefault();
            return;
          }
          const currentPath = typeof window === "undefined" ? "/" : `${window.location.pathname}${window.location.search}`;
          const context = aiContextFromPath(currentPath, activeRoute);
          onNavigate(`/ai?floating=1&context=${encodeURIComponent(context)}&source=${encodeURIComponent(currentPath.slice(0, 240))}`);
        }}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={onPointerUp}
      >
        <Bot className="h-6 w-6" />
        <span className="absolute right-0.5 top-0.5 h-3 w-3 rounded-full border-2 border-primary bg-emerald-400" aria-hidden="true" />
      </Button>
    </div>
  );
}

export function MainLayout({ activeRoute, title, description, onNavigate, children }: { activeRoute: RouteKey; title: string; description: string; onNavigate: (path: string) => void; children: ReactNode }) {
  const [mobileNavigationOpen, setMobileNavigationOpen] = useState(false);
  return (
    <div className="min-h-screen bg-background">
      <div className="flex min-h-screen">
        <Sidebar activeRoute={activeRoute} onNavigate={onNavigate} />
        <div className="min-w-0 flex-1">
          <Header title={title} description={description} onNavigate={onNavigate} onOpenNavigation={() => setMobileNavigationOpen(true)} />
          <main className="mx-auto max-w-[1600px] p-5 md:p-8">
            <RuntimeContractBanner />
            <AnimatePresence mode="wait">
              <motion.div key={activeRoute} initial={{ opacity: 0, y: 8 }} animate={{ opacity: 1, y: 0 }} exit={{ opacity: 0, y: -8 }} transition={{ duration: 0.2 }}>
                {children}
              </motion.div>
            </AnimatePresence>
          </main>
        </div>
      </div>
      <Drawer open={mobileNavigationOpen} onOpenChange={setMobileNavigationOpen}>
        <DrawerContent side="left" className="left-0 right-auto w-[min(22rem,calc(100%-1rem))] border-r border-l-0 p-0">
          <MobileSidebar activeRoute={activeRoute} onNavigate={onNavigate} onClose={() => setMobileNavigationOpen(false)} />
        </DrawerContent>
      </Drawer>
      {activeRoute !== "ai" && <AIGlobalLauncher activeRoute={activeRoute} onNavigate={onNavigate} />}
    </div>
  );
}
