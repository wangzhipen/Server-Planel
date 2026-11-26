// Registries, creating a container and the container list.
import { useState } from "react";
import { Plus } from "lucide-react";
import "@/i18n/pages/docker-craft";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { DockerRegistryPanel } from "@/pages/docker-registry";
import { CustomContainerForm } from "@/pages/docker-custom-create";
import { localize } from "@/i18n";
import { errorMessage } from "@/errors";
import type { DockerController } from "@/pages/docker-page";
import { ContainerTable } from "@/pages/docker/container-table";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";

export function DockerContainers({ fm }: { fm: DockerController }) {
  const { acceptanceCPU, acceptanceImage, acceptanceMemory, acceptanceName, acting, activeHostId, activeTaskHostId, activeTaskId, canManagePanelContainers, canMutateAny, connectionMode, containerCommand, containerPolicy, containerPorts, createCustom, createError, createMode, createPolicy, dataTarget, effectiveHostReady, host, localImages, prepareContainer, resumeTask, selectedHost, setAcceptanceCPU, setAcceptanceImage, setAcceptanceMemory, setAcceptanceName, setContainerCommand, setContainerPorts, setCreateMode, setDataTarget, snapshot, t, taskUnresolved } = fm;
  const [createOpen, setCreateOpen] = useState(false);
  return (
    <>
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <CardTitle>{t("docker.container")}</CardTitle>
              <CardDescription>
                {selectedHost?.name || selectedHost?.address || t("common.chooseHost")}
              </CardDescription>
            </div>
            <div className="flex items-center gap-2">
              {host && (
                <Badge variant={host.running ? "success" : "warning"}>
                  {host.running ? t("docker.running") : t("docker.notRunning")}
                </Badge>
              )}
              <Button size="sm" variant={createOpen ? "secondary" : "outline"} onClick={() => setCreateOpen((v) => !v)}>
                <Plus className="h-4 w-4" />
                {createOpen ? t("dockerCraft.hideForm") : t("dockerCraft.newContainer")}
              </Button>
            </div>
          </div>
        </CardHeader>
        <CardContent>
          <ContainerTable fm={fm} />
        </CardContent>
      </Card>
      {createOpen && (
		<Card>
		  <CardHeader>
			<div className="flex flex-wrap items-start justify-between gap-2">
			  <div>
				<CardTitle>{localize("新建容器", "New container")}</CardTitle>
				<CardDescription>{createMode === "custom" ? localize("像 docker run 一样用任意镜像创建容器：端口、环境变量、目录挂载和自动重启。", "Create a container from any image like docker run: ports, environment, mounts and restart policy.") : localize("沙箱模式：只用管理员批准的镜像，非特权用户、只读系统盘、受控数据目录，适合运行不完全信任的镜像。", "Sandbox: admin-approved images only, unprivileged user, read-only root filesystem and a managed data directory, for images you do not fully trust.")}</CardDescription>
			  </div>
			  <div role="group" className="flex gap-0.5 rounded-lg bg-muted p-0.5 text-xs">
				<PlainButton type="button" aria-pressed={createMode === "custom"} onClick={() => setCreateMode("custom")} className={`h-8 rounded-md px-3 ${createMode === "custom" ? "bg-card font-medium shadow-elev1" : "text-muted-foreground"}`}>{localize("常规", "Standard")}</PlainButton>
				<PlainButton type="button" aria-pressed={createMode === "managed"} onClick={() => setCreateMode("managed")} className={`h-8 rounded-md px-3 ${createMode === "managed" ? "bg-card font-medium shadow-elev1" : "text-muted-foreground"}`}>{localize("沙箱", "Sandbox")}</PlainButton>
			  </div>
			</div>
		  </CardHeader>
		  {createMode === "custom" ? <CardContent className="space-y-3">
			<CustomContainerForm disabled={!effectiveHostReady || !canManagePanelContainers && !canMutateAny || taskUnresolved && activeTaskHostId === activeHostId} busy={acting} localImages={localImages} onSubmit={createCustom} />
			{createError && <p role="alert" className="text-sm text-destructive">{createError}</p>}
			{taskUnresolved && activeTaskHostId === activeHostId && <Button variant="outline" disabled={acting} onClick={() => void resumeTask()}>{localize("查询原任务", "Check original task")}</Button>}
			{connectionMode === "agent" && !host?.writeReady && <span className="text-xs text-amber-700">{t("docker.agentWriteUnavailable")}</span>}
		  </CardContent> : <CardContent className="space-y-3">
			<div className="grid gap-2 md:grid-cols-4">
			  <Input aria-label={localize("容器名称", "Container name")} value={acceptanceName} onChange={(event) => setAcceptanceName(event.target.value)} placeholder="my-site" className="w-auto h-10 rounded-md border bg-background px-3 text-sm" />
			  <Select aria-label={localize("批准的镜像", "Approved image")} value={acceptanceImage} onChange={(event) => setAcceptanceImage(event.target.value)} className="w-auto h-10 rounded-md border bg-background px-3 text-sm">
                <option value="">{localize("选择批准的镜像", "Choose an approved image")}</option>
                {createPolicy?.images.map(image => <option key={image} value={image}>{image}</option>)}
			  </Select>
			  <Input aria-label={localize("CPU限制（毫核）", "CPU limit (millicores)")} type="number" min={50} max={createPolicy?.cpuMilli || 2000} value={acceptanceCPU} onChange={(event) => setAcceptanceCPU(Number(event.target.value))} className="w-auto h-10 rounded-md border bg-background px-3 text-sm" />
			  <Input aria-label={localize("内存限制（MiB）", "Memory limit (MiB)")} type="number" min={32} max={createPolicy?.memoryMiB || 1024} value={acceptanceMemory} onChange={(event) => setAcceptanceMemory(Number(event.target.value))} className="w-auto h-10 rounded-md border bg-background px-3 text-sm" />
			</div>
            <label className="block space-y-1 text-sm">{localize("镜像启动命令（JSON数组；[]使用镜像默认命令）", "Command (JSON array; [] uses the image default)")}<Textarea aria-label={localize("容器启动命令", "Container command")} value={containerCommand} onChange={event => setContainerCommand(event.target.value)} rows={2} className="w-full rounded-md border bg-background p-2 font-mono text-xs" /></label>
            <div className="grid gap-3 md:grid-cols-2">
              <label className="block space-y-1 text-sm">{localize("端口映射（每行IP:宿主端口:容器端口）", "Port mappings (one IP:host port:container port per line)")}<Textarea aria-label={localize("容器端口映射", "Container port mappings")} value={containerPorts} onChange={event => setContainerPorts(event.target.value)} placeholder="127.0.0.1:43128:8080" rows={2} className="w-full rounded-md border bg-background p-2 font-mono text-xs" /></label>
              <label className="block space-y-1 text-sm">{localize("持久数据目录", "Persistent data directory")}<Select aria-label={localize("容器数据目录", "Container data directory")} value={dataTarget} onChange={event => setDataTarget(event.target.value)} className="h-10 w-full rounded-md border bg-background px-3"><option value="">{localize("不挂载持久数据", "No persistent data")}</option>{["/data", "/srv", "/app/data", "/usr/share/nginx/html"].map(target => <option key={target} value={target}>{target}</option>)}</Select></label>
            </div>
            <p className="text-xs text-muted-foreground">{localize("名称为32字符内的小写字母、数字和连字符，以字母开头。", "Names are up to 32 lowercase letters, digits and hyphens, starting with a letter. ")}{createPolicy && localize("端口范围 {min}–{max}，CPU上限 {cpu} 毫核，内存上限 {memory} MiB。", "Ports {min}–{max}, CPU up to {cpu} millicores, memory up to {memory} MiB. ", { min: createPolicy.portMin, max: createPolicy.portMax, cpu: createPolicy.cpuMilli, memory: createPolicy.memoryMiB })}{localize("数据目录由服务端按用户和容器分配，删除容器默认保留数据。镜像或应用需要其他权限时，请选择正式支持的模板。", "The server assigns the data directory per user and container; deleting a container keeps its data by default. If an image needs more privileges, use a supported template.")}</p>
            {(createError || containerPolicy.error) && <p role="alert" className="text-sm text-destructive">{createError || errorMessage(containerPolicy.error, t)} <Button variant="outline" size="sm" onClick={containerPolicy.reload}>{localize("重新读取策略", "Reload policy")}</Button></p>}
			<div className="flex flex-wrap items-center gap-2">
			  <Button disabled={!effectiveHostReady || !canManagePanelContainers || acting || taskUnresolved && activeTaskHostId === activeHostId || !createPolicy || !/^[a-z][a-z0-9-]{0,31}$/.test(acceptanceName.trim()) || !createPolicy.images.includes(acceptanceImage) || acceptanceCPU < 50 || acceptanceCPU > createPolicy.cpuMilli || acceptanceMemory < 32 || acceptanceMemory > createPolicy.memoryMiB} onClick={prepareContainer}>{acting ? localize("正在执行…", "Running…") : localize("创建容器", "Create container")}</Button>
			  {activeTaskId && activeTaskHostId === activeHostId && <span className="text-xs text-muted-foreground">{t("docker.activeTask")}: {activeTaskId}</span>}
              {taskUnresolved && activeTaskHostId === activeHostId && <Button variant="outline" disabled={acting} onClick={() => void resumeTask()}>{localize("查询原任务", "Check original task")}</Button>}
			  {connectionMode === "agent" && !host?.writeReady && <span className="text-xs text-amber-700">{t("docker.agentWriteUnavailable")}</span>}
			</div>
		  </CardContent>}
		</Card>
      )}
      {activeHostId ? <DockerRegistryPanel hostId={activeHostId} enabled={effectiveHostReady && Boolean(host?.running)} onChanged={() => snapshot.reload()} /> : null}
    </>
  );
}
