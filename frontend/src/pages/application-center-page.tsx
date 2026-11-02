import { useConfirm } from "@/components/confirm-dialog";
import { useRemembered } from "@/lib/remembered";
import { Suspense, lazy, useEffect, useRef, useState } from "react";
import {
  AlertTriangle,
  ArchiveRestore,
  ArrowLeft,
  CheckCircle2,
  Copy,
  Download,
  ExternalLink,
  Loader2,
  PackageCheck,
  Play,
  RefreshCw,
  RotateCw,
  Search,
  ShieldCheck,
  Square,
  Trash2,
} from "lucide-react";
import { v8Api, type V8AppInstance, type V8AppTemplate } from "@/api/v8";
import { errorMessage, responseError } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n, localize } from "@/i18n";
import { useToast } from "@/components/ui/toast";
import { normalizeTaskProgress } from "@/lib/task-progress";
import { formatTimestamp } from "@/lib/formatters";
import { dockerFailure } from "@/pages/docker-failures";
import { PageHeader } from "@/components/page-header";
import { SoftwareManagementPage } from "@/pages/software-management-page";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Progress } from "@/components/ui/progress";
import { appRelativePath, hostIdFromPath } from "@/app/routes";

// Compose projects and the deployment list live under 应用 as tabs; they
// load only when opened.
const ComposePage = lazy(() => import("@/pages/compose-page").then((module) => ({ default: module.ComposePage })));
const DeploymentsPage = lazy(() => import("@/pages/deployments-page").then((module) => ({ default: module.DeploymentsPage })));
import { copyText as copyToClipboard } from "@/lib/clipboard";

type RecordValue = Record<string, unknown>;
const categories = ["", "web", "database", "cache", "storage", "tools"];

function record(value: unknown): RecordValue {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as RecordValue)
    : {};
}
function text(value: unknown, fallback = "") {
  return value === undefined || value === null ? fallback : String(value);
}
function list(value: unknown) {
  return Array.isArray(value) ? value.map((item) => text(item)) : [];
}
function categoryLabel(category: string, t: (key: string) => string) {
  return category ? t(`apps.${category}`) : t("apps.allCategories");
}
function statusVariant(
  value: string,
): "success" | "warning" | "danger" | "secondary" {
  if (["running", "healthy"].includes(value)) return "success";
  if (
    ["degraded", "installing", "updating", "rolling_back", "unknown"].includes(
      value,
    )
  )
    return "warning";
  if (["failed", "unhealthy"].includes(value)) return "danger";
  return "secondary";
}
function operationLabel(value: string) {
  const labels: Record<string, string> = {
    install: localize("安装", "Install"),
    update_config: localize("修改配置", "Change configuration"),
    upgrade: localize("升级", "Upgrade"),
    rollback: localize("回滚", "Roll back"),
    start: localize("启动", "Start"),
    stop: localize("停止", "Stop"),
    restart: localize("重启", "Restart"),
    uninstall: localize("卸载", "Uninstall"),
    uninstall_delete_data: localize("卸载并删除数据", "Uninstall and delete data"),
  };
  return labels[value] || value;
}

function appActionText(action: string, name: string) {
  switch (action) {
    case "start": return localize("启动 {name}。", "Start {name}.", { name });
    case "stop": return localize("停止 {name}，它提供的服务会中断，直到再次启动。数据会保留。", "Stop {name}. What it serves is down until it starts again. Its data is kept.", { name });
    case "restart": return localize("重启 {name}，它提供的服务会短暂中断。", "Restart {name}. What it serves is briefly down.", { name });
    case "upgrade": return localize("把 {name} 升级到最新版本，它提供的服务会短暂中断。", "Upgrade {name} to the latest version. What it serves is briefly down.", { name });
    case "rollback": return localize("把 {name} 回滚到上一个版本，它提供的服务会短暂中断。", "Roll {name} back to the previous version. What it serves is briefly down.", { name });
    default: return "";
  }
}

function statusLabel(value: string, t: (key: string) => string) {
  const plain: Record<string, string> = {
    removed: localize("已卸载", "Removed"),
    uninstalling: localize("卸载中", "Uninstalling"),
    success: localize("成功", "Succeeded"),
    completed: localize("成功", "Succeeded"),
    queued: localize("排队中", "Queued"),
    pending: localize("排队中", "Queued"),
    cancelled: localize("已取消", "Cancelled"),
    checking: localize("检查中", "Checking"),
    paused: localize("已暂停", "Paused"),
    rollback: localize("回滚中", "Rolling back"),
    cancelling: localize("取消中", "Cancelling"),
    rolling_back: localize("回滚中", "Rolling back"),
  };
  if (plain[value]) return plain[value];
  const key = {
    running: "apps.running",
    stopped: "apps.stopped",
    failed: "apps.failed",
    installing: "common.installing",
    updating: "apps.updating",
    rolling_back: "common.rollback",
    healthy: "apps.healthy",
    degraded: "apps.degraded",
    unhealthy: "apps.unhealthy",
    unknown: "common.unknown",
  }[value];
  return key ? t(key) : value;
}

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
type AppsTab = "apps" | "stacks" | "software" | "compose" | "deployments";

function AppsSwitch({ active, onNavigate }: { active: AppsTab; onNavigate: (path: string) => void }) {
  const tab = (key: AppsTab, path: string, label: string) => (
    <button type="button" role="tab" aria-selected={active === key} onClick={() => onNavigate(path)} className={`h-9 shrink-0 rounded-md px-3 text-sm sm:px-4 ${active === key ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground"}`}>{label}</button>
  );
  const hint = active === "apps"
    ? localize("以 Docker 容器一键部署：建站、数据库、开发运维、AI 等应用，互不影响、删除干净。", "One-click Docker apps for sites, databases, dev-ops and AI: isolated and removed cleanly.")
    : active === "stacks"
      ? localize("一键部署整套运行环境（LNMP、LNTP、LNMG 等）和单节点 Kubernetes，装好即可访问。", "Deploy whole stacks (LNMP, LNTP, LNMG…) and single-node Kubernetes, ready to open.")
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
        {tab("compose", "/apps/compose", "Compose")}
        {tab("deployments", "/apps/deployments", localize("清单部署", "Manifests"))}
      </div>
      <p className="text-xs text-muted-foreground">{hint}</p>
    </div>
  );
}

function CatalogView({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const [query, setQuery] = useRemembered("apps.query", "");
  const [category, setCategory] = useRemembered("apps.category", "");
  const catalog = useV8Query(
    (signal) =>
      v8Api.listAppTemplates({
        signal,
        query:
          query || category
            ? `?q=${encodeURIComponent(query)}&category=${encodeURIComponent(category)}`
            : "",
      }),
    [query, category],
    { passSignal: true, dedupKey: `app-catalog:${query}:${category}` },
  );
  return (
    <main className="space-y-5">
      <AppsSwitch active="apps" onNavigate={onNavigate} />
      <PageHeader
        title={t("apps.title")}
        description={t("apps.description")}
        actions={
          <>
            <Button
              variant="outline"
              size="sm"
              onClick={() => onNavigate("/apps/installed")}
            >
              <PackageCheck className="h-4 w-4" />
              {t("apps.installed")}
            </Button>
            <Button variant="ghost" size="sm" onClick={() => catalog.reload()}>
              <RefreshCw className="h-4 w-4" />
              {t("common.refresh")}
            </Button>
          </>
        }
      />
      <Card>
        <CardContent className="flex flex-col gap-3 p-4 md:flex-row">
          <label className="relative min-w-0 flex-1">
            <Search className="absolute left-3 top-2.5 h-4 w-4 text-muted-foreground" />
            <input
              aria-label={t("apps.searchPlaceholder")}
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t("apps.searchPlaceholder")}
              className="h-10 w-full rounded-md border bg-background pl-9 pr-3 text-sm outline-none focus:ring-2 focus:ring-ring"
            />
          </label>
          <div className="flex flex-wrap gap-2">
            {categories.map((item) => (
              <Button
                key={item || "all"}
                size="sm"
                variant={category === item ? "default" : "outline"}
                onClick={() => setCategory(item)}
              >
                {categoryLabel(item, t)}
              </Button>
            ))}
          </div>
        </CardContent>
      </Card>
      {catalog.loading && <LoadingState />}
      {catalog.error && (
        <ErrorState
          message={errorMessage(catalog.error, t)}
          onRetry={() => catalog.reload()}
        />
      )}
      {!catalog.loading &&
        !catalog.error &&
        !catalog.data?.templates.length && (
          <EmptyState title={t("apps.noTemplates")} />
        )}
      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
        {catalog.data?.templates.map((item) => (
          <Card key={item.id} className="flex flex-col">
            <CardHeader>
              <div className="flex items-start justify-between gap-3">
                <div>
                  <CardTitle>{item.name}</CardTitle>
                  <CardDescription className="mt-1">
                    {item.description}
                  </CardDescription>
                </div>
                <Badge variant="success">{t("apps.official")}</Badge>
              </div>
            </CardHeader>
            <CardContent className="mt-auto space-y-3">
              <div className="grid grid-cols-2 gap-2 text-xs text-muted-foreground">
                <span>
                  {t("common.version")}: {item.version}
                </span>
                <span>
                  {t("apps.runtime")}: {item.runtimeType}
                </span>
                <span>
                  {t("apps.instances")}: {item.installedCount}{" "}
                  {t("apps.instances")}
                </span>
                <span>{item.publisher}</span>
              </div>
              <Button
                className="w-full"
                variant="outline"
                onClick={() =>
                  onNavigate(`/apps/${encodeURIComponent(item.id)}`)
                }
              >
                {t("apps.detailHint")}
                <ExternalLink className="h-4 w-4" />
              </Button>
            </CardContent>
          </Card>
        ))}
      </div>
    </main>
  );
}

function TemplateView({
  id,
  onNavigate,
}: {
  id: string;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [hostId, setHostId] = useState("");
  const [instanceName, setInstanceName] = useState("");
  const operationLock = useRef(false);
  const currentInputs = useRef("");
  const [preflightInputs, setPreflightInputs] = useState("");
  const [operationError, setOperationError] = useState("");
  const [values, setValues] = useState<Record<string, string>>({});
  const [ports, setPorts] = useState<Record<string, string>>({});
  const [volumes, setVolumes] = useState<Record<string, string>>({});
  const [preflight, setPreflight] = useState<RecordValue>();
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [step, setStep] = useState(1);
  const template = useV8Query(
    (signal) => v8Api.getAppTemplate(id, { signal }),
    [id],
    { passSignal: true, dedupKey: `app-template:${id}` },
  );
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], {
    passSignal: true,
    dedupKey: "hosts-list",
  });
  const selectedHost = hosts.data?.hosts.find((host) => host.id === hostId);
  const directHost = ["direct", "agent"].includes(
    String(selectedHost?.connectionMode || "").toLowerCase(),
  );
  const item = template.data?.template;
  const fields = [...(item?.variables || []), ...(item?.secrets || [])].map(
    record,
  );
  const steps = [
    t("apps.stepApplication"),
    t("apps.stepHostPreflight"),
    t("apps.stepConfirm"),
  ];
  const checks = Array.isArray(preflight?.checks)
    ? preflight.checks.map(record)
    : [];
  const preflightBlocked =
    preflight?.canInstall === false || preflight?.status === "BLOCKED";
  const portPayload = Object.fromEntries(
    (item?.ports || []).map((port) => {
      const value = record(port);
      return [
        text(value.name),
        ports[text(value.name)] || text(value.defaultPort),
      ];
    }),
  );
  const volumePayload = directHost
    ? {}
    : Object.fromEntries(
        (item?.volumes || []).map((volume) => {
          const value = record(volume);
          return [
            text(value.name),
            volumes[text(value.name)] || text(value.defaultPath),
          ];
        }),
      );
  const inputIdentity = JSON.stringify({id, hostId, ports: portPayload, volumes: volumePayload, values});
  currentInputs.current = inputIdentity;
  const preflightReady = Boolean(preflight && preflightInputs === inputIdentity && preflight.canInstall === true && !preflightBlocked);
  async function runPreflight() {
    if (!item || !hostId || operationLock.current) return;
    operationLock.current = true;
    const identity = inputIdentity;
    setBusy(true);
    setOperationError("");
    try {
      const response = await v8Api.preflightApp({
        templateId: item.id,
        hostId,
        ports: portPayload,
      });
      if (response.success !== true) throw responseError(response, t);
      if (currentInputs.current !== identity) return;
      setPreflight(record(response.preflight));
      setPreflightInputs(identity);
    } catch (error) {
      if (currentInputs.current === identity) setOperationError(errorMessage(error, t));
      toast(
        errorMessage(error, t),
        t("apps.preflight"),
      );
    } finally {
      operationLock.current = false;
      setBusy(false);
    }
  }
  async function install() {
    if (!item || !hostId || operationLock.current || !preflightReady || !instanceName.trim() || instanceName.trim().length > 64) return;
    const missing = fields.find((field) => field.required === true && !text(field.default) && !values[text(field.key)]);
    if (missing) {
      setOperationError(localize("请先在第 2 步填写：{name}", "Fill this in on step 2 first: {name}", { name: text(missing.label, text(missing.key)) }));
      return;
    }
    operationLock.current = true;
    setBusy(true);
    setOperationError("");
    try {
      const response = await v8Api.installApp({
        templateId: item.id,
        hostId,
        name: instanceName.trim(),
        values,
        ports: portPayload,
        volumes: volumePayload,
        confirm: true,
      });
      if (response.success !== true) throw responseError(response, t);
      setConfirmOpen(false);
      toast(t("common.actionSubmitted"), t("apps.install"));
      onNavigate(`/apps/instances/${encodeURIComponent(response.instance.id)}`);
    } catch (error) {
      setOperationError(errorMessage(error, t));
      toast(
        errorMessage(error, t),
        t("apps.install"),
      );
    } finally {
      operationLock.current = false;
      setBusy(false);
    }
  }
  if (template.loading) return <LoadingState />;
  if (template.error || !item)
    return (
      <ErrorState
        message={template.error ? errorMessage(template.error, t) : t("common.notFound")}
        onRetry={() => template.reload()}
      />
    );
  return (
    <main className="space-y-5">
      <PageHeader
        title={item.name}
        description={item.description}
        actions={
          <Button variant="ghost" onClick={() => onNavigate("/apps")}>
            <ArrowLeft className="h-4 w-4" />
            {t("apps.catalog")}
          </Button>
        }
      />
      <nav
        aria-label={t("apps.install")}
        className="grid grid-cols-1 gap-2 sm:grid-cols-3"
      >
        {steps.map((label, index) => (
          <button
            key={label}
            type="button"
            aria-current={step === index + 1 ? "step" : undefined}
            onClick={() => setStep(index + 1)}
            className={`rounded-md border px-3 py-2 text-left text-xs ${step === index + 1 ? "border-primary bg-primary/10 font-semibold" : "text-muted-foreground"}`}
          >
            <span className="mr-1">{index + 1}.</span>
            {label}
          </button>
        ))}
      </nav>
      {step === 1 && (
        <Card>
          <CardHeader>
            <CardTitle>{t("apps.requirements")}</CardTitle>
          </CardHeader>
          <CardContent className="grid gap-4 sm:grid-cols-2">
            <Info label={t("apps.runtime")} value={item.runtimeType} />
            <Info
              label={t("common.version")}
              value={text(
                item.versions?.[0] && record(item.versions[0]).version,
              )}
            />
            <Info
              label={t("apps.resources")}
              value={`${item.minimumResources.cpu} · ${item.minimumResources.memory} · ${item.minimumResources.disk}`}
            />
            <Info
              label={t("apps.ports")}
              value={
                item.ports.map((port) => text(record(port).name)).join(", ") ||
                t("common.none")
              }
            />
            <Info
              label={t("apps.volumes")}
              value={
                item.volumes
                  .map((volume) => text(record(volume).containerPath))
                  .join(", ") || t("common.none")
              }
            />
          </CardContent>
        </Card>
      )}
      {step === 2 && (
        <Card>
          <CardHeader>
            <CardTitle>{t("apps.stepHostPreflight")}</CardTitle>
            <CardDescription>{t("apps.installDescription")}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <label className="block space-y-1.5"><span className="text-sm font-medium">{localize("实例名称", "Instance name")}</span><input aria-label={localize("实例名称", "Instance name")} value={instanceName} maxLength={64} disabled={busy} onChange={event => setInstanceName(event.target.value)} placeholder={item.slug ? `my-${item.slug}` : ""} className="h-10 w-full rounded-md border bg-background px-3 text-sm" /><span className="text-xs text-muted-foreground">{localize("为本次实例使用独立名称；模板名称不是实例身份。", "Use a distinct name for this instance; the template name is not its identity.")}</span></label>
            <label className="block space-y-1.5">
              <span className="text-sm font-medium">{t("apps.host")}</span>
              <select
                value={hostId}
                onChange={(event) => {
                  setHostId(event.target.value);
                  setVolumes({});
                  setPreflight(undefined);
                }}
                className="h-10 w-full rounded-md border bg-background px-3 text-sm"
                aria-label={t("apps.chooseHost")}
              >
                <option value="">{t("apps.chooseHost")}</option>
                {hosts.data?.hosts.map((host) => (
                  <option key={host.id} value={host.id}>
                    {host.name} · {host.address}
                  </option>
                ))}
              </select>
              {!hosts.loading && !hosts.error && !hosts.data?.hosts.length && (
                <span className="mt-2 block text-sm text-muted-foreground">{t("apps.noHosts")}</span>
              )}
            </label>
            <Button
              variant="outline"
              disabled={!hostId || busy}
              onClick={runPreflight}
            >
              {busy ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <ShieldCheck className="h-4 w-4" />
              )}
              {t("apps.preflight")}
            </Button>
            {preflight && preflightInputs === inputIdentity && <PreflightPanel value={preflight} checks={checks} />}
            {operationError && <p role="alert" className="text-sm text-destructive">{operationError}{localize("；输入已保留，请核对原因后重新预检。", "; your input is kept. Check the reason and run the preflight again.")}</p>}
            <details open={fields.some((field) => field.required === true && !text(field.default))} className="rounded-lg border p-3">
              <summary className="cursor-pointer text-sm font-medium">{t("apps.advancedSettings")}</summary>
              <div className="mt-4 space-y-5">
                <div className="space-y-3">
                  <h3 className="text-sm font-medium">{t("apps.configuration")}</h3>
                  {fields.some((field) => ["password", "secret", "token"].includes(text(field.type))) && <p className="text-xs text-muted-foreground">{t("apps.secretNeverShown")}</p>}
                  {fields.length ? fields.map((field) => (
                    <label key={text(field.key)} className="block space-y-1.5">
                      <span className="text-sm font-medium">
                        {text(field.label, text(field.key))}{field.required ? " *" : ""}
                      </span>
                      {field.type === "enum" ? (
                        <select
                          value={values[text(field.key)] || ""}
                          onChange={(event) => setValues((current) => ({ ...current, [text(field.key)]: event.target.value }))}
                          className="h-10 w-full rounded-md border bg-background px-3 text-sm"
                        >
                          <option value="">{t("common.choose")}</option>
                          {list(field.options).map((option) => <option key={option}>{option}</option>)}
                        </select>
                      ) : (
                        <input
                          type={["password", "secret", "token"].includes(text(field.type)) ? "password" : "text"}
                          value={values[text(field.key)] || ""}
                          onChange={(event) => setValues((current) => ({ ...current, [text(field.key)]: event.target.value }))}
                          placeholder={["password", "secret", "token"].includes(text(field.type)) ? localize("设置一个密码", "Set a password") : text(field.default)}
                          className="h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring"
                        />
                      )}
                    </label>
                  )) : <p className="text-sm text-muted-foreground">{t("common.noData")}</p>}
                </div>
                <div className="space-y-3">
                  <h3 className="text-sm font-medium">{t("apps.resources")}</h3>
                  <p className="text-xs text-muted-foreground">{t("apps.volumeSafety")}</p>
                  <div className="grid gap-4 sm:grid-cols-2">
                    {item.ports.map((port) => {
                      const value = record(port);
                      const key = text(value.name);
                      return <label key={key} className="block space-y-1.5">
                        <span className="text-sm font-medium">{text(value.description, key)}</span>
                        <input inputMode="numeric" value={ports[key] || ""} placeholder={text(value.defaultPort)} onChange={(event) => { setPorts((current) => ({ ...current, [key]: event.target.value })); setPreflight(undefined); }} className="h-10 w-full rounded-md border bg-background px-3 text-sm" />
                      </label>;
                    })}
                    {directHost ? (
                      <p className="text-sm text-muted-foreground sm:col-span-2">
                        {t("apps.directManagedData")}
                      </p>
                    ) : item.volumes.map((volume) => {
                      const value = record(volume);
                      const key = text(value.name);
                      return <label key={key} className="block space-y-1.5">
                        <span className="text-sm font-medium">{key}</span>
                        <input value={volumes[key] || ""} placeholder={text(value.defaultPath)} onChange={(event) => { setVolumes((current) => ({ ...current, [key]: event.target.value })); setPreflight(undefined); }} className="h-10 w-full rounded-md border bg-background px-3 text-sm" />
                      </label>;
                    })}
                  </div>
                </div>
              </div>
            </details>
          </CardContent>
        </Card>
      )}
      {step === 3 && (
        <Card>
          <CardHeader>
            <CardTitle>{t("apps.confirmInstall")}</CardTitle>
            <CardDescription>{t("apps.installDescription")}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-3 text-sm">
            <Info
              label={t("apps.host")}
              value={
                hosts.data?.hosts.find((host) => host.id === hostId)?.name ||
                t("apps.chooseHost")
              }
            />
            <Info
              label={t("common.version")}
              value={text(
                item.versions?.[0] && record(item.versions[0]).version,
              )}
            />
            <Info
              label={t("apps.ports")}
              value={
                Object.entries(portPayload)
                  .map(([key, value]) => `${key}: ${value}`)
                  .join(", ") || t("common.none")
              }
            />
            <Info
              label={t("apps.volumes")}
              value={
                Object.entries(volumePayload)
                  .map(([key, value]) => `${key}: ${value}`)
                  .join(", ") || localize("面板管理的独立目录", "A separate directory managed by the panel")
              }
            />
            <p className="text-xs text-muted-foreground">
              {t("apps.secretNeverShown")}
            </p>
            {preflight && preflightInputs === inputIdentity && <PreflightPanel value={preflight} checks={checks} />}
          </CardContent>
        </Card>
      )}
      <div className="flex flex-wrap justify-between gap-2">
        <Button
          variant="outline"
          disabled={step === 1}
          onClick={() => setStep((current) => Math.max(1, current - 1))}
        >
          {t("apps.previous")}
        </Button>
        {step < 3 ? (
          <Button
            disabled={
              step === 2 && (!hostId || busy || Boolean(preflight && preflightBlocked))
            }
            onClick={() => {
              if (step === 2 && !preflight) void runPreflight();
              else setStep((current) => Math.min(3, current + 1));
            }}
          >
            {t("apps.next")}
          </Button>
        ) : (
          <Button
            disabled={!hostId || !preflightReady || !instanceName.trim() || busy}
            onClick={() => setConfirmOpen(true)}
          >
            {t("apps.install")}
          </Button>
        )}
      </div>
      <Dialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("apps.confirmInstall")}</DialogTitle>
            <DialogDescription>
              {t("apps.installDescription")}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2 rounded-lg bg-muted p-3 text-sm">
            <Info label={t("apps.instance")} value={instanceName.trim()} />
            <Info
              label={t("apps.host")}
              value={
                hosts.data?.hosts.find((host) => host.id === hostId)?.name ||
                hostId
              }
            />
            <Info
              label={t("apps.ports")}
              value={Object.entries(portPayload)
                .map(([key, value]) => `${key}: ${value}`)
                .join(", ")}
            />
            <Info
              label={t("apps.volumes")}
              value={Object.entries(volumePayload)
                .map(([key, value]) => `${key}: ${value}`)
                .join(", ") || localize("面板管理的独立目录", "A separate directory managed by the panel")}
            />
            <p className="pt-2 text-xs text-muted-foreground">
              {t("apps.secretNeverShown")}
            </p>
          </div>
          {operationError && <p role="alert" className="text-sm text-destructive">{operationError}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setConfirmOpen(false)}>
              {t("common.cancel")}
            </Button>
            <Button disabled={busy} onClick={install}>
              {busy ? <Loader2 className="h-4 w-4 animate-spin" /> : null}
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </main>
  );
}

function InstalledView({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const [hostId, setHostId] = useState("");
  const [status, setStatus] = useState("");
  const [category, setCategory] = useState("");
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], {
    passSignal: true,
    dedupKey: "hosts-list",
  });
  const query = new URLSearchParams();
  if (hostId) query.set("hostId", hostId);
  if (status) query.set("status", status);
  if (category) query.set("category", category);
  const queryString = query.toString();
  const instances = useV8Query(
    (signal) =>
      v8Api.listAppInstances({
        signal,
        query: queryString ? `?${queryString}` : "",
      }),
    [hostId, status, category],
    {
      passSignal: true,
      dedupKey: `app-instances:${hostId}:${status}:${category}`,
    },
  );
  const visibleInstances = (instances.data?.instances || []).filter((item) => status === "removed" || item.status !== "removed");
  return (
    <main className="space-y-5">
      <PageHeader
        title={t("apps.installed")}
        description={t("apps.description")}
        actions={
          <Button variant="outline" onClick={() => onNavigate("/apps")}>
            <PackageCheck className="h-4 w-4" />
            {t("apps.catalog")}
          </Button>
        }
      />
      <Card>
        <CardContent className="flex flex-wrap gap-3 p-4">
          <select
            aria-label={t("apps.host")}
            value={hostId}
            onChange={(event) => setHostId(event.target.value)}
            className="h-10 min-w-48 rounded-md border bg-background px-3 text-sm"
          >
            <option value="">{t("apps.allHosts")}</option>
            {hosts.data?.hosts.map((host) => (
              <option key={host.id} value={host.id}>
                {host.name}
              </option>
            ))}
          </select>
          <select
            aria-label={t("apps.status")}
            value={status}
            onChange={(event) => setStatus(event.target.value)}
            className="h-10 min-w-40 rounded-md border bg-background px-3 text-sm"
          >
            <option value="">{t("apps.allStatuses")}</option>
            <option value="running">{t("apps.running")}</option>
            <option value="stopped">{t("apps.stopped")}</option>
            <option value="failed">{t("apps.failed")}</option>
            <option value="removed">{localize("已卸载", "Removed")}</option>
          </select>
          <select
            aria-label={t("apps.category")}
            value={category}
            onChange={(event) => setCategory(event.target.value)}
            className="h-10 min-w-40 rounded-md border bg-background px-3 text-sm"
          >
            {categories.map((value) => (
              <option key={value || "all"} value={value}>
                {categoryLabel(value, t)}
              </option>
            ))}
          </select>
        </CardContent>
      </Card>
      {instances.loading && <LoadingState />}
      {instances.error && (
        <ErrorState
          message={errorMessage(instances.error, t)}
          onRetry={() => instances.reload()}
        />
      )}
      {!instances.loading &&
        !instances.error &&
        !visibleInstances.length && (
          <EmptyState title={t("apps.noInstances")} />
        )}
      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
        {visibleInstances.map((item) => (
          <InstanceCard
            key={item.id}
            item={item}
            onOpen={() =>
              onNavigate(`/apps/instances/${encodeURIComponent(item.id)}`)
            }
          />
        ))}
      </div>
    </main>
  );
}

function InstanceView({
  id,
  onNavigate,
}: {
  id: string;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [actionBusy, setActionBusy] = useState("");
  const actionLock = useRef(false);
  const [actionError, setActionError] = useState("");
  const [logQuery, setLogQuery] = useState("");
  const [uninstallOpen, setUninstallOpen] = useState(false);
  const [deleteData, setDeleteData] = useState(false);
  const [pendingAction, setPendingAction] = useState("");
  const instance = useV8Query(
    (signal) => v8Api.getAppInstance(id, { signal }),
    [id],
    { passSignal: true, dedupKey: `app-instance:${id}` },
  );
  const item = instance.data?.instance;
  const task = useV8Query(
    (signal) =>
      item?.deploymentTaskId
        ? v8Api.getDeployment(item.deploymentTaskId, { signal })
        : Promise.resolve(undefined),
    [item?.deploymentTaskId],
    {
      enabled: Boolean(item?.deploymentTaskId),
      passSignal: true,
      dedupKey: item?.deploymentTaskId
        ? `app-task:${item.deploymentTaskId}`
        : undefined,
    },
  );
  const template = useV8Query(
    (signal) =>
      item?.templateId
        ? v8Api.getAppTemplate(item.templateId, { signal })
        : Promise.resolve(undefined),
    [item?.templateId],
    {
      enabled: Boolean(item?.templateId),
      passSignal: true,
      dedupKey: item?.templateId
        ? `app-instance-template:${item.templateId}`
        : undefined,
    },
  );
  const logs = useV8Query(
    (signal) => v8Api.getAppLogs(id, { signal, query: "?tail=500" }),
    [id],
    { passSignal: true, dedupKey: `app-logs:${id}` },
  );
  const history = useV8Query(
    (signal) => v8Api.listAppDeployments(id, { signal }),
    [id],
    { passSignal: true, dedupKey: `app-deployments:${id}` },
  );
  const latestAction = history.data?.deployments?.find((entry) =>
    ["start", "stop", "restart", "uninstall", "uninstall_delete_data"].includes(text(record(entry).operation)),
  );
  const actionTaskId = text(record(latestAction).taskId);
  const actionTask = useV8Query(
    (signal) =>
      actionTaskId
        ? v8Api.getTask(actionTaskId, { signal })
        : Promise.resolve(undefined),
    [actionTaskId],
    {
      enabled: Boolean(actionTaskId),
      passSignal: true,
      dedupKey: actionTaskId ? `app-action-task:${actionTaskId}` : undefined,
    },
  );
  const actionTaskStatus = text(actionTask.data?.task?.status).toLowerCase();
  const actionTaskPending = ["pending", "queued", "running", "paused", "cancelling"].includes(
    actionTaskStatus,
  );
  const settledAction = actionTaskStatus && !actionTaskPending ? `${actionTaskId}:${actionTaskStatus}` : "";
  useEffect(() => {
    if (!settledAction) return;
    void instance.reload();
    void history.reload();
  }, [settledAction]);
  const instanceHosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], {
    passSignal: true,
    dedupKey: "hosts-list",
  });
  const installTaskStatus = text(task.data?.task?.status).toLowerCase();
  const installTaskPending = [
    "pending",
    "queued",
    "checking",
    "running",
    "paused",
    "rollback",
    "cancelling",
  ].includes(installTaskStatus);
  useEffect(() => {
    if (!item) return;
    const instancePending = ["installing", "updating", "rolling_back", "uninstalling"].includes(
      item.status,
    );
    if (!instancePending && !installTaskPending && !actionTaskPending) return;
    const timer = window.setInterval(() => {
      void instance.reload();
      if (item.deploymentTaskId) void task.reload();
      if (actionTaskId) void actionTask.reload();
      void history.reload();
    }, 3000);
    return () => window.clearInterval(timer);
  }, [item?.status, item?.deploymentTaskId, actionTaskId, installTaskPending, actionTaskPending]);
  async function action(value: string) {
    if (!item || actionLock.current || actionTaskPending || installTaskPending) return;
    actionLock.current = true;
    setActionError("");
    setActionBusy(value);
    try {
      const response = await v8Api.appAction(id, {
        action: value,
        confirm: true,
      });
      if (response.success !== true) throw responseError(response, t);
      toast(t("common.actionSubmitted"), t("apps.actions"));
      await instance.reload();
      await history.reload();
    } catch (error) {
      setActionError(errorMessage(error, t));
      toast(
        errorMessage(error, t),
        t("apps.actions"),
      );
      await instance.reload();
    } finally {
      actionLock.current = false;
      setActionBusy("");
    }
  }
  async function uninstall() {
    if (!item || actionLock.current || actionTaskPending || installTaskPending) return;
    actionLock.current = true;
    setActionError("");
    setActionBusy("uninstall");
    try {
      const response = await v8Api.uninstallApp(id, {
        confirm: true,
        deleteData,
        deleteDataConfirm: deleteData,
      });
      if (response.success !== true) throw responseError(response, t);
      setUninstallOpen(false);
      setDeleteData(false);
      toast(t("common.actionSubmitted"), t("apps.uninstall"));
      await instance.reload();
    } catch (error) {
      setActionError(errorMessage(error, t));
      toast(
        errorMessage(error, t),
        t("apps.uninstall"),
      );
    } finally {
      actionLock.current = false;
      setActionBusy("");
    }
  }
  async function rollback() {
    if (!item || actionLock.current || actionTaskPending || installTaskPending) return;
    actionLock.current = true;
    setActionError("");
    setActionBusy("rollback");
    try {
      const response = await v8Api.rollbackApp(id, { confirm: true });
      if (response.success !== true) throw responseError(response, t);
      toast(t("common.actionSubmitted"), t("apps.rollback"));
      await instance.reload();
    } catch (error) {
      setActionError(errorMessage(error, t));
      toast(
        errorMessage(error, t),
        t("apps.rollback"),
      );
    } finally {
      actionLock.current = false;
      setActionBusy("");
    }
  }
  async function upgrade() {
    if (!item || actionLock.current || actionTaskPending || installTaskPending) return;
    actionLock.current = true;
    setActionError("");
    setActionBusy("upgrade");
    try {
      const response = await v8Api.upgradeApp(id, { confirm: true });
      if (response.success !== true) throw responseError(response, t);
      toast(t("common.actionSubmitted"), t("apps.upgrade"));
      await instance.reload();
    } catch (error) {
      setActionError(errorMessage(error, t));
      toast(
        errorMessage(error, t),
        t("apps.upgrade"),
      );
    } finally {
      actionLock.current = false;
      setActionBusy("");
    }
  }
  async function confirmPendingAction() {
    const value = pendingAction;
    setPendingAction("");
    if (value === "rollback") await rollback();
    else if (value === "upgrade") await upgrade();
    else if (value) await action(value);
  }
  function download() {
    const blob = new Blob([(logs.data?.logs || []).join("\n")], {
      type: "text/plain;charset=utf-8",
    });
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = `${item?.name || "app"}-logs.txt`;
    anchor.click();
    URL.revokeObjectURL(url);
  }
  if (instance.loading) return <LoadingState />;
  if (instance.error || !item)
    return (
      <ErrorState
        message={instance.error ? errorMessage(instance.error, t) : t("common.notFound")}
        onRetry={() => instance.reload()}
      />
    );
  const filteredLogs = (logs.data?.logs || []).filter((line) =>
    line.toLowerCase().includes(logQuery.toLowerCase()),
  );
  const progress = normalizeTaskProgress(task.data?.task?.progress);
  const removed = item.status === "removed";
  const dataDeleted = (history.data?.deployments || []).some((entry) => text(record(entry).operation) === "uninstall_delete_data" && ["success", "completed"].includes(text(record(entry).status)));
  const hostName = instanceHosts.data?.hosts.find((host) => host.id === item.hostId)?.name || item.hostId;
  // Nothing can be started or stopped while it is still being put in place.
  const busyStatus = ["installing", "updating", "rolling_back", "uninstalling"].includes(item.status);
  const actionTaskError = actionTaskStatus === "failed" ? text(actionTask.data?.task?.errorMessage) || text(actionTask.data?.task?.message) : "";
  return (
    <main className="space-y-5">
      <PageHeader
        title={item.name}
        description={t("apps.instanceDescription")}
        actions={
          <Button variant="ghost" onClick={() => onNavigate("/apps/installed")}>
            <ArrowLeft className="h-4 w-4" />
            {t("apps.installed")}
          </Button>
        }
      />
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <Metric
          label={t("apps.status")}
          value={statusLabel(item.status, t)}
          variant={statusVariant(item.status)}
        />
        <Metric
          label={t("apps.healthStatus")}
          value={statusLabel(text(item.health?.status, "unknown"), t)}
          variant={statusVariant(text(item.health?.status, "unknown"))}
        />
        <Metric label={t("apps.host")} value={hostName} />
        <Metric label={t("common.version")} value={item.templateVersion} />
      </div>
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <CardTitle>{t("apps.actions")}</CardTitle>
              {removed && <CardDescription>{dataDeleted ? localize("应用和数据都已删除。", "The app and its data are gone.") : localize("应用已卸载，数据还保留在主机上。", "The app is uninstalled. Its data is still on the host.")}</CardDescription>}
            </div>
            <div className="flex flex-wrap gap-2">
              {!removed && <>
              <Button
                size="sm"
                disabled={Boolean(actionBusy) || actionTaskPending || busyStatus || item.status === "running"}
                onClick={() => setPendingAction("start")}
              >
                <Play className="h-4 w-4" />
                {t("apps.start")}
              </Button>
              <Button
                size="sm"
                variant="outline"
                disabled={Boolean(actionBusy) || actionTaskPending || busyStatus || item.status === "stopped"}
                onClick={() => setPendingAction("restart")}
              >
                <RotateCw className="h-4 w-4" />
                {t("apps.restart")}
              </Button>
              <Button
                size="sm"
                variant="outline"
                disabled={Boolean(actionBusy) || actionTaskPending || busyStatus || item.status === "stopped"}
                onClick={() => setPendingAction("stop")}
              >
                <Square className="h-4 w-4" />
                {t("apps.stop")}
              </Button>
              {text(
                template.data?.template.versions?.[0] &&
                  record(template.data.template.versions[0]).version,
              ) !== item.templateVersion && (
                <Button
                  size="sm"
                  variant="outline"
                  disabled={Boolean(actionBusy) || actionTaskPending}
                  onClick={() => setPendingAction("upgrade")}
                >
                  <RefreshCw className="h-4 w-4" />
                  {t("apps.upgrade")}
                </Button>
              )}
              {item.status === "failed" && (
                <Button
                  size="sm"
                  variant="outline"
                  disabled={Boolean(actionBusy) || actionTaskPending}
                  onClick={() => setPendingAction("rollback")}
                >
                  <RotateCw className="h-4 w-4" />
                  {t("apps.rollback")}
                </Button>
              )}
              </>}
              {!(removed && dataDeleted) && (
                <Button
                  size="sm"
                  variant="destructive"
                  disabled={Boolean(actionBusy) || actionTaskPending}
                  onClick={() => { setDeleteData(removed); setUninstallOpen(true); }}
                >
                  <Trash2 className="h-4 w-4" />
                  {removed ? localize("删除保留的数据", "Delete the kept data") : t("apps.uninstall")}
                </Button>
              )}
              {!removed && (
                <Button
                  size="sm"
                  variant="outline"
                  disabled={Boolean(actionBusy) || actionTaskPending}
                  onClick={() => onNavigate(`/backups?applicationInstanceId=${encodeURIComponent(item.id)}`)}
                >
                  <ArchiveRestore className="h-4 w-4" />
                  {t("nav.backups.label")}
                </Button>
              )}
            </div>
          </div>
        </CardHeader>
        <CardContent>
          {task.data?.task && (installTaskPending || installTaskStatus === "failed") && (
            <div className="space-y-2">
              <div className="flex justify-between text-sm">
                <span>{t("apps.deploymentTask")}</span>
                <span>
                  {progress === undefined
                    ? t("apps.progressUnavailable")
                    : `${progress}%`}
                </span>
              </div>
              <Progress value={progress} />
            </div>
          )}
          {actionTask.data?.task && (actionTaskPending || actionTaskStatus === "failed") && (
            <div className="space-y-2 rounded-md border p-3">
              <div className="text-sm">
                {operationLabel(text(record(latestAction).operation))} · {statusLabel(actionTaskStatus, t)}
              </div>
              {Number.isFinite(Number(actionTask.data.task.progress)) && (
                <Progress value={normalizeTaskProgress(actionTask.data.task.progress)} />
              )}
              {actionTaskError && <p className="text-sm text-destructive">{dockerFailure(actionTaskError)}</p>}
            </div>
          )}
        </CardContent>
      </Card>
      {!removed && <ConfigurationCard instance={item} onUpdated={() => instance.reload()} />}
      <div className="grid gap-5 xl:grid-cols-2">
        <Card>
          <CardHeader>
            <div className="flex items-center justify-between gap-2">
              <div>
                <CardTitle>{t("apps.logs")}</CardTitle>
              </div>
              <div className="flex gap-1">
                <Button size="sm" variant="ghost" onClick={() => logs.reload()}>
                  <RefreshCw className="h-4 w-4" />
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() =>
                    copyToClipboard(filteredLogs.join("\n"))
                  }
                >
                  <Copy className="h-4 w-4" />
                </Button>
                <Button size="sm" variant="ghost" onClick={download}>
                  <Download className="h-4 w-4" />
                </Button>
              </div>
            </div>
          </CardHeader>
          <CardContent className="space-y-3">
            <input
              value={logQuery}
              onChange={(event) => setLogQuery(event.target.value)}
              placeholder={t("common.search")}
              className="h-9 w-full rounded-md border bg-background px-3 text-sm"
            />
            {logs.error ? (
              <p className="text-sm text-muted-foreground">
                {errorMessage(logs.error, t)}
              </p>
            ) : (
              <pre className="max-h-80 overflow-auto rounded-lg border bg-muted/40 p-3 text-xs leading-5 text-foreground">
                {filteredLogs.join("\n") || t("common.noData")}
              </pre>
            )}
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle>{t("apps.history")}</CardTitle>
          </CardHeader>
          <CardContent className="space-y-2">
            {history.data?.deployments?.length ? (
              history.data.deployments.map((entry, index) => {
                const value = record(entry);
                return (
                  <div
                    key={text(value.id, String(index))}
                    className="flex items-center justify-between gap-3 rounded-md border p-3 text-sm"
                  >
                    <span>
                      {operationLabel(text(value.operation))} ·{" "}
                      {statusLabel(text(value.status), t)}
                    </span>
                    <span className="text-xs text-muted-foreground">
                      {formatTimestamp(value.createdAt)}
                    </span>
                  </div>
                );
              })
            ) : (
              <p className="text-sm text-muted-foreground">
                {t("common.noData")}
              </p>
            )}
          </CardContent>
        </Card>
      </div>
      <Dialog
        open={Boolean(pendingAction)}
        onOpenChange={(open) => !open && setPendingAction("")}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.confirmAction")}</DialogTitle>
            <DialogDescription>{appActionText(pendingAction, item.name)}</DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingAction("")}>
              {t("common.cancel")}
            </Button>
            <Button
              disabled={Boolean(actionBusy)}
              onClick={() => void confirmPendingAction()}
            >
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
      {actionError && <p role="alert" className="text-sm text-destructive">{actionError}{localize("。先刷新原实例和关联任务，核对是否已执行；不要重复提交结果不明的操作。", ". Refresh the instance and its tasks to see whether it ran; do not resubmit an operation with an unknown result.")}</p>}
      <Dialog open={uninstallOpen} onOpenChange={setUninstallOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{removed ? localize("删除保留的数据", "Delete the kept data") : t("apps.uninstallConfirm")}</DialogTitle>
            <DialogDescription>{removed ? t("apps.deleteDataWarning") : localize("容器会被删除，占用的端口会释放。", "The containers are removed and their ports are freed.")}</DialogDescription>
          </DialogHeader>
          <div className="space-y-3 text-sm">
            <Info label={t("apps.instance")} value={item.name} />
            <Info label={t("apps.host")} value={hostName} />
            {!removed && <>
            <label className="flex items-start gap-2 rounded-md border p-3">
              <input
                type="radio"
                name="app-data-retention"
                checked={!deleteData}
                onChange={() => setDeleteData(false)}
              />
              <span>{t("apps.retainData")}</span>
            </label>
            <label className="flex items-start gap-2 rounded-md border border-destructive/50 p-3">
              <input
                type="radio"
                name="app-data-retention"
                checked={deleteData}
                onChange={() => setDeleteData(true)}
              />
              <span>
                <span className="block font-medium">
                  {t("apps.deleteData")}
                </span>
                <span className="block text-xs text-muted-foreground">
                  {t("apps.deleteDataWarning")}
                </span>
              </span>
            </label>
            </>}
          </div>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setUninstallOpen(false)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              disabled={Boolean(actionBusy)}
              onClick={uninstall}
            >
              {actionBusy === "uninstall" ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : null}
              {removed ? localize("删除数据", "Delete data") : t("apps.uninstall")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </main>
  );
}

function ConfigurationCard({
  instance,
  onUpdated,
}: {
  instance: V8AppInstance;
  onUpdated: () => void;
}) {
  const [confirm, confirmDialog] = useConfirm();
  const { t } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  const current = record(instance.configuration);
  const publicValues = record(current.values);
  const secretKeys = list(current.secretKeys);
  const [values, setValues] = useState<Record<string, string>>(() =>
    Object.fromEntries(
      Object.entries(publicValues).map(([key, value]) => [key, text(value)]),
    ),
  );
  const [ports, setPorts] = useState<Record<string, string>>(() =>
    Object.fromEntries(
      (instance.ports || []).map((value) => {
        const item = record(value);
        return [text(item.name), text(item.hostPort)];
      }),
    ),
  );
  const [volumes, setVolumes] = useState<Record<string, string>>(() =>
    Object.fromEntries(
      (instance.volumes || []).map((value) => {
        const item = record(value);
        return [text(item.name), text(item.hostPath)];
      }),
    ),
  );
  const template = useV8Query(
    (signal) => v8Api.getAppTemplate(instance.templateId, { signal }),
    [instance.templateId],
    {
      passSignal: true,
      dedupKey: `app-config-template:${instance.templateId}`,
    },
  );
  const fields = [
    ...(template.data?.template.variables || []),
    ...(template.data?.template.secrets || []),
  ]
    .map(record)
    .filter((field) => field.mutable !== false);
  const editablePorts = (template.data?.template.ports || [])
    .map(record)
    .filter((field) => field.mutable !== false);
  const editableVolumes = (template.data?.template.volumes || [])
    .map(record)
    .filter((field) => field.mutable !== false && Boolean(volumes[text(field.name)]));
  const hasEditable =
    fields.length > 0 || editablePorts.length > 0 || editableVolumes.length > 0;
  useEffect(() => {
    setValues(
      Object.fromEntries(
        Object.entries(publicValues).map(([key, value]) => [key, text(value)]),
      ),
    );
    setPorts(
      Object.fromEntries(
        (instance.ports || []).map((value) => {
          const item = record(value);
          return [text(item.name), text(item.hostPort)];
        }),
      ),
    );
    setVolumes(
      Object.fromEntries(
        (instance.volumes || []).map((value) => {
          const item = record(value);
          return [text(item.name), text(item.hostPath)];
        }),
      ),
    );
  }, [instance.id]);
  async function save() {
    if (!(await confirm(t("apps.confirmConfig"), { title: localize("确认保存配置", "Save configuration?") }))) return;
    setBusy(true);
    try {
      const response = await v8Api.updateAppConfig(instance.id, {
        values,
        ports,
        volumes: Object.fromEntries(Object.entries(volumes).filter(([, value]) => value)),
        confirm: true,
      });
      if (response.success !== true) throw responseError(response, t);
      toast(t("common.actionSubmitted"), t("apps.configuration"));
      onUpdated();
    } catch (error) {
      toast(
        errorMessage(error, t),
        t("apps.configuration"),
      );
    } finally {
      setBusy(false);
    }
  }
  if (template.loading || template.error || !hasEditable) return null;
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle>{t("apps.configuration")}</CardTitle>
        <CardDescription>{t("apps.secretNeverShown")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {fields.map((field) => {
          const key = text(field.key);
          const secret = ["password", "secret", "token"].includes(
            text(field.type),
          );
          return (
            <label key={key} className="block space-y-1.5">
              <span className="text-sm font-medium">
                {text(field.label, key)}
              </span>
              <input
                type={secret ? "password" : "text"}
                value={values[key] || ""}
                onChange={(event) =>
                  setValues((currentValue) => ({
                    ...currentValue,
                    [key]: event.target.value,
                  }))
                }
                placeholder={
                  secret && secretKeys.includes(key)
                    ? t("apps.secretConfigured")
                    : text(publicValues[key], text(field.default))
                }
                className="h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring"
              />
            </label>
          );
        })}
        {editablePorts.map((field) => {
          const key = text(field.name);
          return (
            <label key={`port-${key}`} className="block space-y-1.5">
              <span className="text-sm font-medium">
                {text(field.description, key)}
              </span>
              <input
                inputMode="numeric"
                value={ports[key] || ""}
                onChange={(event) =>
                  setPorts((currentValue) => ({
                    ...currentValue,
                    [key]: event.target.value,
                  }))
                }
                className="h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring"
              />
            </label>
          );
        })}
        {editableVolumes.map((field) => {
          const key = text(field.name);
          return (
            <label key={`volume-${key}`} className="block space-y-1.5">
              <span className="text-sm font-medium">{key}</span>
              <input
                value={volumes[key] || ""}
                onChange={(event) =>
                  setVolumes((currentValue) => ({
                    ...currentValue,
                    [key]: event.target.value,
                  }))
                }
                className="h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring"
              />
            </label>
          );
        })}
        <Button disabled={busy} onClick={save}>
          {busy ? <Loader2 className="h-4 w-4 animate-spin" /> : null}
          {localize("保存配置", "Save configuration")}
        </Button>
      </CardContent>
    </Card>
  );
}

function InstanceCard({
  item,
  onOpen,
}: {
  item: V8AppInstance;
  onOpen: () => void;
}) {
  const { t } = useI18n();
  return (
    <Card>
      <CardHeader>
        <div className="flex items-start justify-between gap-2">
          <div>
            <CardTitle>{item.name}</CardTitle>
            <CardDescription>{t("apps.instanceDescription")}</CardDescription>
          </div>
          <Badge variant={statusVariant(item.status)}>
            {statusLabel(item.status, t)}
          </Badge>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="text-sm text-muted-foreground">
          {t("apps.healthStatus")}:{" "}
          {statusLabel(text(item.health?.status, "unknown"), t)}
        </div>
        <Button className="w-full" variant="outline" onClick={onOpen}>
          {t("apps.instance")}
          <ExternalLink className="h-4 w-4" />
        </Button>
      </CardContent>
    </Card>
  );
}
function PreflightPanel({
  value,
  checks,
}: {
  value: RecordValue;
  checks: RecordValue[];
}) {
  const { t } = useI18n();
  const status = text(value.status, "unknown");
  return (
    <div className="space-y-2 rounded-lg border p-3">
      <div className="flex items-center justify-between">
        <span className="text-sm font-medium">{t("apps.preflight")}</span>
        <Badge
          variant={
            status === "BLOCKED"
              ? "danger"
              : status === "WARNING"
                ? "warning"
                : "success"
          }
        >
          {status === "BLOCKED"
            ? t("apps.preflightBlocked")
            : status === "WARNING"
              ? t("apps.preflightWarning")
              : t("apps.preflightPass")}
        </Badge>
      </div>
      {checks.map((check, index) => (
        <div key={`${text(check.key)}-${index}`} className="flex gap-2 text-xs">
          <CheckCircle2
            className={`mt-0.5 h-4 w-4 ${text(check.status) === "BLOCKED" ? "text-red-500" : text(check.status) === "WARNING" ? "text-amber-500" : "text-emerald-500"}`}
          />
          <span>
            {text(check.detail)}
            {check.suggestion ? ` · ${text(check.suggestion)}` : ""}
          </span>
        </div>
      ))}
    </div>
  );
}
function Info({ label, value }: { label: string; value: string }) {
  return (
    <div className="min-w-0">
      <div className="text-xs text-muted-foreground">{label}</div>
      <div className="truncate text-sm font-medium" title={value}>
        {value || "—"}
      </div>
    </div>
  );
}
function Metric({
  label,
  value,
  variant,
}: {
  label: string;
  value: string;
  variant?: "success" | "warning" | "danger" | "secondary";
}) {
  return (
    <Card>
      <CardContent className="flex items-center justify-between gap-2 p-4">
        <div>
          <div className="text-xs text-muted-foreground">{label}</div>
          <div className="mt-1 truncate text-sm font-semibold">{value}</div>
        </div>
        <Badge variant={variant}>{value}</Badge>
      </CardContent>
    </Card>
  );
}
function LoadingState() {
  const { t } = useI18n();
  return (
    <div className="flex min-h-40 items-center justify-center text-sm text-muted-foreground">
      <Loader2 className="mr-2 h-4 w-4 animate-spin" />
      {t("common.loading")}
    </div>
  );
}
function EmptyState({ title }: { title: string }) {
  return (
    <Card>
      <CardContent className="flex min-h-40 flex-col items-center justify-center gap-2 p-6 text-center">
        <PackageCheck className="h-8 w-8 text-muted-foreground" />
        <p className="text-sm text-muted-foreground">{title}</p>
      </CardContent>
    </Card>
  );
}
function ErrorState({
  message,
  onRetry,
}: {
  message: string;
  onRetry: () => void;
}) {
  const { t } = useI18n();
  return (
    <Card>
      <CardContent className="flex min-h-40 flex-col items-center justify-center gap-3 p-6 text-center">
        <AlertTriangle className="h-8 w-8 text-amber-500" />
        <p className="text-sm text-muted-foreground">{message}</p>
        <Button variant="outline" size="sm" onClick={onRetry}>
          {t("common.retry")}
        </Button>
      </CardContent>
    </Card>
  );
}
