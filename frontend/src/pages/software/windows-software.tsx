import { useMemo, useState } from "react";
import { Download, FileCode2, FolderOpen, Package, Search, TerminalSquare, Trash2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { DataTable, type DataColumn } from "@/components/data-table";
import { Input } from "@/components/ui/input";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useI18n } from "@/i18n";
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

const QUICK_WINGET: Array<{ id: string; name: string; desc: [string, string] }> = [
  { id: "Git.Git", name: "Git for Windows", desc: ["分布式版本控制工具", "Version control system"] },
  { id: "7zip.7zip", name: "7-Zip", desc: ["高压缩比解压缩工具", "File archiver"] },
  { id: "Microsoft.PowerShell", name: "PowerShell 7", desc: ["新一代跨平台 PowerShell (pwsh)", "Modern PowerShell 7 (pwsh)"] },
  { id: "Python.Python.3.12", name: "Python 3.12", desc: ["Python 运行环境与 pip", "Python 3.12 runtime"] },
  { id: "OpenJS.NodeJS.LTS", name: "Node.js LTS", desc: ["Node.js 长期支持版本", "Node.js LTS runtime"] },
  { id: "Microsoft.VCRedist.2015+.x64", name: "VC++ Redistributable", desc: ["常见服务与软件运行库", "Visual C++ 2015-2022 runtime"] },
  { id: "nssm.nssm", name: "NSSM", desc: ["将任意程序注册为 Windows 服务", "Non-Sucking Service Manager"] },
  { id: "Sysinternals.ProcessExplorer", name: "Process Explorer", desc: ["微软官方高级进程排查工具", "Microsoft Sysinternals Process Explorer"] },
];

const WIN_CONFIGS: Array<{ title: [string, string]; path: string; desc: [string, string] }> = [
  { title: ["Hosts 文件", "Hosts file"], path: `C:\\Windows\\System32\\drivers\\etc\\hosts`, desc: ["本地静态域名解析映射", "Local hostname resolution map"] },
  { title: ["OpenSSH 服务配置", "OpenSSH Server config"], path: `C:\\ProgramData\\ssh\\sshd_config`, desc: ["Windows OpenSSH Server 配置", "Windows OpenSSH Server config"] },
  { title: ["IIS 全局配置", "IIS global config"], path: `C:\\Windows\\System32\\inetsrv\\config\\applicationHost.config`, desc: ["IIS 站点与应用池主配置", "IIS global applicationHost config"] },
  { title: ["ServerPanel Agent 目录", "ServerPanel Agent directory"], path: `C:\\ProgramData\\ServerPanel\\Agent`, desc: ["Agent 配置、任务与日志目录", "Agent data, cron and logs directory"] },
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
  const { tx } = useI18n();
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
      header: tx("程序名称", "Program"),
      required: true,
      value: (row) => row.name,
      cell: (row) => (
        <div className="min-w-0">
          <p className="truncate font-medium" title={row.name}>{row.name}</p>
          {row.publisher && <p className="truncate text-xs text-muted-foreground">{row.publisher}</p>}
        </div>
      ),
    },
    { key: "version", header: tx("版本", "Version"), value: (row) => row.version, className: "font-mono text-xs", cell: (row) => row.version || "—" },
    { key: "source", header: tx("来源", "Source"), value: (row) => row.source, cell: (row) => <Badge variant="outline">{row.source}</Badge> },
    {
      key: "actions",
      header: tx("操作", "Actions"),
      align: "right",
      className: "whitespace-nowrap",
      cell: (row) => (
        <div className="flex justify-end gap-1">
          {row.path && (
            <Button size="sm" variant="ghost" onClick={() => openAppPath(`/hosts/${encodeURIComponent(hostId)}/files?path=${encodeURIComponent(row.path)}`)}>
              <FolderOpen className="h-3.5 w-3.5" />
              {tx("目录", "Folder")}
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
              {tx("卸载", "Uninstall")}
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
        <TabsTrigger value="installed"><Package className="h-4 w-4" />{tx("已安装程序", "Installed programs")} ({programs.length})</TabsTrigger>
        {isAdmin && <TabsTrigger value="winget"><Download className="h-4 w-4" />{tx("Winget 安装与更新", "Winget install & updates")}</TabsTrigger>}
        {isAdmin && <TabsTrigger value="configs"><FileCode2 className="h-4 w-4" />{tx("系统配置", "Config files")}</TabsTrigger>}
      </TabsList>

      <TabsContent value="installed" className="space-y-4">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2"><Package className="h-4 w-4 text-primary" />{tx("Windows 已安装程序清单", "Windows installed programs")}</CardTitle>
            <CardDescription>{tx("从 Windows 注册表与软件清单实时采集，支持快速检索与通过 Winget 在终端静默卸载。", "Collected from the Windows registry; search installed software or uninstall via Winget in Terminal.")}</CardDescription>
          </CardHeader>
          <CardContent>
            <DataTable
              id="windows-installed-programs"
              columns={columns}
              rows={programs}
              rowKey={(row) => `${row.id}-${row.version}`}
              loading={loading && !programs.length}
              searchPlaceholder={tx("搜索程序名、发布者或版本...", "Search program, publisher or version...")}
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
              <CardTitle className="flex items-center gap-2"><Download className="h-4 w-4 text-primary" />{tx("Winget 搜索与一键安装", "Winget search & quick install")}</CardTitle>
              <CardDescription>{tx("通过微软官方包管理器 winget 搜索或静默安装常用 Windows 运维工具。", "Search or silently install common Windows server tools using winget.")}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="flex flex-wrap gap-2">
                <Input
                  className="h-9 max-w-sm font-mono text-sm"
                  value={wingetQuery}
                  onChange={(e) => setWingetQuery(e.target.value)}
                  placeholder={tx("输入 Winget 包 ID 或关键字，如 Git.Git / nginx", "Package ID or keyword, e.g. Git.Git")}
                />
                <Button
                  size="sm"
                  variant="outline"
                  disabled={!wingetQuery.trim()}
                  onClick={() => openTerminal(hostId, `winget search ${psSingle(wingetQuery.trim())} --accept-source-agreements`)}
                >
                  <Search className="h-3.5 w-3.5" />
                  {tx("终端搜索", "Search in terminal")}
                </Button>
                <Button
                  size="sm"
                  disabled={!safeWinget}
                  onClick={() => openTerminal(hostId, `winget install --id ${psSingle(wingetQuery.trim())} --exact --silent --accept-package-agreements --accept-source-agreements`)}
                >
                  <TerminalSquare className="h-3.5 w-3.5" />
                  {tx("按 ID 静默安装", "Install by ID")}
                </Button>
              </div>
              <div className="grid gap-2.5 sm:grid-cols-2 xl:grid-cols-4">
                {QUICK_WINGET.map((pkg) => (
                  <div key={pkg.id} className="flex flex-col justify-between gap-2 rounded-xl border bg-muted/20 p-3">
                    <div>
                      <p className="text-sm font-medium">{pkg.name}</p>
                      <p className="font-mono text-micro text-muted-foreground">{pkg.id}</p>
                      <p className="mt-1 text-xs text-muted-foreground">{tx(pkg.desc[0], pkg.desc[1])}</p>
                    </div>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => openTerminal(hostId, `winget install --id ${psSingle(pkg.id)} --exact --silent --accept-package-agreements --accept-source-agreements`)}
                    >
                      <Download className="h-3.5 w-3.5" />
                      {tx("安装", "Install")}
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
              <CardTitle className="flex items-center gap-2"><FileCode2 className="h-4 w-4 text-primary" />{tx("Windows 常用配置文件", "Common Windows config files")}</CardTitle>
              <CardDescription>{tx("一键跳转到文件管理器查看或编辑 Windows 系统与服务配置文件。", "Jump straight to File Manager to inspect or edit Windows configuration files.")}</CardDescription>
            </CardHeader>
            <CardContent className="grid gap-3 sm:grid-cols-2">
              {WIN_CONFIGS.map((cfg) => (
                <div key={cfg.path} className="flex items-center justify-between gap-3 rounded-xl border bg-muted/20 p-3">
                  <div className="min-w-0">
                    <p className="text-sm font-medium">{tx(cfg.title[0], cfg.title[1])}</p>
                    <p className="truncate font-mono text-xs text-muted-foreground" title={cfg.path}>{cfg.path}</p>
                    <p className="mt-0.5 text-xs text-muted-foreground">{tx(cfg.desc[0], cfg.desc[1])}</p>
                  </div>
                  <Button size="sm" variant="outline" onClick={() => openAppPath(`/hosts/${encodeURIComponent(hostId)}/files?path=${encodeURIComponent(cfg.path)}`)}>
                    <FolderOpen className="h-3.5 w-3.5" />
                    {tx("打开", "Open")}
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
