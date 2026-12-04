// "Docker is installed but stopped", with a button that starts it. Shared by
// the Docker and Compose pages, which both need Docker running.
import { useState } from "react";
import { Play } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import "@/i18n/pages/usability-fixes";

export function DockerStoppedCard({ hostId, onStarted }: { hostId: string; onStarted: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [starting, setStarting] = useState(false);
  // Container changes need Docker running; starting it needs only the
  // service permission an administrator has.
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const isAdmin = session.data?.user?.role === "admin";
  const start = async () => {
    if (!(await confirm(t("usabilityFixes.dockerStartConfirm"), { title: t("usabilityFixes.dockerStart"), confirmLabel: t("usabilityFixes.dockerStart") }))) return;
    setStarting(true);
    try {
      const response = await v8Api.serviceAction(hostId, "docker", { hostId, serviceName: "docker", action: "start", confirm: true });
      if (response.success !== true) throw new Error(String((response as { error?: { message?: string } }).error?.message || t("core.operationFailed")));
      toast(t("usabilityFixes.dockerStarted"));
      onStarted();
    } catch (error) {
      toast(t("usabilityFixes.dockerStartFailed"), errorMessage(error, t));
    } finally {
      setStarting(false);
    }
  };
  return (
    <Card>
      {confirmDialog}
      <CardContent className="flex flex-wrap items-center gap-3 pt-5 text-sm">
        <span className="text-muted-foreground">{t("usabilityFixes.dockerStopped")}</span>
        {isAdmin && <Button className="ml-auto" loading={starting} onClick={() => void start()}><Play className="h-4 w-4" />{t("usabilityFixes.dockerStart")}</Button>}
      </CardContent>
    </Card>
  );
}
