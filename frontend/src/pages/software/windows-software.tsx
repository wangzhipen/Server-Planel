import { useMemo, useState } from "react";
import { Download, FileCode2, FolderOpen, Package, Search, TerminalSquare, Trash2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { DataTable, type DataColumn } from "@/components/data-table";
import { Input } from "@/components/ui/input";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useI18n } from "@/i18n";
import "@/i18n/pages/windows-workbench";
import { openAppPath } from "@/lib/app-navigate";
import { PackageUpdates } from "@/pages/software-host-tools";

type InstalledRow = {
  id: string;
  name: string;
  version: string;
  publisher: string;
  source: string;
  path: string;
};

const QUICK_WINGET: Array<{ id: string; name: string; descKey: string }> = [
  { id: "Git.Git", name: "Git for Windows", descKey: "winWb.softPkgGit" },
  { id: "7zip.7zip", name: "7-Zip", descKey: "winWb.softPkg7zip" },
  { id: "Microsoft.PowerShell", name: "PowerShell 7", descKey: "winWb.softPkgPwsh" },
  { id: "Python.Python.3.12", name: "Python 3.12", descKey: "winWb.softPkgPython" },
  { id: "OpenJS.NodeJS.LTS", name: "Node.js LTS", descKey: "winWb.softPkgNode" },
  { id: "Microsoft.VCRedist.2015+.x64", name: "VC++ Redistributable", descKey: "winWb.softPkgVcredist" },
  { id: "nssm.nssm", name: "NSSM", descKey: "winWb.softPkgNssm" },
  { id: "Sysinternals.ProcessExplorer", name: "Process Explorer", descKey: "winWb.softPkgProcexp" },
];

const WIN_CONFIGS: Array<{ titleKey: string; path: string; descKey: string }> = [
  { titleKey: "winWb.softCfgHostsTitle", path: `C:\\Windows\\System32\\drivers\\etc\\hosts`, descKey: "winWb.softCfgHostsDesc" },
  { titleKey: "winWb.softCfgSshTitle", path: `C:\\ProgramData\\ssh\\sshd_config`, descKey: "winWb.softCfgSshDesc" },
  { titleKey: "winWb.softCfgIisTitle", path: `C:\\Windows\\System32\\inetsrv\\config\\applicationHost.config`, descKey: "winWb.softCfgIisDesc" },
  { titleKey: "winWb.softCfgAgentTitle", path: `C:\\ProgramData\\ServerPanel\\Agent`, descKey: "winWb.softCfgAgentDesc" },
];

function openTerminal(hostId: string, command: string) {
  openAppPath(`/hosts/${encodeURIComponent(hostId)}/terminal?command=${encodeURIComponent(command)}`);
}

function psSingle(value: string) {
  return `'${value.replace(/'/g, "''")}'`;
}

export function WindowsSoftwareWorkbench({
  hostId,
  installedRaw,
  loading,
  isAdmin,
}: {
  hostId: string;
  installedRaw: Array<Record<string, unknown>>;
  loading: boolean;
  isAdmin: boolean;
}) {
  const { t } = useI18n();
  const [wingetQuery, setWingetQuery] = useState("");

  const programs = useMemo<InstalledRow[]>(() => {
    return installedRaw.map((item, idx) => ({
      id: String(item.id || item.name || idx),
      name: String(item.name || item.softwareName || item.id || "—"),
      version: String(item.version || item.installedVersion || "—"),
      publisher: String(item.publisher || item.vendor || ""),
      source: String(item.source || item.manager || "Registry"),
      path: String(item.installDir || item.installPath || item.path || ""),
    }));
  }, [installedRaw]);

  const columns: DataColumn<InstalledRow>[] = [
    {
      key: "name",
      header: t("winWb.softColProgram"),
      required: true,
      value: (row) => row.name,
      cell: (row) => (
        <div className="min-w-0">
          <p className="truncate font-medium" title={row.name}>{row.name}</p>
          {row.publisher && <p className="truncate text-xs text-muted-foreground">{row.publisher}</p>}
        </div>
      ),
    },
    { key: "version", header: t("winWb.softColVersion"), value: (row) => row.version, className: "font-mono text-xs", cell: (row) => row.version || "—" },
    { key: "source", header: t("winWb.softColSource"), value: (row) => row.source, cell: (row) => <Badge variant="outline">{row.source}</Badge> },
    {
      key: "actions",
      header: t("winWb.softColActions"),
      align: "right",
      className: "whitespace-nowrap",
      cell: (row) => (
        <div className="flex justify-end gap-1">
          {row.path && (
            <Button size="sm" variant="ghost" onClick={() => openAppPath(`/hosts/${encodeURIComponent(hostId)}/files?path=${encodeURIComponent(row.path)}`)}>
              <FolderOpen className="h-3.5 w-3.5" />
              {t("winWb.softFolder")}
            </Button>
          )}
          {isAdmin && (
            <Button
              size="sm"
              variant="ghost"
              className="text-destructive hover:text-destructive"
              onClick={() => openTerminal(
                hostId,
                `winget uninstall --name ${psSingle(row.name)} --silent --accept-source-agreements`,
              )}
            >
              <Trash2 className="h-3.5 w-3.5" />
              {t("winWb.softUninstall")}
            </Button>
          )}
        </div>
      ),
    },
  ];

  const safeWinget = /^[A-Za-z0-9._+-]{2,120}$/.test(wingetQuery.trim());

  return (
    <Tabs defaultValue="installed">
      <TabsList>
        <TabsTrigger value="installed"><Package className="h-4 w-4" />{t("winWb.softTabInstalled")} ({programs.length})</TabsTrigger>
        {isAdmin && <TabsTrigger value="winget"><Download className="h-4 w-4" />{t("winWb.softTabWinget")}</TabsTrigger>}
        {isAdmin && <TabsTrigger value="configs"><FileCode2 className="h-4 w-4" />{t("winWb.softTabConfigs")}</TabsTrigger>}
      </TabsList>

      <TabsContent value="installed" className="space-y-4">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2"><Package className="h-4 w-4 text-primary" />{t("winWb.softListTitle")}</CardTitle>
            <CardDescription>{t("winWb.softListDesc")}</CardDescription>
          </CardHeader>
          <CardContent>
            <DataTable
              id="windows-installed-programs"
              columns={columns}
              rows={programs}
              rowKey={(row) => `${row.id}-${row.version}`}
              loading={loading && !programs.length}
              searchPlaceholder={t("winWb.softSearchPlaceholder")}
              searchText={(row) => `${row.name} ${row.publisher} ${row.version} ${row.source}`}
              exportName="windows-programs"
            />
          </CardContent>
        </Card>
      </TabsContent>

      {isAdmin && (
        <TabsContent value="winget" className="space-y-4">
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2"><Download className="h-4 w-4 text-primary" />{t("winWb.softWingetTitle")}</CardTitle>
              <CardDescription>{t("winWb.softWingetDesc")}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="flex flex-wrap gap-2">
                <Input
                  className="h-9 max-w-sm font-mono text-sm"
                  value={wingetQuery}
                  onChange={(e) => setWingetQuery(e.target.value)}
                  placeholder={t("winWb.softWingetInput")}
                />
                <Button
                  size="sm"
                  variant="outline"
                  disabled={!wingetQuery.trim()}
                  onClick={() => openTerminal(hostId, `winget search ${psSingle(wingetQuery.trim())} --accept-source-agreements`)}
                >
                  <Search className="h-3.5 w-3.5" />
                  {t("winWb.softWingetSearch")}
                </Button>
                <Button
                  size="sm"
                  disabled={!safeWinget}
                  onClick={() => openTerminal(hostId, `winget install --id ${psSingle(wingetQuery.trim())} --exact --silent --accept-package-agreements --accept-source-agreements`)}
                >
                  <TerminalSquare className="h-3.5 w-3.5" />
                  {t("winWb.softWingetInstallId")}
                </Button>
              </div>
              <div className="grid gap-2.5 sm:grid-cols-2 xl:grid-cols-4">
                {QUICK_WINGET.map((pkg) => (
                  <div key={pkg.id} className="flex flex-col justify-between gap-2 rounded-xl border bg-muted/20 p-3">
                    <div>
                      <p className="text-sm font-medium">{pkg.name}</p>
                      <p className="font-mono text-micro text-muted-foreground">{pkg.id}</p>
                      <p className="mt-1 text-xs text-muted-foreground">{t(pkg.descKey)}</p>
                    </div>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => openTerminal(hostId, `winget install --id ${psSingle(pkg.id)} --exact --silent --accept-package-agreements --accept-source-agreements`)}
                    >
                      <Download className="h-3.5 w-3.5" />
                      {t("winWb.softInstall")}
                    </Button>
                  </div>
                ))}
              </div>
            </CardContent>
          </Card>
          <PackageUpdates key={hostId} hostId={hostId} />
        </TabsContent>
      )}

      {isAdmin && (
        <TabsContent value="configs" className="space-y-4">
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2"><FileCode2 className="h-4 w-4 text-primary" />{t("winWb.softCfgTitle")}</CardTitle>
              <CardDescription>{t("winWb.softCfgDesc")}</CardDescription>
            </CardHeader>
            <CardContent className="grid gap-3 sm:grid-cols-2">
              {WIN_CONFIGS.map((cfg) => (
                <div key={cfg.path} className="flex items-center justify-between gap-3 rounded-xl border bg-muted/20 p-3">
                  <div className="min-w-0">
                    <p className="text-sm font-medium">{t(cfg.titleKey)}</p>
                    <p className="truncate font-mono text-xs text-muted-foreground" title={cfg.path}>{cfg.path}</p>
                    <p className="mt-0.5 text-xs text-muted-foreground">{t(cfg.descKey)}</p>
                  </div>
                  <Button size="sm" variant="outline" onClick={() => openAppPath(`/hosts/${encodeURIComponent(hostId)}/files?path=${encodeURIComponent(cfg.path)}`)}>
                    <FolderOpen className="h-3.5 w-3.5" />
                    {t("winWb.softOpen")}
                  </Button>
                </div>
              ))}
            </CardContent>
          </Card>
        </TabsContent>
      )}
    </Tabs>
  );
}
