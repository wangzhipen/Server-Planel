import { AnimatePresence, motion } from "framer-motion";
import { Bot } from "lucide-react";
import { useCallback, useEffect, useRef, useState, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { Sidebar, MobileSidebar } from "@/components/sidebar";
import { Header } from "@/components/header";
import { RuntimeContractBanner } from "@/components/runtime-contract-banner";
import { aiContextFromPath, type RouteKey } from "@/app/routes";
import { Drawer, DrawerContent } from "@/components/ui/drawer";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";

const aiLauncherStorageKey = "server-panel-ai-window-position-v3";


type LauncherPosition = { x: number; y: number };

function AIGlobalLauncher({ activeRoute, onOpenAI }: { activeRoute: RouteKey; onOpenAI: (context: RouteKey, source: string) => void }) {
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
        : clamp({ x: window.innerWidth - 72, y: window.innerHeight - 88 }),
    [clamp],
  );
  const safePosition = useCallback((candidate: LauncherPosition): LauncherPosition => {
    if (typeof window === "undefined") return candidate;
    const alternatives = [
      clamp(candidate),
      clamp({ x: window.innerWidth - 72, y: window.innerHeight - 88 }),
      clamp({ x: window.innerWidth - 72, y: 140 }),
      clamp({ x: window.innerWidth - 72, y: 76 }),
      clamp({ x: 20, y: window.innerHeight - 88 }),
      clamp({ x: 20, y: 76 }),
    ];
    const blockers = Array.from(document.querySelectorAll<HTMLElement>("[data-ai-avoid-ai]"));
    const intersects = (position: LauncherPosition) => {
      const launcher = { left: position.x, top: position.y, right: position.x + 56, bottom: position.y + 56 };
      return blockers.some((element) => {
        const rect = element.getBoundingClientRect();
        return rect.width > 0 && rect.height > 0 && launcher.left < rect.right && launcher.right > rect.left && launcher.top < rect.bottom && launcher.bottom > rect.top;
      });
    };
    return alternatives.find((position) => !intersects(position)) || alternatives[0];
  }, [clamp]);
  useEffect(() => {
    try {
      const raw = window.localStorage.getItem(aiLauncherStorageKey);
      if (raw) {
        const parsed = JSON.parse(raw) as Partial<LauncherPosition>;
        if (typeof parsed.x === "number" && typeof parsed.y === "number") {
          setPosition(safePosition({ x: parsed.x, y: parsed.y }));
          return;
        }
      }
    } catch {
      // Position storage is optional.
    }
    setPosition(safePosition(defaultPosition()));
  }, [activeRoute, defaultPosition, safePosition]);
  useEffect(() => {
    const frame = window.requestAnimationFrame(() => setPosition((current) => safePosition(current)));
    return () => window.cancelAnimationFrame(frame);
  }, [activeRoute, safePosition]);
  useEffect(() => {
    try {
      window.localStorage.setItem(aiLauncherStorageKey, JSON.stringify(position));
    } catch {
      // Position storage is optional.
    }
  }, [position]);
  useEffect(() => {
    const onResize = () => setPosition((current) => safePosition(current));
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, [safePosition]);
  useEffect(() => {
    const observer = new MutationObserver(() => {
      setPosition((current) => {
        const next = safePosition(current);
        return next.x === current.x && next.y === current.y ? current : next;
      });
    });
    observer.observe(document.body, { childList: true, subtree: true });
    return () => observer.disconnect();
  }, [safePosition]);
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
    setPosition((current) => safePosition(current));
  }
  return (
    <div className="pointer-events-auto fixed z-50" style={{ left: position.x, top: position.y }}>
      <Button
        type="button"
        size="icon"
        className="relative h-12 w-12 rounded-full shadow-lg ring-4 ring-primary/10 transition-transform hover:scale-105"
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
          onOpenAI(context, currentPath.slice(0, 240));
        }}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={onPointerUp}
      >
        <Bot className="h-5 w-5" />
        <span className="absolute right-0.5 top-0.5 h-2.5 w-2.5 rounded-full border-2 border-primary bg-emerald-400" aria-hidden="true" />
      </Button>
    </div>
  );
}

export function MainLayout({ activeRoute, title, description, onNavigate, onOpenAI, children }: { activeRoute: RouteKey; title: string; description: string; onNavigate: (path: string) => void; onOpenAI: (context: RouteKey, source: string) => void; children: ReactNode }) {
  const [mobileNavigationOpen, setMobileNavigationOpen] = useState(false);
  return (
    <div className="min-h-screen bg-background">
      <div className="flex min-h-screen">
        <Sidebar activeRoute={activeRoute} onNavigate={onNavigate} />
        <div className="min-w-0 flex-1">
          <Header title={title} description={description} onNavigate={onNavigate} onOpenNavigation={() => setMobileNavigationOpen(true)} />
          <main className="mx-auto max-w-[1480px] p-4 md:p-5">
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
      {activeRoute !== "ai" && <AIGlobalLauncher activeRoute={activeRoute} onOpenAI={onOpenAI} />}
    </div>
  );
}
