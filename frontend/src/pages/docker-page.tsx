// Docker on one host: containers, images, volumes, networks, Compose and
// events. State and actions live in pages/docker/use-docker-*.ts.
import { useDockerState } from "@/pages/docker/use-docker-state";
import { useDockerActions } from "@/pages/docker/use-docker-actions";
import { DockerOverview } from "@/pages/docker/docker-overview";
import { DockerContainers } from "@/pages/docker/docker-containers";
import { DockerResources } from "@/pages/docker/docker-resources";
import { DockerDialogs } from "@/pages/docker/docker-dialogs";
export { containerShellCommand } from "@/pages/docker/shared";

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
  return (
    <div className="space-y-6">
      <DockerOverview fm={fm} />
      <DockerContainers fm={fm} />
      <DockerResources fm={fm} />
      <DockerDialogs fm={fm} />
    </div>
  );
}
