// The page of an optional module (k8s, vmlab, mcp, plugins), or, while the
// module is turned off, a short notice in its place (lib/panel-modules.ts).
import { lazy, Suspense, type ReactNode } from "react";
import { PageLoading } from "@/components/page-loading";
import { usePanelModules, type OptionalModule } from "@/lib/panel-modules";

const ModuleOffNotice = lazy(() => import("./module-off-notice").then((loaded) => ({ default: loaded.ModuleOffNotice })));

export function ModuleGate({ module, onNavigate, children }: { module: OptionalModule; onNavigate: (path: string) => void; children: ReactNode }) {
  const { modules, ready } = usePanelModules();
  if (modules[module]) return <>{children}</>;
  // The last known switches said off; wait for the server before saying so.
  if (!ready) return <PageLoading />;
  return (
    <Suspense fallback={<PageLoading />}>
      <ModuleOffNotice module={module} onNavigate={onNavigate} />
    </Suspense>
  );
}
