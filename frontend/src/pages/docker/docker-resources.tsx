// Images, image maintenance, volumes, networks, events and Compose.
import { useState } from "react";
import { Download, Hammer, Loader2, RefreshCw, ShieldAlert, Upload } from "lucide-react";
import { useI18n } from "@/i18n";
import { useSession } from "@/pages/k8s/k8s-data";
import { DockerJobDialog, type DockerJobKind } from "@/pages/docker/docker-jobs";
import { Badge } from "@/components/ui/badge";
import { DataTable } from "@/components/data-table";
import { ContainerFilesDialog, ContainerLimitsDialog, ContainerNetworkDialog, DockerCleanupDialog, DockerEventsCard, DockerVolumesCard } from "@/pages/docker-tools";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { localize } from "@/i18n";
import { ImageWatchLine, imageNames } from "@/pages/docker/image-watch";
import { ImageScanBadge, ImageScanDialog, scanName, useImageScans, type ImageScan } from "@/pages/docker/image-scan";
import { type DockerImageRow, NetworkCard, Output, sizeBytes } from "@/pages/docker/shared";
import type { DockerController } from "@/pages/docker-page";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/docker-resources";
import { translate } from "@/i18n";
import "@/i18n/pages/shared-docker";

export function DockerResources({ fm }: { fm: DockerController }) {
  const { acting, activeHostId, canMutateAny, checkImageUpdates, checkingUpdates, cleanupOpen, composeFile, confirm, dockerTools, effectiveHostReady, filesContainer, host, imageWatch, limitsContainer, networkContainer, networkItems, networks, runDockerAction, selectedImage, setCleanupOpen, setComposeFile, setFilesContainer, setLimitsContainer, setNetworkContainer, setPendingAction, setSelectedImage, snapshot, t, updateFor, volumes } = fm;
  const { t: tm } = useI18n();
  const session = useSession();
  const isAdmin = (session.data as { user?: { role?: string } } | undefined)?.user?.role === "admin";
  const [job, setJob] = useState<DockerJobKind | null>(null);
  const jobs = Boolean(isAdmin && dockerTools && activeHostId && effectiveHostReady && host?.running);
  const chosen = snapshot.data?.images.find((image) => image.imageId === selectedImage);
  const scanReady = Boolean(dockerTools && activeHostId && effectiveHostReady && host?.running);
  const imageScans = useImageScans(activeHostId || "", scanReady);
  const [openScan, setOpenScan] = useState<ImageScan | null>(null);
  const chosenScan = chosen ? imageScans.byImage(scanName(chosen)) : undefined;
  return (
    <>
      {openScan ? <ImageScanDialog scan={imageScans.byImage(openScan.image) || openScan} trivyImage={imageScans.trivyImage} onClose={() => setOpenScan(null)} onRescan={canMutateAny ? () => { void imageScans.start(openScan.image); setOpenScan(null); } : undefined} /> : null}
      {job && activeHostId ? <DockerJobDialog hostId={activeHostId} job={job} onClose={() => setJob(null)} onDone={() => snapshot.reload()} /> : null}
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div>
              <CardTitle>{t("docker.images")}</CardTitle>
              <CardDescription>{t("docker.imageDescription")}</CardDescription>
            </div>
            <div className="flex flex-wrap gap-2">
              {jobs ? <>
                <Button size="sm" variant="outline" onClick={() => setJob({ kind: "build" })}><Hammer className="h-4 w-4" />{tm("dockerJobs.build")}</Button>
                <Button size="sm" variant="outline" onClick={() => setJob({ kind: "load" })}><Upload className="h-4 w-4" />{tm("dockerJobs.load")}</Button>
              </> : null}
              <Button size="sm" variant="outline" disabled={!activeHostId || !effectiveHostReady || checkingUpdates} onClick={() => void checkImageUpdates()}>
                {checkingUpdates ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{translate("dockerResources.checkForUpdates")}
              </Button>
            </div>
          </div>
        </CardHeader>
        <CardContent>
          <ImageWatchLine hostId={activeHostId} watch={imageWatch} />
          <DataTable
            id="docker-images"
            aiBatch
            columns={[
              { key: "repository", header: t("docker.repository"), required: true, value: (image: DockerImageRow) => image.repository, cell: (image: DockerImageRow) => <span className="font-medium">{image.repository}{imageNames(image).some((name) => updateFor(name)?.update) ? <Badge variant="warning" className="ml-1.5">{translate("dockerResources.update")}</Badge> : null}</span> },
              { key: "tag", header: t("docker.tag"), width: 140, value: (image: DockerImageRow) => image.tag, cell: (image: DockerImageRow) => image.tag },
              { key: "id", header: t("docker.id"), width: 150, value: (image: DockerImageRow) => image.imageId, cell: (image: DockerImageRow) => <span className="font-mono text-xs text-muted-foreground">{image.imageId}</span> },
              ...(scanReady ? [{ key: "vulns", header: tm("dockerImageScan.column"), width: 150, value: (image: DockerImageRow) => { const scan = imageScans.byImage(scanName(image)); return scan?.status === "done" ? scan.critical * 1000 + scan.high : -1; }, csv: (image: DockerImageRow) => { const scan = imageScans.byImage(scanName(image)); return scan?.status === "done" ? `${scan.critical}/${scan.high}/${scan.medium}/${scan.low}` : ""; }, cell: (image: DockerImageRow) => <ImageScanBadge scan={imageScans.byImage(scanName(image))} onOpen={setOpenScan} /> }] : []),
              { key: "size", header: t("docker.size"), width: 110, value: (image: DockerImageRow) => sizeBytes(image.size), csv: (image: DockerImageRow) => image.size, cell: (image: DockerImageRow) => <span className="text-muted-foreground">{image.size || "—"}</span> },
            ]}
            rows={snapshot.data?.images}
            rowKey={(image) => image.imageId + image.tag}
            loading={snapshot.loading}
            searchable
            exportName="docker-images"
            emptyTitle={translate("dockerResources.noImages")}
          />
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("docker.imageMaintenance")}</CardTitle>
          <CardDescription>
            {t("docker.imageMaintenanceDescription")}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap gap-2">
          <Select
            aria-label={t("docker.selectImage")}
            value={selectedImage}
            onChange={(event) => setSelectedImage(event.target.value)}
            className="h-10 min-w-64 rounded-md border bg-background px-3 text-sm"
          >
            <option value="">{t("docker.selectImage")}</option>
            {snapshot.data?.images.map((image) => (
              <option key={image.imageId} value={image.imageId}>
                {image.repository}:{image.tag}
              </option>
            ))}
          </Select>
          <Button
            variant="destructive"
            disabled={!effectiveHostReady || !canMutateAny || !selectedImage || acting}
            onClick={() =>
              setPendingAction({
                action: "image_remove",
                imageId: selectedImage,
              })
            }
          >
            {t("docker.deleteImage")}
          </Button>
          {scanReady && canMutateAny ? <Button variant="outline" disabled={!chosen || chosenScan?.status === "running"} onClick={() => chosen && void imageScans.start(scanName(chosen))}>{chosenScan?.status === "running" ? <Loader2 className="h-4 w-4 animate-spin" /> : <ShieldAlert className="h-4 w-4" />}{chosenScan?.status === "running" ? tm("dockerImageScan.scanning") : chosenScan ? tm("dockerImageScan.rescan") : tm("dockerImageScan.scan")}</Button> : null}
          {jobs ? <Button variant="outline" disabled={!chosen} onClick={() => chosen && setJob({ kind: "save", image: chosen.tag && chosen.tag !== "<none>" ? `${chosen.repository}:${chosen.tag}` : chosen.imageId })}><Download className="h-4 w-4" />{tm("dockerJobs.save")}</Button> : null}
        </CardContent>
      </Card>
      {dockerTools && activeHostId ? <DockerVolumesCard hostId={activeHostId} ready={effectiveHostReady && Boolean(host?.running)} confirm={confirm} /> : <Card>
        <CardHeader>
          <div className="flex items-center justify-between">
            <div>
              <CardTitle>{t("docker.volumes")}</CardTitle>
              <CardDescription>
                {t("docker.volumesDescription")}
              </CardDescription>
            </div>
            <Button
              variant="outline"
              onClick={() => void runDockerAction("volumes")}
              disabled={!effectiveHostReady || acting}
            >
              <RefreshCw className="h-4 w-4" />
              {t("common.refresh")}
            </Button>
          </div>
        </CardHeader>
        <CardContent>
          <Output value={volumes} placeholder={t("docker.noVolumes")} />
        </CardContent>
      </Card>}
      <NetworkCard
        networks={networkItems || []}
        ready={effectiveHostReady}
        allowMutations={canMutateAny}
        acting={acting}
        onRefresh={networks.reload}
        onInspect={(id) =>
          void runDockerAction("network_inspect", { networkId: id })
        }
        onCreate={(name, driver) =>
          setPendingAction({
            action: "network_create",
            networkName: name,
            networkDriver: driver,
          })
        }
        onRemove={(id) =>
          setPendingAction({ action: "network_remove", networkId: id })
        }
      />
      {dockerTools && activeHostId && <DockerEventsCard hostId={activeHostId} ready={effectiveHostReady && Boolean(host?.running)} />}
      {dockerTools && activeHostId && <>
        <ContainerFilesDialog hostId={activeHostId} container={filesContainer} onClose={() => setFilesContainer(null)} />
        <ContainerLimitsDialog hostId={activeHostId} container={limitsContainer} onClose={() => setLimitsContainer(null)} />
        <ContainerNetworkDialog hostId={activeHostId} container={networkContainer} networks={(networkItems || []).map((item) => ({ id: String(item.id || item.ID || ""), name: String(item.name || item.Name || "") })).filter((item) => item.name)} onClose={() => setNetworkContainer(null)} />
        <DockerCleanupDialog hostId={activeHostId} open={cleanupOpen} onOpenChange={setCleanupOpen} onDone={() => snapshot.reload()} />
      </>}
      <Card>
        <CardHeader>
          <CardTitle>{t("docker.composeWorkspace")}</CardTitle>
          <CardDescription>
            {t("docker.composeDescription")}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-col gap-2 md:flex-row">
            <Input
              value={composeFile}
              onChange={(event) => setComposeFile(event.target.value)}
              placeholder="/opt/server-panel/compose/app/compose.yml"
              className="h-10 flex-1 rounded-md border bg-background px-3 font-mono text-sm"
            />
            <Button
              variant="outline"
              disabled={!effectiveHostReady || !composeFile || acting}
              onClick={() => void runDockerAction("compose_validate")}
            >
              {t("docker.validateCompose")}
            </Button>
            <Button
              variant="outline"
              disabled={!effectiveHostReady || !composeFile || acting}
              onClick={() => void runDockerAction("compose_ps")}
            >
              {t("docker.composeStatus")}
            </Button>
            <Button
              disabled={!effectiveHostReady || !canMutateAny || !composeFile || acting}
              onClick={() => setPendingAction({ action: "compose_up" })}
            >
              {t("docker.composeUp")}
            </Button>
            <Button
              variant="destructive"
              disabled={!effectiveHostReady || !canMutateAny || !composeFile || acting}
              onClick={() => setPendingAction({ action: "compose_down" })}
            >
              {t("docker.composeDown")}
            </Button>
          </div>
        </CardContent>
      </Card>
    </>
  );
}
