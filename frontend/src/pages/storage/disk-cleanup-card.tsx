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
}: {
  hostId: string;
  filesystems: StorageFilesystem[];
}) {
  const { t } = useI18n();
  const usedPct = (fs?: StorageFilesystem) => (fs && fs.size > 0 ? (fs.used / fs.size) * 100 : 0);
  const topMount = filesystems
    .filter((fs) => fs.mountpoint && !fs.mountpoint.startsWith("/boot"))
    .sort((a, b) => usedPct(b) - usedPct(a))[0];
  const mount = topMount?.mountpoint || "/";
  const pct = Math.round(usedPct(topMount));
  const safeMount = /^\/[a-zA-Z0-9._/-]*$/.test(mount) ? mount : "/";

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
                onClick={() => openTerminalCommand(hostId, `du -xhd1 ${safeMount} 2>/dev/null | sort -hr | head -n 15`)}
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
              <p className="text-sm font-medium">{t("diskCleanup.pruneDocker")}</p>
              <p className="mt-0.5 text-xs text-muted-foreground">{t("diskCleanup.pruneDockerDesc")}</p>
            </div>
            <div>
              <Button
                size="sm"
                variant="outline"
                onClick={() => openTerminalCommand(hostId, "docker system df && docker builder prune -f && docker image prune -f")}
              >
                <HardDrive className="h-3.5 w-3.5" />
                {t("diskCleanup.pruneDocker")}
              </Button>
            </div>
          </div>

          <div className="flex flex-col justify-between gap-2 rounded-xl border bg-muted/20 p-3">
            <div>
              <p className="text-sm font-medium">{t("diskCleanup.vacuumLogs")}</p>
              <p className="mt-0.5 text-xs text-muted-foreground">{t("diskCleanup.vacuumLogsDesc")}</p>
            </div>
            <div>
              <Button
                size="sm"
                variant="outline"
                onClick={() => openTerminalCommand(hostId, "journalctl --disk-usage && journalctl --vacuum-time=7d")}
              >
                <TerminalSquare className="h-3.5 w-3.5" />
                {t("diskCleanup.vacuumLogs")}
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
