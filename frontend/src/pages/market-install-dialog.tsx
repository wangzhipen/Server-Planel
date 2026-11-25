import { useEffect, useRef, useState } from "react";
import { AlertTriangle, ArrowRight, CheckCircle2, Circle, ExternalLink, Info, Layers, Loader2, Package, PackagePlus, ShieldCheck, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { localize, useI18n, listSep } from "@/i18n";
import { usePanelModules } from "@/lib/panel-modules";
import { cn } from "@/lib/utils";
import { MarketTaskView } from "@/pages/market-task-view";
import { AppAvatar } from "@/pages/market-avatar";
import { kindLabel, requirementRows, statusText, statusVariant, type AppCheck, type Facts, type MarketApp, type Need, type Reason, type TaskRow } from "@/pages/market-types";
import { Checkbox } from "@/components/ui/checkbox";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/inspection-fixes";

export function ReasonIcon({ level }: { level: string }) {
  if (level === "block") return <XCircle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-destructive" />;
  if (level === "dep") return <PackagePlus className="mt-0.5 h-3.5 w-3.5 shrink-0 text-warning" />;
  if (level === "warn") return <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-warning" />;
  return <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-muted-foreground" />;
}

export async function waitTask(taskId: string, stop: () => boolean) {
  for (;;) {
    if (stop()) return "stopped";
    try {
      const response = await v8Api.getSoftwareTask(taskId);
      const status = String((response.task as TaskRow | undefined)?.status || "");
      if (["success", "failed", "cancelled", "interrupted"].includes(status)) return status;
    } catch { /* keep polling */ }
    await new Promise((resolve) => window.setTimeout(resolve, 3000));
  }
}

type DepState = "pending" | "running" | "done" | "failed";

export function MarketInstallDialog({ app, apps, check, facts, hostId, hostName, isAdmin, ready, onClose, onStarted, onRecheck }: {
  app: MarketApp; apps: MarketApp[]; check?: AppCheck; facts?: Facts; hostId?: string; hostName?: string; isAdmin: boolean; ready: boolean;
  onClose: () => void; onStarted: (taskId: string) => void; onRecheck: () => Promise<void>;
}) {
  const { t, tx, language } = useI18n();
  const showK8s = usePanelModules().modules.k8s;
  const zh = language !== "en-US";
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const lines = app.lines.filter((line) => line.versions?.length);
  const recommended = check?.lines.find((line) => line.recommended)?.line;
  const [lineId, setLineId] = useState(recommended || lines[lines.length - 1]?.id || "");
  const line = lines.find((item) => item.id === lineId) || lines[0];
  const [version, setVersion] = useState(line?.versions[0] || "");
  useEffect(() => { setVersion(line?.versions[0] || ""); }, [lineId]); // eslint-disable-line react-hooks/exhaustive-deps
  const lineCheck = check?.lines.find((item) => item.line === line?.id);
  const status = lineCheck?.status;
  const blocked = status === "blocked";
  const needs = lineCheck?.needs || [];
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [depStates, setDepStates] = useState<Record<string, DepState>>({});
  const [depTask, setDepTask] = useState("");
  const [autoContinue, setAutoContinue] = useState(true);
  const [waitingRecheck, setWaitingRecheck] = useState(false);
  const pendingAuto = useRef(false);
  const closed = useRef(false);
  useEffect(() => { closed.current = false; return () => { closed.current = true; }; }, []);
  const depsRunning = Object.values(depStates).includes("running") || waitingRecheck;
  const rows = requirementRows(app, line, facts);
  const reasons = [...(lineCheck?.reasons || [])].sort((a, b) => order(a) - order(b));
  const target = app.kind === "package" ? tx("系统包管理器（/usr、/etc）", "System package manager (/usr, /etc)")
    : app.kind === "compose" ? `/opt/server-panel/apps/${app.id}/${version}（${tx("数据", "data")} /opt/server-panel/data/${app.id}）`
    : app.kind === "stack" ? `/opt/server-panel/data/www/${app.id}`
    : `/opt/server-panel/apps/${app.id}/${version}`;
  const notes = (zh ? app.notesZh : app.notesEn) || [];

  async function startInstall(skipConfirm = false) {
    if (!hostId || !version) return;
    if (!skipConfirm) {
      const what = app.kind === "stack" ? tx("将依次安装 {list} 并自动组装成可访问的站点。", "Installs {list} in order and wires them into a working site.", { list: (app.components || []).map((item) => apps.find((entry) => entry.id === item.app)?.name || item.app).join(listSep()) })
        : app.kind === "compose" ? tx("将拉取镜像并以 Docker Compose 启动 {name}。", "Pulls the images and starts {name} with Docker Compose.", { name: app.name })
        : tx("将以 root 身份安装 {name} {version}。", "Installs {name} {version} as root.", { name: app.name, version });
      const ok = await confirm(`${what} ${tx("目标主机：{host}；位置：{dir}。安装在后台进行，可随时查看每一步的输出。", "Host: {host}; location: {dir}. It runs in the background and every step's output can be watched.", { host: hostName || hostId, dir: target })}`, { title: tx("确认安装 {name}", "Install {name}?", { name: app.name }), confirmLabel: tx("开始安装", "Install") });
      if (!ok) return;
    }
    setBusy(true); setError("");
    try {
      const response = await v8Api.installMarketApp(hostId, { appId: app.id, version, confirm: true });
      const task = response.task as TaskRow | undefined;
      if (!response.success || !task?.id) throw new Error(String(response.message || tx("安装任务未创建", "The install job was not created")));
      toast(tx("已开始安装", "Install started"), `${app.name} ${version}`);
      onStarted(String(task.id));
    } catch (failure) {
      const body = (failure as { body?: { reasons?: Reason[] } })?.body;
      setError(body?.reasons?.length ? body.reasons.map((r) => (zh ? r.zh : r.en)).join("；") : errorMessage(failure, t));
    } finally { setBusy(false); }
  }

  // After the dependencies are installed and the host re-checked, carry on
  // with the app itself when the user asked for it.
  useEffect(() => {
    if (!pendingAuto.current || waitingRecheck || !lineCheck) return;
    if (lineCheck.status === "ok" || lineCheck.status === "warn") {
      pendingAuto.current = false;
      void startInstall(true);
    } else if (lineCheck.status === "blocked" || (lineCheck.needs || []).length) {
      pendingAuto.current = false;
    }
  }, [lineCheck, waitingRecheck]); // eslint-disable-line react-hooks/exhaustive-deps

  async function installDependencies() {
    if (!hostId || !needs.length) return;
    const list = needs.map((need) => `${needLabel(need)}`).join(listSep());
    const ok = await confirm(tx("将在 {host} 上依次安装：{list}。{after}", "Installs on {host}, in order: {list}. {after}", { host: hostName || hostId, list, after: (needs.some((need) => need.line === "replace") ? tx("注意：会先停止并卸载系统自带的旧版 Docker，期间这台主机上现有的容器会停止。", "Note: the old distribution Docker is stopped and removed first; existing containers on this host stop meanwhile.") : "") + (autoContinue ? tx("全部成功后自动继续安装 {name}。", "Then {name} is installed automatically.", { name: app.name }) + t("inspectionFixes.keepOpen", { name: app.name }) : tx("完成后可以继续安装 {name}。", "Then you can install {name}.", { name: app.name })) }), { title: tx("一键安装依赖", "Install dependencies"), confirmLabel: tx("开始安装依赖", "Install dependencies") });
    if (!ok) return;
    setError("");
    for (const need of needs) {
      if (depStates[need.app] === "done") continue;
      const dep = apps.find((entry) => entry.id === need.app);
      const depVersion = dep?.lines.find((item) => item.id === need.line)?.versions[0] || dep?.lines.find((item) => item.versions.length)?.versions[0];
      if (!dep || !depVersion) { setError(tx("软件市场里找不到依赖 {name}", "The dependency {name} is not in the market", { name: need.name })); return; }
      setDepStates((current) => ({ ...current, [need.app]: "running" }));
      try {
        const response = await v8Api.installMarketApp(hostId, { appId: dep.id, version: depVersion, confirm: true });
        const task = response.task as TaskRow | undefined;
        if (!response.success || !task?.id) throw new Error(String(response.message || ""));
        setDepTask(String(task.id));
        const result = await waitTask(String(task.id), () => closed.current);
        if (result === "stopped") return;
        if (result !== "success") throw new Error(tx("{name} 安装失败，请查看下方输出", "{name} failed; see the output below", { name: dep.name }));
        setDepStates((current) => ({ ...current, [need.app]: "done" }));
      } catch (failure) {
        const body = (failure as { body?: { reasons?: Reason[] } })?.body;
        setDepStates((current) => ({ ...current, [need.app]: "failed" }));
        setError(body?.reasons?.length ? body.reasons.map((r) => (zh ? r.zh : r.en)).join("；") : errorMessage(failure, t));
        return;
      }
    }
    setDepTask("");
    toast(tx("依赖已安装", "Dependencies installed"), tx("正在重新检测主机…", "Re-checking the host…"));
    pendingAuto.current = autoContinue;
    setWaitingRecheck(true);
    try { await onRecheck(); } finally { setWaitingRecheck(false); }
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
      {confirmDialog}
      <DialogContent className="max-w-3xl">
        <DialogHeader>
          <div className="flex items-center gap-3">
            <AppAvatar id={app.id} name={app.name} />
            <div className="min-w-0">
              <DialogTitle className="flex items-center gap-2">{app.name}{app.website && <a href={app.website} target="_blank" rel="noreferrer" className="text-muted-foreground hover:text-primary" aria-label={tx("官网", "Website")}><ExternalLink className="h-3.5 w-3.5" /></a>}</DialogTitle>
              <DialogDescription>{zh ? app.summary : app.summaryEn}</DialogDescription>
            </div>
          </div>
        </DialogHeader>
        <DialogBody className="space-y-5 overflow-x-hidden">
          <div className="flex flex-wrap gap-1.5 text-xs">
            <Badge variant="outline">{kindLabel(app.kind)}</Badge>
            {app.kind !== "stack" && <Badge variant="outline"><ShieldCheck className="h-3 w-3" />{app.checksum === "none" ? tx("HTTPS 下载", "HTTPS download") : app.checksum}</Badge>}
            {app.images?.map((image) => <Badge key={image} variant="secondary" className="font-mono">{image}</Badge>)}
            {app.ports?.length ? <Badge variant="secondary">{tx("默认端口 {p}（被占用时自动顺延）", "Port {p} (next free if taken)", { p: app.ports.join(", ") })}</Badge> : null}
          </div>

          {app.components?.length ? <section>
            <h3 className="mb-2 flex items-center gap-2 text-sm font-medium"><Layers className="h-4 w-4 text-primary" />{tx("包含的组件（按顺序安装）", "What it installs, in order")}</h3>
            <ol className="grid gap-2 sm:grid-cols-2">
              {app.components.map((item, index) => {
                const entry = apps.find((candidate) => candidate.id === item.app);
                return <li key={item.app} className="flex items-center gap-2.5 rounded-lg border p-2.5 text-sm">
                  <span className="grid h-6 w-6 shrink-0 place-items-center rounded-full bg-primary/10 text-xs font-semibold text-primary">{index + 1}</span>
                  <span className="min-w-0"><span className="block font-medium">{entry?.name || item.app} <span className="font-mono text-xs text-muted-foreground">{entry?.lines.find((candidate) => candidate.id === item.line)?.versions[0] || item.line}</span></span><span className="block text-xs text-muted-foreground">{zh ? item.role : item.roleEn}</span></span>
                </li>;
              })}
            </ol>
            <p className="mt-2 text-xs text-muted-foreground">{tx("已经通过软件市场安装过的组件会直接复用，不会重复安装。", "Components already installed from the market are reused.")}</p>
          </section> : null}

          {app.kind !== "package" && app.kind !== "stack" && lines.length > 1 && <section>
            <h3 className="mb-2 text-sm font-medium">{tx("选择版本", "Version")}</h3>
            <div className="grid gap-2 sm:grid-cols-3">
              {lines.map((item) => {
                const lc = check?.lines.find((entry) => entry.line === item.id);
                return <PlainButton key={item.id} type="button" onClick={() => setLineId(item.id)} className={cn("flex items-center gap-2 rounded-lg border p-2.5 text-left text-sm transition-colors", item.id === line?.id ? "border-primary bg-primary/5 ring-1 ring-primary/40" : "hover:bg-muted/50")}>
                  <span className={cn("h-2 w-2 shrink-0 rounded-full", lc?.status === "ok" ? "bg-success" : lc?.status === "warn" || lc?.status === "deps" ? "bg-warning" : lc?.status === "blocked" ? "bg-destructive" : "bg-muted-foreground/40")} />
                  <span className="font-medium">{item.label && !/[一-鿿]/.test(item.label) ? item.label : item.id}</span>
                  <span className="truncate text-xs text-muted-foreground">{item.versions[0]}</span>
                  <span className="ml-auto flex gap-1">{item.lts && <Badge variant="secondary">LTS</Badge>}{item.eol && <Badge variant="warning">EOL</Badge>}{lc?.recommended && <Badge variant="success">{tx("推荐", "Pick")}</Badge>}</span>
                </PlainButton>;
              })}
            </div>
            {line && line.versions.length > 1 && <Select aria-label={tx("具体版本", "Exact version")} value={version} onChange={(event) => setVersion(event.target.value)} className="mt-2 h-9 w-full rounded-md border bg-background px-2 text-sm">{line.versions.map((v) => <option key={v} value={v}>{v}</option>)}</Select>}
          </section>}

          <section>
            <div className="mb-2 flex flex-wrap items-center gap-2">
              <h3 className="text-sm font-medium">{tx("安装要求与当前主机", "Requirements and this host")}</h3>
              {hostName && <span className="text-xs text-muted-foreground">{hostName}</span>}
              {status && <Badge className="ml-auto" variant={statusVariant(status)}>{statusText(status)}</Badge>}
            </div>
            {rows.length > 0 && <div className="overflow-x-auto rounded-lg border">
              <table className="w-full min-w-[480px] text-sm">
                <thead className="bg-muted/40 text-xs text-muted-foreground"><tr><th className="px-3 py-2 text-left font-normal">{tx("项目", "Item")}</th><th className="px-3 py-2 text-left font-normal">{tx("要求", "Needs")}</th><th className="px-3 py-2 text-left font-normal">{tx("当前主机", "This host")}</th><th className="w-8 px-3 py-2" /></tr></thead>
                <tbody>
                  {rows.map((row) => <tr key={row.key} className={cn("border-t", row.ok === false && "bg-destructive/5")}>
                    <td className="px-3 py-2 text-muted-foreground">{row.label}</td>
                    <td className="px-3 py-2">{row.need}</td>
                    <td className="px-3 py-2"><span className={cn(row.ok === false && "font-medium text-destructive")}>{row.have}</span>{row.hint && <span className="ml-1.5 text-xs text-muted-foreground">（{row.hint}）</span>}</td>
                    <td className="px-3 py-2">{row.ok === true ? <CheckCircle2 className="h-4 w-4 text-success" /> : row.ok === false ? (row.hint ? <PackagePlus className="h-4 w-4 text-warning" /> : <XCircle className="h-4 w-4 text-destructive" />) : <Circle className="h-4 w-4 text-muted-foreground/40" />}</td>
                  </tr>)}
                </tbody>
              </table>
            </div>}
            {!lineCheck ? <p className="mt-2 text-sm text-muted-foreground">{ready ? tx("正在等待主机检测结果…", "Waiting for the host check…") : tx("选择主机后会自动检测", "Pick a host to check it")}</p>
              : <ul className="mt-3 space-y-1.5 text-sm">
                {reasons.map((reason, index) => <li key={index} className={cn("flex gap-2", reason.level === "block" && "text-destructive")}><ReasonIcon level={reason.level} /><span>{zh ? reason.zh : reason.en}</span></li>)}
                {!reasons.length && <li className="flex gap-2 text-muted-foreground"><CheckCircle2 className="mt-0.5 h-3.5 w-3.5 text-success" />{tx("系统、资源与网络都满足要求，可以直接安装", "OS, resources and network all fit; ready to install")}</li>}
              </ul>}
          </section>

          {needs.length > 0 && <section className="rounded-xl border border-warning/40 bg-warning/5 p-4">
            <h3 className="flex items-center gap-2 text-sm font-medium"><PackagePlus className="h-4 w-4 text-warning" />{tx("还缺少 {n} 个依赖组件", "{n} dependencies missing", { n: needs.length })}</h3>
            <p className="mt-1 text-xs text-muted-foreground">{tx("这些组件装好后才能安装 {name}。可以一键自动安装，过程和普通安装一样可查看每一步。", "{name} needs these first. Install them in one go and watch every step.", { name: app.name })}</p>
            <ul className="mt-3 space-y-2">
              {needs.map((need: Need) => {
                const state = depStates[need.app] || "pending";
                return <li key={need.app} className="flex items-start gap-2.5 rounded-lg border bg-card p-2.5 text-sm">
                  {state === "done" ? <CheckCircle2 className="mt-0.5 h-4 w-4 text-success" /> : state === "running" ? <Loader2 className="mt-0.5 h-4 w-4 animate-spin text-primary" /> : state === "failed" ? <XCircle className="mt-0.5 h-4 w-4 text-destructive" /> : <Package className="mt-0.5 h-4 w-4 text-muted-foreground" />}
                  <span className="min-w-0 flex-1"><span className="block font-medium">{needLabel(need)}</span><span className="block text-xs text-muted-foreground">{zh ? need.zh : need.en}</span></span>
                  <Badge variant={state === "done" ? "success" : state === "failed" ? "danger" : state === "running" ? "default" : "secondary"}>{state === "done" ? tx("已安装", "Installed") : state === "failed" ? tx("失败", "Failed") : state === "running" ? tx("安装中", "Installing") : tx("待安装", "To install")}</Badge>
                </li>;
              })}
            </ul>
            <div className="mt-3 flex flex-wrap items-center gap-3">
              <Button onClick={() => void installDependencies()} loading={depsRunning} disabled={!isAdmin || !ready || depsRunning} disabledReason={!isAdmin ? tx("仅管理员可以安装软件", "Only admins can install software") : undefined}><PackagePlus className="h-4 w-4" />{tx("一键安装依赖", "Install dependencies")}</Button>
              <label className="flex items-center gap-2 text-sm"><Checkbox checked={autoContinue} onChange={(event) => setAutoContinue(event.target.checked)} />{tx("依赖装好后自动继续安装 {name}", "Then install {name} automatically", { name: app.name })}</label>
              {autoContinue && <p className="text-xs text-muted-foreground">{t("inspectionFixes.keepOpenHint")}</p>}
            </div>
            {waitingRecheck && <p className="mt-2 flex items-center gap-2 text-xs text-muted-foreground"><Loader2 className="h-3 w-3 animate-spin" />{tx("依赖已就绪，正在重新检测主机…", "Dependencies ready; re-checking the host…")}</p>}
          </section>}
          {depTask && <MarketTaskView key={depTask} taskId={depTask} />}

          {notes.length > 0 && <section>
            <h3 className="mb-1.5 text-sm font-medium">{tx("安装后", "After installing")}</h3>
            <ul className="space-y-1 text-sm text-muted-foreground">{notes.map((note) => <li key={note} className="flex gap-2"><ArrowRight className="mt-1 h-3.5 w-3.5 shrink-0" />{note}</li>)}</ul>
          </section>}

          <dl className="grid gap-2 text-xs sm:grid-cols-2">
            <div><dt className="text-muted-foreground">{tx("安装位置", "Install location")}</dt><dd className="break-all font-mono">{target}</dd></div>
            {check?.installed?.length ? <div><dt className="text-muted-foreground">{tx("已安装版本", "Installed")}</dt><dd className="font-mono">{check.installed.join(", ")}</dd></div> : null}
            {check?.system?.length ? <div><dt className="text-muted-foreground">{tx("服务器已有（非面板安装）", "On the server (not via panel)")}</dt><dd className="font-mono">{check.system.join(", ")}</dd></div> : null}
          </dl>
          {error && <p role="alert" className="rounded-md border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
          <div className="sticky bottom-0 -mx-1 flex flex-wrap justify-end gap-2 bg-background/95 px-1 py-2 backdrop-blur">
            <Button variant="outline" onClick={onClose} disabled={busy}>{tx("关闭", "Close")}</Button>
            {app.kind === "compose" && showK8s && <Button variant="outline" disabled={busy} onClick={() => { onClose(); window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path: `/k8s?import=${encodeURIComponent(app.id)}` } })); }}>{tx("部署到 K8s", "Deploy to K8s")}</Button>}
            <Button onClick={() => void startInstall()} loading={busy} disabled={!isAdmin || !ready || !lineCheck || blocked || status === "deps" || depsRunning || !version}
              disabledReason={!isAdmin ? tx("仅管理员可以安装软件", "Only admins can install software") : !ready || !lineCheck ? tx("等待主机检测完成", "Waiting for the host check") : blocked ? tx("主机不满足条件，见上方红色项", "The host does not meet the requirements (see the red items)") : status === "deps" ? tx("请先安装依赖", "Install the dependencies first") : undefined}>
              <Package className="h-4 w-4" />{check?.installed?.includes(version) ? tx("重新安装", "Reinstall") : app.kind === "stack" ? tx("一键部署", "Deploy") : tx("一键安装", "Install")}
            </Button>
          </div>
        </DialogBody>
      </DialogContent>
    </Dialog>
  );
}

function needLabel(need: Need) {
  if (need.line === "replace") return localize("{name}（替换旧版 Docker）", "{name} (replacing the old Docker)", { name: need.name });
  return need.line && need.line !== "repo" ? `${need.name} ${need.line}` : need.name;
}

function order(reason: Reason) {
  return { block: 0, dep: 1, warn: 2, info: 3 }[reason.level] ?? 4;
}
