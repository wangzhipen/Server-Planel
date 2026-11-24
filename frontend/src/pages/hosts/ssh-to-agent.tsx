// One click from Direct SSH to the Agent: the panel runs the install command
// over the host's saved SSH connection and follows it to the end.
import { useEffect, useRef, useState } from "react";
import { CheckCircle2, Loader2, Repeat, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ssh-to-agent";

export type SSHInstallJob = { state: "none" | "running" | "done" | "failed"; reason?: string; detail?: string; restoreFailed?: boolean; output?: string };

const path = (hostId: string) => `/api/v8/hosts/${encodeURIComponent(hostId)}/agent/ssh-install`;

export function SSHToAgentButton({ hostId, disabled, onDone }: { hostId: string; disabled?: boolean; onDone: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [open, setOpen] = useState(false);
  const [job, setJob] = useState<SSHInstallJob | null>(null);
  const [starting, setStarting] = useState(false);
  const finished = useRef(false);
  const done = useRef(onDone);
  done.current = onDone;

  useEffect(() => {
    if (job?.state !== "running") return;
    const timer = window.setInterval(async () => {
      try {
        const next = await v8Api.call<SSHInstallJob>("GET", path(hostId));
        setJob(next);
        if (next.state === "done" && !finished.current) {
          finished.current = true;
          done.current();
        }
      } catch {
        // The next poll tries again.
      }
    }, 2000);
    return () => window.clearInterval(timer);
  }, [job?.state, hostId]);

  async function start() {
    setStarting(true);
    finished.current = false;
    try {
      setJob(await v8Api.call<SSHInstallJob>("POST", path(hostId)));
    } catch (error) {
      toast(t("sshToAgent.startFailed"), errorMessage(error, t));
    } finally {
      setStarting(false);
    }
  }

  const running = job?.state === "running";
  return (
    <>
      <Button size="sm" variant="outline" disabled={disabled} onClick={() => { setJob(null); setOpen(true); }}>
        <Repeat className="h-4 w-4" />
        {t("sshToAgent.button")}
      </Button>
      <Dialog open={open} onOpenChange={(next) => { if (!running) setOpen(next); }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("sshToAgent.title")}</DialogTitle>
            <DialogDescription>{t("sshToAgent.intro")}</DialogDescription>
          </DialogHeader>
          <DialogBody className="space-y-3 text-sm">
            <SSHInstallState job={job} />
          </DialogBody>
          <DialogFooter>
            {!job || job.state === "none" ? (
              <>
                <Button variant="outline" onClick={() => setOpen(false)}>{t("sshToAgent.cancel")}</Button>
                <Button disabled={starting} onClick={() => void start()}>{starting && <Loader2 className="h-4 w-4 animate-spin" />}{t("sshToAgent.start")}</Button>
              </>
            ) : (
              <Button variant="outline" disabled={running} onClick={() => setOpen(false)}>{t("sshToAgent.close")}</Button>
            )}
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

export function SSHInstallState({ job }: { job: SSHInstallJob | null }) {
  const { t } = useI18n();
  if (!job || job.state === "none") {
    return (
      <>
        <p className="text-muted-foreground">{t("sshToAgent.needs")}</p>
        <p className="text-muted-foreground">{t("sshToAgent.keep")}</p>
      </>
    );
  }
  if (job.state === "running") {
    return <p className="flex items-center gap-2"><Loader2 className="h-4 w-4 animate-spin" />{t("sshToAgent.running")}</p>;
  }
  if (job.state === "done") {
    return <p className="flex items-center gap-2 text-success"><CheckCircle2 className="h-4 w-4" />{t("sshToAgent.done")}</p>;
  }
  const reason = job.reason === "connect" ? t("sshToAgent.reasonConnect", { detail: job.detail ?? "" }) : job.reason === "timeout" ? t("sshToAgent.reasonTimeout") : t("sshToAgent.reasonExit", { detail: job.detail ?? "" });
  return (
    <>
      <p className="flex items-center gap-2 text-destructive"><XCircle className="h-4 w-4" />{job.restoreFailed ? t("sshToAgent.restoreFailed") : t("sshToAgent.failed")}</p>
      <p>{reason}</p>
      {job.output && <pre className="max-h-64 overflow-auto whitespace-pre-wrap rounded-md bg-muted p-3 font-mono text-xs">{job.output}</pre>}
    </>
  );
}
