import { FolderOpen, HardDrive, Sparkles, TerminalSquare, Trash2 } from "lucide-react";
import "@/i18n/pages/disk-cleanup";
import { useI18n } from "@/i18n";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { openAppPath } from "@/lib/app-navigate";
import { askAI } from "@/lib/ask-ai";
import type { StorageFilesystem } from "@/pages/storage/types";

function openTerminalCommand(hostId: string, command: string) {
  openAppPath(`/hosts/${encodeURIComponent(hostId)}/terminal?command=${encodeURIComponent(command)}`);
}

export function DiskCleanupCard({
  hostId,
  filesystems,
  windows = false,
}: {
  hostId: string;
  filesystems: StorageFilesystem[];
  windows?: boolean;
}) {
  const { t, tx } = useI18n();
  const usedPct = (fs?: StorageFilesystem) => (fs && fs.size > 0 ? (fs.used / fs.size) * 100 : 0);
  const topMount = filesystems
    .filter((fs) => fs.mountpoint && !fs.mountpoint.startsWith("/boot"))
    .sort((a, b) => usedPct(b) - usedPct(a))[0];
  const mount = topMount?.mountpoint || (windows ? "C:\\" : "/");
  const pct = Math.round(usedPct(topMount));
  const safeMount = windows
    ? (/^[A-Za-z]:\\?$/.test(mount) ? (mount.endsWith("\\") ? mount : `${mount}\\`) : "C:\\")
    : (/^\/[a-zA-Z0-9._/-]*$/.test(mount) ? mount : "/");

  return (
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-2">
        <div>
          <CardTitle className="flex items-center gap-2">
            <Trash2 className="h-4 w-4 text-primary" />
            {t("diskCleanup.title")}
          </CardTitle>
          <CardDescription>{t("diskCleanup.description")}</CardDescription>
        </div>
        {topMount && (
          <Badge variant={pct >= 85 ? "danger" : pct >= 70 ? "warning" : "secondary"}>
            {t("diskCleanup.highestMount", { mount: safeMount, pct })}
          </Badge>
        )}
      </CardHeader>
      <CardContent>
        <div className="grid gap-2.5 sm:grid-cols-2 xl:grid-cols-4">
          <div className="flex flex-col justify-between gap-2 rounded-xl border bg-muted/20 p-3">
            <div>
              <p className="text-sm font-medium">{t("diskCleanup.scanLargeDirs")}</p>
              <p className="mt-0.5 text-xs text-muted-foreground">{t("diskCleanup.scanLargeDirsDesc", { mount: safeMount })}</p>
            </div>
            <div className="flex flex-wrap gap-1.5">
              <Button
                size="sm"
                variant="outline"
                onClick={() => openTerminalCommand(
                  hostId,
                  windows
                    ? `Get-ChildItem '${safeMount}' -Directory -ErrorAction SilentlyContinue | ForEach-Object { $s=(Get-ChildItem $_.FullName -Recurse -File -ErrorAction SilentlyContinue | Measure-Object -Property Length -Sum).Sum; [pscustomobject]@{ Folder=$_.FullName; SizeGB=[math]::Round($s/1GB,2) } } | Sort-Object SizeGB -Descending | Select-Object -First 15 | Format-Table -AutoSize`
                    : `du -xhd1 ${safeMount} 2>/dev/null | sort -hr | head -n 15`,
                )}
              >
                <TerminalSquare className="h-3.5 w-3.5" />
                {t("diskCleanup.scanLargeDirs")}
              </Button>
              <Button
                size="sm"
                variant="ghost"
                onClick={() => openAppPath(`/hosts/${encodeURIComponent(hostId)}/files?path=${encodeURIComponent(safeMount)}`)}
              >
                <FolderOpen className="h-3.5 w-3.5" />
                {t("diskCleanup.openFiles")}
              </Button>
            </div>
          </div>

          <div className="flex flex-col justify-between gap-2 rounded-xl border bg-muted/20 p-3">
            <div>
              <p className="text-sm font-medium">{windows ? tx("清理系统临时文件", "Clean Windows Temp") : t("diskCleanup.pruneDocker")}</p>
              <p className="mt-0.5 text-xs text-muted-foreground">{windows ? tx("统计并清理 Windows Temp 与用户临时目录", "Inspect and clean Windows Temp folders") : t("diskCleanup.pruneDockerDesc")}</p>
            </div>
            <div>
              <Button
                size="sm"
                variant="outline"
                onClick={() => openTerminalCommand(
                  hostId,
                  windows
                    ? `foreach ($p in @('C:\\Windows\\Temp', $env:TEMP)) { $s=(Get-ChildItem $p -Recurse -File -ErrorAction SilentlyContinue | Measure-Object Length -Sum).Sum; Write-Output ("$p : " + [math]::Round($s/1MB,1) + ' MB'); Get-ChildItem $p -Force -ErrorAction SilentlyContinue | Remove-Item -Recurse -Force -ErrorAction SilentlyContinue }`
                    : "docker system df && docker builder prune -f && docker image prune -f",
                )}
              >
                <HardDrive className="h-3.5 w-3.5" />
                {windows ? tx("清理临时目录", "Clean Temp") : t("diskCleanup.pruneDocker")}
              </Button>
            </div>
          </div>

          <div className="flex flex-col justify-between gap-2 rounded-xl border bg-muted/20 p-3">
            <div>
              <p className="text-sm font-medium">{windows ? tx("分析 Windows 更新缓存", "Analyze WinSxS / Update Cache") : t("diskCleanup.vacuumLogs")}</p>
              <p className="mt-0.5 text-xs text-muted-foreground">{windows ? tx("查看 SoftwareDistribution 与组件存储占用", "Check SoftwareDistribution & WinSxS reclaimable space") : t("diskCleanup.vacuumLogsDesc")}</p>
            </div>
            <div>
              <Button
                size="sm"
                variant="outline"
                onClick={() => openTerminalCommand(
                  hostId,
                  windows
                    ? `$s=(Get-ChildItem 'C:\\Windows\\SoftwareDistribution\\Download' -Recurse -File -ErrorAction SilentlyContinue | Measure-Object Length -Sum).Sum; Write-Output ('Update Download Cache: ' + [math]::Round($s/1MB,1) + ' MB'); dism /online /Cleanup-Image /AnalyzeComponentStore`
                    : "journalctl --disk-usage && journalctl --vacuum-time=7d",
                )}
              >
                <TerminalSquare className="h-3.5 w-3.5" />
                {windows ? tx("检查更新缓存", "Analyze cache") : t("diskCleanup.vacuumLogs")}
              </Button>
            </div>
          </div>

          <div className="flex flex-col justify-between gap-2 rounded-xl border border-primary/25 bg-primary/5 p-3">
            <div>
              <p className="text-sm font-medium">{t("diskCleanup.askAI")}</p>
              <p className="mt-0.5 text-xs text-muted-foreground">{t("diskCleanup.askAIDesc")}</p>
            </div>
            <div>
              <Button
                size="sm"
                onClick={() => askAI({
                  hostId,
                  prompt: t("diskCleanup.askPrompt", { host: hostId, mount: safeMount, pct }),
                })}
              >
                <Sparkles className="h-3.5 w-3.5" />
                {t("diskCleanup.askAI")}
              </Button>
            </div>
          </div>
        </div>
      </CardContent>
    </Card>
  );
}
