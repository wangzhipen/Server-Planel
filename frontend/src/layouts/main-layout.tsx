import { AnimatePresence, motion } from "framer-motion";
import type { ReactNode } from "react";
import { Sidebar } from "@/components/sidebar";
import { Header } from "@/components/header";
import { RuntimeContractBanner } from "@/components/runtime-contract-banner";
import type { RouteKey } from "@/app/routes";

export function MainLayout({ activeRoute, title, description, onNavigate, children }: { activeRoute: RouteKey; title: string; description: string; onNavigate: (path: string) => void; children: ReactNode }) {
  return (
    <div className="min-h-screen bg-[radial-gradient(circle_at_top_right,hsl(var(--accent)/.75),transparent_35%),hsl(var(--background))]">
      <div className="flex min-h-screen">
        <Sidebar activeRoute={activeRoute} onNavigate={onNavigate} />
        <div className="min-w-0 flex-1">
          <Header title={title} description={description} />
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
    </div>
  );
}
