// Websites: creating, editing and removing nginx sites, with certificates.
import { PageActions } from "@/components/page-shell";
import { ErrorNotice } from "@/components/error-notice";
import { useEffect, useState, type ReactNode } from "react";
import { Archive, BarChart3, Copy, FolderOpen, Lock, Gauge, MoreHorizontal, Power, Radar, ScrollText, Settings2, FileText, Globe, Loader2, Plus, RefreshCw, ShieldCheck, Trash2, Truck } from "lucide-react";
import { WebsiteAccessDialog, WebsiteStatsDialog } from "@/pages/website-access";
import { v8Api, type V8HostOperationRequest } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { SiteSpeedDialog, SiteTamperDialog } from "@/pages/security-site";
import { DataTable } from "@/components/data-table";
import { DetailDrawer, DetailFields } from "@/components/detail-drawer";
import { SiteCertBadge, SiteSslDialog, useSiteCerts, type SiteCert } from "@/pages/website-ssl";
import { CertOverviewDialog } from "@/pages/website-ssl-extras";
import { DnsManagerDialog } from "@/pages/dns-manager";
import { useSession } from "@/pages/k8s/k8s-data";
import { SiteSettingsDialog, type SiteSettingsTab } from "@/pages/website-settings";
import "@/i18n/pages/site-waf";
import { SiteStagingDialog } from "@/pages/website-staging";
import { SiteMoveDialog } from "@/pages/website-move";
import "@/i18n/pages/site-move";
import { SiteBackupDialog, ensureSiteBackup, removeSiteBackups } from "@/pages/website-backup";
import "@/i18n/pages/site-delete";
import { MenuItem, Popover } from "@/components/ui/popover";
import { type ManagedSite, parseExistingSites, parseWebsiteList, websiteFailure } from "@/pages/operations/website-parsers";
import { type JsonRecord, operationResponseSucceeded, Output, type ReadyProps, record, Shell } from "@/pages/operations/shared";
import { draftFor, SiteForm, type SiteDraft } from "@/pages/operations/site-form";
import { BlueprintLaunch, type BlueprintSummary } from "@/pages/operations/blueprint-launch";
import "@/i18n/pages/blueprints";
import "@/i18n/pages/ai-phone";
import { onPanelNavigate, prefillFor } from "@/lib/panel-links";

type SiteAction = { icon: ReactNode; label: string; title?: string; disabled?: boolean; destructive?: boolean; onSelect: () => void };

export function ProductWebsitePage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [editing, setEditing] = useState<{ site?: ManagedSite; draft: SiteDraft } | null>(null);
  const [launch, setLaunch] = useState<BlueprintSummary | null>(null);
  const [viewer, setViewer] = useState<{ title: string; output: string; loading: boolean } | null>(null);
  const [pending, setPending] = useState<{ site: ManagedSite; action: "enable" | "disable" | "delete" } | null>(null);
  const [care, setCare] = useState<{ site: ManagedSite; kind: "speed" | "tamper" } | null>(null);
  const [sslSite, setSslSite] = useState<ManagedSite | null>(null);
  const [settingsSite, setSettingsSite] = useState<ManagedSite | null>(null);
  const [settingsTab, setSettingsTab] = useState<SiteSettingsTab>("aliases");
  const [backupSite, setBackupSite] = useState<ManagedSite | null>(null);
  const [accessSite, setAccessSite] = useState<ManagedSite | null>(null);
  const [statsSite, setStatsSite] = useState<ManagedSite | null>(null);
  const [stagingSite, setStagingSite] = useState<ManagedSite | null>(null);
  const [movingSite, setMovingSite] = useState<ManagedSite | null>(null);
  const [menuSite, setMenuSite] = useState("");
  const [certs, setCerts] = useState<SiteCert[]>([]);
  const [certTick, setCertTick] = useState(0);
  const [certOverview, setCertOverview] = useState(false);
  // Global search opens DNS management straight away with ?dns=1.
  const [dnsOpen, setDnsOpen] = useState(() => new URLSearchParams(window.location.search).get("dns") === "1");
  // Closing drops ?dns=1, so a reload does not open it again.
  const closeOrOpenDns = (open: boolean) => {
    setDnsOpen(open);
    const url = new URL(window.location.href);
    if (!open && url.searchParams.has("dns")) {
      url.searchParams.delete("dns");
      window.history.replaceState(window.history.state, "", url.toString());
    }
  };
  const session = useSession();
  const isAdmin = (session.data as { user?: { role?: string } } | undefined)?.user?.role === "admin";
  const [saving, setSaving] = useState(false);
  const [detailFile, setDetailFile] = useState("");
  // A link from the assistant (plan I2) opens the new-site form filled in;
  // the user checks it and saves it themselves.
  useEffect(() => {
    const apply = (search: string) => {
      const values = prefillFor(search, "website");
      if (!values) return;
      const draft = draftFor(undefined);
      const mode = values.mode === "proxy" || values.mode === "php" ? values.mode : values.proxy ? "proxy" : "static";
      setEditing({ draft: { ...draft, domain: values.domain || "", mode, root: values.root || (values.domain ? `/var/www/${values.domain}` : draft.root), rootTouched: Boolean(values.root), proxy: values.proxy || draft.proxy, port: values.port || draft.port } });
    };
    apply(window.location.search);
    return onPanelNavigate(apply);
  }, []);
  return (
    <Shell
      area="website"
      title={t("nav.websites.label")}
      description={tx("用 Nginx 托管静态网站或反向代理到本机服务，一键申请免费 HTTPS 证书并自动续期。", "Host static sites or reverse-proxy local services with Nginx, with free HTTPS certificates renewed automatically.")}
      preferredHostId={hostId}
      capability="website"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
      initialAction="list"
    >
      {(state) => {
        const listed = state.lastAction === "list" ? parseWebsiteList(state.output) : { sites: [] as ManagedSite[], nginx: undefined, iis: false, apache: undefined };
        // Windows hosts run sites on the Agent-managed nginx for Windows.
        const windowsHost = /windows/i.test(String((state.capabilities.data as { system?: { os?: string } } | undefined)?.system?.os ?? ""));
        const rootBase = windowsHost ? "C:/www/" : "/var/www/";
        const detailSite = listed.sites.find((site) => site.file === detailFile);
        async function call(action: string, extra: JsonRecord) {
          const response = await v8Api.runHostOperation(state.hostId, "website", { area: "website", action, ...extra } as V8HostOperationRequest);
          const result = record(response.result);
          if (!operationResponseSucceeded(response as unknown as JsonRecord, "website", action)) {
            const failure = String(result.error || result.output || (response as unknown as JsonRecord).message || "").trim();
            throw new Error(websiteFailure(failure, tx) || t("core.operationFailed"));
          }
          return String(result.output ?? "");
        }
        /** Saves the draft; throws when the site was not saved, keeping the form open. */
        async function persist() {
          if (!editing) return;
          setSaving(true);
          try {
            const draft = editing.draft;
            await call(editing.site ? "update" : "create", {
              domain: draft.domain.trim().toLowerCase(),
              root: draft.mode !== "proxy" ? draft.root.trim() : rootBase + draft.domain.trim().toLowerCase(),
              proxy: draft.mode === "proxy" ? draft.proxy.trim() : "",
              kind: draft.mode === "php" ? "php" : undefined,
              port: Number(draft.port),
              confirm: true,
            });
            toast(editing.site ? tx("网站已更新", "Site updated") : tx("网站已创建", "Site created"), draft.domain);
            // The site exists now: a backup that cannot be set up is
            // reported, never a reason to call the creation failed.
            if (!editing.site && draft.backup && draft.mode !== "proxy") {
              const domain = draft.domain.trim().toLowerCase();
              try {
                if (await ensureSiteBackup(state.hostId, domain, draft.root.trim(), tx) === "created") toast(tx("已开启每日备份", "Daily backup on"), tx("网站目录每天备份一次，保留 7 份；可在网站的「备份」里修改。", "The site folder is backed up daily, 7 copies kept; change it under the site's Backup."));
              } catch (error) {
                toast(tx("网站已创建，但每日备份没有开启", "Site created, but the daily backup is not on"), errorMessage(error, t));
              }
            }
            setEditing(null);
            void state.run("list");
          } catch (error) {
            toast(tx("保存失败", "Save failed"), errorMessage(error, t));
            throw error;
          } finally {
            setSaving(false);
          }
        }
        async function show(site: ManagedSite, action: "config" | "access_logs" | "error_logs") {
          const titles = { config: tx("配置文件", "Configuration"), access_logs: tx("访问日志", "Access log"), error_logs: tx("错误日志", "Error log") };
          setViewer({ title: `${site.domain} · ${titles[action]}`, output: "", loading: true });
          try {
            const output = await call(action, { domain: site.domain });
            setViewer({ title: `${site.domain} · ${titles[action]}`, output: output.trim() || tx("（暂无内容）", "(empty)"), loading: false });
          } catch (error) {
            setViewer({ title: `${site.domain} · ${titles[action]}`, output: errorMessage(error, t), loading: false });
          }
        }
        async function confirmPending() {
          if (!pending) return;
          setSaving(true);
          try {
            await call(pending.action, { domain: pending.site.domain, confirm: true });
            if (pending.action === "delete" && state.hostId) {
              const site = pending.site;
              await removeSiteBackups(state.hostId, site.domain, site.root || "").then((n) => { if (n) toast(t("siteDelete.removed", { n: String(n) }), site.domain); }, (error) => toast(t("siteDelete.notRemoved", { error: errorMessage(error, t) }), site.domain));
            }
            toast(pending.action === "delete" ? tx("网站已删除", "Site deleted") : pending.action === "enable" ? tx("网站已启用", "Site enabled") : tx("网站已停用", "Site disabled"), pending.site.domain);
            setPending(null);
            void state.run("list");
          } catch (error) {
            toast(tx("操作失败", "Action failed"), errorMessage(error, t));
          } finally {
            setSaving(false);
          }
        }
        async function installNginx() {
          setSaving(true);
          try {
            const output = await call("install", { confirm: true });
            toast(tx("Nginx 已安装并启动", "nginx installed and started"), output.trim());
            void state.run("list");
          } catch (error) {
            toast(tx("安装失败", "Install failed"), errorMessage(error, t));
          } finally {
            setSaving(false);
          }
        }
        const certFor = (site: ManagedSite) => certs.find((cert) => cert.domain === site.domain);
        const siteState = (site: ManagedSite) => <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground"><span className={`h-2 w-2 rounded-full ${site.enabled ? "bg-success" : "bg-muted-foreground/40"}`} />{site.enabled ? tx("运行中", "Enabled") : tx("已停用", "Disabled")}</span>;
        const siteTags = (site: ManagedSite) => <span className="flex flex-wrap gap-1">
          <Badge variant="secondary">{site.proxy ? tx("反向代理", "Reverse proxy") : site.kind === "php" ? "PHP" : tx("静态网站", "Static site")}</Badge>
          {site.authUser ? <Badge variant="outline">{tx("密码保护", "Password")}</Badge> : null}
          {site.allow?.length ? <Badge variant="outline">{tx("IP 白名单", "Allowlist")}</Badge> : null}
          {site.rateLimit ? <Badge variant="outline">{tx("限流 {n}/s", "Limit {n}/s", { n: site.rateLimit })}</Badge> : null}
          {site.k8s ? <Badge variant="outline" title={tx("由 K8s 模块发布：{ref}", "Published by the K8s module: {ref}", { ref: site.k8s.split(" ")[1] || "" })}>{tx("来自 K8s", "From K8s")}</Badge> : null}
        </span>;
        const siteButtons = (site: ManagedSite, look: "ghost" | "outline" = "ghost") => <>
          <Button size="sm" variant={look} onClick={() => setEditing({ site, draft: draftFor(site, rootBase) })} disabled={!state.ready || Boolean(site.k8s)} title={site.k8s ? tx("这个站点由 K8s 模块管理，请在 K8s 的网络页修改", "Managed by the K8s module; change it on the K8s network page") : undefined}>{tx("编辑", "Edit")}</Button>
          {state.hostId && !windowsHost ? <Button size="sm" variant={look} onClick={() => setSslSite(site)}>HTTPS</Button> : null}
          {state.hostId && !windowsHost && site.enabled && !site.k8s ? <Button size="sm" variant={look} onClick={() => { setSettingsTab("waf"); setSettingsSite(site); }} title={t("siteWaf.listHint")}><ShieldCheck className="h-4 w-4" />{t("siteWaf.listButton")}</Button> : null}
        </>;
        // Everything else a site can do: the row's menu and the drawer's buttons.
        const siteActions = (site: ManagedSite) => ([
          state.hostId && !windowsHost && { icon: <Settings2 />, label: tx("设置", "Settings"), disabled: !site.enabled, title: !site.enabled ? tx("请先启用网站", "Enable the site first") : undefined, onSelect: () => { setSettingsTab("aliases"); setSettingsSite(site); } },
          state.hostId && !site.proxy && site.root && { icon: <Archive />, label: tx("备份", "Backup"), onSelect: () => setBackupSite(site) },
          state.hostId && !windowsHost && !site.proxy && site.root && site.kind !== "php" && !site.k8s && { icon: <Copy />, label: t("staging.menu"), disabled: !site.enabled, title: !site.enabled ? t("staging.enableFirst") : undefined, onSelect: () => setStagingSite(site) },
          state.hostId && !windowsHost && !site.k8s && { icon: <Truck />, label: t("siteMove.menu"), onSelect: () => setMovingSite(site) },
          !site.proxy && state.hostId && { icon: <FolderOpen />, label: tx("打开网站目录", "Open site folder"), onSelect: () => { window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path: `/hosts/${encodeURIComponent(state.hostId)}/files?path=${encodeURIComponent(site.root)}` } })); } },
          { icon: <FileText />, label: tx("查看配置文件", "View config"), onSelect: () => { void show(site, "config"); } },
          { icon: <ScrollText />, label: tx("访问日志", "Access log"), onSelect: () => { void show(site, "access_logs"); } },
          { icon: <ScrollText />, label: tx("错误日志", "Error log"), onSelect: () => { void show(site, "error_logs"); } },
          state.hostId && !windowsHost && { icon: <BarChart3 />, label: tx("访问统计", "Traffic"), onSelect: () => { setStatsSite(site); } },
          state.hostId && !windowsHost && !site.k8s && { icon: <Lock />, label: tx("访问控制", "Access control"), onSelect: () => { setAccessSite(site); } },
          state.hostId && !windowsHost && { icon: <Gauge />, label: tx("测速与优化", "Speed and tuning"), onSelect: () => { setCare({ site, kind: "speed" }); } },
          state.hostId && !windowsHost && { icon: <ShieldCheck />, label: tx("防篡改", "Tamper protection"), onSelect: () => { setCare({ site, kind: "tamper" }); } },
          { icon: <Radar />, label: tx("添加拨测", "Add a probe"), onSelect: () => { const port = Number(site.port); const url = port === 443 || certFor(site)?.notAfter ? `https://${site.domain}/` : port === 80 || !port ? `http://${site.domain}/` : `http://${site.domain}:${port}/`; window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path: `/probe?add=${encodeURIComponent(url)}&site=${encodeURIComponent(site.domain)}` } })); } },
          { icon: <Power />, label: site.enabled ? tx("停用网站", "Disable site") : tx("启用网站", "Enable site"), onSelect: () => { setPending({ site, action: site.enabled ? "disable" : "enable" }); } },
          !site.k8s && { icon: <Trash2 />, label: tx("删除网站", "Delete site"), destructive: true, onSelect: () => { setPending({ site, action: "delete" }); } },
        ] as Array<SiteAction | false | undefined | "">).filter(Boolean) as SiteAction[];
        const nginxForeign = listed.nginx?.foreign;
        const nginxMissing = listed.nginx && !listed.nginx.installed;
        const nginxStopped = listed.nginx?.installed && listed.nginx.state !== "active";
        return (
          <>
            {!windowsHost && <SiteCertsSync hostId={state.hostId} tick={certTick} listed={state.output} onCerts={setCerts} />}
            {dnsOpen && <DnsManagerDialog open={dnsOpen} onOpenChange={closeOrOpenDns} />}
            <CertOverviewDialog open={certOverview} onOpenChange={(open) => { setCertOverview(open); if (!open) setCertTick((value) => value + 1); }} />
            {nginxForeign ? <div role="status" className="rounded-xl border border-warning/40 bg-warning/10 p-3 text-sm">{tx("这台主机已有另一套 Nginx 在运行（{path}），通常由宝塔等其他面板管理。为避免端口冲突和改坏现有网站，本面板不会接管它，也请不要再安装第二个 Nginx；请继续在原管理工具中维护这些网站。", "Another nginx is already running on this host ({path}), usually managed by another panel such as BaoTa. To avoid port conflicts and breaking existing sites, this panel will not take it over; don't install a second nginx, and keep managing these sites in the original tool.", { path: nginxForeign })}</div>
              : nginxMissing && (windowsHost
                ? <div role="status" className="flex flex-wrap items-center gap-3 rounded-xl border border-warning/40 bg-warning/10 p-3 text-sm"><span className="min-w-0 flex-1">{tx("Windows 主机的网站运行在面板托管的 Nginx for Windows 上（安装到 ProgramData\\ServerPanel\\nginx，开机由 Agent 自动拉起，并自动放行防火墙）。安装后即可创建静态网站和反向代理。", "Sites on Windows run on a panel-managed nginx for Windows (installed in ProgramData\\ServerPanel\\nginx, started by the Agent at boot, allowed through the firewall). Install it to create static sites and reverse proxies.")}</span><Button size="sm" onClick={() => void installNginx()} disabled={saving || !state.ready}>{saving ? <RefreshCw className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{tx("安装 Nginx", "Install nginx")}</Button></div>
                : listed.apache
                  ? <div role="status" className="rounded-xl border border-warning/40 bg-warning/10 p-3 text-sm">{t("aiPhone.apacheHolds", { unit: listed.apache.unit, count: listed.apache.vhosts ? t("aiPhone.apacheVhosts", { n: listed.apache.vhosts }) : "" })}</div>
                  : <div role="status" className="rounded-xl border border-warning/40 bg-warning/10 p-3 text-sm">{tx("这台主机还没有安装 Nginx。请先到「软件清单」安装 Nginx，再创建网站。", "Nginx is not installed on this host. Install it from Software first.")}</div>)}
            {listed.iis && <div role="status" className="rounded-xl border border-warning/40 bg-warning/10 p-3 text-sm">{tx("这台主机的 IIS（W3SVC）正在运行，通常占用 80/443 端口。请给面板网站使用其他端口，或在「服务管理」中停止 IIS 后再使用 80 端口。", "IIS (W3SVC) is running on this host and usually holds ports 80/443. Use other ports for panel sites, or stop IIS in Services before using port 80.")}</div>}
            {windowsHost && !nginxMissing && <p className="text-xs text-muted-foreground">{tx("Windows 主机支持网站创建、编辑、启停、配置与日志；一键 HTTPS、站点设置、测速和防篡改目前仅支持 Linux 主机。", "On Windows, sites can be created, edited, enabled, disabled and inspected; one-click HTTPS, site settings, speed tuning and tamper protection are Linux-only for now.")}</p>}
            {nginxStopped && <div role="status" className="rounded-xl border border-border/70 bg-muted/40 p-3 text-sm text-muted-foreground">{tx("Nginx 当前未运行，创建或更新网站时会自动启动。", "Nginx is not running; creating or updating a site starts it.")}</div>}
            <Card>
              <CardHeader>
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div>
                    <CardTitle>{tx("网站列表", "Sites")}</CardTitle>
                    <CardDescription>{tx("共 {count} 个网站", "{count} sites", { count: listed.sites.length })}</CardDescription>
                  </div>
                  <div className="flex flex-wrap gap-2">
                    <PageActions primary={<Button size="sm" onClick={() => setEditing({ draft: draftFor(undefined, rootBase) })} disabled={!state.ready || Boolean(nginxMissing)}><Plus className="h-4 w-4" />{tx("创建网站", "New site")}</Button>}><Button variant="outline" size="sm" onClick={() => void state.run("list")} disabled={!state.ready || state.busy}><RefreshCw className={`h-4 w-4 ${state.busy ? "animate-spin" : ""}`} />{t("common.refresh")}</Button>{!windowsHost && <Button variant="outline" size="sm" onClick={() => setCertOverview(true)}><ShieldCheck className="h-4 w-4" />{tx("证书总览", "All certificates")}</Button>}{isAdmin && <Button variant="outline" size="sm" onClick={() => setDnsOpen(true)}><Globe className="h-4 w-4" />{t("dnsManage.menu")}</Button>}</PageActions>
                  </div>
                </div>
              </CardHeader>
              <CardContent>
                <DataTable
                  id="websites"
                  rows={listed.sites}
                  rowKey={(site) => site.file}
                  loading={state.busy && !listed.sites.length}
                  error={state.error || undefined}
                  onRetry={() => void state.run("list")}
                  emptyTitle={tx("还没有网站", "No sites yet")}
                  emptyAction={!nginxMissing ? <Button size="sm" variant="outline" onClick={() => setEditing({ draft: draftFor(undefined, rootBase) })} disabled={!state.ready}><Plus className="h-4 w-4" />{tx("创建第一个网站", "Create your first site")}</Button> : undefined}
                  searchPlaceholder={tx("搜索域名或目录", "Search domain or path")}
                  searchText={(site) => `${site.domain} ${site.root} ${site.proxy}`}
                  onRowClick={(site) => setDetailFile(site.file)}
                  activeKey={detailFile}
                  exportName="websites"
                  columns={[
                    { key: "domain", header: t("siteDelete.colDomain"), required: true, width: 220, value: (site) => site.domain, cell: (site) => <span className="font-medium">{site.domain}</span> },
                    { key: "state", header: t("common.status"), width: 100, value: (site) => site.enabled ? "1" : "0", csv: (site) => site.enabled ? "enabled" : "disabled", cell: siteState },
                    { key: "kind", header: t("siteDelete.colKind"), width: 200, value: (site) => site.proxy ? "proxy" : site.kind || "static", cell: siteTags },
                    { key: "target", header: t("siteDelete.colTarget"), width: 240, value: (site) => site.proxy || site.root, cell: (site) => <span className="block truncate font-mono text-xs text-muted-foreground" title={site.proxy || site.root}>{site.proxy ? `→ ${site.proxy}` : site.root || "—"}</span> },
                    { key: "port", header: t("siteDelete.colPort"), width: 80, value: (site) => Number(site.port) || 0, cell: (site) => <span className="num text-xs text-muted-foreground">{site.port}</span> },
                    { key: "cert", header: "HTTPS", width: 130, value: (site) => certFor(site)?.notAfter || "", cell: (site) => <SiteCertBadge cert={certFor(site)} /> },
                    { key: "actions", header: t("core.actions"), required: true, align: "right", width: 260, cell: (site) => <span className="flex justify-end gap-1">
                          {siteButtons(site)}
                          <Popover open={menuSite === site.file} onOpenChange={(open) => setMenuSite(open ? site.file : "")} trigger={<Button size="sm" variant="ghost" aria-label={tx("更多操作", "More actions")} onClick={() => setMenuSite(menuSite === site.file ? "" : site.file)}><MoreHorizontal className="h-4 w-4" /></Button>}>
                            {siteActions(site).map((action) => <MenuItem key={action.label} icon={action.icon} destructive={action.destructive} disabled={action.disabled} onSelect={() => { setMenuSite(""); action.onSelect(); }}>{action.label}</MenuItem>)}
                          </Popover>
                    </span> },
                  ]}
                />
                {detailSite && (({ site }: { site: ManagedSite }) => <DetailDrawer
                  open
                  onClose={() => setDetailFile("")}
                  title={site.domain}
                  context={{ type: "website", id: site.domain, name: site.domain }}
                  status={<SiteCertBadge cert={certFor(site)} />}
                  subtitle={siteState(site)}
                  actions={<>
                    {siteButtons(site, "outline")}
                    {siteActions(site).map((action) => <Button key={action.label} size="sm" variant="outline" className={action.destructive ? "text-destructive" : undefined} disabled={action.disabled} title={action.title} onClick={action.onSelect}>{action.label}</Button>)}
                  </>}
                >
                  <div className="space-y-4">
                    <DetailFields items={[
                      [t("siteDelete.colTarget"), <span key="target" className="break-all font-mono text-xs">{site.proxy ? `→ ${site.proxy}` : site.root || "—"}</span>],
                      [t("siteDelete.colPort"), site.port],
                      [t("siteDelete.colKind"), siteTags(site)],
                      [t("siteDelete.colFile"), <span key="file" className="break-all font-mono text-xs">{site.file}</span>],
                    ]} />
                  </div>
                </DetailDrawer>)({ site: detailSite })}
                {state.lastAction === "list" && (() => {
                  const existing = parseExistingSites(state.output);
                  if (!existing.length) return null;
                  return (
                    <div className="mt-5 space-y-2">
                      <div>
                        <p className="text-sm font-medium">{tx("服务器上已有的站点（{n}）", "Sites already on this server ({n})", { n: existing.length })}</p>
                        <p className="text-xs text-muted-foreground">{tx("这些站点不是面板创建的，从 Nginx 当前生效的配置中读取。可以在文件管理中打开配置文件修改，改完在服务页重新加载 Nginx。", "Not created by the panel; read from Nginx's live configuration. Open the config file in Files to change it, then reload Nginx on the Services page.")}</p>
                      </div>
                      <ul className="divide-y rounded-lg border">
                        {existing.map((site, index) => (
                          <li key={`${site.file}:${index}`} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-3 py-3 text-sm">
                            <div className="min-w-0 flex-1 basis-72">
                              <div className="flex flex-wrap items-center gap-2">
                                <span className="font-medium">{site.names[0] || tx("（默认站点）", "(default site)")}</span>
                                {site.names.slice(1).map((name) => <Badge key={name} variant="secondary">{name}</Badge>)}
                                <span className="text-xs text-muted-foreground">:{site.listen.join(", :")}</span>
                              </div>
                              <p className="mt-1 break-all text-xs text-muted-foreground">{site.proxy ? tx("反向代理 → {p}", "Proxy → {p}", { p: site.proxy }) : site.root ? tx("目录 {r}", "Root {r}", { r: site.root }) : tx("无根目录或代理", "No root or proxy")}</p>
                              <p className="break-all font-mono text-micro text-muted-foreground">{site.file}</p>
                            </div>
                            <Button size="sm" variant="ghost" onClick={() => { window.location.href = `/app/files?hostId=${encodeURIComponent(state.hostId)}&path=${encodeURIComponent(site.file.replace(/\/[^/]*$/, "") || "/")}`; }}>{tx("打开配置目录", "Open config folder")}</Button>
                          </li>
                        ))}
                      </ul>
                    </div>
                  );
                })()}
              </CardContent>
            </Card>

            <Dialog open={Boolean(editing)} onOpenChange={(open) => { if (!open && !saving) { if (launch) void state.run("list"); setEditing(null); setLaunch(null); } }}>
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>{editing?.site ? tx("编辑网站", "Edit site") : launch ? t("blueprints.fromBlueprint") : tx("创建网站", "New site")}</DialogTitle>
                  <DialogDescription>{editing?.site ? tx("保存前会用 nginx -t 校验配置，失败时自动回滚。", "The config is checked with nginx -t and rolled back if it fails.") : launch ? t("blueprints.fromBlueprintHint") : tx("三步：类型、地址、备份与确认。", "Three steps: kind, address, backup and review.")}</DialogDescription>
                </DialogHeader>
                {editing && launch && state.hostId ? <BlueprintLaunch blueprint={launch} hostId={state.hostId} initial={editing.draft.domain ? { domain: editing.draft.domain } : undefined} onBack={() => setLaunch(null)} onNavigate={(path) => window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path } }))} />
                  : editing && <SiteForm draft={editing.draft} onChange={(draft) => setEditing({ ...editing, draft })} site={editing.site} windowsHost={windowsHost} rootBase={rootBase} saving={saving} onCancel={() => setEditing(null)} onSave={persist} onBlueprint={editing.site ? undefined : setLaunch} taken={listed.sites.map((site) => site.domain)} />}
              </DialogContent>
            </Dialog>

            <Dialog open={Boolean(viewer)} onOpenChange={(open) => !open && setViewer(null)}>
              <DialogContent className="max-w-3xl">
                <DialogHeader>
                  <DialogTitle>{viewer?.title}</DialogTitle>
                  <DialogDescription>{tx("只读查看，最近 100 行", "Read-only, last 100 lines")}</DialogDescription>
                </DialogHeader>
                <Output value={viewer?.output || ""} busy={Boolean(viewer?.loading)} placeholder="" />
              </DialogContent>
            </Dialog>

            {accessSite && state.hostId ? <WebsiteAccessDialog hostId={state.hostId} domain={accessSite.domain} access={accessSite} onClose={() => setAccessSite(null)} onSaved={() => { setAccessSite(null); void state.run("list"); }} /> : null}
            {movingSite && state.hostId ? <SiteMoveDialog hostId={state.hostId} domain={movingSite.domain} onClose={() => setMovingSite(null)} /> : null}
            {stagingSite && state.hostId ? <SiteStagingDialog hostId={state.hostId} domain={stagingSite.domain} onClose={() => setStagingSite(null)} /> : null}
            {statsSite && state.hostId ? <WebsiteStatsDialog hostId={state.hostId} domain={statsSite.domain} onClose={() => setStatsSite(null)} /> : null}
            {backupSite && state.hostId ? <SiteBackupDialog hostId={state.hostId} domain={backupSite.domain} root={backupSite.root} open onOpenChange={(open) => { if (!open) setBackupSite(null); }} /> : null}
            {settingsSite && state.hostId ? <SiteSettingsDialog hostId={state.hostId} domain={settingsSite.domain} initialTab={settingsTab} open onOpenChange={(open) => { if (!open) setSettingsSite(null); }} onSaved={() => setCertTick((value) => value + 1)} /> : null}
            {sslSite && state.hostId ? <SiteSslDialog hostId={state.hostId} domain={sslSite.domain} open onOpenChange={(open) => { if (!open) { setSslSite(null); setCertTick((value) => value + 1); } }} onChanged={() => setCertTick((value) => value + 1)} /> : null}
            {care && state.hostId && care.kind === "speed" ? <SiteSpeedDialog hostId={state.hostId} site={care.site} open onOpenChange={(open) => !open && setCare(null)} /> : null}
            {care && state.hostId && care.kind === "tamper" ? <SiteTamperDialog hostId={state.hostId} site={care.site} open onOpenChange={(open) => !open && setCare(null)} /> : null}
            <Dialog open={Boolean(pending)} onOpenChange={(open) => !open && !saving && setPending(null)}>
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>{pending?.action === "delete" ? tx("删除网站", "Delete site") : pending?.action === "enable" ? tx("启用网站", "Enable site") : tx("停用网站", "Disable site")}</DialogTitle>
                  <DialogDescription>
                    {pending?.action === "delete"
                      ? tx("将删除 {domain} 的 Nginx 配置并重载 Nginx；网站目录里的文件会保留。", "Removes the Nginx config for {domain} and reloads Nginx; files in the site directory are kept.", { domain: pending?.site.domain || "" }) + " " + t("siteDelete.backups")
                      : tx("将{action} {domain} 并重载 Nginx。", "This will {action} {domain} and reload Nginx.", { domain: pending?.site.domain || "", action: pending?.action === "enable" ? tx("启用", "enable") : tx("停用", "disable") })}
                  </DialogDescription>
                </DialogHeader>
                <div className="flex justify-end gap-2">
                  <Button variant="outline" onClick={() => setPending(null)} disabled={saving}>{t("common.cancel")}</Button>
                  <Button variant={pending?.action === "delete" ? "destructive" : "default"} onClick={() => void confirmPending()} disabled={saving}>{saving && <Loader2 className="h-4 w-4 animate-spin" />}{t("common.confirm")}</Button>
                </div>
              </DialogContent>
            </Dialog>
          </>
        );
      }}
    </Shell>
  );
}

/** Keeps the page's certificate list in step with the selected host. */
function SiteCertsSync({ hostId, tick, listed, onCerts }: { hostId?: string; tick: number; listed: string; onCerts: (certs: SiteCert[]) => void }) {
  const { certs, reload, error } = useSiteCerts(hostId);
  useEffect(() => { onCerts(certs); }, [certs, onCerts]);
  useEffect(() => { void reload(); }, [tick, listed, reload]);
  return error ? <ErrorNotice error={error} onRetry={reload} /> : null;
}
