// Docker on one host: containers, images, volumes, networks, Compose and
// events. State and actions live in pages/docker/use-docker-*.ts.
import { useDockerState } from "@/pages/docker/use-docker-state";
import { useDockerActions } from "@/pages/docker/use-docker-actions";
import { DockerOverview } from "@/pages/docker/docker-overview";
import { DockerContainers } from "@/pages/docker/docker-containers";
import { DockerResources } from "@/pages/docker/docker-resources";
import { DockerDialogs } from "@/pages/docker/docker-dialogs";
export { containerShellCommand } from "@/pages/docker/shared";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { useI18n } from "@/i18n";
import { openAppPath } from "@/lib/app-navigate";
import "@/i18n/pages/inspection-fixes";

export type DockerPageProps = {
  hostId?: string;
  locked?: boolean;
  hostReady?: boolean;
  hostReadyMessage?: string;
};

/** Everything the views read: the state and actions of the Docker page. */
export type DockerController = ReturnType<typeof useDockerState> & ReturnType<typeof useDockerActions>;

export function DockerPage(props: DockerPageProps = {}) {
  const part0 = useDockerState(props);
  const part1 = useDockerActions({ ...part0 });
  const fm: DockerController = { ...part0, ...part1 };
  const { t } = useI18n();
  // U-10: without Docker the forms only invited clicks that could not work.
  if (fm.activeHostId && !fm.effectiveHostReady && fm.availabilityState === "CAPABILITY_UNAVAILABLE") {
    return (
      <div className="space-y-6">
        <DockerOverview fm={fm} />
        <Card><CardContent className="flex flex-wrap items-center gap-3 pt-5 text-sm">
          <span className="text-muted-foreground">{t("inspectionFixes.noDockerHint")}</span>
          <Button className="ml-auto" variant="outline" onClick={() => openAppPath(`/hosts/${encodeURIComponent(fm.activeHostId)}/software`)}>{t("inspectionFixes.installDocker")}</Button>
        </CardContent></Card>
      </div>
    );
  }
  return (
    <div className="flex min-h-full w-full flex-col gap-5">
      <DockerOverview fm={fm} />
      <div className="grid min-h-0 flex-1 gap-5 min-[1800px]:grid-cols-[minmax(0,1.45fr)_minmax(420px,1fr)] min-[1800px]:items-start">
        <div className="min-w-0 space-y-5">
          <DockerContainers fm={fm} />
        </div>
        <div className="min-w-0 space-y-5">
          <DockerResources fm={fm} />
        </div>
      </div>
      <DockerDialogs fm={fm} />
    </div>
  );
}
