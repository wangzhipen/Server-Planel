import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useEffect, useState, type FormEvent } from "react";
import { Boxes, Database, ExternalLink, Globe, Loader2, Network, Play, RotateCcw, Trash2, Zap } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { useI18n, listSep } from "@/i18n";
import { cn } from "@/lib/utils";
import { gb, lab, labErrorText, type LabJob, type LabMachine, type LabScenario, type LabScenarioRun, type LabState } from "@/pages/vmlab-desktop-shared";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/vmlab-desktop-e3";

// The client lab's E3 parts: scenarios, the network overview and idle power
// saving.

const messageOf = (failure: unknown) => (failure instanceof Error ? failure.message : String(failure));
const field = "h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm";

const scenarioIcons: Record<string, typeof Boxes> = { "k8s-ha": Boxes, lnmp: Globe, "mysql-replica": Database, "redis-sentinel": Zap };

// ---------------------------------------------------------------- scenarios

export function ScenariosPanel({ state, onChanged, onNavigate, onOpenMachine }: { state: LabState; onChanged: () => void; onNavigate: (path: string) => void; onOpenMachine: (id: string) => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [launching, setLaunching] = useState<LabScenario | null>(null);
  const [working, setWorking] = useState("");
  const scenarios = state.scenarios || [];
  const runs = [...(state.scenarioRuns || [])].reverse();
  const jobs = new Map(state.jobs.map((job) => [job.id, job]));
  const name = (scenario?: LabScenario) => (scenario ? tx(scenario.nameZh, scenario.nameEn) : "");
  const retry = async (run: LabScenarioRun) => {
    setWorking(run.id);
    try {
      await lab(`scenarios/${run.id}/retry`, { method: "POST" });
      toast(t("vmlabDesktopE3.continuingTheScenario"), t("vmlabDesktopE3.theMachinesAlreadyMade"));
    } catch (failure) {
      toast(t("vmlabDesktopE3.notRetried"), labErrorText(messageOf(failure), tx));
    } finally {
      setWorking("");
      onChanged();
    }
  };
  const remove = async (run: LabScenarioRun) => {
    const existing = (run.machines || []).filter((id) => state.machines.some((machine) => machine.id === id));
    let machines = false;
    if (existing.length > 0) {
      machines = await confirm(t("vmlabDesktopE3.moveTheMachinesOf", { p: run.prefix, n: existing.length }), { destructive: true, confirmLabel: t("vmlabDesktopE3.moveMachinesToThe") });
      if (!machines && !await confirm(t("vmlabDesktopE3.removeOnlyTheRecord"), { confirmLabel: t("vmlabDesktopE3.keepMachines") })) return;
    }
    setWorking(run.id);
    try {
      await lab(`scenarios/${run.id}${machines ? "?machines=1" : ""}`, { method: "DELETE" });
      toast(t("vmlabDesktopE3.scenarioRemoved"), "");
    } catch (failure) {
      toast(t("vmlabDesktopE3.theScenarioWasNot"), labErrorText(messageOf(failure), tx));
    } finally {
      setWorking("");
      onChanged();
    }
  };
  return (
    <div className="space-y-4">
      {confirmDialog}
      <Card>
        <CardHeader className="pb-3">
          <CardTitle className="flex items-center gap-2"><Boxes className="h-4 w-4" />{t("vmlabDesktopE3.scenarios")}</CardTitle>
          <CardDescription>{t("vmlabDesktopE3.buildASetOf")}</CardDescription>
        </CardHeader>
        <CardContent>
          <div className="grid gap-2 sm:grid-cols-2">
            {scenarios.map((scenario) => {
              const Icon = scenarioIcons[scenario.id] || Boxes;
              return (
                <div key={scenario.id} className="flex flex-col gap-2 rounded-xl border bg-card p-3">
                  <div className="flex items-start gap-2.5">
                    <span className="grid h-8 w-8 shrink-0 place-items-center rounded-lg bg-primary/10 text-primary"><Icon className="h-4 w-4" /></span>
                    <div className="min-w-0 flex-1">
                      <p className="text-sm font-medium">{name(scenario)}</p>
                      <p className="text-xs text-muted-foreground">{t("vmlabDesktopE3.machinesCEachAbout", { n: scenario.machines, c: scenario.cpus, m: gb(scenario.memoryMb), t: scenario.minutes })}</p>
                    </div>
                  </div>
                  <p className="flex-1 text-xs text-muted-foreground">{tx(scenario.summaryZh, scenario.summaryEn)}</p>
                  <div><Button size="sm" disabled={!state.engine.found} onClick={() => setLaunching(scenario)}><Play className="mr-1.5 h-3.5 w-3.5" />{t("vmlabDesktopE3.build")}</Button></div>
                </div>
              );
            })}
          </div>
          {!state.engine.found && <p className="mt-2 text-xs text-warning">{t("vmlabDesktopE3.installQemuUnderSettings")}</p>}
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="pb-3">
          <CardTitle>{t("vmlabDesktopE3.builtScenarios")}</CardTitle>
        </CardHeader>
        <CardContent>
          {runs.length === 0 ? <p className="text-sm text-muted-foreground">{t("vmlabDesktopE3.noScenariosYet")}</p> : (
            <div className="space-y-2">
              {runs.map((run) => {
                const scenario = scenarios.find((item) => item.id === run.scenario);
                const job: LabJob | undefined = run.jobId ? jobs.get(run.jobId) : undefined;
                const running = run.state === "running";
                return (
                  <div key={run.id} className="space-y-2 rounded-lg border p-3">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-sm font-medium">{name(scenario) || run.scenario}</span>
                      <Badge variant="outline" className="font-mono text-micro">{run.prefix}</Badge>
                      <Badge variant={run.state === "failed" ? "danger" : run.state === "done" ? "success" : "secondary"}>
                        {running ? t("vmlabDesktopE3.building") : run.state === "done" ? t("vmlabDesktopE3.ready") : t("vmlabDesktopE3.failed")}
                      </Badge>
                      <span className="text-xs text-muted-foreground">{new Date(run.createdAt).toLocaleString()}</span>
                      <Button variant="ghost" size="icon" className="ml-auto h-7 w-7" disabled={running || working === run.id} title={t("vmlabDesktopE3.removeTheScenario")} aria-label={t("vmlabDesktopE3.removeTheScenario")} onClick={() => void remove(run)}>
                        {working === run.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Trash2 className="h-3.5 w-3.5" />}
                      </Button>
                    </div>
                    {running && (
                      <div className="space-y-1">
                        <div className="h-1.5 rounded-full bg-muted"><div className="h-1.5 rounded-full bg-primary transition-all" style={{ width: `${Math.max(2, Math.round((job?.progress || 0) * 100))}%` }} /></div>
                        <p className="text-xs text-muted-foreground">{scenarioStep(job?.message || run.step || "", tx)}</p>
                      </div>
                    )}
                    {run.state === "failed" && (
                      <div className="flex flex-wrap items-start gap-2">
                        {run.error && <p className="min-w-0 flex-1 break-words text-xs text-destructive">{labErrorText(run.error, tx)}</p>}
                        {(run.machines || []).length === run.names.length && <Button size="sm" variant="outline" className="h-7" disabled={working === run.id} onClick={() => void retry(run)}><RotateCcw className="mr-1 h-3.5 w-3.5" />{t("vmlabDesktopE3.retry")}</Button>}
                      </div>
                    )}
                    <div className="flex flex-wrap gap-1.5">
                      {run.names.map((machineName, index) => {
                        const machine = state.machines.find((item) => item.name === machineName && (run.machines || []).includes(item.id));
                        return (
                          <PlainButton key={machineName} type="button" disabled={!machine} onClick={() => machine && onOpenMachine(machine.id)}
                            className="flex items-center gap-1.5 rounded-md border px-2 py-1 text-xs hover:bg-muted disabled:opacity-60">
                            <span className={cn("h-1.5 w-1.5 rounded-full", machine?.status === "running" ? "bg-success" : machine?.status === "paused" ? "bg-warning" : "bg-muted-foreground/40")} />
                            {machineName}<span className="num text-muted-foreground">{run.addresses[index]}</span>
                          </PlainButton>
                        );
                      })}
                    </div>
                    {run.state === "done" && <ScenarioResult run={run} onNavigate={onNavigate} />}
                  </div>
                );
              })}
            </div>
          )}
        </CardContent>
      </Card>
      {launching && <ScenarioDialog scenario={launching} state={state} onClose={() => setLaunching(null)} onStarted={() => { setLaunching(null); onChanged(); }} />}
    </div>
  );
}

// scenarioStep reads the job's English step in Chinese.
function scenarioStep(message: string, tx: (zh: string, en: string, values?: Record<string, string | number>) => string) {
  const rules: { match: RegExp; zh: string; en: string }[] = [
    { match: /^Preparing /, zh: "正在准备", en: "$&" },
    { match: /^Getting (.+) ready$/, zh: "正在准备镜像 $1", en: "$&" },
    { match: /^Waiting for the download of (.+)$/, zh: "等待 $1 下载完成", en: "$&" },
    { match: /^Downloading (.+)$/, zh: "正在下载 $1", en: "$&" },
    { match: /^Creating (\S+)$/, zh: "正在创建 $1", en: "$&" },
    { match: /^Starting (.+)$/, zh: "正在启动 $1", en: "$&" },
    { match: /^Machines ready: (\d+) of (\d+)$/, zh: "虚拟机就绪 $1 / $2（开机、接入面板、安装软件）", en: "$&" },
    { match: /^Finding the machines in the panel$/, zh: "正在面板里找到这些主机", en: "$&" },
    { match: /^Installing K3s on (\S+)$/, zh: "正在 $1 上安装 K3s（通常 2–5 分钟）", en: "$&" },
    { match: /^Adding the cluster to the panel$/, zh: "正在把集群接入面板", en: "$&" },
    { match: /^Turning on high availability \(virtual IP (\S+)\) and joining (.+)$/, zh: "正在开启高可用（虚拟 IP $1），$2 加入集群（通常 10–20 分钟）", en: "$&" },
    { match: /^Checking the three servers$/, zh: "正在检查三台服务器", en: "$&" },
    { match: /^Forwarding port (\d+) to the site$/, zh: "正在把端口 $1 转发到网站", en: "$&" },
    { match: /^Checking the site in the panel's Websites$/, zh: "正在面板「网站」里确认站点", en: "$&" },
    { match: /^Checking replication$/, zh: "正在检查主从复制", en: "$&" },
    { match: /^Checking the Sentinels$/, zh: "正在检查哨兵", en: "$&" },
    { match: /^Retrying /, zh: "正在重试", en: "$&" },
    { match: /^Waiting for (\S+)$/, zh: "等待 $1 可连接", en: "$&" },
    { match: /^.+ (\S+) is ready$/, zh: "场景 $1 已就绪", en: "$&" },
  ];
  for (const rule of rules) if (rule.match.test(message)) return tx(message.replace(rule.match, rule.zh), message.replace(rule.match, rule.en));
  return message;
}

function ScenarioResult({ run, onNavigate }: { run: LabScenarioRun; onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const secrets = <span className="font-mono">/root/lab-scenario.txt</span>;
  switch (run.scenario) {
    case "k8s-ha":
      return (
        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <span>{t("vmlabDesktopE3.clusterIsHighlyAvailable", { p: run.prefix, v: run.vip || "" })}</span>
          <Button variant="outline" size="sm" className="h-7" onClick={() => onNavigate("/k8s")}><ExternalLink className="mr-1 h-3.5 w-3.5" />{t("vmlabDesktopE3.openInKubernetes")}</Button>
        </div>
      );
    case "lnmp":
      return (
        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <span>{t("vmlabDesktopE3.siteIsReady", { d: run.domain || "" })}{run.forward ? <>{t("vmlabDesktopE3.onThisComputerOpen")}<span className="font-mono">http://127.0.0.1:{run.forward}/</span></> : ""}{t("vmlabDesktopE3.theDatabaseLoginIs")}{secrets}{t("vmlabDesktopE3.rootOnly")}</span>
          <Button variant="outline" size="sm" className="h-7" onClick={() => onNavigate("/websites")}><ExternalLink className="mr-1 h-3.5 w-3.5" />{t("vmlabDesktopE3.openInWebsites")}</Button>
        </div>
      );
    case "mysql-replica":
      return <p className="text-xs text-muted-foreground">{t("vmlabDesktopE3.sourceReadOnlyReplica", { a: run.addresses[0], b: run.addresses[1] || "" })}{secrets}{t("vmlabDesktopE3.rootOnly")}</p>;
    case "redis-sentinel":
      return <p className="text-xs text-muted-foreground">{t("vmlabDesktopE3.primary6379SentinelsOn", { a: run.addresses[0] })}{secrets}{t("vmlabDesktopE3.rootOnly")}</p>;
  }
  return null;
}

function ScenarioDialog({ scenario, state, onClose, onStarted }: { scenario: LabScenario; state: LabState; onClose: () => void; onStarted: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  // The suggested prefix gives names no machine here and no panel host has.
  const suggest = (taken: Set<string>) => {
    let suggestion = scenario.prefix;
    for (let index = 2; Array.from({ length: scenario.machines }, (_, n) => `${suggestion}-${n + 1}`).some((item) => taken.has(item)); index++) suggestion = `${scenario.prefix}${index}`;
    return suggestion;
  };
  const [prefix, setPrefix] = useState(() => suggest(new Set(state.machines.map((machine) => machine.name))));
  const [prefixEdited, setPrefixEdited] = useState(false);
  useEffect(() => {
    let live = true;
    void fetch("/api/v8/hosts").then((response) => (response.ok ? response.json() : null)).then((answer: { hosts?: { name: string }[] } | null) => {
      if (!live || !answer?.hosts || prefixEdited) return;
      setPrefix(suggest(new Set([...state.machines.map((machine) => machine.name), ...answer.hosts.map((host) => host.name)])));
    }).catch(() => { /* the panel check on Build still applies */ });
    return () => { live = false; };
    // Once, when the dialog opens.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const [cpus, setCpus] = useState(String(scenario.cpus));
  const [memory, setMemory] = useState(String(scenario.memoryMb));
  const [disk, setDisk] = useState(String(scenario.diskGb));
  const [domain, setDomain] = useState("");
  const [forward, setForward] = useState("8080");
  const [working, setWorking] = useState(false);
  const [error, setError] = useState("");
  const lnmp = scenario.id === "lnmp";
  const totalMemory = Number(memory) * scenario.machines;
  const tight = state.engine.memoryMb > 0 && totalMemory > state.engine.memoryMb - 1024;
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    setError("");
    try {
      await lab("scenarios", { method: "POST", body: JSON.stringify({ scenario: scenario.id, prefix: prefix.trim(), cpus: Number(cpus), memoryMb: Number(memory), diskGb: Number(disk), domain: lnmp ? domain.trim() : "", forward: lnmp && forward ? Number(forward) : 0 }) });
      toast(t("vmlabDesktopE3.buildingTheScenario"), t("vmlabDesktopE3.youCanLeaveThis"));
      onStarted();
    } catch (failure) {
      setError(labErrorText(messageOf(failure), tx));
    } finally {
      setWorking(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => !open && !working && onClose()}>
      <DialogContent className="max-w-lg">
        <form onSubmit={submit} className="flex min-h-0 flex-col gap-4">
          <DialogHeader>
            <DialogTitle>{t("vmlabDesktopE3.build2", { n: tx(scenario.nameZh, scenario.nameEn) })}</DialogTitle>
            <DialogDescription>{tx(scenario.summaryZh, scenario.summaryEn)}</DialogDescription>
          </DialogHeader>
          <DialogBody className="space-y-3">
            <label className="block space-y-1 text-sm">
              <span className="font-medium">{t("vmlabDesktopE3.namePrefix")}</span>
              <Input className={`w-auto ${field}`} value={prefix} onChange={(event) => { setPrefixEdited(true); setPrefix(event.target.value.toLowerCase()); }} maxLength={22} required />
              <span className="block text-xs text-muted-foreground">{t("vmlabDesktopE3.machinesAndPanelHosts", { names: Array.from({ length: scenario.machines }, (_, n) => `${prefix || "…"}-${n + 1}`).join(listSep()) })}</span>
            </label>
            <div className="grid grid-cols-3 gap-2">
              <label className="space-y-1 text-sm"><span className="font-medium">CPU</span>
                <Select className={`w-auto ${field}`} value={cpus} onChange={(event) => setCpus(event.target.value)}>{[1, 2, 4, 8].filter((value) => value <= state.engine.cpus).map((value) => <option key={value} value={value}>{value}</option>)}</Select></label>
              <label className="space-y-1 text-sm"><span className="font-medium">{t("vmlabDesktopE3.memory")}</span>
                <Select className={`w-auto ${field}`} value={memory} onChange={(event) => setMemory(event.target.value)}>{[768, 1024, 1536, 2048, 3072, 4096, 8192].filter((value) => value >= scenario.minMemoryMb).map((value) => <option key={value} value={value}>{gb(value)}</option>)}</Select></label>
              <label className="space-y-1 text-sm"><span className="font-medium">{t("vmlabDesktopE3.disk")}</span>
                <Select className={`w-auto ${field}`} value={disk} onChange={(event) => setDisk(event.target.value)}>{[10, 12, 20, 40, 80].map((value) => <option key={value} value={value}>{value} GB</option>)}</Select></label>
            </div>
            <p className={cn("text-xs", tight ? "text-warning" : "text-muted-foreground")}>{t("vmlabDesktopE3.machinesWithOfMemory", { n: scenario.machines, m: gb(totalMemory), t: gb(state.engine.memoryMb) })}</p>
            {lnmp && <>
              <label className="block space-y-1 text-sm">
                <span className="font-medium">{t("vmlabDesktopE3.siteDomain")}</span>
                <Input className={`w-auto ${field}`} value={domain} onChange={(event) => setDomain(event.target.value.toLowerCase())} placeholder={`${prefix || "web"}.lab`} maxLength={100} />
              </label>
              <label className="block space-y-1 text-sm">
                <span className="font-medium">{t("vmlabDesktopE3.portOnThisComputer")}</span>
                <Input className={`w-auto ${field}`} value={forward} onChange={(event) => setForward(event.target.value.replace(/\D/g, ""))} placeholder={t("vmlabDesktopE3.emptyNone")} inputMode="numeric" />
                <span className="block text-xs text-muted-foreground">{t("vmlabDesktopE3.forwardedToPort80")}</span>
              </label>
            </>}
            <p className="rounded-lg bg-muted/50 p-2.5 text-xs text-muted-foreground">{t("vmlabDesktopE3.usesUbuntu2404")}</p>
            {error && <p className="break-words text-sm text-destructive">{error}</p>}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" disabled={working} onClick={onClose}>{t("vmlabDesktopE3.cancel")}</Button>
            <Button type="submit" disabled={working || !prefix.trim()}>{working && <Loader2 className="mr-1.5 h-4 w-4 animate-spin" />}{t("vmlabDesktopE3.build3")}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// ---------------------------------------------------------------- network

export function LabNetworkOverview({ state, onOpenMachine }: { state: LabState; onOpenMachine: (id: string) => void }) {
  const { t } = useI18n();
  const members = state.machines.filter((machine) => machine.labIp).sort((a, b) => ipOrder(a.labIp) - ipOrder(b.labIp));
  const outside = state.machines.filter((machine) => !machine.labIp);
  const vips = (state.scenarioRuns || []).filter((run) => run.vip).map((run) => ({ address: run.vip as string, prefix: run.prefix }));
  const forwards = state.machines.flatMap((machine) => (machine.forwards || []).map((forward) => ({ machine, forward })));
  const dot = (machine: LabMachine) => <span className={cn("inline-block h-1.5 w-1.5 shrink-0 rounded-full", machine.status === "running" ? "bg-success" : machine.status === "paused" ? "bg-warning" : "bg-muted-foreground/40")} />;
  return (
    <div className="space-y-4">
      <Card>
        <CardHeader className="pb-3">
          <CardTitle className="flex items-center gap-2"><Network className="h-4 w-4" />{t("vmlabDesktopE3.labNetwork")}</CardTitle>
          <CardDescription>{t("vmlabDesktopE3.membersReachEachOther")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <Topology members={members} outside={outside} vips={vips} />
          {members.length === 0 && vips.length === 0 ? <p className="text-sm text-muted-foreground">{t("vmlabDesktopE3.noMachineIsOn")}</p> : (
            <div className="overflow-x-auto">
              <Table className="min-w-[28rem]">
                <TableHeader><TableRow><TableHead>{t("vmlabDesktopE3.address")}</TableHead><TableHead>{t("vmlabDesktopE3.machine")}</TableHead><TableHead>{t("vmlabDesktopE3.status")}</TableHead><TableHead>{t("vmlabDesktopE3.group")}</TableHead></TableRow></TableHeader>
                <TableBody>
                  {members.map((machine) => (
                    <TableRow key={machine.id}>
                      <TableCell className="num font-mono text-xs">{machine.labIp}{machine.labNetPending && <span className="ml-1 text-warning">{t("vmlabDesktopE3.afterARestart")}</span>}</TableCell>
                      <TableCell><PlainButton type="button" className="flex items-center gap-1.5 hover:underline" onClick={() => onOpenMachine(machine.id)}>{dot(machine)}{machine.name}</PlainButton></TableCell>
                      <TableCell className="text-xs text-muted-foreground">{machine.status === "running" ? t("vmlabDesktopE3.running") : machine.status === "paused" ? t("vmlabDesktopE3.paused") : t("vmlabDesktopE3.off")}</TableCell>
                      <TableCell className="text-xs text-muted-foreground">{machine.group || "—"}</TableCell>
                    </TableRow>
                  ))}
                  {vips.map((vip) => (
                    <TableRow key={vip.address}>
                      <TableCell className="num font-mono text-xs">{vip.address}</TableCell>
                      <TableCell colSpan={3} className="text-xs text-muted-foreground">{t("vmlabDesktopE3.virtualIpOfK8s", { p: vip.prefix })}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
        </CardContent>
      </Card>
      <Card>
        <CardHeader className="pb-3">
          <CardTitle>{t("vmlabDesktopE3.portForwards")}</CardTitle>
          <CardDescription>{t("vmlabDesktopE3.portsOnThisComputer")}</CardDescription>
        </CardHeader>
        <CardContent>
          {forwards.length === 0 ? <p className="text-sm text-muted-foreground">{t("vmlabDesktopE3.noPortForwardsYet")}</p> : (
            <div className="overflow-x-auto">
              <Table className="min-w-[28rem]">
                <TableHeader><TableRow><TableHead>{t("vmlabDesktopE3.thisComputer")}</TableHead><TableHead>{t("vmlabDesktopE3.machine")}</TableHead><TableHead>{t("vmlabDesktopE3.openTo")}</TableHead><TableHead>{t("vmlabDesktopE3.note")}</TableHead></TableRow></TableHeader>
                <TableBody>
                  {forwards.sort((a, b) => a.forward.hostPort - b.forward.hostPort).map(({ machine, forward }) => (
                    <TableRow key={`${machine.id}-${forward.proto}-${forward.hostPort}`}>
                      <TableCell className="num font-mono text-xs">{forward.proto.toUpperCase()} {forward.hostPort}</TableCell>
                      <TableCell><PlainButton type="button" className="flex items-center gap-1.5 text-left hover:underline" onClick={() => onOpenMachine(machine.id)}>{dot(machine)}{machine.name}<span className="num font-mono text-xs text-muted-foreground">:{forward.guestPort}</span></PlainButton></TableCell>
                      <TableCell className="text-xs text-muted-foreground">{forward.lan ? t("vmlabDesktopE3.localNetwork") : t("vmlabDesktopE3.thisComputer2")}</TableCell>
                      <TableCell className="max-w-0 truncate text-xs text-muted-foreground">{forward.note || "—"}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
          {state.machines.some((machine) => machine.sshPort) && <p className="mt-2 text-xs text-muted-foreground">{t("vmlabDesktopE3.eachRunningMachineAlso")}</p>}
        </CardContent>
      </Card>
    </div>
  );
}

function ipOrder(address?: string) {
  return Number((address || "").split(".").pop() || 0);
}

// Topology draws the lab switch with its members, and the machines outside.
function Topology({ members, outside, vips }: { members: LabMachine[]; outside: LabMachine[]; vips: { address: string; prefix: string }[] }) {
  const { t } = useI18n();
  const nodes = [...members.map((machine) => ({ key: machine.id, label: machine.name, sub: machine.labIp || "", status: machine.status as string })), ...vips.map((vip) => ({ key: vip.address, label: `VIP ${vip.prefix}`, sub: vip.address, status: "vip" }))];
  if (nodes.length === 0 && outside.length === 0) return null;
  const columns = Math.min(Math.max(nodes.length, 1), 6);
  const width = 720;
  const cell = width / columns;
  const rows = Math.max(1, Math.ceil(nodes.length / columns));
  const height = 70 + rows * 64;
  return (
    <div className="space-y-2">
      {nodes.length > 0 && (
        <svg viewBox={`0 0 ${width} ${height}`} className="w-full max-w-3xl" role="img" aria-label={t("vmlabDesktopE3.labNetworkTopology")}>
          <rect x={width / 2 - 90} y={8} width={180} height={34} rx={8} className="fill-primary/10 stroke-primary" strokeWidth={1} />
          <text x={width / 2} y={30} textAnchor="middle" className="fill-foreground text-body-sm font-medium">{t("vmlabDesktopE3.labSwitch1088")}</text>
          {/* A trunk down from the switch, a bus above each row and a drop to each node, and a rail on the left between rows, so no line crosses a box. */}
          <line x1={width / 2} y1={42} x2={width / 2} y2={58} className="stroke-border" strokeWidth={1} />
          {rows > 1 && <line x1={2} y1={58} x2={2} y2={70 + (rows - 1) * 64 - 12} className="stroke-border" strokeWidth={1} />}
          {Array.from({ length: rows }, (_, row) => {
            const count = Math.min(columns, nodes.length - row * columns);
            const left = rows > 1 ? 2 : Math.min(cell / 2, width / 2);
            const right = Math.max(cell * (count - 1) + cell / 2, width / 2);
            return <line key={row} x1={left} y1={70 + row * 64 - 12} x2={right} y2={70 + row * 64 - 12} className="stroke-border" strokeWidth={1} />;
          })}
          {nodes.map((node, index) => {
            const row = Math.floor(index / columns);
            const x = cell * (index % columns) + cell / 2;
            const y = 70 + row * 64;
            const color = node.status === "running" ? "stroke-success" : node.status === "paused" ? "stroke-warning" : node.status === "vip" ? "stroke-primary" : "stroke-muted-foreground/50";
            return (
              <g key={node.key}>
                <line x1={x} y1={y - 12} x2={x} y2={y} className="stroke-border" strokeWidth={1} strokeDasharray={node.status === "vip" ? "3 2" : undefined} />
                <rect x={x - Math.min(54, cell / 2 - 6)} y={y} width={Math.min(108, cell - 12)} height={42} rx={7} className={cn("fill-card", color)} strokeWidth={1.5} />
                <text x={x} y={y + 18} textAnchor="middle" className="fill-foreground text-xs">{node.label.length > 14 ? `${node.label.slice(0, 13)}…` : node.label}</text>
                <text x={x} y={y + 33} textAnchor="middle" className="fill-muted-foreground font-mono text-micro">{node.sub}</text>
              </g>
            );
          })}
        </svg>
      )}
      {outside.length > 0 && <p className="text-xs text-muted-foreground">{t("vmlabDesktopE3.notOnTheLab")}{outside.map((machine) => machine.name).join(listSep())}</p>}
    </div>
  );
}

// ---------------------------------------------------------------- idle power saving

export function IdleSetting({ machine, onChanged }: { machine: LabMachine; onChanged: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [working, setWorking] = useState(false);
  const minutes = machine.idleMinutes || 0;
  const action = machine.idleAction || "pause";
  const save = async (nextMinutes: number, nextAction: string) => {
    setWorking(true);
    try {
      await lab(`vms/${machine.id}/idle`, { method: "POST", body: JSON.stringify({ minutes: nextMinutes, action: nextAction }) });
    } catch (failure) {
      toast(t("vmlabDesktopE3.theSettingWasNot"), labErrorText(messageOf(failure), tx));
    } finally {
      setWorking(false);
      onChanged();
    }
  };
  const select = "h-7 rounded-lg border border-input bg-background px-2 text-xs";
  return (
    <div className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground" title={t("vmlabDesktopE3.afterThisLongWith")}>
      <span>{t("vmlabDesktopE3.idlePowerSaving")}</span>
      <Select className={`w-auto ${select}`} value={minutes} disabled={working} onChange={(event) => void save(Number(event.target.value), action)}>
        <option value={0}>{t("vmlabDesktopE3.off2")}</option>
        {[15, 30, 60, 120, 240].map((value) => <option key={value} value={value}>{value < 60 ? t("vmlabDesktopE3.idleMin", { n: value }) : t("vmlabDesktopE3.idleH", { n: value / 60 })}</option>)}
      </Select>
      {minutes > 0 && (
        <Select className={`w-auto ${select}`} value={action} disabled={working} onChange={(event) => void save(minutes, event.target.value)}>
          <option value="pause">{t("vmlabDesktopE3.thenPause")}</option>
          <option value="shutdown">{t("vmlabDesktopE3.thenShutDown")}</option>
        </Select>
      )}
      {working && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
    </div>
  );
}
