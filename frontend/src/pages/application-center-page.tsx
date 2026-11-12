// The application center: the catalog, installed apps, stacks, software,
// Compose and deployments, one tab each. The views live in pages/apps/.
import { Suspense, lazy } from "react";
import { Loader2 } from "lucide-react";
import { localize } from "@/i18n";
import { SoftwareManagementPage } from "@/pages/software-management-page";
import { appRelativePath, hostIdFromPath } from "@/app/routes";
import { InstanceView } from "@/pages/apps/instance-view";
import { InstalledView } from "@/pages/apps/installed-view";
import { CatalogView } from "@/pages/apps/catalog-view";
import { TemplateView } from "@/pages/apps/template-view";
import { PlainButton } from "@/components/ui/plain-button";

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
        <Suspense fallback={<Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />}><DockerPage /></Suspense>
      </main>
    );
  if (relative.startsWith("/apps/compose"))
    return (
      <main className="space-y-5">
        <AppsSwitch active="compose" onNavigate={onNavigate} />
        <Suspense fallback={<Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />}><ComposePage hostId={hostIdFromPath(pathname)} /></Suspense>
      </main>
    );
  if (relative.startsWith("/apps/deployments"))
    return (
      <main className="space-y-5">
        <AppsSwitch active="deployments" onNavigate={onNavigate} />
        <Suspense fallback={<Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />}><DeploymentsPage /></Suspense>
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
  const tab = (key: AppsTab, path: string, label: string) => (
    <PlainButton type="button" role="tab" aria-selected={active === key} onClick={() => onNavigate(path)} className={`h-9 shrink-0 rounded-md px-3 text-sm sm:px-4 ${active === key ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground"}`}>{label}</PlainButton>
  );
  const hint = active === "apps"
    ? localize("以 Docker 容器一键部署：建站、数据库、开发运维、AI 等应用，互不影响、删除干净。", "One-click Docker apps for sites, databases, dev-ops and AI: isolated and removed cleanly.")
    : active === "stacks"
      ? localize("一键部署整套运行环境（LNMP、LNTP、LNMG 等）和单节点 Kubernetes，装好即可访问。", "Deploy whole stacks (LNMP, LNTP, LNMG…) and single-node Kubernetes, ready to open.")
      : active === "containers"
        ? localize("服务器上正在运行的全部容器：启停、日志、终端、镜像、网络和卷。", "Every container on the server: start and stop, logs, shell, images, networks and volumes.")
      : active === "compose"
        ? localize("用自己的 docker-compose.yml 管理多容器项目：启动、停止、查看日志。", "Run multi-container projects from your own docker-compose.yml: start, stop, logs.")
        : active === "deployments"
          ? localize("按清单部署并可回滚：每一步的变更前状态都有记录。", "Manifest deployments with rollback: the state before each step is recorded.")
          : localize("直接安装在服务器上的软件：语言环境、Nginx、MySQL、Redis 等，多版本可共存。", "Software installed directly on a server: runtimes, Nginx, MySQL, Redis and more; versions coexist.");
  return (
    <div className="flex flex-wrap items-center gap-3">
      <div role="tablist" className="no-scrollbar inline-flex max-w-full gap-0.5 overflow-x-auto rounded-lg bg-muted p-0.5">
        {tab("apps", "/apps", localize("Docker 应用", "Docker apps"))}
        {tab("stacks", "/apps/stacks", localize("一键部署环境", "Stacks & K8s"))}
        {tab("software", "/apps/software", localize("服务器软件", "Server software"))}
        {tab("containers", "/apps/containers", localize("容器", "Containers"))}
        {tab("compose", "/apps/compose", "Compose")}
        {tab("deployments", "/apps/deployments", localize("清单部署", "Manifests"))}
      </div>
      <p className="text-xs text-muted-foreground">{hint}</p>
    </div>
  );
}
