import { ErrorNotice } from "@/components/error-notice";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ArrowRight, Check, CheckCircle2, ChevronDown, Copy, Globe, HelpCircle, Loader2, Plus, RefreshCw, Server, ShieldCheck, Trash2, X, XCircle, Zap } from "lucide-react";
import { v8Api, type V8Host } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { pickLanguage, useI18n } from "@/i18n";
import { chineseErrorPhrases } from "@/errors/english-phrases";
import { errorMessage } from "@/errors";
import { copyText as copyToClipboard } from "@/lib/clipboard";
import { cn } from "@/lib/utils";
import { panelOrigin } from "@/lib/desktop";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { useConfirm } from "@/components/confirm-dialog";

type JsonRecord = Record<string, unknown>;
type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

interface Mapping {
  id: string;
  hostId: string;
  hostName: string;
  connectionMode: string;
  name: string;
  targetHost: string;
  targetPort: number;
  protocol?: string;
  listenPort: number;
  allowFrom: string[];
  enabled: boolean;
  listening: boolean;
  listenError?: string;
  active: number;
  total: number;
  rejected: number;
  bytesIn: number;
  bytesOut: number;
  lastError?: string;
  lastConnectedAt?: string;
  recovered?: number;
  recoveredAt?: string;
}

interface TestResult { ok: boolean; latencyMs: number; banner?: string; error?: string; transport: string }

type Service = { key: string; label: string; port: number; hint: [string, string] };

// Common services and what they are for, so a first-timer can pick by name.
const SERVICES: Service[] = [
  { key: "ssh", label: "SSH", port: 22, hint: ["远程登录 Linux 命令行", "Remote Linux shell"] },
  { key: "web", label: "HTTP", port: 80, hint: ["网站或网页后台", "A website or web console"] },
  { key: "https", label: "HTTPS", port: 443, hint: ["加密网站", "An HTTPS website"] },
  { key: "rdp", label: "RDP", port: 3389, hint: ["Windows 远程桌面", "Windows remote desktop"] },
  { key: "mysql", label: "MySQL", port: 3306, hint: ["MySQL / MariaDB 数据库", "MySQL / MariaDB"] },
  { key: "pg", label: "PostgreSQL", port: 5432, hint: ["PostgreSQL 数据库", "PostgreSQL"] },
  { key: "redis", label: "Redis", port: 6379, hint: ["Redis 缓存", "Redis"] },
  { key: "vnc", label: "VNC", port: 5900, hint: ["Linux 图形桌面", "Linux desktop"] },
];

function serviceFor(port: number) {
  return SERVICES.find((item) => item.port === port);
}

/** How to connect from your own computer once the mapping listens. */
function connectGuide(port: number, address: string, listenPort: number, tx: Tx): Array<{ text: string; command?: string }> {
  const endpoint = `${address}:${listenPort}`;
  switch (port) {
    case 22: return [{ text: tx("在你电脑的终端（Windows 用 PowerShell）运行：", "In a terminal on your computer (PowerShell on Windows):"), command: `ssh -p ${listenPort} root@${address}` }, { text: tx("把 root 换成主机上的用户名，输入该用户的密码即可登录。", "Replace root with a user on the host and enter its password.") }];
    case 80: case 8080: case 8000: return [{ text: tx("在浏览器打开：", "Open in a browser:"), command: `http://${endpoint}` }];
    case 443: case 8443: return [{ text: tx("在浏览器打开（证书是为原域名签发的，浏览器提示不安全属正常）：", "Open in a browser (the certificate names the original domain, so a warning is expected):"), command: `https://${endpoint}` }];
    case 3389: return [{ text: tx("打开 Windows 的“远程桌面连接”（mstsc），计算机一栏填：", "Open Remote Desktop Connection (mstsc) and enter:"), command: endpoint }, { text: tx("用该 Windows 主机上的账号密码登录。", "Sign in with an account on that Windows host.") }];
    case 3306: return [{ text: tx("用 MySQL 客户端（命令行、Navicat、DBeaver 等）连接：", "Connect with a MySQL client (CLI, Navicat, DBeaver…):"), command: `mysql -h ${address} -P ${listenPort} -u root -p` }];
    case 5432: return [{ text: tx("用 PostgreSQL 客户端连接：", "Connect with a PostgreSQL client:"), command: `psql -h ${address} -p ${listenPort} -U postgres` }];
    case 6379: return [{ text: tx("用 redis-cli 或图形客户端连接：", "Connect with redis-cli or a GUI client:"), command: `redis-cli -h ${address} -p ${listenPort}` }];
    case 5900: return [{ text: tx("用 VNC Viewer 连接：", "Connect with a VNC viewer:"), command: endpoint }];
    default: return [{ text: tx("在你要用的客户端里，把服务器地址填成：", "In your client, use this server address:"), command: endpoint }];
  }
}

function CopyLine({ value }: { value: string }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  return (
    <div className="flex items-center gap-2 rounded-lg bg-muted/60 px-3 py-1.5 font-mono text-body-sm">
      <span className="min-w-0 flex-1 truncate">{value}</span>
      <PlainButton type="button" className="rounded p-1 text-muted-foreground hover:bg-background hover:text-foreground" onClick={() => { void copyToClipboard(value); toast(tx("已复制", "Copied")); }} aria-label={tx("复制", "Copy")}><Copy className="h-3.5 w-3.5" /></PlainButton>
    </div>
  );
}

function ConnectGuide({ mapping, address }: { mapping: Pick<Mapping, "targetPort" | "listenPort" | "protocol">; address: string }) {
  const { tx } = useI18n();
  return (
    <div className="space-y-2">
      {connectGuide(mapping.targetPort, address, mapping.listenPort, tx).map((step, index) => (
        <div key={index} className="space-y-1">
          <p className="text-xs text-muted-foreground">{step.text}</p>
          {step.command ? <CopyLine value={step.command} /> : null}
        </div>
      ))}
      <p className="flex items-start gap-1.5 text-micro text-muted-foreground"><HelpCircle className="mt-0.5 h-3 w-3 shrink-0" />{tx("连不上时：确认云服务器安全组（防火墙）放行了 {p} 端口 {proto}，并且你当前的公网 IP 在允许的来源里。", "Cannot connect? Make sure the cloud security group allows {proto} port {p}, and that your public IP is among the allowed clients.", { p: mapping.listenPort, proto: (mapping.protocol || "tcp").toUpperCase() })}</p>
    </div>
  );
}

function TestOutcome({ result, tx }: { result: TestResult; tx: Tx }) {
  return (
    <div className={cn("flex items-start gap-2 rounded-lg border px-3 py-2 text-xs", result.ok ? "border-success/40 bg-success/5" : "border-destructive/40 bg-destructive/5")}>
      {result.ok ? <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-success" /> : <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-destructive" />}
      <div className="min-w-0">
        <p className="font-medium">{result.ok ? tx("目标服务可以访问 · {ms} ms · 经 {via}", "The service answers · {ms} ms · via {via}", { ms: result.latencyMs, via: result.transport === "agent" ? "Agent" : "SSH" }) : tx("面板连不上目标服务", "The panel cannot reach the service")}</p>
        {result.ok ? <p className="truncate font-mono text-muted-foreground">{result.banner ? tx("服务响应：{b}", "Service greeting: {b}", { b: result.banner }) : tx("已建立连接（该服务不主动发送欢迎信息）", "Connected (the service sends no greeting)")}</p> : <p className="break-all text-muted-foreground">{result.error || tx("请确认服务正在运行、地址和端口填写正确。", "Check that the service runs and the address and port are right.")}</p>}
      </div>
    </div>
  );
}

function MappingCard({ mapping, address, isAdmin, onChanged }: { mapping: Mapping; address: string; isAdmin: boolean; onChanged: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [busy, setBusy] = useState("");
  const [result, setResult] = useState<TestResult | null>(null);
  const [guide, setGuide] = useState(false);
  const endpoint = `${address}:${mapping.listenPort}`;
  const state = !mapping.enabled ? "off" : mapping.listening ? "on" : "error";
  const service = serviceFor(mapping.targetPort);
  const run = async (action: string, task: () => Promise<unknown>) => {
    setBusy(action);
    try { await task(); onChanged(); } catch (error) { toast(tx("操作失败", "Action failed"), errorMessage(error, t)); } finally { setBusy(""); }
  };
  const test = () => run("test", async () => {
    const response = await v8Api.testPortMapping(mapping.id) as unknown as JsonRecord;
    setResult((response.result || null) as TestResult | null);
  });
  return (
    <Card data-mapping-id={mapping.id}>
      {confirmDialog}
      <CardContent className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <span className={cn("h-2.5 w-2.5 rounded-full", state === "on" ? "bg-success" : state === "error" ? "bg-destructive" : "bg-muted-foreground/40")} />
          <p className="font-medium">{mapping.name}</p>
          {service ? <Badge variant="secondary">{service.label}</Badge> : null}
          {mapping.protocol === "udp" ? <Badge variant="secondary">UDP</Badge> : null}
          <span className="ml-auto text-xs text-muted-foreground">{state === "off" ? tx("已停用", "Disabled") : state === "on" ? tx("可以使用", "Ready") : tx("监听失败", "Listen failed")}</span>
        </div>
        <div className="grid items-center gap-2 rounded-xl border border-border/70 bg-muted/30 p-3 text-xs sm:grid-cols-[1fr_auto_1fr_auto_1fr]">
          <div className="min-w-0"><p className="text-muted-foreground">{tx("你连接这里", "You connect to")}</p><p className="break-all font-mono text-body-sm font-semibold">{endpoint}</p></div>
          <ArrowRight className="hidden h-4 w-4 text-muted-foreground sm:block" />
          <div className="min-w-0"><p className="text-muted-foreground">{tx("经过主机", "Through host")}</p><p className="truncate text-body-sm font-medium">{mapping.hostName || mapping.hostId}<span className="ml-1 text-micro font-normal text-muted-foreground">{mapping.connectionMode === "agent" ? tx("Agent 隧道", "Agent tunnel") : "SSH"}</span></p></div>
          <ArrowRight className="hidden h-4 w-4 text-muted-foreground sm:block" />
          <div className="min-w-0"><p className="text-muted-foreground">{tx("到达服务", "Reaches")}</p><p className="break-all font-mono text-body-sm font-semibold">{mapping.targetHost}:{mapping.targetPort}</p></div>
        </div>
        <div className="grid grid-cols-2 gap-2 text-xs sm:grid-cols-4">
          <div><p className="text-muted-foreground">{tx("活动 / 累计连接", "Active / total")}</p><p className="font-medium tabular-nums">{mapping.active} / {mapping.total}</p></div>
          <div><p className="text-muted-foreground">{tx("上行 / 下行", "Up / down")}</p><p className="font-medium tabular-nums">{formatBytes(mapping.bytesIn)} / {formatBytes(mapping.bytesOut)}</p></div>
          <div><p className="text-muted-foreground">{tx("被拒绝的来源", "Rejected")}</p><p className={cn("font-medium tabular-nums", mapping.rejected ? "text-warning" : "")}>{mapping.rejected}</p></div>
          <div><p className="text-muted-foreground">{tx("最近连接", "Last connection")}</p><p className="font-medium">{mapping.lastConnectedAt ? formatTimestamp(mapping.lastConnectedAt) : "—"}</p></div>
        </div>
        <p className="flex flex-wrap items-center gap-1 text-xs text-muted-foreground"><ShieldCheck className="h-3.5 w-3.5" />{tx("只允许这些来源连接：", "Only these clients may connect: ")}{mapping.allowFrom.map((item) => <code key={item} className="rounded bg-muted px-1">{item === "0.0.0.0/0" ? tx("任何人", "anyone") : item}</code>)}</p>
        {mapping.listenError ? <p className="text-xs text-destructive">{tx("监听失败：", "Listen failed: ")}{mapping.listenError}{mapping.enabled ? tx("。面板每 15 秒自动重试，端口空出后即恢复。", ". The panel retries every 15 seconds and resumes once the port is free.") : ""}</p> : null}
        {mapping.recovered ? <p className="text-xs text-muted-foreground">{tx("监听中断后已自动恢复 {n} 次，最近一次 {at}", "Recovered on its own {n} times after the listener stopped, last at {at}", { n: String(mapping.recovered), at: mapping.recoveredAt ? formatTimestamp(mapping.recoveredAt) : "—" })}</p> : null}
        {mapping.lastError ? <p className="text-xs text-warning">{tx("最近一次转发失败：", "Last relay error: ")}{pickLanguage(chineseErrorPhrases(mapping.lastError), mapping.lastError)}</p> : null}
        {result ? <TestOutcome result={result} tx={tx} /> : null}
        {guide ? <div className="rounded-xl border border-border/70 p-3"><ConnectGuide mapping={mapping} address={address} /></div> : null}
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={() => setGuide((value) => !value)}><HelpCircle className="h-4 w-4" />{guide ? tx("收起连接方法", "Hide how to connect") : tx("怎么连接", "How to connect")}</Button>
          {isAdmin ? <>
            <Button size="sm" variant="outline" loading={busy === "test"} onClick={() => void test()}><Zap className="h-4 w-4" />{tx("检测是否可用", "Check it works")}</Button>
            <Button size="sm" variant="outline" loading={busy === "toggle"} onClick={() => void run("toggle", () => v8Api.updatePortMapping(mapping.id, { enabled: !mapping.enabled }))}>{mapping.enabled ? tx("停用", "Disable") : tx("启用", "Enable")}</Button>
            <Button size="sm" variant="outline" className="ml-auto text-destructive" loading={busy === "delete"} onClick={() => void confirm(tx("映射 {n} 会被删除，正在进行的连接会被断开。", "The mapping {n} is deleted and open connections are closed.", { n: mapping.name }), { title: tx("删除映射？", "Delete the mapping?"), confirmLabel: tx("删除", "Delete"), destructive: true }).then((yes) => { if (yes) void run("delete", () => v8Api.deletePortMapping(mapping.id)); })}><Trash2 className="h-4 w-4" />{tx("删除", "Delete")}</Button>
          </> : null}
        </div>
      </CardContent>
    </Card>
  );
}

function Step({ index, title, done, active, children }: { index: number; title: string; done: boolean; active: boolean; children: React.ReactNode }) {
  return (
    <div className={cn("rounded-xl border p-4 transition-colors", active ? "border-primary/40 bg-primary/[0.03]" : "border-border/70")}>
      <p className="mb-3 flex items-center gap-2 text-sm font-medium">
        <span className={cn("grid h-6 w-6 place-items-center rounded-full text-xs font-semibold", done ? "bg-success text-white" : active ? "bg-primary text-primary-foreground" : "bg-muted text-muted-foreground")}>{done ? <Check className="h-3.5 w-3.5" /> : index}</span>
        {title}
      </p>
      {children}
    </div>
  );
}

/** Four steps from "which host" to a verified, ready-to-use mapping. */
function MappingWizard({ hosts, hostStatuses, clientAddress, address, range, listed, onClose, onCreated }: { hosts: V8Host[]; hostStatuses: Record<string, string>; clientAddress: string; address: string; range: JsonRecord; listed: readonly string[]; onClose: () => void; onCreated: () => void }) {
  const { t, tx } = useI18n();
  const [hostId, setHostId] = useState("");
  const [serviceKey, setServiceKey] = useState("");
  const [targetPort, setTargetPort] = useState("");
  const [location, setLocation] = useState<"local" | "lan">("local");
  const [lanAddress, setLanAddress] = useState("");
  const [name, setName] = useState("");
  const [listenPort, setListenPort] = useState("");
  const [access, setAccess] = useState<"me" | "custom" | "anyone">("me");
  const [custom, setCustom] = useState("");
  const [protocol, setProtocol] = useState("tcp");
  const [advanced, setAdvanced] = useState(false);
  const [phase, setPhase] = useState<"form" | "creating" | "testing" | "done">("form");
  const [created, setCreated] = useState<Mapping | null>(null);
  const [result, setResult] = useState<TestResult | null>(null);
  const [error, setError] = useState("");
  const host = hosts.find((item) => item.id === hostId);
  // Once the new mapping is listed, deleting it closes this panel (found in acceptance, r390).
  const seenListed = useRef(false);
  useEffect(() => {
    if (!created) { seenListed.current = false; return; }
    if (listed.includes(created.id)) seenListed.current = true;
    else if (seenListed.current) onClose();
  }, [created, listed, onClose]);
  const port = Number(targetPort);
  const targetHost = location === "local" ? "127.0.0.1" : lanAddress.trim();
  const allowFrom = access === "me" ? [clientAddress] : access === "anyone" ? ["0.0.0.0/0"] : custom.split(/[\s,，]+/).filter(Boolean);
  const step1 = Boolean(hostId);
  const step2 = step1 && port > 0 && port < 65536 && (location === "local" || /^[0-9a-fA-F.:]+$/.test(targetHost));
  const step3 = step2 && allowFrom.length > 0 && allowFrom.every(Boolean);
  const chooseService = (service: Service | null) => {
    setServiceKey(service ? service.key : "custom");
    if (service) {
      setTargetPort(String(service.port));
      if (!name) setName(`${host?.name || ""} ${service.label}`.trim());
    }
  };
  const submit = async () => {
    setError("");
    setPhase("creating");
    try {
      const response = await v8Api.createPortMapping({ hostId, name: name.trim() || `${host?.name || ""} ${port}`.trim(), targetHost, targetPort: port, protocol, listenPort: listenPort ? Number(listenPort) : 0, allowFrom, enabled: true }) as unknown as JsonRecord;
      const mapping = response.mapping as Mapping;
      setCreated(mapping);
      onCreated();
      setPhase("testing");
      try {
        const test = await v8Api.testPortMapping(mapping.id) as unknown as JsonRecord;
        setResult((test.result || null) as TestResult | null);
      } catch (testError) {
        setResult({ ok: false, latencyMs: 0, transport: host?.connectionMode || "agent", error: errorMessage(testError, t) });
      }
      setPhase("done");
    } catch (createError) {
      setError(errorMessage(createError, t));
      setPhase("form");
    }
  };
  if (phase === "testing" || phase === "creating") {
    return (
      <Card><CardContent className="flex flex-col items-center gap-3 py-12 text-center">
        <Loader2 className="h-8 w-8 animate-spin text-primary" />
        <p className="font-medium">{phase === "creating" ? tx("正在创建映射并开始监听…", "Creating the mapping…") : tx("正在检测：面板能不能经 {via} 连到 {t}…", "Checking that the panel reaches {t} via {via}…", { via: host?.connectionMode === "agent" ? "Agent" : "SSH", t: `${targetHost}:${port}` })}</p>
      </CardContent></Card>
    );
  }
  if (phase === "done" && created) {
    const listening = created.listening !== false;
    const ok = listening && Boolean(result?.ok);
    return (
      <Card>
        <CardContent className="space-y-4 p-5">
          <div className={cn("flex items-start gap-3 rounded-xl border p-4", ok ? "border-success/40 bg-success/5" : "border-warning/40 bg-warning/5")}>
            {ok ? <CheckCircle2 className="mt-0.5 h-6 w-6 shrink-0 text-success" /> : <XCircle className="mt-0.5 h-6 w-6 shrink-0 text-warning" />}
            <div>
              <p className="font-semibold">{ok ? tx("映射已创建并验证可用", "The mapping is created and works") : tx("映射已创建，但验证没有通过", "The mapping is created but the check failed")}</p>
              <p className="mt-0.5 text-sm text-muted-foreground">{ok ? tx("按下面的方法在你的电脑上连接即可。", "Connect from your computer as shown below.") : tx("看下面哪一步没通过；改好后点“检测是否可用”再试。", "See which check failed; fix it and use Check it works again.")}</p>
            </div>
          </div>
          <div className="space-y-2 text-sm">
            <p className="flex items-center gap-2">{listening ? <CheckCircle2 className="h-4 w-4 text-success" /> : <XCircle className="h-4 w-4 text-destructive" />}{listening ? tx("面板已在端口 {p} 监听", "The panel listens on port {p}", { p: created.listenPort }) : tx("面板没能监听端口：{e}", "The panel could not listen: {e}", { e: created.listenError || "" })}</p>
            {result ? <TestOutcome result={result} tx={tx} /> : null}
          </div>
          {ok ? <div className="rounded-xl border border-border/70 p-4"><p className="mb-2 text-sm font-medium">{tx("怎么连接", "How to connect")}</p><ConnectGuide mapping={created} address={address} /></div> : null}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => { setPhase("form"); setCreated(null); setResult(null); setServiceKey(""); setTargetPort(""); setName(""); }}>{tx("再建一个", "Create another")}</Button>
            <Button onClick={onClose}>{tx("完成", "Done")}</Button>
          </div>
        </CardContent>
      </Card>
    );
  }
  const field = "h-9 w-full rounded-lg border bg-background px-2.5 text-sm";
  return (
    <Card>
      <CardHeader className="pb-3">
        <div className="flex items-start justify-between gap-2">
          <div>
            <CardTitle className="flex items-center gap-2 text-base"><Plus className="h-4 w-4" />{tx("新建端口映射", "New port mapping")}</CardTitle>
            <CardDescription className="mt-1">{tx("例：家里或公司内网的电脑没有公网 IP，但装了 Agent。映射后，你在任何地方连接“面板地址:端口”，就等于直接连到那台电脑上的服务；主机上不用开放任何端口。", "Example: a machine on a home or office network has no public IP but runs the Agent. Once mapped, connecting to panel-address:port from anywhere reaches its service directly; nothing is opened on the host.")}</CardDescription>
          </div>
          <PlainButton type="button" onClick={onClose} className="rounded p-1 text-muted-foreground hover:bg-muted" aria-label={tx("关闭", "Close")}><X className="h-4 w-4" /></PlainButton>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        <Step index={1} title={tx("服务在哪台主机上？", "Which host runs the service?")} done={step1} active={!step1}>
          <div className="grid gap-2 [grid-template-columns:repeat(auto-fill,minmax(200px,1fr))]">
            {hosts.filter((item) => item.enabled !== false).map((item) => {
              const online = hostStatuses[item.id] === "online";
              return (
                <PlainButton key={item.id} type="button" onClick={() => setHostId(item.id)} className={cn("flex items-center gap-2.5 rounded-lg border px-3 py-2 text-left transition-colors", hostId === item.id ? "border-primary bg-primary/10" : "hover:bg-muted/60")}>
                  <Server className="h-4 w-4 shrink-0 text-muted-foreground" />
                  <span className="min-w-0 flex-1"><span className="block truncate text-sm font-medium">{item.name || item.address}</span><span className="block text-micro text-muted-foreground">{item.connectionMode === "agent" ? tx("Agent 隧道", "Agent tunnel") : tx("SSH 转发", "SSH forwarding")} · {/windows/i.test(item.os || "") ? "Windows" : "Linux"}</span></span>
                  <span className={cn("h-2 w-2 shrink-0 rounded-full", online ? "bg-success" : hostStatuses[item.id] ? "bg-muted-foreground/40" : "bg-warning")} title={online ? tx("在线", "Online") : tx("离线或未知", "Offline or unknown")} />
                </PlainButton>
              );
            })}
          </div>
        </Step>

        <Step index={2} title={tx("要访问它上面的什么服务？", "Which service on it?")} done={step2} active={step1 && !step2}>
          <div className="space-y-3">
            <div className="grid gap-2 [grid-template-columns:repeat(auto-fill,minmax(150px,1fr))]">
              {SERVICES.map((service) => (
                <PlainButton key={service.key} type="button" disabled={!step1} onClick={() => chooseService(service)} className={cn("rounded-lg border px-3 py-2 text-left transition-colors disabled:opacity-50", serviceKey === service.key ? "border-primary bg-primary/10" : "hover:bg-muted/60")}>
                  <span className="block text-sm font-medium">{service.label} <span className="font-mono text-xs text-muted-foreground">{service.port}</span></span>
                  <span className="block text-micro text-muted-foreground">{tx(service.hint[0], service.hint[1])}</span>
                </PlainButton>
              ))}
              <PlainButton type="button" disabled={!step1} onClick={() => chooseService(null)} className={cn("rounded-lg border border-dashed px-3 py-2 text-left transition-colors disabled:opacity-50", serviceKey === "custom" ? "border-primary bg-primary/10" : "hover:bg-muted/60")}>
                <span className="block text-sm font-medium">{tx("其他端口", "Other port")}</span>
                <span className="block text-micro text-muted-foreground">{tx("自己填写端口号", "Enter the port yourself")}</span>
              </PlainButton>
            </div>
            {serviceKey ? (
              <div className="grid gap-3 md:grid-cols-2">
                <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{tx("服务端口", "Service port")}</span><Input className={`w-auto ${field}`} inputMode="numeric" value={targetPort} onChange={(event) => setTargetPort(event.target.value.replace(/\D/g, ""))} placeholder="22" /></label>
                <div className="space-y-1 text-xs">
                  <span className="font-medium text-muted-foreground">{tx("服务运行在", "The service runs on")}</span>
                  <div className="flex gap-0.5 rounded-lg bg-muted p-0.5">
                    <PlainButton type="button" onClick={() => setLocation("local")} className={cn("h-8 flex-1 rounded-md text-xs", location === "local" ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{tx("这台主机本身", "This host itself")}</PlainButton>
                    <PlainButton type="button" onClick={() => setLocation("lan")} className={cn("h-8 flex-1 rounded-md text-xs", location === "lan" ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{tx("它内网里的另一台设备", "Another device on its network")}</PlainButton>
                  </div>
                </div>
                {location === "lan" ? <label className="space-y-1 text-xs md:col-span-2"><span className="font-medium text-muted-foreground">{tx("那台设备的内网 IP（例如 192.168.1.20）", "That device's private IP (e.g. 192.168.1.20)")}</span><Input className={`w-auto ${field}`} value={lanAddress} onChange={(event) => setLanAddress(event.target.value)} placeholder="192.168.1.20" /></label> : null}
              </div>
            ) : null}
          </div>
        </Step>

        <Step index={3} title={tx("谁可以连接？", "Who may connect?")} done={step3} active={step2 && !step3}>
          <div className="space-y-3">
            <div className="grid gap-2 md:grid-cols-3">
              {([
                ["me", tx("只有我", "Only me"), tx("你当前的公网 IP：{ip}。最安全，换网络后需要修改。", "Your current public IP: {ip}. Safest; update it when you change networks.", { ip: clientAddress || "—" })],
                ["custom", tx("指定的 IP", "Specific IPs"), tx("填写允许的 IP 或网段，多个用逗号分隔。", "Allowed IPs or ranges, comma separated.")],
                ["anyone", tx("任何人", "Anyone"), tx("知道地址就能连，只在服务自身有密码时使用。", "Anyone with the address; only when the service has its own password.")],
              ] as const).map(([key, label, hint]) => (
                <PlainButton key={key} type="button" disabled={!step2} onClick={() => setAccess(key)} className={cn("rounded-lg border px-3 py-2 text-left transition-colors disabled:opacity-50", access === key ? key === "anyone" ? "border-warning bg-warning/10" : "border-primary bg-primary/10" : "hover:bg-muted/60")}>
                  <span className="block text-sm font-medium">{label}</span>
                  <span className="block text-micro text-muted-foreground">{hint}</span>
                </PlainButton>
              ))}
            </div>
            {access === "custom" ? <Input className={`w-auto ${field}`} value={custom} onChange={(event) => setCustom(event.target.value)} placeholder="1.2.3.4, 10.0.0.0/8" /> : null}
            <PlainButton type="button" className="flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground" onClick={() => setAdvanced((value) => !value)}><ChevronDown className={cn("h-3.5 w-3.5 transition-transform", advanced ? "" : "-rotate-90")} />{tx("高级选项（名称、监听端口、协议）", "Advanced (name, listen port, protocol)")}</PlainButton>
            {advanced ? (
              <div className="grid gap-3 md:grid-cols-3">
                <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{tx("名称", "Name")}</span><Input className={`w-auto ${field}`} value={name} onChange={(event) => setName(event.target.value)} placeholder={tx("例如：家里 NAS 的 SSH", "e.g. Home NAS SSH")} /></label>
                <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{tx("面板监听端口（{min}–{max}）", "Panel port ({min}–{max})", { min: String(range.min ?? "—"), max: String(range.max ?? "—") })}</span><Input className={`w-auto ${field}`} inputMode="numeric" placeholder={tx("留空自动分配", "Empty = automatic")} value={listenPort} onChange={(event) => setListenPort(event.target.value.replace(/\D/g, ""))} /></label>
                <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{tx("协议", "Protocol")}</span><Select className={`w-auto ${field}`} value={protocol} onChange={(event) => setProtocol(event.target.value)}><option value="tcp">{tx("TCP（绝大多数服务）", "TCP (most services)")}</option><option value="udp" disabled={host?.connectionMode !== "agent"}>{tx("UDP（仅 Agent 主机）", "UDP (Agent hosts only)")}</option></Select></label>
              </div>
            ) : null}
          </div>
        </Step>

        <Step index={4} title={tx("创建并验证", "Create and verify")} done={false} active={step3}>
          <div className="space-y-3">
            {step3 ? (
              <div className="flex flex-wrap items-center gap-2 rounded-lg bg-muted/40 px-3 py-2 text-sm">
                <Globe className="h-4 w-4 text-muted-foreground" />
                <span className="font-mono">{address}:{listenPort || tx("自动端口", "auto")}</span>
                <ArrowRight className="h-4 w-4 text-muted-foreground" />
                <span>{host?.name || host?.address}</span>
                <ArrowRight className="h-4 w-4 text-muted-foreground" />
                <span className="font-mono">{targetHost}:{port}</span>
              </div>
            ) : <p className="text-xs text-muted-foreground">{tx("完成上面三步后，这里会显示连接路线。", "The route appears here once the steps above are done.")}</p>}
            <p className="text-xs text-muted-foreground">{tx("创建后面板会马上检测：端口是否开始监听、能否经主机连到这个服务。", "Right after creating, the panel checks that the port listens and that it reaches the service through the host.")}</p>
            {error ? <p className="text-sm text-destructive">{error}</p> : null}
            <Button disabled={!step3} onClick={() => void submit()}><Zap className="h-4 w-4" />{tx("创建并验证", "Create and verify")}</Button>
          </div>
        </Step>
      </CardContent>
    </Card>
  );
}

export function PenetrationPage() {
  const { tx } = useI18n();
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { dedupKey: "hosts-list" });
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const fleet = useV8Query((signal) => v8Api.getMonitoringOverview({ signal }), [], { passSignal: true, dedupKey: "dashboard-monitoring-overview", cacheTtlMs: 15_000 });
  const isAdmin = session.data?.user.role === "admin";
  const mappings = useV8Query((signal) => v8Api.listPortMappings({ signal }) as unknown as Promise<JsonRecord>, [], { passSignal: true });
  useTaskPolling({ enabled: true, intervalMs: 5000, onPoll: mappings.reload });
  const [creating, setCreating] = useState(false);
  const items = useMemo(() => ((mappings.data?.mappings as Mapping[] | undefined) || []), [mappings.data]);
  const listedIds = useMemo(() => items.map((item) => item.id), [items]);
  const closeWizard = useCallback(() => setCreating(false), []);
  const hostStatuses = useMemo(() => {
    const rows = ((fleet.data as { overview?: { hosts?: { items?: Array<{ hostId?: string; status?: string }> } } } | undefined)?.overview?.hosts?.items) || [];
    return Object.fromEntries(rows.filter((row) => row.hostId).map((row) => [String(row.hostId), String(row.status || "")]));
  }, [fleet.data]);
  const allHosts = hosts.data?.hosts || [];
  const range = (mappings.data?.portRange || {}) as JsonRecord;
  const address = typeof window !== "undefined" ? new URL(panelOrigin()).hostname : "";
  const clientAddress = String(mappings.data?.clientAddress || "");
  const ready = items.filter((item) => item.enabled && item.listening).length;
  const broken = items.filter((item) => item.enabled && !item.listening).length;
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <div className="grid flex-1 gap-3 [grid-template-columns:repeat(auto-fit,minmax(150px,1fr))]">
          <div className="rounded-xl border bg-card px-4 py-3"><p className="text-xs text-muted-foreground">{tx("映射", "Mappings")}</p><p className="text-xl font-semibold tabular-nums">{items.length}</p></div>
          <div className="rounded-xl border bg-card px-4 py-3"><p className="text-xs text-muted-foreground">{tx("可以使用", "Ready")}</p><p className="text-xl font-semibold tabular-nums text-success">{ready}</p></div>
          <div className="rounded-xl border bg-card px-4 py-3"><p className="text-xs text-muted-foreground">{tx("有问题", "Problems")}</p><p className={cn("text-xl font-semibold tabular-nums", broken ? "text-destructive" : "")}>{broken}</p></div>
          <div className="rounded-xl border bg-card px-4 py-3"><p className="text-xs text-muted-foreground">{tx("你的公网 IP", "Your public IP")}</p><p className="truncate font-mono text-sm font-semibold">{clientAddress || "—"}</p></div>
        </div>
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-sm text-muted-foreground">{tx("Agent 主机走加密的 Agent 隧道，SSH 主机走 SSH 转发；主机上不需要开放任何端口。", "Agent hosts use the encrypted Agent tunnel and SSH hosts SSH forwarding; nothing is opened on the host.")}</p>
        <div className="flex gap-2">
          <Button size="sm" variant="outline" loading={mappings.refreshing} onClick={mappings.reload}><RefreshCw className="h-4 w-4" />{tx("刷新", "Refresh")}</Button>
          {isAdmin && !creating ? <Button size="sm" onClick={() => setCreating(true)}><Plus className="h-4 w-4" />{tx("新建端口映射", "New mapping")}</Button> : null}
        </div>
      </div>
      {isAdmin && creating ? <MappingWizard hosts={allHosts} hostStatuses={hostStatuses} clientAddress={clientAddress} address={address} range={range} listed={listedIds} onClose={closeWizard} onCreated={mappings.reload} /> : null}
      {mappings.error ? <ErrorNotice error={mappings.error} onRetry={mappings.reload} compact /> : null}
      {!mappings.loading && !items.length && !creating ? (
        <Card><CardContent className="flex flex-col items-center gap-3 py-12 text-center">
          <Globe className="h-8 w-8 text-muted-foreground" />
          <p className="font-medium">{tx("还没有端口映射", "No port mappings yet")}</p>
          <p className="max-w-md text-sm text-muted-foreground">{tx("想在外面访问内网里的 SSH、远程桌面、数据库或网页后台？点“新建端口映射”，按四步走就能用。", "Want to reach SSH, remote desktop, a database or a web console on a private network from outside? Click New mapping and follow four steps.")}</p>
          {isAdmin ? <Button onClick={() => setCreating(true)}><Plus className="h-4 w-4" />{tx("新建端口映射", "New mapping")}</Button> : null}
        </CardContent></Card>
      ) : null}
      <div className="grid gap-3 xl:grid-cols-2">
        {items.map((item) => <MappingCard key={item.id} mapping={item} address={address} isAdmin={isAdmin} onChanged={mappings.reload} />)}
      </div>
    </div>
  );
}
