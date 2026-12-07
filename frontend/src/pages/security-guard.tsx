import { LoadingState } from "@/components/ui/states";
import { ErrorNotice } from "@/components/error-notice";
import { useState } from "react";
import { statusText } from "@/i18n/status";
import { Ban, Bug, Container, Eye, EyeOff, FileWarning, Loader2, Lock, Play, ShieldCheck, Unlock } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n, listSep } from "@/i18n";
import { errorMessage } from "@/errors";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/security-guard";

type JsonRecord = Record<string, unknown>;

export interface GuardBlock { ip: string; ports: string; expiresAt?: string; note?: string }
export interface GuardPort { port: number; proto: string; note?: string }
export interface GuardStatus { installed: boolean; iptables: boolean; sshPort: number; timer: string; watch: string; active: boolean; loginAlerts: boolean; blocks: GuardBlock[]; closed: GuardPort[] }

function record(value: unknown): JsonRecord {
  const item = value && typeof value === "object" ? value as JsonRecord : {};
  if (item.success === false) throw new Error(String(item.message || "request failed"));
  return item;
}

/** Sends one host guard action and returns the new state. */
export async function guardAction(hostId: string, body: JsonRecord): Promise<GuardStatus> {
  return record(await v8Api.call("POST", `/api/v8/security/hosts/${encodeURIComponent(hostId)}/guard`, body)).guard as GuardStatus;
}

const portsLabel = (ports: string, tx: (zh: string, en: string) => string) => (ports === "all" ? tx("全部端口", "All ports") : ports === "web" ? tx("网站 80/443", "Web 80/443") : ports);

/** The panel's own block list, closed ports and real-time monitoring for one host. */
export function GuardCard({ hostId, tick, onChanged }: { hostId: string; tick: number; onChanged: () => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [local, setLocal] = useState(0);
  const status = useV8Query((signal) => v8Api.call<JsonRecord>("GET", `/api/v8/security/hosts/${encodeURIComponent(hostId)}/guard`, undefined, { signal }).then((value) => record(value).guard as GuardStatus), [hostId, local], { passSignal: true, refresh: tick, dedupKey: `security-guard:${hostId}:${local}` });
  const [busy, setBusy] = useState("");
  const [ip, setIp] = useState("");
  const [ports, setPorts] = useState("all");
  const [hours, setHours] = useState("24");
  const [port, setPort] = useState("");
  const [proto, setProto] = useState("tcp");
  const data = status.data;
  const run = async (key: string, body: JsonRecord, done: string) => {
    setBusy(key);
    try {
      await guardAction(hostId, body);
      toast(done);
      setLocal((value) => value + 1);
      onChanged();
      return true;
    } catch (error) {
      toast(t("securityGuard.actionFailed"), errorMessage(error, t));
      return false;
    } finally {
      setBusy("");
    }
  };
  const block = async () => {
    const address = ip.trim();
    if (!address) return;
    if (!await confirm(t("securityGuard.blockFromOnThis", { ip: address, ports: portsLabel(ports, tx) }), { title: t("securityGuard.blockAddress"), confirmLabel: t("securityGuard.block"), destructive: true })) return;
    if (await run("block", { action: "block", ip: address, ports, hours: Number(hours) }, t("securityGuard.blocked"))) setIp("");
  };
  const close = async () => {
    const value = Number(port);
    if (!value) return;
    if (!await confirm(t("securityGuard.closeEverySourceExcept", { port: value, proto }), { title: t("securityGuard.closePort"), confirmLabel: t("securityGuard.close"), destructive: true })) return;
    if (await run("close", { action: "close", port: value, proto }, t("securityGuard.portClosed"))) setPort("");
  };
  const watching = data?.watch === "active";
  return (
    <Card>
      {confirmDialog}
      <CardHeader className="pb-3">
        <CardTitle className="flex items-center gap-2 text-base"><ShieldCheck className="h-4 w-4 text-primary" />{t("securityGuard.hostGuard")}</CardTitle>
        <CardDescription>{t("securityGuard.thePanelSOwn")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {status.loading && !data ? <LoadingState className="py-4" /> : status.error ? <ErrorNotice error={status.error} onRetry={status.reload} compact /> : data ? (
          <>
            <div className="flex flex-wrap items-center gap-2 text-xs">
              {!data.iptables ? <Badge variant="danger">{t("securityGuard.noIptablesOnThis")}</Badge> : <Badge variant={data.active ? "success" : "outline"}>{data.active ? t("securityGuard.rulesActive") : t("securityGuard.noRulesYet")}</Badge>}
              <Badge variant={watching ? "success" : "outline"}>{watching ? t("securityGuard.watching") : t("securityGuard.notWatching")}</Badge>
              {data.loginAlerts ? <Badge variant="success">{t("securityGuard.newAddressLoginAlerts")}</Badge> : null}
              <Button size="sm" variant={watching ? "outline" : "default"} className="ml-auto" disabled={Boolean(busy)} onClick={() => void run("monitor", { action: "monitor", on: !watching }, watching ? t("securityGuard.watchingOff") : t("securityGuard.watchingOn"))}>
                {busy === "monitor" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : watching ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                {watching ? t("securityGuard.stopWatching") : t("securityGuard.startWatching")}
              </Button>
            </div>
            {!watching ? <p className="text-xs text-muted-foreground">{t("securityGuard.whenOnChangesTo")}</p> : null}

            <div className="space-y-2">
              <p className="text-sm font-medium">{t("securityGuard.blockedAddresses")}</p>
              {data.blocks.length ? (
                <div className="divide-y rounded-lg border text-xs">
                  {data.blocks.map((item) => (
                    <div key={item.ip} className="flex flex-wrap items-center gap-2 px-3 py-2">
                      <span className="font-mono">{item.ip}</span>
                      <Badge variant="outline">{portsLabel(item.ports, tx)}</Badge>
                      <span className="text-muted-foreground">{item.expiresAt ? t("securityGuard.until", { t: formatTimestamp(item.expiresAt) }) : t("securityGuard.permanent")}</span>
                      {item.note ? <span className="min-w-0 flex-1 truncate text-muted-foreground" title={item.note}>{item.note}</span> : <span className="flex-1" />}
                      <Button size="sm" variant="ghost" className="h-7" disabled={Boolean(busy)} onClick={() => void run("unblock:" + item.ip, { action: "unblock", ip: item.ip }, t("securityGuard.unblocked"))}><Unlock className="h-3.5 w-3.5" />{t("securityGuard.unblock")}</Button>
                    </div>
                  ))}
                </div>
              ) : <p className="text-xs text-muted-foreground">{t("securityGuard.nothingBlockedWebAttack")}</p>}
              <div className="flex flex-wrap gap-2">
                <Input value={ip} onChange={(event) => setIp(event.target.value)} placeholder={t("securityGuard.ipOrRangeE")} className="h-9 min-w-0 flex-1 rounded-lg border bg-background px-3 font-mono text-sm" aria-label={t("securityGuard.addressToBlock")} />
                <Select value={ports} onChange={(event) => setPorts(event.target.value)} className="w-auto h-9 rounded-lg border bg-background px-2 text-sm" aria-label={t("securityGuard.scope")}>
                  <option value="all">{t("securityGuard.allPorts")}</option>
                  <option value="web">{t("securityGuard.web80443Only")}</option>
                </Select>
                <Select value={hours} onChange={(event) => setHours(event.target.value)} className="w-auto h-9 rounded-lg border bg-background px-2 text-sm" aria-label={t("securityGuard.duration")}>
                  <option value="1">{t("securityGuard.n1Hour")}</option>
                  <option value="24">{t("securityGuard.n24Hours")}</option>
                  <option value="168">{t("securityGuard.n7Days")}</option>
                  <option value="0">{t("securityGuard.permanent")}</option>
                </Select>
                <Button size="sm" className="h-9" disabled={!ip.trim() || Boolean(busy) || !data.iptables} onClick={() => void block()}>{busy === "block" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Ban className="h-3.5 w-3.5" />}{t("securityGuard.block")}</Button>
              </div>
            </div>

            <div className="space-y-2">
              <p className="text-sm font-medium">{t("securityGuard.closedPorts")}</p>
              {data.closed.length ? (
                <div className="divide-y rounded-lg border text-xs">
                  {data.closed.map((item) => (
                    <div key={`${item.port}/${item.proto}`} className="flex items-center gap-2 px-3 py-2">
                      <span className="font-mono">{item.port}/{item.proto}</span>
                      <span className="min-w-0 flex-1 truncate text-muted-foreground">{item.note || t("securityGuard.localAccessOnly")}</span>
                      <Button size="sm" variant="ghost" className="h-7" disabled={Boolean(busy)} onClick={() => void run(`open:${item.port}`, { action: "open", port: item.port, proto: item.proto }, t("securityGuard.portReopened"))}><Unlock className="h-3.5 w-3.5" />{t("securityGuard.reopen")}</Button>
                    </div>
                  ))}
                </div>
              ) : <p className="text-xs text-muted-foreground">{t("securityGuard.noPortsClosedBy")}</p>}
              <div className="flex flex-wrap gap-2">
                <Input value={port} onChange={(event) => setPort(event.target.value.replace(/\D/g, "").slice(0, 5))} placeholder={t("securityGuard.port")} inputMode="numeric" className="h-9 w-28 rounded-lg border bg-background px-3 font-mono text-sm" aria-label={t("securityGuard.port")} />
                <Select value={proto} onChange={(event) => setProto(event.target.value)} className="w-auto h-9 rounded-lg border bg-background px-2 text-sm" aria-label={t("securityGuard.protocol")}>
                  <option value="tcp">TCP</option>
                  <option value="udp">UDP</option>
                </Select>
                <Button size="sm" variant="outline" className="h-9" disabled={!port || Boolean(busy) || !data.iptables} onClick={() => void close()}>{busy === "close" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Lock className="h-3.5 w-3.5" />}{t("securityGuard.closePort")}</Button>
              </div>
            </div>
          </>
        ) : null}
      </CardContent>
    </Card>
  );
}

interface WebshellReport { incomplete?: boolean; coverageKnown?: boolean; note?: string; skippedLarge?: number; fileLimit?: boolean; matchLimit?: boolean; readErrors?: boolean; roots: string[]; files: number; findings: Array<{ path: string; rules: string[]; severity: string }> }
interface RkReport { warnings: Array<{ text: string; severity: string }>; ignored: number }
interface ContainerReport { incomplete?: boolean; trivyComplete?: boolean; docker: boolean; trivy: boolean; containers: Array<{ name: string; image: string; problems: string[] }>; images: Array<{ image: string; critical: number; high: number; fixable: number }>; findings: unknown[] }

function useReport<T>(hostId: string, tool: string, tick: number) {
  return useV8Query((signal) => v8Api.getSecurityReport(hostId, tool, { signal }).then((value) => ({ report: (record(value).report || null) as T | null, at: String(record(value).createdAt || "") })), [hostId, tool], { passSignal: true, refresh: tick, dedupKey: `security-report:${hostId}:${tool}` });
}

const severityVariant = (severity: string) => (severity === "critical" || severity === "high" ? "danger" : severity === "medium" ? "warning" : "outline");

/** Webshell files, rootkits and container risks: three deeper checks. */
export function DeepChecksCard({ hostId, tick, rkhunter, onRun, onInstallRkhunter, installing, running }: { hostId: string; tick: number; rkhunter?: boolean; onRun: (action: string) => void; onInstallRkhunter: () => void; installing: boolean; running: string[] }) {
  const { t } = useI18n();
  const webshell = useReport<WebshellReport>(hostId, "webshell", tick);
  const rk = useReport<RkReport>(hostId, "rkhunter", tick);
  const containers = useReport<ContainerReport>(hostId, "container", tick);
  const row = (icon: React.ReactNode, title: string, description: string, action: string, result: React.ReactNode, extra?: React.ReactNode) => (
    <div className="space-y-1.5 rounded-xl border p-3">
      <div className="flex flex-wrap items-center gap-2">
        {icon}
        <span className="text-sm font-medium">{title}</span>
        <span className="ml-auto flex gap-2">
          {extra}
          <Button size="sm" variant="outline" disabled={running.includes(action)} onClick={() => onRun(action)}>{running.includes(action) ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Play className="h-3.5 w-3.5" />}{t("securityGuard.check")}</Button>
        </span>
      </div>
      <p className="text-xs text-muted-foreground">{description}</p>
      <div className="text-xs">{result}</div>
    </div>
  );
  const ws = webshell.data?.report;
  const rkr = rk.data?.report;
  const ct = containers.data?.report;
  return (
    <Card>
      <CardHeader className="pb-3"><CardTitle className="text-base">{t("securityGuard.deepChecks")}</CardTitle><CardDescription>{t("securityGuard.websiteBackdoorsRootkitsAnd")}</CardDescription></CardHeader>
      <CardContent className="space-y-3">
        {row(<FileWarning className="h-4 w-4 text-primary" />, t("securityGuard.webshellScan"), t("securityGuard.scansPhpJspAnd"), "webshell",
          ws ? <span>{t("securityGuard.directoriesScripts", { d: ws.roots.length, f: ws.files })}{ws.findings.length ? <span className="text-destructive">{t("securityGuard.suspiciousFilesQuarantineThem", { n: ws.findings.length })}</span> : ws.incomplete || !ws.coverageKnown ? <span className="text-amber-600">{t("securityGuard.incompleteScanCoverage")}</span> : <span className="text-success">{t("securityGuard.nothingSuspicious")}</span>}{webshell.data?.at ? <span className="text-muted-foreground"> · {formatTimestamp(webshell.data.at)}</span> : null}{ws.note ? <span className="mt-1 block text-xs text-muted-foreground">{ws.note}{ws.skippedLarge ? t("securityGuard.skippedLargeFiles", { n: ws.skippedLarge }) : ""}</span> : null}{ws.findings.slice(0, 5).map((item) => <span key={item.path} className="mt-1 flex items-start gap-1.5"><Badge variant={severityVariant(item.severity)}>{statusText(item.severity, t)}</Badge><span className="min-w-0 break-all font-mono">{item.path}</span></span>)}</span> : <span className="text-muted-foreground">{t("securityGuard.notCheckedYet")}</span>)}
        {row(<Bug className="h-4 w-4 text-primary" />, t("securityGuard.rootkitsRootkitHunter"), t("securityGuard.looksForKnownRootkits"), "rkhunter",
          !rkhunter ? <span className="text-muted-foreground">{t("securityGuard.rootkitHunterIsNot")}</span> : rkr ? <span>{rkr.warnings.length ? <span className="text-destructive">{t("securityGuard.warnings", { n: rkr.warnings.length })}</span> : <span className="text-success">{t("securityGuard.noWarnings")}</span>}<span className="text-muted-foreground">{t("securityGuard.commonFalsePositivesIgnored", { n: rkr.ignored })}{rk.data?.at ? ` · ${formatTimestamp(rk.data.at)}` : ""}</span>{rkr.warnings.slice(0, 4).map((item, index) => <span key={index} className="mt-1 block text-muted-foreground">{item.text}</span>)}</span> : <span className="text-muted-foreground">{t("securityGuard.notCheckedYet")}</span>,
          !rkhunter ? <Button size="sm" disabled={installing} onClick={onInstallRkhunter}>{installing ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}{t("securityGuard.install")}</Button> : undefined)}
        {row(<Container className="h-4 w-4 text-primary" />, t("securityGuard.containers"), t("securityGuard.checksRunningDockerContainers"), "container",
          ct ? (!ct.docker ? <span className="text-muted-foreground">{t("securityGuard.dockerIsNotRunning")}</span> : <span>{ct.findings.length ? <span className="text-destructive">{t("securityGuard.problems", { n: ct.findings.length })}</span> : <span className="text-success">{t("securityGuard.noContainerProblems")}</span>}<span className="text-muted-foreground"> · {ct.trivyComplete ? t("securityGuard.imagesScanned") : ct.trivy ? t("securityGuard.imageScanNotFully") : t("securityGuard.trivyNotInstalledImages")}{containers.data?.at ? ` · ${formatTimestamp(containers.data.at)}` : ""}</span>{ct.containers.slice(0, 4).map((item) => <span key={item.name} className="mt-1 block"><span className="font-mono">{item.name}</span><span className="text-muted-foreground">：{item.problems.join(listSep())}</span></span>)}</span>) : <span className="text-muted-foreground">{t("securityGuard.notCheckedYet")}</span>)}
      </CardContent>
    </Card>
  );
}
