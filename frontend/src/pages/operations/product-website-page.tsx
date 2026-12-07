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
import "@/i18n/pages/product-website-page";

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
      description={t("productWebsitePage.hostStaticSitesOr")}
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
            toast(editing.site ? t("productWebsitePage.siteUpdated") : t("productWebsitePage.siteCreated"), draft.domain);
            // The site exists now: a backup that cannot be set up is
            // reported, never a reason to call the creation failed.
            if (!editing.site && draft.backup && draft.mode !== "proxy") {
              const domain = draft.domain.trim().toLowerCase();
              try {
                if (await ensureSiteBackup(state.hostId, domain, draft.root.trim(), tx) === "created") toast(t("productWebsitePage.dailyBackupOn"), t("productWebsitePage.theSiteFolderIs"));
              } catch (error) {
                toast(t("productWebsitePage.siteCreatedButThe"), errorMessage(error, t));
              }
            }
            setEditing(null);
            void state.run("list");
          } catch (error) {
            toast(t("productWebsitePage.saveFailed"), errorMessage(error, t));
            throw error;
          } finally {
            setSaving(false);
          }
        }
        async function show(site: ManagedSite, action: "config" | "access_logs" | "error_logs") {
          const titles = { config: t("productWebsitePage.configuration"), access_logs: t("productWebsitePage.accessLog"), error_logs: t("productWebsitePage.errorLog") };
          setViewer({ title: `${site.domain} · ${titles[action]}`, output: "", loading: true });
          try {
            const output = await call(action, { domain: site.domain });
            setViewer({ title: `${site.domain} · ${titles[action]}`, output: output.trim() || t("productWebsitePage.empty"), loading: false });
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
            toast(pending.action === "delete" ? t("productWebsitePage.siteDeleted") : pending.action === "enable" ? t("productWebsitePage.siteEnabled") : t("productWebsitePage.siteDisabled"), pending.site.domain);
            setPending(null);
            void state.run("list");
          } catch (error) {
            toast(t("productWebsitePage.actionFailed"), errorMessage(error, t));
          } finally {
            setSaving(false);
          }
        }
        async function installNginx() {
          setSaving(true);
          try {
            const output = await call("install", { confirm: true });
            toast(t("productWebsitePage.nginxInstalledAndStarted"), output.trim());
            void state.run("list");
          } catch (error) {
            toast(t("productWebsitePage.installFailed"), errorMessage(error, t));
          } finally {
            setSaving(false);
          }
        }
        const certFor = (site: ManagedSite) => certs.find((cert) => cert.domain === site.domain);
        const siteState = (site: ManagedSite) => <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground"><span className={`h-2 w-2 rounded-full ${site.enabled ? "bg-success" : "bg-muted-foreground/40"}`} />{site.enabled ? t("productWebsitePage.enabled") : t("productWebsitePage.disabled")}</span>;
        const siteTags = (site: ManagedSite) => <span className="flex flex-wrap gap-1">
          <Badge variant="secondary">{site.proxy ? t("productWebsitePage.reverseProxy") : site.kind === "php" ? "PHP" : t("productWebsitePage.staticSite")}</Badge>
          {site.authUser ? <Badge variant="outline">{t("productWebsitePage.password")}</Badge> : null}
          {site.allow?.length ? <Badge variant="outline">{t("productWebsitePage.allowlist")}</Badge> : null}
          {site.rateLimit ? <Badge variant="outline">{t("productWebsitePage.limitS", { n: site.rateLimit })}</Badge> : null}
          {site.k8s ? <Badge variant="outline" title={t("productWebsitePage.publishedByTheK8s", { ref: site.k8s.split(" ")[1] || "" })}>{t("productWebsitePage.fromK8s")}</Badge> : null}
        </span>;
        const siteButtons = (site: ManagedSite, look: "ghost" | "outline" = "ghost") => <>
          <Button size="sm" variant={look} onClick={() => setEditing({ site, draft: draftFor(site, rootBase) })} disabled={!state.ready || Boolean(site.k8s)} title={site.k8s ? t("productWebsitePage.managedByTheK8s") : undefined}>{t("productWebsitePage.edit")}</Button>
          {state.hostId && !windowsHost ? <Button size="sm" variant={look} onClick={() => setSslSite(site)}>HTTPS</Button> : null}
          {state.hostId && !windowsHost && site.enabled && !site.k8s ? <Button size="sm" variant={look} onClick={() => { setSettingsTab("waf"); setSettingsSite(site); }} title={t("siteWaf.listHint")}><ShieldCheck className="h-4 w-4" />{t("siteWaf.listButton")}</Button> : null}
        </>;
        // Everything else a site can do: the row's menu and the drawer's buttons.
        const siteActions = (site: ManagedSite) => ([
          state.hostId && !windowsHost && { icon: <Settings2 />, label: t("productWebsitePage.settings"), disabled: !site.enabled, title: !site.enabled ? t("productWebsitePage.enableTheSiteFirst") : undefined, onSelect: () => { setSettingsTab("aliases"); setSettingsSite(site); } },
          state.hostId && !site.proxy && site.root && { icon: <Archive />, label: t("productWebsitePage.backup"), onSelect: () => setBackupSite(site) },
          state.hostId && !windowsHost && !site.proxy && site.root && site.kind !== "php" && !site.k8s && { icon: <Copy />, label: t("staging.menu"), disabled: !site.enabled, title: !site.enabled ? t("staging.enableFirst") : undefined, onSelect: () => setStagingSite(site) },
          state.hostId && !windowsHost && !site.k8s && { icon: <Truck />, label: t("siteMove.menu"), onSelect: () => setMovingSite(site) },
          !site.proxy && state.hostId && { icon: <FolderOpen />, label: t("productWebsitePage.openSiteFolder"), onSelect: () => { window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path: `/hosts/${encodeURIComponent(state.hostId)}/files?path=${encodeURIComponent(site.root)}` } })); } },
          { icon: <FileText />, label: t("productWebsitePage.viewConfig"), onSelect: () => { void show(site, "config"); } },
          { icon: <ScrollText />, label: t("productWebsitePage.accessLog"), onSelect: () => { void show(site, "access_logs"); } },
          { icon: <ScrollText />, label: t("productWebsitePage.errorLog"), onSelect: () => { void show(site, "error_logs"); } },
          state.hostId && !windowsHost && { icon: <BarChart3 />, label: t("productWebsitePage.traffic"), onSelect: () => { setStatsSite(site); } },
          state.hostId && !windowsHost && !site.k8s && { icon: <Lock />, label: t("productWebsitePage.accessControl"), onSelect: () => { setAccessSite(site); } },
          state.hostId && !windowsHost && { icon: <Gauge />, label: t("productWebsitePage.speedAndTuning"), onSelect: () => { setCare({ site, kind: "speed" }); } },
          state.hostId && !windowsHost && { icon: <ShieldCheck />, label: t("productWebsitePage.tamperProtection"), onSelect: () => { setCare({ site, kind: "tamper" }); } },
          { icon: <Radar />, label: t("productWebsitePage.addAProbe"), onSelect: () => { const port = Number(site.port); const url = port === 443 || certFor(site)?.notAfter ? `https://${site.domain}/` : port === 80 || !port ? `http://${site.domain}/` : `http://${site.domain}:${port}/`; window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path: `/probe?add=${encodeURIComponent(url)}&site=${encodeURIComponent(site.domain)}` } })); } },
          { icon: <Power />, label: site.enabled ? t("productWebsitePage.disableSite") : t("productWebsitePage.enableSite"), onSelect: () => { setPending({ site, action: site.enabled ? "disable" : "enable" }); } },
          !site.k8s && { icon: <Trash2 />, label: t("productWebsitePage.deleteSite"), destructive: true, onSelect: () => { setPending({ site, action: "delete" }); } },
        ] as Array<SiteAction | false | undefined | "">).filter(Boolean) as SiteAction[];
        const nginxForeign = listed.nginx?.foreign;
        const nginxMissing = listed.nginx && !listed.nginx.installed;
        const nginxStopped = listed.nginx?.installed && listed.nginx.state !== "active";
        return (
          <>
            {!windowsHost && <SiteCertsSync hostId={state.hostId} tick={certTick} listed={state.output} onCerts={setCerts} />}
            {dnsOpen && <DnsManagerDialog open={dnsOpen} onOpenChange={closeOrOpenDns} />}
            <CertOverviewDialog open={certOverview} onOpenChange={(open) => { setCertOverview(open); if (!open) setCertTick((value) => value + 1); }} />
            {nginxForeign ? <div role="status" className="rounded-xl border border-warning/40 bg-warning/10 p-3 text-sm">{t("productWebsitePage.anotherNginxIsAlready", { path: nginxForeign })}</div>
              : nginxMissing && (windowsHost
                ? <div role="status" className="flex flex-wrap items-center gap-3 rounded-xl border border-warning/40 bg-warning/10 p-3 text-sm"><span className="min-w-0 flex-1">{t("productWebsitePage.sitesOnWindowsRun")}</span><Button size="sm" onClick={() => void installNginx()} disabled={saving || !state.ready}>{saving ? <RefreshCw className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{t("productWebsitePage.installNginx")}</Button></div>
                : listed.apache
                  ? <div role="status" className="rounded-xl border border-warning/40 bg-warning/10 p-3 text-sm">{t("aiPhone.apacheHolds", { unit: listed.apache.unit, count: listed.apache.vhosts ? t("aiPhone.apacheVhosts", { n: listed.apache.vhosts }) : "" })}</div>
                  : <div role="status" className="rounded-xl border border-warning/40 bg-warning/10 p-3 text-sm">{t("productWebsitePage.nginxIsNotInstalled")}</div>)}
            {listed.iis && <div role="status" className="rounded-xl border border-warning/40 bg-warning/10 p-3 text-sm">{t("productWebsitePage.iisW3svcIsRunning")}</div>}
            {windowsHost && !nginxMissing && <p className="text-xs text-muted-foreground">{t("productWebsitePage.onWindowsSitesCan")}</p>}
            {nginxStopped && <div role="status" className="rounded-xl border border-border/70 bg-muted/40 p-3 text-sm text-muted-foreground">{t("productWebsitePage.nginxIsNotRunning")}</div>}
            <Card>
              <CardHeader>
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div>
                    <CardTitle>{t("productWebsitePage.sites")}</CardTitle>
                    <CardDescription>{t("productWebsitePage.sites2", { count: listed.sites.length })}</CardDescription>
                  </div>
                  <div className="flex flex-wrap gap-2">
                    <PageActions primary={<Button size="sm" onClick={() => setEditing({ draft: draftFor(undefined, rootBase) })} disabled={!state.ready || Boolean(nginxMissing)}><Plus className="h-4 w-4" />{t("productWebsitePage.newSite")}</Button>}><Button variant="outline" size="sm" onClick={() => void state.run("list")} disabled={!state.ready || state.busy}><RefreshCw className={`h-4 w-4 ${state.busy ? "animate-spin" : ""}`} />{t("common.refresh")}</Button>{!windowsHost && <Button variant="outline" size="sm" onClick={() => setCertOverview(true)}><ShieldCheck className="h-4 w-4" />{t("productWebsitePage.allCertificates")}</Button>}{isAdmin && <Button variant="outline" size="sm" onClick={() => setDnsOpen(true)}><Globe className="h-4 w-4" />{t("dnsManage.menu")}</Button>}</PageActions>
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
                  emptyTitle={t("productWebsitePage.noSitesYet")}
                  emptyAction={!nginxMissing ? <Button size="sm" variant="outline" onClick={() => setEditing({ draft: draftFor(undefined, rootBase) })} disabled={!state.ready}><Plus className="h-4 w-4" />{t("productWebsitePage.createYourFirstSite")}</Button> : undefined}
                  searchPlaceholder={t("productWebsitePage.searchDomainOrPath")}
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
                          <Popover open={menuSite === site.file} onOpenChange={(open) => setMenuSite(open ? site.file : "")} trigger={<Button size="sm" variant="ghost" aria-label={t("productWebsitePage.moreActions")} onClick={() => setMenuSite(menuSite === site.file ? "" : site.file)}><MoreHorizontal className="h-4 w-4" /></Button>}>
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
                        <p className="text-sm font-medium">{t("productWebsitePage.sitesAlreadyOnThis", { n: existing.length })}</p>
                        <p className="text-xs text-muted-foreground">{t("productWebsitePage.notCreatedByThe")}</p>
                      </div>
                      <ul className="divide-y rounded-lg border">
                        {existing.map((site, index) => (
                          <li key={`${site.file}:${index}`} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-3 py-3 text-sm">
                            <div className="min-w-0 flex-1 basis-72">
                              <div className="flex flex-wrap items-center gap-2">
                                <span className="font-medium">{site.names[0] || t("productWebsitePage.defaultSite")}</span>
                                {site.names.slice(1).map((name) => <Badge key={name} variant="secondary">{name}</Badge>)}
                                <span className="text-xs text-muted-foreground">:{site.listen.join(", :")}</span>
                              </div>
                              <p className="mt-1 break-all text-xs text-muted-foreground">{site.proxy ? t("productWebsitePage.proxy", { p: site.proxy }) : site.root ? t("productWebsitePage.root", { r: site.root }) : t("productWebsitePage.noRootOrProxy")}</p>
                              <p className="break-all font-mono text-micro text-muted-foreground">{site.file}</p>
                            </div>
                            <Button size="sm" variant="ghost" onClick={() => { window.location.href = `/app/files?hostId=${encodeURIComponent(state.hostId)}&path=${encodeURIComponent(site.file.replace(/\/[^/]*$/, "") || "/")}`; }}>{t("productWebsitePage.openConfigFolder")}</Button>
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
                  <DialogTitle>{editing?.site ? t("productWebsitePage.editSite") : launch ? t("blueprints.fromBlueprint") : t("productWebsitePage.newSite")}</DialogTitle>
                  <DialogDescription>{editing?.site ? t("productWebsitePage.theConfigIsChecked") : launch ? t("blueprints.fromBlueprintHint") : t("productWebsitePage.threeStepsKindAddress")}</DialogDescription>
                </DialogHeader>
                {editing && launch && state.hostId ? <BlueprintLaunch blueprint={launch} hostId={state.hostId} initial={editing.draft.domain ? { domain: editing.draft.domain } : undefined} onBack={() => setLaunch(null)} onNavigate={(path) => window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path } }))} />
                  : editing && <SiteForm draft={editing.draft} onChange={(draft) => setEditing({ ...editing, draft })} site={editing.site} windowsHost={windowsHost} rootBase={rootBase} saving={saving} onCancel={() => setEditing(null)} onSave={persist} onBlueprint={editing.site ? undefined : setLaunch} taken={listed.sites.map((site) => site.domain)} />}
              </DialogContent>
            </Dialog>

            <Dialog open={Boolean(viewer)} onOpenChange={(open) => !open && setViewer(null)}>
              <DialogContent className="max-w-3xl">
                <DialogHeader>
                  <DialogTitle>{viewer?.title}</DialogTitle>
                  <DialogDescription>{t("productWebsitePage.readOnlyLast100")}</DialogDescription>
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
                  <DialogTitle>{pending?.action === "delete" ? t("productWebsitePage.deleteSite") : pending?.action === "enable" ? t("productWebsitePage.enableSite") : t("productWebsitePage.disableSite")}</DialogTitle>
                  <DialogDescription>
                    {pending?.action === "delete"
                      ? t("productWebsitePage.removesTheNginxConfig", { domain: pending?.site.domain || "" }) + " " + t("siteDelete.backups")
                      : t("productWebsitePage.thisWillAndReload", { domain: pending?.site.domain || "", action: pending?.action === "enable" ? t("productWebsitePage.enable") : t("productWebsitePage.disable") })}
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
