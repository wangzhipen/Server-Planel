import { EmptyState, LoadingState } from "@/components/ui/states";
import { ErrorNotice } from "@/components/error-notice";
import { useState } from "react";
import { Loader2, RefreshCw } from "lucide-react";
import { v8Api, type V8DockerAction } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { ComposeManageDialog } from "./compose-manage";

export type ComposeProject = { name: string; status: string; files: string[] };

/** Parses `docker compose ls --format json`. */
export function parseComposeList(output: string): ComposeProject[] {
  try {
    const rows = JSON.parse(output.trim() || "[]") as Array<Record<string, unknown>>;
    if (!Array.isArray(rows)) return [];
    return rows.map((row) => ({
      name: String(row.Name || ""),
      status: String(row.Status || ""),
      files: String(row.ConfigFiles || "").split(",").map((file) => file.trim()).filter(Boolean),
    })).filter((row) => row.name);
  } catch {
    return [];
  }
}

const standardName = /\/(compose|docker-compose)\.ya?ml$/;

function blankAction(action: string, composeFile = "", confirm = false): V8DockerAction {
  return { action, composeFile, confirm, containerId: "", containerName: "", imageRef: "", commandProfile: "", cpuMilli: 0, memoryMiB: 0, imageId: "", volumeName: "", networkId: "", networkName: "", networkDriver: "", tail: 100 };
}

async function waitTask(taskId: string) {
  for (let attempt = 0; attempt < 120; attempt += 1) {
    const result = await v8Api.getTask(taskId);
    const status = String(result.task?.status || "").toLowerCase();
    if (["success", "failed", "cancelled", "interrupted"].includes(status)) return { status, message: String(result.task?.message || "") };
    await new Promise((resolve) => window.setTimeout(resolve, 2000));
  }
  return { status: "pending", message: "" };
}

/** Compose projects that already exist on the server, managed in place. */
export function ExistingComposeProjects({ hostId, ready }: { hostId: string; ready: boolean }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [busy, setBusy] = useState("");
  const [managing, setManaging] = useState<ComposeProject | null>(null);
  const projects = useV8Query(async (signal) => {
    const result = await v8Api.dockerAction(hostId, blankAction("compose_ls"), { signal });
    const docker = (result.response as { docker?: { success?: boolean; output?: string; error?: string } } | undefined)?.docker;
    if (!result.success || !docker?.success) throw new Error(docker?.error || tx("读取 Compose 项目失败（需要 Docker Compose v2）", "Could not list Compose projects (needs Docker Compose v2)"));
    return parseComposeList(docker.output || "");
  }, [hostId, ready], { enabled: Boolean(hostId && ready), passSignal: true, dedupKey: hostId ? `compose-ls-${hostId}` : undefined });

  async function act(project: ComposeProject, action: string) {
    const file = project.files[0];
    const labels: Record<string, [string, string]> = { compose_start: ["启动", "Start"], compose_stop: ["停止", "Stop"], compose_restart: ["重启", "Restart"], compose_up: ["重新部署（up -d）", "Redeploy (up -d)"], compose_down: ["下线（down，删除容器，保留数据卷）", "Take down (down: removes containers, keeps volumes)"] };
    const [zh, en] = labels[action];
    const ok = await confirm(tx("对项目 {name} 执行：{what}", "Run on {name}: {what}", { name: project.name, what: tx(zh, en) }), { title: tx("确认操作", "Confirm"), confirmLabel: tx(zh, en).split("（")[0], destructive: action === "compose_down" || action === "compose_stop" });
    if (!ok) return;
    setBusy(`${project.name}:${action}`);
    try {
      const result = await v8Api.dockerAction(hostId, blankAction(action, file, true));
      const taskId = String((result.task as { id?: unknown } | undefined)?.id || "");
      if (!result.success || !taskId) throw new Error(t("core.operationFailed"));
      const done = await waitTask(taskId);
      if (done.status === "pending") toast(tx("仍在执行，可在任务中心查看", "Still running; see the task center"));
      else if (done.status !== "success") throw new Error(done.message || t("core.operationFailed"));
      else toast(tx("{name}：{what} 完成", "{name}: {what} done", { name: project.name, what: tx(zh, en).split("（")[0] }));
    } catch (failure) {
      toast(tx("操作失败", "Operation failed"), errorMessage(failure, t));
    } finally {
      setBusy("");
      projects.reload();
    }
  }

  const list = projects.data || [];
  return (
    <Card>
      {confirmDialog}
      {managing && <ComposeManageDialog hostId={hostId} file={managing.files[0]} name={managing.name} onClose={() => { setManaging(null); projects.reload(); }} />}
      <CardHeader>
        <div className="flex items-center justify-between gap-2">
          <div>
            <CardTitle>{tx("服务器上的 Compose 项目", "Compose projects on this server")}</CardTitle>
            <CardDescription>{tx("包括在服务器上手动用 docker compose 启动的项目；操作在项目自己的目录里执行。", "Including projects started by hand with docker compose; actions run in each project's own directory.")}</CardDescription>
          </div>
          <Button size="sm" variant="outline" disabled={!ready || projects.loading} onClick={projects.reload}><RefreshCw className={`h-4 w-4 ${projects.loading ? "animate-spin" : ""}`} />{t("common.refresh")}</Button>
        </div>
      </CardHeader>
      <CardContent>
        {projects.error ? <ErrorNotice error={projects.error} onRetry={projects.reload} compact />
          : projects.loading && !list.length ? <LoadingState className="py-6" />
          : !list.length ? <EmptyState title={tx("这台服务器上还没有 Compose 项目", "No Compose projects on this server yet")} className="py-6" />
          : <div className="divide-y rounded-lg border">
            {list.map((project) => {
              const running = /running/i.test(project.status);
              const manageable = project.files.length > 0 && standardName.test(project.files[0]);
              return (
                <div key={project.name} className="flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2.5 text-sm">
                  <div className="min-w-0 flex-1">
                    <p className="font-medium">{project.name} <Badge variant={running ? "success" : "secondary"}>{running ? tx("运行中", "Running") : tx("已停止", "Stopped")}</Badge></p>
                    <p className="truncate font-mono text-xs text-muted-foreground" title={project.files.join(", ")}>{project.files.join(", ") || "—"} · {project.status}</p>
                  </div>
                  {manageable ? <div className="flex flex-wrap gap-1.5">
                    <Button size="sm" disabled={!ready || Boolean(busy)} onClick={() => setManaging(project)}>{tx("管理", "Manage")}</Button>
                    {(running ? ["compose_restart", "compose_stop", "compose_up", "compose_down"] : ["compose_start", "compose_up", "compose_down"]).map((action) => (
                      <Button key={action} size="sm" variant={action === "compose_down" ? "ghost" : "outline"} className={action === "compose_down" ? "text-destructive" : undefined} disabled={!ready || Boolean(busy)} onClick={() => void act(project, action)}>
                        {busy === `${project.name}:${action}` && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                        {{ compose_start: tx("启动", "Start"), compose_stop: tx("停止", "Stop"), compose_restart: tx("重启", "Restart"), compose_up: tx("重新部署", "Redeploy"), compose_down: tx("下线", "Down") }[action]}
                      </Button>
                    ))}
                  </div> : <span className="text-xs text-muted-foreground">{tx("配置文件名不是标准的 compose.yml / docker-compose.yml，只能查看", "Non-standard compose file name; view only")}</span>}
                </div>
              );
            })}
          </div>}
      </CardContent>
    </Card>
  );
}
