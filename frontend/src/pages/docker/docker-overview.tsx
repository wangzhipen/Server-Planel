// The top of the Docker page: the host, its availability and the summary.
import { PageBarActions } from "@/components/page-bar-actions";
import { Box, Container, FileText, RefreshCw, Server } from "lucide-react";
import { DockerCleanupIcon } from "@/pages/docker-tools";
import { Button } from "@/components/ui/button";
import { localize } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { Summary } from "@/pages/docker/shared";
import type { DockerController } from "@/pages/docker-page";
import { Select } from "@/components/ui/select";
import { DockerStoppedCard } from "@/pages/docker/start-docker";
import "@/i18n/pages/docker-overview";
import { translate } from "@/i18n";
import "@/i18n/pages/shared-docker";

export function DockerOverview({ fm }: { fm: DockerController }) {
  const { activeHostId, availabilityState, confirmDialog, dockerTools, effectiveHostReady, effectiveHostReadyMessage, host, hosts, locked, selectedHost, setCleanupOpen, setSelectedHostId, snapshot, t } = fm;
  // Installed but stopped: the page could only say so. Start the service
  // here instead of sending the user to the services page.
  const stopped = Boolean(host && /stop|inactive|exit|dead/i.test(String(host.status || "")));
  return (
    <>
      {confirmDialog}
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("docker.title")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("docker.description")}
          </p>
        </div>
        <PageBarActions>
          {!locked && (
            <Select
              aria-label={t("common.selectHost")}
              value={activeHostId}
              onChange={(event) => setSelectedHostId(event.target.value)}
              className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="">{t("common.selectHost")}</option>
              {hosts.data?.hosts.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.name || item.address}
                </option>
              ))}
            </Select>
          )}
          {dockerTools && <Button variant="outline" onClick={() => setCleanupOpen(true)} disabled={!effectiveHostReady || !host?.running}><DockerCleanupIcon className="h-4 w-4" />{translate("dockerOverview.cleanUp")}</Button>}
          <Button
            variant="outline"
            onClick={snapshot.reload}
            disabled={!effectiveHostReady}
          >
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </PageBarActions>
      </div>
      {/* Without Docker the page's own card says so and offers the install. */}
      {!effectiveHostReady && availabilityState !== "CAPABILITY_UNAVAILABLE" && (
        <HostAvailabilityNotice state={availabilityState} message={effectiveHostReadyMessage} />
      )}
      <section className="grid gap-4 [grid-template-columns:repeat(auto-fit,minmax(170px,1fr))]">
        <Summary
          icon={Server}
          label={t("common.host")}
          value={selectedHost?.name || "—"}
        />
        <Summary
          icon={Box}
          label={t("docker.dockerStatus")}
          value={host ? statusLabel(host.status, t) : "—"}
        />
        <Summary
          icon={Container}
          label={t("docker.containers")}
          value={snapshot.data ? String(snapshot.data.containers.length) : "—"}
        />
        <Summary
          icon={FileText}
          label={t("docker.images")}
          value={snapshot.data ? String(snapshot.data.images.length) : "—"}
        />
      </section>
      {stopped && activeHostId && <DockerStoppedCard hostId={activeHostId} onStarted={snapshot.reload} />}
    </>
  );
}
