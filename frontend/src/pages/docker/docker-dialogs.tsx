// Inspecting, logs, network details and confirming an action.
import "@/i18n/pages/log-follow";
import { useEffect, useRef, useState } from "react";
import { X } from "lucide-react";
import { usePolling } from "@/hooks/use-polling";
import { Button } from "@/components/ui/button";
import { Drawer, DrawerClose, DrawerContent } from "@/components/ui/drawer";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { localize } from "@/i18n";
import { errorMessage } from "@/errors";
import { containerActionText } from "@/pages/docker/shared";
import type { DockerController } from "@/pages/docker-page";
import "@/i18n/pages/docker-dialogs";
import { translate } from "@/i18n";
import "@/i18n/pages/shared-docker";

export function DockerDialogs({ fm }: { fm: DockerController }) {
  const { acting, containerLabel, inspect, logs, logsContainer, networkDetail, pendingAction, runDockerAction, setInspect, setLogsContainer, setNetworkDetail, setPendingAction, t } = fm;
  const [following, setFollowing] = useState(false);
  const logBox = useRef<HTMLPreElement>(null);
  useEffect(() => setFollowing(false), [logsContainer]);
  usePolling(() => logs.reload(), following && Boolean(logsContainer));
  // A followed log stays at its newest line.
  useEffect(() => { if (following && logBox.current) logBox.current.scrollTop = logBox.current.scrollHeight; }, [following, logs.data]);
  return (
    <>
      <Drawer open={Boolean(inspect)} onOpenChange={(open) => !open && setInspect("")}>
        <DrawerContent>
          <div className="flex items-start justify-between">
            <p className="text-lg font-semibold">{translate("dockerDialogs.containerDetails")}</p>
            <DrawerClose asChild>
              <Button variant="ghost" size="icon" aria-label={t("common.close")}>
                <X className="h-4 w-4" />
              </Button>
            </DrawerClose>
          </div>
          <pre className="mt-6 max-h-[75vh] overflow-auto rounded-lg border bg-muted/40 p-4 text-xs leading-6 text-foreground">{inspect}</pre>
        </DrawerContent>
      </Drawer>
      <Drawer
        open={Boolean(logsContainer)}
        onOpenChange={(open) => !open && setLogsContainer(null)}
      >
        <DrawerContent>
          <div className="flex items-start justify-between">
            <div>
              <p className="text-lg font-semibold">{t("docker.logsTitle")}</p>
              <p className="mt-1 text-sm text-muted-foreground">
                {t("docker.logsDescription", {
                  container: containerLabel(logsContainer || "") || "—",
                })}
              </p>
            </div>
            <DrawerClose asChild>
              <Button
                variant="ghost"
                size="icon"
                aria-label={t("common.close")}
              >
                <X className="h-4 w-4" />
              </Button>
            </DrawerClose>
          </div>
          <div className="mt-4 flex items-center gap-2">
            <Button size="sm" variant={following ? "default" : "outline"} onClick={() => setFollowing((value) => !value)}>{following ? t("logFollow.stop") : t("logFollow.follow")}</Button>
            {following && <span className="text-xs text-muted-foreground">{t("logFollow.following")}</span>}
          </div>
          <pre ref={logBox} className="mt-3 max-h-[70vh] overflow-auto rounded-lg border bg-muted/40 p-4 text-xs leading-6 text-foreground">
            {logs.data?.logs?.length
              ? logs.data.logs.join("\n")
              : logs.loading
                ? t("common.loading")
                : logs.error
                  ? errorMessage(logs.error, t)
                  : t("docker.noLogs")}
          </pre>
        </DrawerContent>
      </Drawer>
      <Drawer
        open={Boolean(networkDetail)}
        onOpenChange={(open) => !open && setNetworkDetail("")}
      >
        <DrawerContent>
          <div className="flex items-start justify-between">
            <div>
              <p className="text-lg font-semibold">{t("docker.networkDetails")}</p>
              <p className="mt-1 text-sm text-muted-foreground">
                {t("docker.networkDetailsDescription")}
              </p>
            </div>
            <DrawerClose asChild>
              <Button
                variant="ghost"
                size="icon"
                aria-label={t("common.close")}
              >
                <X className="h-4 w-4" />
              </Button>
            </DrawerClose>
          </div>
          <pre className="mt-6 max-h-[70vh] overflow-auto rounded-lg bg-muted/40 p-4 text-xs">
            {networkDetail}
          </pre>
        </DrawerContent>
      </Drawer>
      <Dialog
        open={Boolean(pendingAction)}
        onOpenChange={(open) => !open && setPendingAction(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.confirmAction")}</DialogTitle>
            <DialogDescription>
              {containerActionText(pendingAction?.action, containerLabel(pendingAction?.containerId || "")) || t("docker.confirmDescription")}
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingAction(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              disabled={acting}
              onClick={() =>
                pendingAction &&
                void runDockerAction(
                  pendingAction.action,
                  {
                    containerId: pendingAction.containerId,
					containerName: pendingAction.containerName,
					imageRef: pendingAction.imageRef,
					commandProfile: pendingAction.commandProfile,
					cpuMilli: pendingAction.cpuMilli,
					memoryMiB: pendingAction.memoryMiB,
                    command: pendingAction.command,
                    ports: pendingAction.ports,
                    dataTarget: pendingAction.dataTarget,
                    imageId: pendingAction.imageId,
                    networkId: pendingAction.networkId,
                    networkName: pendingAction.networkName,
                    networkDriver: pendingAction.networkDriver,
                  },
                  true,
                )
              }
            >
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </>
  );
}
