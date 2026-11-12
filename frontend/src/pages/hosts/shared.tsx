// Helpers and small views of the hosts page: the selected host's overview,
// services and software, and the Agent install command.
import { Activity, Copy, Cpu, HardDrive, MemoryStick } from "lucide-react";
import { v8Api, type V8HostCapabilities } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { useToast } from "@/components/ui/toast";
import { copyText as copyToClipboard } from "@/lib/clipboard";
import { AgentVersionDetail, friendlyVersion } from "@/pages/agent-upgrade";
import { formatTimestamp } from "@/lib/formatters";

export function requireSuccess<T extends { success: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export type AgentEnrollmentDisplay = Pick<
  Awaited<ReturnType<typeof v8Api.issueHostAgentEnrollmentToken>>,
  "agentId" | "hostId" | "registrationToken" | "expiresInSeconds" | "panelBaseURL" | "agentEndpoint" | "linuxInstallCommand" | "installCommand"
>;

export function statusVariant(status?: string) {
  if (status === "online" || status === "active" || status === "running")
    return "success" as const;
  if (status === "offline" || status === "failed") return "danger" as const;
  return "warning" as const;
}

export function SystemOverview({
  capabilities,
  system,
  hostId,
  isAdmin,
}: {
  capabilities?: V8HostCapabilities;
  system?: V8HostCapabilities["system"];
  hostId: string;
  isAdmin: boolean;
}) {
  const { t } = useI18n();
  return (
    <div className="space-y-5">
      <div className="grid gap-3 sm:grid-cols-3">
        <Info
          icon={Cpu}
          label={t("hosts.cpuModel")}
          value={system?.cpuModel || "—"}
        />
        <Info
          icon={MemoryStick}
          label={t("hosts.memoryInfo")}
          value={system?.memory ? t("common.collected") : "—"}
        />
        <Info
          icon={HardDrive}
          label={t("hosts.diskInfo")}
          value={
            system?.disks?.length
              ? t("common.mountPoints", { count: system.disks.length })
              : "—"
          }
        />
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        <Detail label={t("hosts.hostname")} value={system?.hostname} />
        <Detail
          label={t("hosts.systemVersion")}
          value={(system?.os || "—") + " " + (system?.osVersion || "")}
        />
        <Detail label={t("hosts.kernel")} value={system?.kernel} />
        <Detail label={t("hosts.architecture")} value={system?.architecture} />
        {capabilities?.agent.version && isAdmin ? (
          <AgentVersionDetail hostId={hostId} version={capabilities.agent.version} isAdmin={isAdmin} />
        ) : (
          <Detail
            label={t("common.agent")}
            value={friendlyVersion(capabilities?.agent.version)}
          />
        )}
        <Detail
          label={t("hosts.lastHeartbeat")}
          value={formatTimestamp(capabilities?.agent.lastHeartbeat)}
        />
      </div>
    </div>
  );
}

export function ServiceTable({ capabilities }: { capabilities?: V8HostCapabilities }) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("hosts.services")}</TableHead>
          <TableHead>{t("common.status")}</TableHead>
          <TableHead>{t("hosts.capability")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {capabilities?.services?.map((service) => (
          <TableRow key={service.name}>
            <TableCell className="font-medium">{service.name}</TableCell>
            <TableCell>
              <Badge variant={statusVariant(service.status)}>
                {statusLabel(service.status, t)}
              </Badge>
            </TableCell>
            <TableCell className="text-xs text-muted-foreground">
              {service.canViewLogs
                ? t("hosts.canViewLogs")
                : t("hosts.noLogPermission")}
              {service.canRestart ? " · " + t("hosts.canRestart") : ""}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

export function SoftwareTable({
  capabilities,
}: {
  capabilities?: V8HostCapabilities;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("hosts.software")}</TableHead>
          <TableHead>{t("hosts.install")}</TableHead>
          <TableHead>{t("common.status")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {capabilities?.software?.map((software) => (
          <TableRow key={software.name}>
            <TableCell className="font-medium">{software.name}</TableCell>
            <TableCell>
              <Badge variant={software.installed ? "success" : "secondary"}>
                {software.installed
                  ? t("common.installed")
                  : t("common.notFound")}
              </Badge>
            </TableCell>
            <TableCell className="text-sm text-muted-foreground">
              {statusLabel(software.status, t)}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

export function Info({
  icon: Icon,
  label,
  value,
}: {
  icon: typeof Activity;
  label: string;
  value: string;
}) {
  return (
    <div className="rounded-lg border bg-muted/30 p-4">
      <Icon className="h-4 w-4 text-primary" />
      <p className="mt-3 text-xs text-muted-foreground">{label}</p>
      <p className="mt-1 truncate text-sm font-medium">{value}</p>
    </div>
  );
}

export function Detail({ label, value }: { label: string; value?: string }) {
  return (
    <div className="flex items-center justify-between border-b py-3 text-sm last:border-0">
      <span className="text-muted-foreground">{label}</span>
      <span className="max-w-[60%] truncate font-medium">{value || "—"}</span>
    </div>
  );
}

export function EmptyState({ label }: { label: string }) {
  return (
    <div className="flex flex-col items-center justify-center py-12 text-sm text-muted-foreground">
      <Activity className="mb-3 h-6 w-6" />
      {label}

    </div>
  );
}

export function LinuxInstallCommand({ command, token, reveal, windows }: { command: string; token: string; reveal: boolean; windows?: boolean }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const shown = reveal ? command : command.split(token).join("••••••••");
  return (
    <div className="space-y-1.5 rounded-md border border-primary/30 bg-primary/5 p-3">
      <div className="flex items-center justify-between gap-2">
        <p className="text-xs font-medium">{windows ? tx("Windows 一键安装（在目标主机上以管理员身份打开 PowerShell 执行）", "Windows one-line install (run in an administrator PowerShell on the target host)") : tx("Linux 一键安装（在目标主机上以 root 执行）", "Linux one-line install (run as root on the target host)")}</p>
        <Button type="button" size="sm" variant="outline" onClick={() => { void copyToClipboard(command).then(() => toast(tx("安装命令已复制", "Install command copied")), () => toast(tx("复制失败", "Copy failed"))); }}>
          <Copy className="h-4 w-4" />
          {tx("复制命令", "Copy command")}
        </Button>
      </div>
      <pre className="overflow-x-auto whitespace-pre-wrap break-all rounded border bg-muted/40 p-2 font-mono text-micro leading-5 text-foreground">{shown}</pre>
      <p className="text-micro text-muted-foreground">{windows ? tx("脚本会从本面板下载与当前版本一致的 Windows Agent 并校验 SHA-256，安装为 ServerPanelAgent 系统服务。远程桌面：专业版/Server 走原生 RDP（3389），家庭版由 Agent 直接共享屏幕（含登录界面），无需另装 VNC。", "The script downloads the Windows Agent matching this panel, verifies its SHA-256 and installs the ServerPanelAgent service. Remote desktop: Pro/Server use native RDP (3389); on Home the Agent shares the screen itself, sign-in screen included, with no VNC to install.") : tx("脚本会从本面板下载与当前版本一致的 Agent 并校验 SHA-256，安装为受限的系统服务；检测到 Docker 时会一并安装受限 Docker 代理。默认允许的文件目录：/var/www、/tmp、/var/log、/opt/server-panel/apps，可用 ALLOWED_ROOTS=目录1:目录2 覆盖。", "The script downloads the Agent matching this panel, verifies its SHA-256 and installs it as a restricted service; with Docker present it also installs the restricted Docker broker. Default file roots: /var/www, /tmp, /var/log, /opt/server-panel/apps; override with ALLOWED_ROOTS=dir1:dir2.")}</p>
    </div>
  );
}
