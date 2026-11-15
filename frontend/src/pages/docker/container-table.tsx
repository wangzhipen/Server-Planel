// The container list: sorted, searched and filtered by state like every list,
// the common actions on the row and all of them in the container's drawer.
import { useEffect, useState, type MouseEvent, type ReactNode } from "react";
import { ArrowUpCircle, Container, FileText, Info, ShieldCheck, SquareTerminal } from "lucide-react";
import { DataTable, type DataColumn, type DataFilter } from "@/components/data-table";
import { DetailDrawer } from "@/components/detail-drawer";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { localize } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { openContextMenu } from "@/lib/context-menu";
import { copyItem } from "@/lib/entity-menus";
import { openTerminalWith } from "@/lib/terminal-run";
import { ContainerFilesIcon, ContainerLimitsIcon, ContainerNetworkIcon } from "@/pages/docker-tools";
import { containerAge, containerShellCommand, containerStateText } from "@/pages/docker/shared";
import { formatTimestamp } from "@/lib/formatters";
import type { DockerController } from "@/pages/docker-page";

type DockerContainer = NonNullable<DockerController["snapshot"]["data"]>["containers"][number];
type ContainerAction = "start" | "restart" | "stop" | "remove";

const isUp = (container: DockerContainer) => container.status.toLowerCase().includes("up");
const nameOf = (container: DockerContainer) => (container.name || container.containerId).replace(/^\//, "");

function UsageBar({ label, percent, high, text, title }: { label: string; percent: number; high: number; text: string; title?: string }) {
  return (
    <div className="flex items-center gap-2" title={title}>
      <span className="w-9 text-muted-foreground">{label}</span>
      <div className="h-1.5 w-16 overflow-hidden rounded-full bg-muted"><div className={`h-full rounded-full ${percent > high ? "bg-destructive" : "bg-primary"}`} style={{ width: `${Math.min(100, percent)}%` }} /></div>
      <span className="num">{text}</span>
    </div>
  );
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[8rem_1fr] gap-3 border-b py-2 text-sm last:border-b-0">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-all">{children}</dd>
    </div>
  );
}

export function ContainerTable({ fm }: { fm: DockerController }) {
  const { t, snapshot, statFor, statsError, acting, activeHostId, dockerTools, effectiveHostReady, canManageContainer, updateFor, confirm, runDockerAction, setImageUpdates, setPendingAction, setLogsContainer, setFilesContainer, setLimitsContainer, setNetworkContainer } = fm;
  const [openId, setOpenId] = useState("");
  // Ages count on between refreshes.
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 60_000);
    return () => window.clearInterval(timer);
  }, []);
  const containers = snapshot.data?.containers;
  const open = containers?.find((container) => container.containerId === openId);
  const manageable = (container: DockerContainer) => effectiveHostReady && !acting && canManageContainer(container);
  // Every action leaves the drawer: what it opens (logs, a confirmation) takes its place.
  const act = (run: () => void) => () => { setOpenId(""); run(); };
  const ask = (action: ContainerAction, container: DockerContainer) => act(() => setPendingAction({ action, containerId: container.containerId, containerName: nameOf(container) }));
  const shell = (container: DockerContainer) => act(() => { if (activeHostId) openTerminalWith(activeHostId, containerShellCommand(container.containerId), nameOf(container).slice(0, 20)); });
  async function update(container: DockerContainer) {
    setOpenId("");
    if (!(await confirm(localize("更新 {name}：拉取新镜像，停止并用相同配置重建容器（约停机几十秒）。旧容器会保留为 {name}-before-update。", "Update {name}: pull the new image, stop it and recreate it with the same settings (tens of seconds of downtime). The old container is kept as {name}-before-update.", { name: container.name }), { title: localize("更新容器？", "Update the container?"), confirmLabel: localize("更新", "Update") }))) return;
    if (await runDockerAction("container_update", { containerId: container.containerId }, true)) setImageUpdates(null);
  }
  function menu(event: MouseEvent, container: DockerContainer) {
    const up = isUp(container);
    const name = nameOf(container);
    const manage = manageable(container);
    openContextMenu(event, [
      { label: localize("详情", "Details"), icon: <Info className="h-4 w-4" />, onSelect: () => setOpenId(container.containerId) },
      { label: t("common.logs"), icon: <FileText className="h-4 w-4" />, onSelect: () => setLogsContainer(container.containerId) },
      up && activeHostId ? { label: localize("在终端中进入容器", "Shell in container"), icon: <SquareTerminal className="h-4 w-4" />, onSelect: shell(container) } : null,
      dockerTools && up ? { label: localize("浏览容器内的文件", "Browse files"), icon: <ContainerFilesIcon className="h-4 w-4" />, onSelect: () => setFilesContainer({ id: container.containerId, name }) } : null,
      "separator",
      { label: t("docker.start"), disabled: !manage || up, onSelect: ask("start", container) },
      { label: t("docker.restart"), disabled: !manage || !up, onSelect: ask("restart", container) },
      { label: t("docker.stop"), disabled: !manage || !up, onSelect: ask("stop", container) },
      { label: t("docker.delete"), destructive: true, disabled: !manage || up, onSelect: ask("remove", container) },
      "separator",
      copyItem(localize("复制名称", "Copy name"), name),
      copyItem(localize("复制容器 ID", "Copy container ID"), container.containerId),
      copyItem(localize("复制镜像", "Copy image"), container.image),
    ], name);
  }
  const usage = (container: DockerContainer) => {
    const stat = statFor(container);
    if (!stat) return <span className="text-xs text-muted-foreground">—</span>;
    return (
      <div className="min-w-32 space-y-1 text-xs">
        <UsageBar label="CPU" percent={stat.cpuPercent} high={80} text={`${stat.cpuPercent.toFixed(1)}%`} />
        <UsageBar label={localize("内存", "Mem")} percent={stat.memPercent} high={85} text={stat.memUsage.split("/")[0].trim()} title={stat.memUsage} />
      </div>
    );
  };
  const columns: DataColumn<DockerContainer>[] = [
    { key: "name", header: t("docker.containerName"), required: true, value: nameOf, cell: (container) => <span className="flex items-center gap-2 whitespace-nowrap font-medium"><Container className="h-4 w-4 shrink-0 text-primary" />{container.name || container.containerId}</span> },
    { key: "image", header: t("docker.image"), value: (container) => container.image, cell: (container) => <span className="block max-w-[16rem] truncate text-muted-foreground" title={container.image}>{container.image}{updateFor(container.image)?.update ? <Badge variant="warning" className="ml-1.5">{localize("有新版本", "Update")}</Badge> : null}</span> },
    { key: "status", header: t("common.status"), value: (container) => container.status, csv: (container) => statusLabel(container.status, t), cell: (container) => <span className="flex flex-wrap items-center gap-1.5"><Badge variant={isUp(container) ? "success" : "warning"}>{statusLabel(container.status, t)}</Badge>{containerAge(container, now, t) && <span className="text-xs text-muted-foreground">{containerAge(container, now, t)}</span>}</span> },
    { key: "ports", header: t("docker.ports"), value: (container) => container.ports || "", cell: (container) => <span className="text-muted-foreground">{container.ports || "—"}</span> },
    { key: "usage", header: localize("CPU / 内存", "CPU / Memory"), value: (container) => statFor(container)?.cpuPercent ?? null, csv: (container) => { const stat = statFor(container); return stat ? `${stat.cpuPercent.toFixed(1)}% ${stat.memUsage}` : ""; }, cell: usage },
    {
      key: "actions", header: t("common.operation"), align: "right", required: true, cell: (container) => (
        <span className="flex justify-end gap-1">
          {updateFor(container.image)?.update && <Button variant="ghost" size="sm" disabled={acting} title={localize("拉取新镜像并用相同配置重建；旧容器保留为 {name}-before-update，新容器起不来会自动换回", "Pull the new image and recreate with the same settings; the old container is kept as {name}-before-update and comes back if the new one fails", { name: container.name })} onClick={() => void update(container)}><ArrowUpCircle className="h-4 w-4" /></Button>}
          {isUp(container) && activeHostId && <Button variant="ghost" size="sm" title={localize("在终端中进入容器（docker exec）", "Open a shell in the container (docker exec)")} onClick={shell(container)}><SquareTerminal className="h-4 w-4" />{localize("终端", "Shell")}</Button>}
          <Button variant="ghost" size="sm" onClick={() => setLogsContainer(container.containerId)}><FileText className="h-4 w-4" />{t("common.logs")}</Button>
          <Button variant="outline" size="sm" onClick={() => setOpenId(container.containerId)}>{localize("管理", "Manage")}</Button>
        </span>
      ),
    },
  ];
  const filters: DataFilter<DockerContainer>[] = [
    { key: "state", label: t("common.status"), options: [{ value: "up", label: localize("运行中", "Running") }, { value: "down", label: localize("已停止", "Stopped") }], value: (container) => (isUp(container) ? "up" : "down") },
  ];
  const stat = open ? statFor(open) : undefined;
  return (
    <>
      <DataTable
        id="docker-containers"
        aiBatch
        columns={columns}
        rows={containers}
        rowKey={(container) => container.containerId}
        loading={snapshot.loading}
        error={snapshot.error}
        onRetry={snapshot.reload}
        emptyTitle={localize("这台主机上还没有容器", "No containers on this host yet")}
        searchable
        searchPlaceholder={localize("搜索名称、镜像或端口", "Search names, images or ports")}
        filters={filters}
        exportName="containers"
        onRowClick={(container) => setOpenId(container.containerId)}
        onRowContextMenu={menu}
        activeKey={openId || undefined}
      />
      {open && (
        <DetailDrawer
          open
          onClose={() => setOpenId("")}
          title={nameOf(open)}
          context={{ type: "container", id: open.containerId, name: nameOf(open) }}
          status={<Badge variant={isUp(open) ? "success" : "warning"}>{statusLabel(open.status, t)}</Badge>}
          subtitle={open.image}
          // Buttons are disabled rather than hidden, so none moves when the state changes (found in acceptance, r390).
          actions={
            <>
              {activeHostId && <Button size="sm" variant="outline" disabled={!isUp(open)} onClick={shell(open)}><SquareTerminal className="h-4 w-4" />{localize("终端", "Shell")}</Button>}
              <Button size="sm" variant="outline" onClick={act(() => setLogsContainer(open.containerId))}><FileText className="h-4 w-4" />{t("common.logs")}</Button>
              <Button size="sm" variant="outline" disabled={!effectiveHostReady || acting} onClick={act(() => void runDockerAction("inspect", { containerId: open.containerId }))}><ShieldCheck className="h-4 w-4" />{t("docker.inspect")}</Button>
              {dockerTools && <Button size="sm" variant="outline" disabled={!isUp(open)} onClick={act(() => setFilesContainer({ id: open.containerId, name: nameOf(open) }))}><ContainerFilesIcon className="h-4 w-4" />{localize("文件", "Files")}</Button>}
              {dockerTools && canManageContainer(open) && <Button size="sm" variant="outline" onClick={act(() => setLimitsContainer({ id: open.containerId, name: nameOf(open) }))}><ContainerLimitsIcon className="h-4 w-4" />{localize("资源限制", "Limits")}</Button>}
              {dockerTools && canManageContainer(open) && <Button size="sm" variant="outline" onClick={act(() => setNetworkContainer({ id: open.containerId, name: nameOf(open) }))}><ContainerNetworkIcon className="h-4 w-4" />{localize("网络", "Networks")}</Button>}
              {updateFor(open.image)?.update && <Button size="sm" variant="outline" disabled={acting} onClick={() => void update(open)}><ArrowUpCircle className="h-4 w-4" />{localize("更新镜像", "Update image")}</Button>}
              <span className="mx-1 h-5 w-px bg-border" aria-hidden />
              <Button size="sm" variant="outline" disabled={!manageable(open) || isUp(open)} onClick={ask("start", open)}>{t("docker.start")}</Button>
              <Button size="sm" variant="outline" disabled={!manageable(open) || !isUp(open)} onClick={ask("restart", open)}>{t("docker.restart")}</Button>
              <Button size="sm" variant="outline" disabled={!manageable(open) || !isUp(open)} onClick={ask("stop", open)}>{t("docker.stop")}</Button>
              <Button size="sm" variant="destructive" disabled={!manageable(open) || isUp(open)} title={isUp(open) ? localize("请先停止容器再删除", "Stop the container before deleting it") : undefined} onClick={ask("remove", open)}>{t("docker.delete")}</Button>
            </>
          }
        >
          <dl className="px-6 py-4">
            <Fact label={localize("容器 ID", "Container ID")}><code className="font-mono text-xs">{open.containerId}</code></Fact>
            <Fact label={t("docker.image")}>{open.image}</Fact>
            <Fact label={t("common.status")}><span title={t("dockerState.asOf", { raw: open.status })}>{containerStateText(open.status, t)}{containerAge(open, now, t) ? ` · ${containerAge(open, now, t)}` : ""}</span></Fact>
            {open.startedAt && <Fact label={t("dockerState.startedAt")}>{formatTimestamp(open.startedAt)}</Fact>}
            {open.finishedAt && !isUp(open) && <Fact label={t("dockerState.finishedAt")}>{formatTimestamp(open.finishedAt)}</Fact>}
            <Fact label={t("docker.ports")}>{open.ports || "—"}</Fact>
            <Fact label="CPU">{stat ? `${stat.cpuPercent.toFixed(1)}%` : statsError || "—"}</Fact>
            <Fact label={localize("内存", "Memory")}>{stat ? `${stat.memUsage} (${stat.memPercent.toFixed(1)}%)` : "—"}</Fact>
            {stat && <Fact label={localize("网络 I/O", "Network I/O")}>{stat.netIO}</Fact>}
            {stat && <Fact label={localize("磁盘 I/O", "Disk I/O")}>{stat.blockIO}</Fact>}
            {stat && <Fact label={localize("进程数", "Processes")}>{stat.pids}</Fact>}
            {!canManageContainer(open) && <p className="pt-3 text-xs text-muted-foreground">{localize("这是面板自身的容器，或这台主机现在不能写入，所以不能在这里启停或删除。", "This is one of the panel's own containers, or the host cannot be written to now, so it cannot be started, stopped or deleted here.")}</p>}
          </dl>
        </DetailDrawer>
      )}
    </>
  );
}
