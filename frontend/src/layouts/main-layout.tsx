import { AnimatePresence, motion } from "framer-motion";
import { useState, type ReactNode } from "react";
import { Sidebar, MobileSidebar } from "@/components/sidebar";
import { Header } from "@/components/header";
import { RuntimeContractBanner } from "@/components/runtime-contract-banner";
import type { RouteKey } from "@/app/routes";
import { Drawer, DrawerContent } from "@/components/ui/drawer";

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
    </div>
  );
}
