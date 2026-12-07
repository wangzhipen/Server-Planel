// The application center: the catalog, installed apps, stacks, software,
// Compose and deployments, one tab each. The views live in pages/apps/.
import { LoadingState } from "@/components/ui/states";
import { useI18n } from "@/i18n";
import { ModuleTabs } from "@/components/ui/module-tabs";
import { Suspense, lazy } from "react";
import { localize } from "@/i18n";
import { SoftwareManagementPage } from "@/pages/software-management-page";
import { appRelativePath, hostIdFromPath } from "@/app/routes";
import { InstanceView } from "@/pages/apps/instance-view";
import { InstalledView } from "@/pages/apps/installed-view";
import { CatalogView } from "@/pages/apps/catalog-view";
import { TemplateView } from "@/pages/apps/template-view";
import "@/i18n/pages/application-center-page";
import { translate } from "@/i18n";

// Compose projects and the deployment list live under 应用 as tabs; they
// load only when opened.
const ComposePage = lazy(() => import("@/pages/compose-page").then((module) => ({ default: module.ComposePage })));

const DockerPage = lazy(() => import("@/pages/docker-page").then((module) => ({ default: module.DockerPage })));

const DeploymentsPage = lazy(() => import("@/pages/deployments-page").then((module) => ({ default: module.DeploymentsPage })));

export function ApplicationCenterPage({
  pathname,
  onNavigate,
}: {
  pathname: string;
  onNavigate: (path: string) => void;
}) {
  const relative = appRelativePath(pathname);
  const instanceMatch = relative.match(/^\/apps\/instances\/([^/]+)/);
  if (instanceMatch)
    return (
      <InstanceView
        id={decodeURIComponent(instanceMatch[1])}
        onNavigate={onNavigate}
      />
    );
  if (relative.startsWith("/apps/installed"))
    return <InstalledView onNavigate={onNavigate} />;
  if (relative.startsWith("/apps/software"))
    return (
      <main className="space-y-5">
        <AppsSwitch active="software" onNavigate={onNavigate} />
        <SoftwareManagementPage scope="software" />
      </main>
    );
  if (relative.startsWith("/apps/stacks"))
    return (
      <main className="space-y-5">
        <AppsSwitch active="stacks" onNavigate={onNavigate} />
        <SoftwareManagementPage scope="stacks" />
      </main>
    );
  if (relative.startsWith("/apps/containers"))
    return (
      <main className="space-y-5">
        <AppsSwitch active="containers" onNavigate={onNavigate} />
        <Suspense fallback={<LoadingState />}><DockerPage /></Suspense>
      </main>
    );
  if (relative.startsWith("/apps/compose"))
    return (
      <main className="space-y-5">
        <AppsSwitch active="compose" onNavigate={onNavigate} />
        <Suspense fallback={<LoadingState />}><ComposePage hostId={hostIdFromPath(pathname)} /></Suspense>
      </main>
    );
  if (relative.startsWith("/apps/deployments"))
    return (
      <main className="space-y-5">
        <AppsSwitch active="deployments" onNavigate={onNavigate} />
        <Suspense fallback={<LoadingState />}><DeploymentsPage /></Suspense>
      </main>
    );
  // The original managed templates stay reachable at their own address.
  if (relative.startsWith("/apps/managed")) return <CatalogView onNavigate={onNavigate} />;
  // Choosing a host adds ?hostId= to the address; it is the same page.
  const page = relative.split("?")[0];
  if (page === "/apps" || page === "/apps/" || page === "")
    return (
      <main className="space-y-5">
        <AppsSwitch active="apps" onNavigate={onNavigate} />
        <SoftwareManagementPage scope="docker" />
      </main>
    );
  const templateMatch = relative.match(/^\/apps\/([^/]+)\/?$/);
  if (templateMatch)
    return (
      <TemplateView
        id={decodeURIComponent(templateMatch[1])}
        onNavigate={onNavigate}
      />
    );
  return <CatalogView onNavigate={onNavigate} />;
}

/** One place to install things: Docker apps or software directly on a server. */
type AppsTab = "apps" | "stacks" | "software" | "containers" | "compose" | "deployments";

export function AppsSwitch({ active, onNavigate }: { active: AppsTab; onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const hint = active === "apps"
    ? translate("applicationCenterPage.oneClickDockerApps")
    : active === "stacks"
      ? translate("applicationCenterPage.deployWholeStacksLnmp")
      : active === "containers"
        ? translate("applicationCenterPage.everyContainerOnThe")
      : active === "compose"
        ? translate("applicationCenterPage.runMultiContainerProjects")
        : active === "deployments"
          ? translate("applicationCenterPage.manifestDeploymentsWithRollback")
          : translate("applicationCenterPage.softwareInstalledDirectlyOn");
  return (
    <div className="space-y-2">
      <ModuleTabs<AppsTab> label={t("moduleTabs.apps")} value={active}
        onValueChange={(key) => onNavigate(key === "apps" ? "/apps" : `/apps/${key}`)}
        items={[
          { value: "apps", label: translate("applicationCenterPage.dockerApps") },
          { value: "stacks", label: translate("applicationCenterPage.stacksK8s") },
          { value: "software", label: translate("applicationCenterPage.serverSoftware") },
          { value: "containers", label: translate("applicationCenterPage.containers") },
          { value: "compose", label: "Compose" },
          { value: "deployments", label: translate("applicationCenterPage.manifests") },
        ]} />
      <p className="text-xs text-muted-foreground">{hint}</p>
    </div>
  );
}
