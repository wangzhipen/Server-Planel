// A host's storage: mounted filesystems, disks and partitions, and swap.
// Every change goes through the panel's checks first (system mounts,
// devices in use, the typed device name for formatting) and again on the
// host itself; /etc/fstab is backed up and put back if it stops working.
import { PageActions } from "@/components/page-shell";
import "@/i18n/pages/storage";
import { useMemo, useState } from "react";
import { HardDrive, Layers, MemoryStick, RefreshCw, Maximize2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatBytes } from "@/lib/formatters";
import { useConfirm } from "@/components/confirm-dialog";
import { DataTable, type DataColumn } from "@/components/data-table";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Progress } from "@/components/ui/progress";
import { useToast } from "@/components/ui/toast";
import { useAppStore } from "@/stores/app-store";
import { FormatDialog, MountDialog, SwapDialog, SwappinessForm, UnmountDialog, type SwapDialogState } from "@/pages/storage/storage-dialogs";
import { DiskHealthCard } from "@/pages/storage/disk-health";
import { RaidCard } from "@/pages/storage/raid-card";
import { DiskCleanupCard } from "@/pages/storage/disk-cleanup-card";
import { normalizeOverview, storageBase, type StorageDevice, type StorageFilesystem, type StorageOverview, type StorageResult, type SwapEntry } from "@/pages/storage/types";

type DeviceRow = StorageDevice & { depth: number; children: number };

/** Devices in tree order (disk, its partitions, volumes on them), loops and optical drives left out. */
export function deviceTree(devices: StorageDevice[]): DeviceRow[] {
  const shown = devices.filter((device) => device.type !== "loop" && device.type !== "rom");
  const byParent = new Map<string, StorageDevice[]>();
  for (const device of shown) {
    const key = device.parent || "";
    byParent.set(key, [...(byParent.get(key) || []), device]);
  }
  const known = new Set(shown.map((device) => device.kname));
  const rows: DeviceRow[] = [];
  const visit = (device: StorageDevice, depth: number) => {
    const children = byParent.get(device.kname) || [];
    rows.push({ ...device, depth, children: children.length });
    for (const child of children) visit(child, depth + 1);
  };
  for (const device of shown) if (!device.parent || !known.has(device.parent)) visit(device, 0);
  return rows;
}

/** Share in use as df counts it: used ÷ (used + available), leaving out the
 * blocks reserved for root, so it matches the overview and the disk alerts. */
export function usedShare(row: { used: number; available: number; size: number }) {
  const base = row.used + row.available;
  if (base > 0) return row.used / base;
  return row.size ? row.used / row.size : 0;
}

const unusable = new Set(["swap", "LVM2_member", "linux_raid_member", "crypto_LUKS"]);

const systemMounts = new Set(["/", "/boot", "/boot/efi", "/usr", "/var", "/etc", "/home", "/root", "/tmp", "/bin", "/sbin", "/lib", "/lib64", "[SWAP]"]);

/** Whether the device sits on the disk the system runs from (internal/hoststorage systemDisk). */
export function onSystemDisk(row: StorageDevice, devices: StorageDevice[]) {
  let disk = row;
  for (let step = 0; disk.parent && step < devices.length; step += 1) {
    const parent = devices.find((device) => device.kname === disk.parent);
    if (!parent) break;
    disk = parent;
  }
  const tree = [disk];
  for (let index = 0; index < tree.length; index += 1) for (const device of devices) if (device.parent && device.parent === tree[index].kname) tree.push(device);
  return tree.some((device) => Boolean(device.mountpoint) && systemMounts.has(device.mountpoint || ""));
}

/** Whether the panel would offer to format a device (the server decides). */
export function canFormat(row: DeviceRow, overview: StorageOverview) {
  if (row.readOnly || row.mountpoint || row.children > 0 || !["disk", "part", "lvm"].includes(row.type)) return false;
  if (row.fstype && unusable.has(row.fstype)) return false;
  if (overview.swap.entries.some((entry) => entry.path === row.path)) return false;
  if (onSystemDisk(row, overview.devices)) return false;
  return !overview.fstab.some((entry) => entry.spec === row.path || (row.uuid && entry.spec === `UUID=${row.uuid}`));
}

export function canMount(row: DeviceRow) {
  return Boolean(row.fstype) && !unusable.has(row.fstype || "") && !row.mountpoint && row.children === 0;
}

export function StoragePage({ hostId, hostReady = true, hostReadyMessage = "" }: { hostId: string; hostReady?: boolean; hostReadyMessage?: string }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [mounting, setMounting] = useState<StorageDevice | null>(null);
  const [formatting, setFormatting] = useState<StorageDevice | null>(null);
  const [unmounting, setUnmounting] = useState<StorageFilesystem | null>(null);
  const [swapDialog, setSwapDialog] = useState<SwapDialogState | null>(null);
  const [growing, setGrowing] = useState("");
  const query = useV8Query(
    `storage:${hostId}`,
    (signal) => v8Api.call<{ storage?: unknown }>("GET", storageBase(hostId), undefined, { signal }).then((response) => normalizeOverview(response.storage)),
    [hostId],
    { enabled: Boolean(hostId) && hostReady, passSignal: true },
  );
  const overview = query.data;
  const isWindows = Boolean(overview?.tools?.windows);
  const devices = useMemo(() => deviceTree(overview?.devices || []), [overview]);
  const growable = overview?.filesystems.filter((item) => item.growable) || [];
  const disks = devices.filter((item) => item.type === "disk");

  const grow = async (filesystem: StorageFilesystem) => {
    const ok = await confirm(t("storage.grow.confirm", { mountpoint: filesystem.mountpoint }), {
      confirmLabel: t("storage.grow.submit"),
      consequences: [t("storage.grow.consequences.what"), t("storage.grow.consequences.online"), t("storage.grow.consequences.steps")],
    });
    if (!ok) return;
    setGrowing(filesystem.mountpoint);
    try {
      const response = await v8Api.call<{ result: StorageResult }>("POST", `${storageBase(hostId)}/grow`, { mountpoint: filesystem.mountpoint });
      const { before = 0, after = 0 } = response.result;
      toast(after > before
        ? t("storage.grow.done", { mountpoint: filesystem.mountpoint, before: formatBytes(before), after: formatBytes(after) })
        : t("storage.grow.nothing", { mountpoint: filesystem.mountpoint, size: formatBytes(after || filesystem.size) }));
      query.reload();
    } catch (error) {
      toast(errorMessage(error, t));
    } finally {
      setGrowing("");
    }
  };

  const filesystemColumns: DataColumn<StorageFilesystem>[] = [
    {
      key: "mountpoint", header: t("storage.filesystems.mountpoint"), required: true, value: (row) => row.mountpoint,
      cell: (row) => (
        <span className="flex items-center gap-1.5 font-medium">
          {row.mountpoint}
          {row.protected && <Badge variant="outline">{t("storage.filesystems.system")}</Badge>}
          {row.growable && <Badge variant="warning">{t("storage.filesystems.growable")}</Badge>}
        </span>
      ),
    },
    { key: "source", header: t("storage.filesystems.device"), value: (row) => row.source, cell: (row) => <span className="font-mono text-xs">{row.source}</span> },
    { key: "type", header: t("storage.filesystems.type"), value: (row) => row.type, cell: (row) => row.type },
    {
      key: "usage", header: t("storage.filesystems.usage"), value: (row) => usedShare(row), csv: (row) => row.used,
      cell: (row) => {
        const percent = Math.round(usedShare(row) * 100);
        return (
          <div className="min-w-36 space-y-1">
            <div className="flex justify-between gap-2 text-xs"><span>{formatBytes(row.used)} / {formatBytes(row.size)}</span><span className={percent >= 90 ? "font-semibold text-destructive" : "text-muted-foreground"}>{percent}%</span></div>
            <Progress value={percent} className={percent >= 90 ? "[&>div]:bg-destructive" : percent >= 80 ? "[&>div]:bg-warning" : undefined} />
          </div>
        );
      },
    },
    { key: "available", header: t("storage.filesystems.available"), align: "right", value: (row) => row.available, cell: (row) => formatBytes(row.available) },
    ...(isWindows ? [] : [
      { key: "inodes", header: t("storage.filesystems.inodes"), align: "right" as const, defaultHidden: true, value: (row: StorageFilesystem) => row.inodesUsedPercent, cell: (row: StorageFilesystem) => `${row.inodesUsedPercent}%` },
      { key: "boot", header: t("storage.filesystems.boot"), value: (row: StorageFilesystem) => (row.inFstab ? 1 : 0), csv: (row: StorageFilesystem) => (row.inFstab ? "yes" : "no"), cell: (row: StorageFilesystem) => (row.inFstab ? t("storage.filesystems.bootYes") : <span className="text-muted-foreground">{t("storage.filesystems.bootNo")}</span>) },
      {
        key: "actions", header: t("storage.filesystems.actions"), align: "right" as const,
        cell: (row: StorageFilesystem) => (
          <div className="flex justify-end gap-1">
            {row.growable && <Button size="sm" variant="outline" loading={growing === row.mountpoint} onClick={() => void grow(row)}><Maximize2 className="h-3.5 w-3.5" />{t("storage.filesystems.grow")}</Button>}
            {!row.growable && !row.protected && ["ext2", "ext3", "ext4", "xfs"].includes(row.type) && <Button size="sm" variant="ghost" loading={growing === row.mountpoint} onClick={() => void grow(row)}>{t("storage.filesystems.grow")}</Button>}
            {!row.protected && <Button size="sm" variant="ghost" onClick={() => setUnmounting(row)}>{t("storage.filesystems.unmount")}</Button>}
          </div>
        ),
      },
    ]),
  ];

  const kindLabel = (type: string) => {
    const key = `storage.disks.kinds.${type}`;
    const label = t(key);
    return label === key ? type : label;
  };
  const deviceColumns: DataColumn<DeviceRow>[] = [
    {
      key: "name", header: t("storage.disks.name"), required: true, value: (row) => row.path,
      cell: (row) => (
        <span className="flex items-center gap-1.5" style={{ paddingLeft: `${row.depth * 1.25}rem` }}>
          {row.depth > 0 && <span aria-hidden className="text-muted-foreground">└</span>}
          <span className="font-mono text-xs">{row.path}</span>
          {row.unallocated ? <Badge variant="warning">{t("storage.disks.unallocated", { size: formatBytes(row.unallocated) })}</Badge> : null}
        </span>
      ),
    },
    { key: "kind", header: t("storage.disks.kind"), value: (row) => row.type, cell: (row) => kindLabel(row.type) },
    { key: "size", header: t("storage.disks.size"), align: "right", value: (row) => row.size, cell: (row) => formatBytes(row.size) },
    { key: "fstype", header: t("storage.disks.fstype"), value: (row) => row.fstype || "", cell: (row) => row.fstype || <span className="text-muted-foreground">{t("storage.disks.noFilesystem")}</span> },
    { key: "mountpoint", header: t("storage.disks.mountpoint"), value: (row) => row.mountpoint || "", cell: (row) => row.mountpoint || "—" },
    ...(isWindows
      ? [{ key: "health", header: tx("健康 / 标签", "Health / Label"), value: (row: DeviceRow) => row.label || "", cell: (row: DeviceRow) => row.label ? <Badge variant={/healthy/i.test(row.label) ? "success" : /warning|unhealthy/i.test(row.label) ? "danger" : "outline"}>{row.label}</Badge> : "—" }]
      : []),
    { key: "model", header: t("storage.disks.model"), defaultHidden: !isWindows, value: (row) => row.model || "", cell: (row) => row.model || "—" },
    ...(isWindows ? [] : [{
      key: "actions", header: t("storage.disks.actions"), align: "right" as const,
      cell: (row: DeviceRow) => overview && (
        <div className="flex justify-end gap-1">
          {canMount(row) && <Button size="sm" variant="outline" onClick={() => setMounting(row)}>{t("storage.disks.mount")}</Button>}
          {canFormat(row, overview) && <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" onClick={() => setFormatting(row)}>{t("storage.disks.format")}</Button>}
        </div>
      ),
    }]),
  ];

  const swapColumns: DataColumn<SwapEntry>[] = [
    { key: "path", header: t("storage.swap.path"), required: true, value: (row) => row.path, cell: (row) => <span className="font-mono text-xs">{row.path}</span> },
    { key: "kind", header: t("storage.swap.kind"), value: (row) => row.kind, cell: (row) => (isWindows ? tx("页面文件", "Pagefile") : row.kind === "file" ? t("storage.swap.kindFile") : t("storage.swap.kindPartition")) },
    { key: "size", header: t("storage.swap.size"), align: "right", value: (row) => row.size, cell: (row) => formatBytes(row.size) },
    { key: "used", header: t("storage.swap.used"), align: "right", value: (row) => row.used, cell: (row) => formatBytes(row.used) },
    ...(isWindows ? [] : [
      { key: "boot", header: t("storage.swap.boot"), value: (row: SwapEntry) => (row.inFstab ? 1 : 0), cell: (row: SwapEntry) => (row.inFstab ? t("storage.filesystems.bootYes") : t("storage.filesystems.bootNo")) },
      {
        key: "actions", header: t("storage.disks.actions"), align: "right" as const,
        cell: (row: SwapEntry) => (
          <div className="flex justify-end gap-1">
            {row.kind === "file" && <Button size="sm" variant="ghost" onClick={() => setSwapDialog({ mode: "resize", entry: row })}>{t("storage.swap.resize")}</Button>}
            <Button size="sm" variant="ghost" onClick={() => setSwapDialog({ mode: "remove", entry: row })}>{t("storage.swap.remove")}</Button>
          </div>
        ),
      },
    ]),
  ];

  if (!hostReady) return <Alert tone="warning">{hostReadyMessage || t("storage.linuxOnly")}</Alert>;
  const done = (message: string) => { toast(message); query.reload(); };
  const totalDisk = disks.reduce((sum, disk) => sum + disk.size, 0);
  return (
    <div className="space-y-4">
      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <Summary icon={<HardDrive className="h-4 w-4" />} label={t("storage.summary.disks")} value={overview ? t("storage.summary.disksValue", { count: disks.length, size: formatBytes(totalDisk) }) : "—"} />
        <Summary icon={<Layers className="h-4 w-4" />} label={isWindows ? tx("逻辑盘符", "Logical drives") : t("storage.summary.mounted")} value={overview ? t("storage.summary.mountedValue", { count: overview.filesystems.length }) : "—"} />
        <Summary icon={<Maximize2 className="h-4 w-4" />} label={t("storage.summary.growable")} value={overview ? (growable.length ? t("storage.summary.growableValue", { count: growable.length }) : t("storage.summary.growableNone")) : "—"} tone={growable.length ? "warning" : undefined} />
        <Summary icon={<MemoryStick className="h-4 w-4" />} label={isWindows ? tx("虚拟内存 / 页面文件", "Pagefile") : t("storage.summary.swap")} value={overview ? (overview.swap.total ? t("storage.summary.swapValue", { used: formatBytes(overview.swap.used), total: formatBytes(overview.swap.total) }) : t("storage.summary.swapNone")) : "—"} />
      </div>
      {growable.length > 0 && <Alert tone="warning">{t("storage.growHint", { count: growable.length })}</Alert>}
      <DiskCleanupCard hostId={hostId} filesystems={overview?.filesystems || []} windows={isWindows} />

      <Card>
        <CardHeader className="flex flex-row items-start justify-between gap-3">
          <div><CardTitle>{isWindows ? tx("逻辑盘符与卷", "Logical drives & volumes") : t("storage.filesystems.title")}</CardTitle><CardDescription>{isWindows ? tx("所有固定磁盘、可移动盘与网络映射盘的容量与使用率。", "Capacity and usage across all Windows logical drives.") : t("storage.filesystems.description")}</CardDescription></div>
          <PageActions><Button size="sm" variant="outline" onClick={() => query.reload()} loading={query.loading}><RefreshCw className="h-3.5 w-3.5" />{t("storage.refresh")}</Button></PageActions>
        </CardHeader>
        <CardContent>
          <DataTable id="storage-filesystems" columns={filesystemColumns} rows={overview?.filesystems} rowKey={(row) => row.mountpoint} loading={query.loading && !overview} error={query.error} onRetry={query.reload} emptyTitle={t("storage.filesystems.empty")} exportName="filesystems" paged={false} />
        </CardContent>
      </Card>

      <Card>
        <CardHeader><CardTitle>{t("storage.disks.title")}</CardTitle><CardDescription>{t("storage.disks.description")}</CardDescription></CardHeader>
        <CardContent>
          <DataTable id="storage-devices" columns={deviceColumns} rows={overview ? devices : undefined} rowKey={(row) => `${row.kname}:${row.parent || ""}`} loading={query.loading && !overview} error={query.error} onRetry={query.reload} emptyTitle={t("storage.disks.empty")} exportName="disks" paged={false} />
        </CardContent>
      </Card>

      {!isWindows && <RaidCard hostId={hostId} />}
      <DiskHealthCard hostId={hostId} />

      <Card>
        <CardHeader className="flex flex-row items-start justify-between gap-3">
          <div>
            <CardTitle>{isWindows ? tx("虚拟内存 / 页面文件", "Virtual memory / Pagefile") : t("storage.swap.title")}</CardTitle>
            <CardDescription>{isWindows ? tx("Windows 页面文件（pagefile.sys）分配与当前使用情况。", "Windows pagefile allocation and current usage.") : t("storage.swap.description")}{overview ? ` ${t("storage.swap.memory", { total: formatBytes(overview.swap.memTotal), available: formatBytes(overview.swap.memAvailable) })}` : ""}</CardDescription>
          </div>
          {!isWindows && <Button size="sm" onClick={() => setSwapDialog({ mode: "create" })} disabled={!overview}>{t("storage.swap.create")}</Button>}
        </CardHeader>
        <CardContent className="space-y-4">
          <DataTable id="storage-swap" columns={swapColumns} rows={overview?.swap.entries} rowKey={(row) => row.path} loading={query.loading && !overview} error={query.error} onRetry={query.reload} emptyTitle={t("storage.swap.empty")} paged={false} />
          {!isWindows && overview && <SwappinessForm hostId={hostId} current={overview.swap.swappiness} onDone={done} />}
        </CardContent>
      </Card>

      {mounting && <MountDialog hostId={hostId} device={mounting} onClose={() => setMounting(null)} onDone={done} />}
      {formatting && overview && <FormatDialog hostId={hostId} device={formatting} tools={overview.tools} confirm={confirm} onClose={() => setFormatting(null)} onDone={done} />}
      {unmounting && <UnmountDialog hostId={hostId} filesystem={unmounting} onClose={() => setUnmounting(null)} onDone={done} />}
      {swapDialog && overview && <SwapDialog hostId={hostId} state={swapDialog} memTotal={overview.swap.memTotal} onClose={() => setSwapDialog(null)} onDone={done} />}
      {confirmDialog}
    </div>
  );
}

/** /storage outside a host workspace: the host chosen in the top bar. */
export function SelectedHostStoragePage() {
  const { t } = useI18n();
  const { selectedHostId } = useAppStore();
  if (!selectedHostId) return <Alert tone="info">{t("hostAvailability.noHostSelected")}</Alert>;
  return <StoragePage hostId={selectedHostId} />;
}

function Summary({ icon, label, value, tone }: { icon: React.ReactNode; label: string; value: string; tone?: "warning" }) {
  return (
    <Card>
      <CardContent className="flex items-center gap-3 p-4">
        <span className={tone === "warning" ? "grid h-9 w-9 place-items-center rounded-lg bg-warning/10 text-warning" : "grid h-9 w-9 place-items-center rounded-lg bg-primary/10 text-primary"}>{icon}</span>
        <div className="min-w-0"><p className="text-xs text-muted-foreground">{label}</p><p className="truncate text-sm font-semibold">{value}</p></div>
      </CardContent>
    </Card>
  );
}
