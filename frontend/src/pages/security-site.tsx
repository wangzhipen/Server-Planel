import { useEffect, useMemo, useState } from "react";
import { Gauge, Loader2, ShieldCheck } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Radio } from "@/components/ui/radio-group";

type JsonRecord = Record<string, unknown>;

export interface SiteRef { domain: string; port: number; root: string; proxy: string }

interface SpeedRun { status: number; dnsMs: number; connectMs: number; tlsMs: number; ttfbMs: number; totalMs: number; bytes: number; protocol: string; remoteIp?: string; error?: string }
interface SpeedProbe { probe: string; name: string; runs: SpeedRun[]; median: SpeedRun; headers?: Record<string, string>; certDays?: number; error?: string }
interface SpeedReport { url: string; testedAt: string; probes: SpeedProbe[]; grade: string; advice: Array<{ key: string; level: string; title: string; detail: string; optimize?: string }>; staticUrl?: string }

function record(value: unknown): JsonRecord {
  const item = value && typeof value === "object" ? value as JsonRecord : {};
  if (item.success === false) throw new Error(String(item.message || "request failed"));
  return item;
}

const fmtMs = (value: number) => value >= 1000 ? `${(value / 1000).toFixed(2)} s` : `${value.toFixed(0)} ms`;
const fmtBytes = (value: number) => value >= 1048576 ? `${(value / 1048576).toFixed(1)} MB` : value >= 1024 ? `${(value / 1024).toFixed(1)} KB` : `${value} B`;

/** Speed test from several probes, recommendations and one-click nginx optimisation. */
export function SiteSpeedDialog({ hostId, site, open, onOpenChange }: { hostId: string; site: SiteRef; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "hosts-list" });
  const hostList = hosts.data?.hosts || [];
  const siteHost = hostList.find((item) => item.id === hostId);
  const [url, setUrl] = useState(`http://${site.domain}${site.port && site.port !== 80 ? `:${site.port}` : ""}/`);
  const [resolve, setResolve] = useState("");
  const [probes, setProbes] = useState<Set<string>>(new Set([hostId]));
  const [running, setRunning] = useState(false);
  const [report, setReport] = useState<SpeedReport | null>(null);
  const [before, setBefore] = useState<SpeedReport | null>(null);
  const [options, setOptions] = useState<Set<string>>(new Set());
  const [applying, setApplying] = useState(false);
  const slug = site.domain.toLowerCase().replace(/\./g, "-");
  const last = useV8Query((signal) => v8Api.getSecurityReport(hostId, `speed:${slug}`, { signal }).then((value) => record(value)).catch(() => null), [hostId, slug, open], { passSignal: true, dedupKey: `speed:${hostId}:${slug}:${open}` });
  useEffect(() => { if (siteHost && !resolve) setResolve(siteHost.address); }, [siteHost]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { if (!report && last.data?.report) setReport(last.data.report as SpeedReport); }, [last.data]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { setOptions(new Set((report?.advice || []).map((item) => item.optimize).filter((value): value is string => Boolean(value)))); }, [report]);
  const test = async () => {
    setRunning(true);
    try {
      const result = record(await v8Api.runSecuritySpeedTest({ url, resolve: resolve || undefined, hostIds: [...probes], siteHostId: hostId, domain: site.domain }));
      setReport(result.report as SpeedReport);
      return result.report as SpeedReport;
    } catch (error) {
      toast(tx("测速失败", "Speed test failed"), errorMessage(error, t));
      return null;
    } finally { setRunning(false); }
  };
  const optimize = async () => {
    const chosen = [...options];
    const labels: Record<string, string> = { gzip: tx("开启 gzip 压缩", "Enable gzip"), headers: tx("添加安全响应头", "Add security headers"), server_tokens: tx("隐藏 nginx 版本号", "Hide the nginx version"), static_cache: tx("静态资源浏览器缓存 7 天", "Cache static files for 7 days"), http2: tx("开启 HTTP/2", "Enable HTTP/2"), brotli: tx("开启 Brotli 压缩", "Enable Brotli compression") };
    if (!await confirm(`${chosen.map((key) => `• ${labels[key] || key}`).join("\n")}\n\n${tx("写入 /etc/nginx/server-panel.d/{slug}/optimize.conf，并在站点配置中引用；先备份，nginx -t 通过后才重载，失败自动恢复原配置。完成后自动重新测速对比。", "Written to /etc/nginx/server-panel.d/{slug}/optimize.conf and included by the site; backed up first, reloaded only after nginx -t passes, restored on failure. The site is re-tested afterwards.", { slug })}`, { title: tx("应用站点优化", "Apply optimisation"), confirmLabel: tx("应用", "Apply") })) return;
    setApplying(true);
    try {
      const result = record(await v8Api.optimizeSecuritySite({ hostId, domain: site.domain, options: chosen, proxy: Boolean(site.proxy) }));
      toast(tx("已应用", "Applied"), String(result.message || ""));
      setBefore(report);
      await test();
    } catch (error) {
      toast(tx("优化未应用", "Not applied"), errorMessage(error, t));
    } finally { setApplying(false); }
  };
  const levelVariant = (level: string): "success" | "warning" | "danger" | "outline" => level === "good" ? "success" : level === "warn" ? "warning" : level === "bad" ? "danger" : "outline";
  const head = "px-2 py-1 text-left text-xs font-normal text-muted-foreground";
  const compare = useMemo(() => {
    if (!before || !report) return null;
    const pick = (value: SpeedReport) => value.probes.find((probe) => !probe.error) || value.probes[0];
    const a = pick(before), b = pick(report);
    return { name: b.name, ttfb: [a.median.ttfbMs, b.median.ttfbMs], total: [a.median.totalMs, b.median.totalMs], bytes: [a.median.bytes, b.median.bytes], encoding: [a.headers?.["content-encoding"] || "—", b.headers?.["content-encoding"] || "—"] };
  }, [before, report]);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-4xl">
        {confirmDialog}
        <DialogHeader><DialogTitle>{tx("网站体检 · 测速与优化", "Site check · speed and optimisation")} — {site.domain}</DialogTitle><DialogDescription>{tx("从面板服务器与所选主机分别访问，每个节点 3 次取中位数。", "Measured from the panel server and the chosen hosts, three runs each, median shown.")}</DialogDescription></DialogHeader>
        <DialogBody className="space-y-4 text-sm">
          <div className="grid gap-2 sm:grid-cols-[1fr_12rem]">
            <Input className="w-auto h-9 rounded-lg border bg-background px-3 font-mono text-sm" value={url} onChange={(event) => setUrl(event.target.value)} aria-label={tx("网址", "URL")} />
            <Input className="w-auto h-9 rounded-lg border bg-background px-3 font-mono text-sm" value={resolve} onChange={(event) => setResolve(event.target.value.trim())} placeholder={tx("解析到（可选 IP）", "Resolve to (optional IP)")} aria-label={tx("解析到", "Resolve to")} />
          </div>
          <div className="flex flex-wrap items-center gap-3 text-xs">
            <span className="text-muted-foreground">{tx("测速节点：", "Probes:")}</span>
            <label className="flex items-center gap-1"><Checkbox checked disabled />{tx("面板服务器", "Panel server")}</label>
            {hostList.filter((item) => item.enabled).map((item) => <label key={item.id} className="flex items-center gap-1"><Checkbox checked={probes.has(item.id)} onChange={() => setProbes((current) => { const next = new Set(current); if (next.has(item.id)) next.delete(item.id); else next.add(item.id); return next; })} />{item.name}{item.id === hostId ? tx("（本机，经 127.0.0.1）", " (local, via 127.0.0.1)") : ""}</label>)}
            <Button size="sm" className="ml-auto" onClick={() => void test()} disabled={running || applying}>{running ? <Loader2 className="h-4 w-4 animate-spin" /> : <Gauge className="h-4 w-4" />}{tx("开始测速", "Run test")}</Button>
          </div>
          {report ? <>
            <div className="flex flex-wrap items-baseline gap-3"><span className="text-3xl font-semibold">{report.grade}</span><span className="text-xs text-muted-foreground">{tx("评级依据最慢节点的首字节时间", "Grade from the slowest probe's time to first byte")} · {formatTimestamp(report.testedAt)}</span></div>
            <div className="overflow-x-auto rounded-lg border">
              <table className="w-full min-w-[42rem] text-sm">
                <thead className="bg-muted/40"><tr><th className={head}>{tx("节点", "Probe")}</th><th className={head}>{tx("状态", "Status")}</th><th className={head}>DNS</th><th className={head}>{tx("连接", "Connect")}</th><th className={head}>TLS</th><th className={head}>{tx("首字节", "TTFB")}</th><th className={head}>{tx("总耗时", "Total")}</th><th className={head}>{tx("大小", "Size")}</th><th className={head}>{tx("协议", "Protocol")}</th></tr></thead>
                <tbody>{report.probes.map((probe) => <tr key={probe.probe} className="border-t">
                  <td className="px-2 py-1.5">{probe.name}{probe.median.remoteIp ? <span className="block font-mono text-micro text-muted-foreground">{probe.median.remoteIp}</span> : null}</td>
                  {probe.error ? <td colSpan={8} className="px-2 py-1.5 text-xs text-destructive">{probe.error}</td> : <>
                    <td className="px-2 py-1.5"><Badge variant={probe.median.status < 400 ? "outline" : "danger"}>{probe.median.status}</Badge></td>
                    <td className="px-2 py-1.5 text-xs">{fmtMs(probe.median.dnsMs)}</td><td className="px-2 py-1.5 text-xs">{fmtMs(probe.median.connectMs)}</td><td className="px-2 py-1.5 text-xs">{probe.median.tlsMs ? fmtMs(probe.median.tlsMs) : "—"}</td>
                    <td className="px-2 py-1.5 font-medium">{fmtMs(probe.median.ttfbMs)}</td><td className="px-2 py-1.5">{fmtMs(probe.median.totalMs)}</td><td className="px-2 py-1.5 text-xs">{fmtBytes(probe.median.bytes)}</td><td className="px-2 py-1.5 text-xs">{probe.median.protocol}</td>
                  </>}
                </tr>)}</tbody>
              </table>
            </div>
            {compare ? <div className="rounded-lg border border-primary/30 bg-primary/5 p-3 text-xs"><p className="mb-1 font-medium">{tx("优化前后对比（{n}）", "Before and after ({n})", { n: compare.name })}</p><p>{tx("首字节", "TTFB")} {fmtMs(compare.ttfb[0])} → {fmtMs(compare.ttfb[1])} · {tx("总耗时", "Total")} {fmtMs(compare.total[0])} → {fmtMs(compare.total[1])} · {tx("传输大小", "Transferred")} {fmtBytes(compare.bytes[0])} → {fmtBytes(compare.bytes[1])} · {tx("压缩", "Compression")} {compare.encoding[0]} → {compare.encoding[1]}</p></div> : null}
            <div className="space-y-1.5">
              <p className="text-xs font-medium text-muted-foreground">{tx("诊断与建议", "Findings")}</p>
              {report.advice.map((item) => <div key={item.key} className="flex items-start gap-2 rounded-lg border p-2 text-xs">
                <Badge variant={levelVariant(item.level)}>{{ good: tx("良好", "Good"), warn: tx("建议", "Advice"), bad: tx("问题", "Problem"), info: tx("提示", "Info") }[item.level] || item.level}</Badge>
                <span className="min-w-0 flex-1"><span className="block font-medium">{item.title}</span>{item.detail ? <span className="block break-all text-muted-foreground">{item.detail}</span> : null}</span>
                {item.optimize ? <label className="flex shrink-0 items-center gap-1"><Checkbox checked={options.has(item.optimize)} onChange={() => setOptions((current) => { const next = new Set(current); if (next.has(item.optimize!)) next.delete(item.optimize!); else next.add(item.optimize!); return next; })} />{tx("一键修复", "Fix")}</label> : null}
              </div>)}
            </div>
          </> : <p className="text-muted-foreground">{tx("还没有测速结果。", "No results yet.")}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>{tx("关闭", "Close")}</Button>
          <Button onClick={() => void optimize()} disabled={!options.size || applying || running}>{applying ? <Loader2 className="h-4 w-4 animate-spin" /> : null}{tx("应用所选优化（{n}）", "Apply selected ({n})", { n: options.size })}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

interface TamperSite { slug: string; domain: string; root: string; mode: string; excludes: string[]; files: number; status: string; message?: string; lastCheck?: string; unlockUntil?: string; snapshotKb?: number; timer?: string; updatedAt: string }

/** Web tamper protection for one site. */
export function SiteTamperDialog({ hostId, site, open, onOpenChange }: { hostId: string; site: SiteRef; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [tick, setTick] = useState(0);
  const status = useV8Query((signal) => open ? v8Api.listSecurityTamper(hostId, { signal }).then((value) => record(value)) : Promise.resolve(null), [hostId, open], { passSignal: true, refresh: tick, dedupKey: `tamper:${hostId}:${open}` });
  const slug = site.domain.toLowerCase().replace(/\./g, "-");
  const current = ((status.data?.sites || []) as TamperSite[]).find((item) => item.slug === slug);
  const defaults = (status.data?.defaults || []) as string[];
  const [mode, setMode] = useState("watch");
  const [root, setRoot] = useState(site.root);
  const [excludes, setExcludes] = useState("");
  const [minutes, setMinutes] = useState(30);
  const [busy, setBusy] = useState("");
  useEffect(() => {
    if (current) { setMode(current.mode); setRoot(current.root); setExcludes(current.excludes.join("\n")); }
    else if (status.data) setExcludes(defaults.join("\n"));
  }, [status.data]); // eslint-disable-line react-hooks/exhaustive-deps
  const act = async (action: string, extra: JsonRecord, question: string, title: string) => {
    if (!await confirm(question, { title, confirmLabel: tx("确定", "Confirm"), destructive: action === "disable" })) return;
    setBusy(action);
    try {
      record(await v8Api.runSecurityTamperAction(hostId, { action, domain: site.domain, ...extra }));
      toast(tx("已完成", "Done"), title);
      setTick((value) => value + 1);
    } catch (error) {
      toast(tx("操作失败", "Failed"), errorMessage(error, t));
    } finally { setBusy(""); }
  };
  const modes: Array<[string, string, string]> = [
    ["watch", tx("监测", "Watch"), tx("每分钟比对一次，发现修改、删除、新增文件就产生安全事件，不改动文件。", "Compares every minute and raises an event on any change; files are not touched.")],
    ["restore", tx("自动还原", "Auto-restore"), tx("被改或被删的文件从快照还原，新增的文件移入隔离区（不删除）。快照占用与网站相同的空间。", "Changed or deleted files are restored from a snapshot; new files are moved to quarantine (not deleted). The snapshot needs as much space as the site.")],
    ["lock", tx("锁定", "Lock"), tx("给文件加不可修改标记（chattr +i），连 root 也需先解锁才能修改；排除目录保持可写（需在锁定前已存在，锁定后无法新建目录）。发布前请临时解锁。", "Marks files immutable (chattr +i): even root must unlock first; excluded directories stay writable (they must exist before locking; no new directories can be created while locked). Unlock temporarily to release.")],
  ];
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-2xl">
        {confirmDialog}
        <DialogHeader><DialogTitle>{tx("网页防篡改", "Web tamper protection")} — {site.domain}</DialogTitle><DialogDescription>{tx("主机端每分钟检查一次受保护目录（systemd 定时器，没有 systemd 时用 cron），面板每 30 秒收集结果并生成安全事件。", "The host checks the protected directory every minute (systemd timer, or cron), and the panel collects the results every 30 seconds into Security Center events.")}</DialogDescription></DialogHeader>
        <DialogBody className="space-y-4 text-sm">
          {status.loading && !status.data ? <Loader2 className="h-5 w-5 animate-spin" /> : current ? (
            <div className="space-y-1 rounded-lg border p-3 text-xs">
              <div className="flex flex-wrap items-center gap-2"><Badge variant={current.status === "active" ? "success" : current.status === "pending" ? "outline" : "danger"}>{current.status === "active" ? tx("保护中", "Protected") : current.status === "pending" ? tx("正在开启", "Enabling") : tx("异常", "Problem")}</Badge><Badge variant="outline">{modes.find((item) => item[0] === current.mode)?.[1] || current.mode}</Badge><span>{tx("{n} 个文件", "{n} files", { n: current.files })}</span>{current.snapshotKb ? <span>{tx("快照", "Snapshot")} {(current.snapshotKb / 1024).toFixed(1)} MB</span> : null}<span className="text-muted-foreground">{tx("定时检查", "Timer")}: {current.timer || "—"}</span></div>
              <p className="text-muted-foreground">{tx("最近检查", "Last check")} {current.lastCheck ? formatTimestamp(current.lastCheck) : "—"}{current.unlockUntil ? ` · ${tx("临时解锁至", "Unlocked until")} ${formatTimestamp(current.unlockUntil)}` : ""}</p>
              {current.message ? <p className="text-destructive">{current.message}</p> : null}
            </div>
          ) : <p className="text-muted-foreground">{tx("该网站尚未开启防篡改。", "Tamper protection is off for this site.")}</p>}
          <div className="space-y-2">
            {modes.map(([key, label, detail]) => <label key={key} className="flex items-start gap-2 rounded-lg border p-2"><Radio name="tamper-mode" className="mt-1" checked={mode === key} onChange={() => setMode(key)} /><span><span className="block font-medium">{label}</span><span className="text-xs text-muted-foreground">{detail}</span></span></label>)}
          </div>
          <label className="block text-xs"><span className="text-muted-foreground">{tx("受保护目录", "Protected directory")}</span><Input className="mt-1 h-9 w-full rounded-lg border bg-background px-3 font-mono text-sm" value={root} onChange={(event) => setRoot(event.target.value.trim())} /></label>
          <label className="block text-xs"><span className="text-muted-foreground">{tx("排除（每行一个目录名或 *.扩展名；上传、缓存、日志目录应排除）", "Exclude (one directory name or *.ext per line; exclude upload, cache and log directories)")}</span><Textarea className="mt-1 h-24 w-full rounded-lg border bg-background px-3 py-2 font-mono text-xs" value={excludes} onChange={(event) => setExcludes(event.target.value)} /></label>
        </DialogBody>
        <DialogFooter>
          {current ? <>
            <Button variant="ghost" className="text-destructive" disabled={Boolean(busy)} onClick={() => void act("disable", {}, tx("关闭后不再检测该目录；锁定模式会先解除不可修改标记。快照与隔离区一并删除。", "Stops protecting the directory; lock mode is released first. The snapshot and quarantine are removed."), tx("关闭防篡改", "Turn off"))}>{tx("关闭", "Turn off")}</Button>
            {current.mode === "lock" ? <span className="flex items-center gap-1"><Input type="number" min={1} max={1440} className="h-9 w-20 rounded-lg border bg-background px-2 text-sm" value={minutes} onChange={(event) => setMinutes(Number(event.target.value))} aria-label={tx("分钟", "Minutes")} /><Button variant="outline" disabled={Boolean(busy)} onClick={() => void act("unlock", { minutes }, tx("临时解锁 {m} 分钟，期间可以发布；到期后自动以当时的文件为新基线重新锁定。", "Unlock for {m} minutes to release; afterwards the files at that moment become the new baseline and are locked again.", { m: minutes }), tx("临时解锁", "Unlock"))}>{tx("临时解锁", "Unlock")}</Button></span> : null}
            <Button variant="outline" disabled={Boolean(busy)} onClick={() => void act("accept", {}, tx("把当前文件作为新的基线（正常发布后使用）。之前的篡改事件会被关闭。", "Takes the current files as the new baseline (after a legitimate release). Earlier tamper events are closed."), tx("更新基线", "Update baseline"))}>{tx("更新基线", "Update baseline")}</Button>
          </> : null}
          <Button disabled={Boolean(busy) || !root} onClick={() => void act("enable", { root, mode, excludes: excludes.split("\n").map((item) => item.trim()).filter(Boolean) }, tx("以当前文件为基线开启保护（{mode}）。首次需要计算所有文件的哈希，大网站可能需要几分钟。主机上会安装每分钟运行一次的检查（server-panel-tamper.timer）。", "Starts protection ({mode}) with the current files as the baseline. Hashing every file may take minutes for large sites. A once-a-minute check (server-panel-tamper.timer) is installed on the host.", { mode: modes.find((item) => item[0] === mode)?.[1] || mode }), current ? tx("更新防篡改设置", "Update protection") : tx("开启防篡改", "Turn on"))}>{busy === "enable" ? <Loader2 className="h-4 w-4 animate-spin" /> : <ShieldCheck className="h-4 w-4" />}{current ? tx("保存并重建基线", "Save and rebuild baseline") : tx("开启保护", "Turn on")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** Protected sites of a host, for the Security Center host view. */
export function TamperOverviewCard({ hostId, tick }: { hostId: string; tick: number }) {
  const { tx } = useI18n();
  const status = useV8Query((signal) => v8Api.listSecurityTamper(hostId, { signal }).then((value) => record(value)), [hostId], { passSignal: true, refresh: tick, dedupKey: `tamper-overview:${hostId}` });
  const sites = (status.data?.sites || []) as TamperSite[];
  const modeLabel = (mode: string) => ({ watch: tx("监测", "Watch"), restore: tx("自动还原", "Auto-restore"), lock: tx("锁定", "Lock") } as Record<string, string>)[mode] || mode;
  return (
    <Card>
      <CardHeader className="pb-3"><CardTitle className="text-base">{tx("网页防篡改", "Web tamper protection")}</CardTitle><CardDescription>{tx("在「网站」页面为每个站点开启；主机端每分钟检查一次。", "Turn it on per site on the Websites page; the host checks every minute.")}</CardDescription></CardHeader>
      <CardContent className="text-sm">
      {status.loading && !status.data ? <Loader2 className="h-4 w-4 animate-spin" /> : sites.length ? <div className="divide-y">{sites.map((site) => <div key={site.slug} className="flex flex-wrap items-center gap-2 py-1.5 text-xs"><Badge variant={site.status === "active" ? "success" : "danger"}>{modeLabel(site.mode)}</Badge><span className="font-medium">{site.domain}</span><span className="font-mono text-muted-foreground">{site.root}</span><span className="ml-auto text-muted-foreground">{tx("{n} 个文件", "{n} files", { n: site.files })} · {site.lastCheck ? formatTimestamp(site.lastCheck) : "—"}</span>{site.message ? <span className="w-full text-destructive">{site.message}</span> : null}</div>)}</div> : <p className="text-xs text-muted-foreground">{tx("这台主机还没有受保护的网站。", "No protected sites on this host.")}</p>}
      </CardContent>
    </Card>
  );
}
