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
import "@/i18n/pages/docker-containers";
import { translate } from "@/i18n";
import "@/i18n/pages/shared-docker";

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
				<CardTitle>{translate("dockerContainers.newContainer")}</CardTitle>
				<CardDescription>{createMode === "custom" ? translate("dockerContainers.createAContainerFrom") : translate("dockerContainers.sandboxAdminApprovedImages")}</CardDescription>
			  </div>
			  <div role="group" className="flex gap-0.5 rounded-lg bg-muted p-0.5 text-xs">
				<PlainButton type="button" aria-pressed={createMode === "custom"} onClick={() => setCreateMode("custom")} className={`h-8 rounded-md px-3 ${createMode === "custom" ? "bg-card font-medium shadow-elev1" : "text-muted-foreground"}`}>{translate("dockerContainers.standard")}</PlainButton>
				<PlainButton type="button" aria-pressed={createMode === "managed"} onClick={() => setCreateMode("managed")} className={`h-8 rounded-md px-3 ${createMode === "managed" ? "bg-card font-medium shadow-elev1" : "text-muted-foreground"}`}>{translate("dockerContainers.sandbox")}</PlainButton>
			  </div>
			</div>
		  </CardHeader>
		  {createMode === "custom" ? <CardContent className="space-y-3">
			<CustomContainerForm disabled={!effectiveHostReady || !canManagePanelContainers && !canMutateAny || taskUnresolved && activeTaskHostId === activeHostId} busy={acting} localImages={localImages} onSubmit={createCustom} />
			{createError && <p role="alert" className="text-sm text-destructive">{createError}</p>}
			{taskUnresolved && activeTaskHostId === activeHostId && <Button variant="outline" disabled={acting} onClick={() => void resumeTask()}>{translate("dockerContainers.checkOriginalTask")}</Button>}
			{connectionMode === "agent" && !host?.writeReady && <span className="text-xs text-amber-700">{t("docker.agentWriteUnavailable")}</span>}
		  </CardContent> : <CardContent className="space-y-3">
			<div className="grid gap-2 md:grid-cols-4">
			  <Input aria-label={translate("dockerContainers.containerName")} value={acceptanceName} onChange={(event) => setAcceptanceName(event.target.value)} placeholder="my-site" className="w-auto h-10 rounded-md border bg-background px-3 text-sm" />
			  <Select aria-label={translate("dockerContainers.approvedImage")} value={acceptanceImage} onChange={(event) => setAcceptanceImage(event.target.value)} className="w-auto h-10 rounded-md border bg-background px-3 text-sm">
                <option value="">{translate("dockerContainers.chooseAnApprovedImage")}</option>
                {createPolicy?.images.map(image => <option key={image} value={image}>{image}</option>)}
			  </Select>
			  <Input aria-label={translate("dockerContainers.cpuLimitMillicores")} type="number" min={50} max={createPolicy?.cpuMilli || 2000} value={acceptanceCPU} onChange={(event) => setAcceptanceCPU(Number(event.target.value))} className="w-auto h-10 rounded-md border bg-background px-3 text-sm" />
			  <Input aria-label={translate("dockerContainers.memoryLimitMib")} type="number" min={32} max={createPolicy?.memoryMiB || 1024} value={acceptanceMemory} onChange={(event) => setAcceptanceMemory(Number(event.target.value))} className="w-auto h-10 rounded-md border bg-background px-3 text-sm" />
			</div>
            <label className="block space-y-1 text-sm">{translate("dockerContainers.commandJsonArrayUses")}<Textarea aria-label={translate("dockerContainers.containerCommand")} value={containerCommand} onChange={event => setContainerCommand(event.target.value)} rows={2} className="w-full rounded-md border bg-background p-2 font-mono text-xs" /></label>
            <div className="grid gap-3 md:grid-cols-2">
              <label className="block space-y-1 text-sm">{translate("dockerContainers.portMappingsOneIp")}<Textarea aria-label={translate("dockerContainers.containerPortMappings")} value={containerPorts} onChange={event => setContainerPorts(event.target.value)} placeholder="127.0.0.1:43128:8080" rows={2} className="w-full rounded-md border bg-background p-2 font-mono text-xs" /></label>
              <label className="block space-y-1 text-sm">{translate("dockerContainers.persistentDataDirectory")}<Select aria-label={translate("dockerContainers.containerDataDirectory")} value={dataTarget} onChange={event => setDataTarget(event.target.value)} className="h-10 w-full rounded-md border bg-background px-3"><option value="">{translate("dockerContainers.noPersistentData")}</option>{["/data", "/srv", "/app/data", "/usr/share/nginx/html"].map(target => <option key={target} value={target}>{target}</option>)}</Select></label>
            </div>
            <p className="text-xs text-muted-foreground">{translate("dockerContainers.namesAreUpTo")}{createPolicy && translate("dockerContainers.portsCpuUpTo", { min: createPolicy.portMin, max: createPolicy.portMax, cpu: createPolicy.cpuMilli, memory: createPolicy.memoryMiB })}{translate("dockerContainers.theServerAssignsThe")}</p>
            {(createError || containerPolicy.error) && <p role="alert" className="text-sm text-destructive">{createError || errorMessage(containerPolicy.error, t)} <Button variant="outline" size="sm" onClick={containerPolicy.reload}>{translate("dockerContainers.reloadPolicy")}</Button></p>}
			<div className="flex flex-wrap items-center gap-2">
			  <Button disabled={!effectiveHostReady || !canManagePanelContainers || acting || taskUnresolved && activeTaskHostId === activeHostId || !createPolicy || !/^[a-z][a-z0-9-]{0,31}$/.test(acceptanceName.trim()) || !createPolicy.images.includes(acceptanceImage) || acceptanceCPU < 50 || acceptanceCPU > createPolicy.cpuMilli || acceptanceMemory < 32 || acceptanceMemory > createPolicy.memoryMiB} onClick={prepareContainer}>{acting ? translate("dockerContainers.running") : translate("dockerContainers.createContainer")}</Button>
			  {activeTaskId && activeTaskHostId === activeHostId && <span className="text-xs text-muted-foreground">{t("docker.activeTask")}: {activeTaskId}</span>}
              {taskUnresolved && activeTaskHostId === activeHostId && <Button variant="outline" disabled={acting} onClick={() => void resumeTask()}>{translate("dockerContainers.checkOriginalTask")}</Button>}
			  {connectionMode === "agent" && !host?.writeReady && <span className="text-xs text-amber-700">{t("docker.agentWriteUnavailable")}</span>}
			</div>
		  </CardContent>}
		</Card>
      )}
      {activeHostId ? <DockerRegistryPanel hostId={activeHostId} enabled={effectiveHostReady && Boolean(host?.running)} onChanged={() => snapshot.reload()} /> : null}
    </>
  );
}
