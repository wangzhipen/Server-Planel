import { useEffect, useState } from "react";
import { AlertTriangle, CheckCircle2, Copy, Info, Loader2, RotateCw, Stethoscope, Wrench, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import "@/i18n/pages/agent-repair";

type Check = { key: string; status: "ok" | "warn" | "fail" | "info"; title: string; detail?: string };
type Diagnosis = { verdict: string; checks: Check[]; commands: { title: string; command: string }[]; panelUrl?: string };

/** "中文 / English" strings from the server, shown in the current language. */
export function pickLanguage(text: string, language: string) {
  const parts = text.split(" / ");
  if (parts.length < 2) return text;
  return language.startsWith("zh") ? parts[0] : parts.slice(1).join(" / ");
}

const icons = {
  ok: <CheckCircle2 className="h-4 w-4 shrink-0 text-success" />,
  warn: <AlertTriangle className="h-4 w-4 shrink-0 text-warning" />,
  fail: <XCircle className="h-4 w-4 shrink-0 text-destructive" />,
  info: <Info className="h-4 w-4 shrink-0 text-muted-foreground" />,
};

/** Explains why a host's Agent is not connected and what to run on the host. */
export function AgentDiagnosePanel({ hostId, canRepair }: { hostId: string; canRepair?: boolean }) {
  const { tx, t, language } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<Diagnosis>();
  useEffect(() => setResult(undefined), [hostId]);

  async function run() {
    setBusy(true);
    try {
      const response = await v8Api.call<Diagnosis>("POST", `/api/v8/hosts/${encodeURIComponent(hostId)}/agent/diagnose`);
      setResult(response);
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  async function copy(command: string) {
    try {
      await navigator.clipboard.writeText(command);
      toast(tx("已复制", "Copied"));
    } catch {
      toast(tx("复制失败", "Copy failed"));
    }
  }

  const text = (value: string) => pickLanguage(value, language);
  return (
    <section className="mb-4 rounded-xl border border-warning/40 bg-warning/5 p-3">
      <div className="flex flex-wrap items-center gap-2">
        <AlertTriangle className="h-4 w-4 text-warning" />
        <span className="text-sm font-medium">{tx("Agent 未连接", "Agent not connected")}</span>
        <span className="text-xs text-muted-foreground">{tx("检查注册、心跳、主机连通性和面板地址", "Checks registration, heartbeat, host reachability and the panel address")}</span>
        <Button size="sm" variant="outline" className="ml-auto" disabled={busy} onClick={() => void run()}>
          {busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Stethoscope className="h-4 w-4" />}
          {result ? tx("重新诊断", "Diagnose again") : tx("诊断离线原因", "Diagnose")}
        </Button>
      </div>
      {canRepair && <AgentSSHRepair hostId={hostId} />}
      {result && (
        <div className="mt-3 space-y-3">
          <p className="rounded-md bg-card px-3 py-2 text-sm font-medium">{text(result.verdict)}</p>
          <ul className="space-y-2">
            {result.checks.map((check) => (
              <li key={check.key} className="flex gap-2 text-sm">
                {icons[check.status] || icons.info}
                <div className="min-w-0">
                  <div className="font-medium">{text(check.title)}</div>
                  {check.detail && <div className={cn("break-words text-xs text-muted-foreground")}>{text(check.detail)}</div>}
                </div>
              </li>
            ))}
          </ul>
          {result.commands.length > 0 && (
            <div className="space-y-1.5">
              <div className="text-xs text-muted-foreground">{tx("在主机上执行以下命令排查：", "Run these on the host:")}</div>
              {result.commands.map((item) => (
                <div key={item.command} className="rounded-md border bg-card p-2">
                  <div className="mb-1 flex items-center gap-2 text-xs text-muted-foreground">
                    {text(item.title)}
                    <Button size="sm" variant="ghost" className="ml-auto h-6 px-2" onClick={() => void copy(item.command)} aria-label={tx("复制命令", "Copy command")}><Copy className="h-3 w-3" /></Button>
                  </div>
                  <code className="block overflow-x-auto whitespace-pre font-mono text-xs">{item.command}</code>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </section>
  );
}

type RepairJob = { action?: string; state: "none" | "running" | "done" | "failed"; reason?: string; detail?: string; output?: string };

/** Restarts or reinstalls a down Agent over the host's saved SSH connection. */
function AgentSSHRepair({ hostId }: { hostId: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [job, setJob] = useState<RepairJob | null>(null);
  const [confirm, confirmDialog] = useConfirm();
  const path = `/api/v8/hosts/${encodeURIComponent(hostId)}/agent/ssh-repair`;
  useEffect(() => setJob(null), [hostId]);
  useEffect(() => {
    if (job?.state !== "running") return;
    const timer = window.setInterval(async () => {
      try {
        setJob(await v8Api.call<RepairJob>("GET", path));
      } catch {
        // The next poll tries again.
      }
    }, 2000);
    return () => window.clearInterval(timer);
  }, [job?.state, path]);

  async function start(action: "restart" | "reinstall") {
    if (!(await confirm(t(action === "restart" ? "agentRepair.confirmRestart" : "agentRepair.confirmReinstall")))) return;
    try {
      setJob(await v8Api.call<RepairJob>("POST", path, { action }));
    } catch (error) {
      toast(t("agentRepair.startFailed"), errorMessage(error, t));
    }
  }

  const running = job?.state === "running";
  const reason = job?.reason === "credential" ? t("agentRepair.reasonCredential") : job?.reason === "connect" ? t("agentRepair.reasonConnect", { detail: job.detail ?? "" }) : job?.reason === "timeout" ? t("agentRepair.reasonTimeout") : t("agentRepair.reasonExit", { detail: job?.detail ?? "" });
  return (
    <div className="mt-3 space-y-2 rounded-md border bg-card p-2 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{t("agentRepair.title")}</span>
        <Button size="sm" variant="outline" className="ml-auto" disabled={running} onClick={() => void start("restart")}><RotateCw className="h-4 w-4" />{t("agentRepair.restart")}</Button>
        <Button size="sm" variant="outline" disabled={running} onClick={() => void start("reinstall")}><Wrench className="h-4 w-4" />{t("agentRepair.reinstall")}</Button>
      </div>
      <p className="text-xs text-muted-foreground">{t("agentRepair.hint")}</p>
      {running && <p className="flex items-center gap-2"><Loader2 className="h-4 w-4 animate-spin" />{t("agentRepair.running")}</p>}
      {job?.state === "done" && <p className="flex items-center gap-2 text-success"><CheckCircle2 className="h-4 w-4" />{t("agentRepair.done")}</p>}
      {job?.state === "failed" && <p className="flex items-center gap-2 text-destructive"><XCircle className="h-4 w-4" />{t("agentRepair.failed")} {reason}</p>}
      {job?.output && job.state !== "running" && <pre className="max-h-48 overflow-auto whitespace-pre-wrap rounded bg-muted p-2 font-mono text-xs">{job.output}</pre>}
      {confirmDialog}
    </div>
  );
}
