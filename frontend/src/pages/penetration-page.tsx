import { PageActions } from "@/components/page-shell";
import { ErrorNotice } from "@/components/error-notice";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Activity, ArrowRight, Check, CheckCircle2, ChevronDown, Clock, Copy, Download, ExternalLink, Globe, HelpCircle, Loader2, Lock, Pencil, Plus, PowerOff, RefreshCw, Search, Server, ShieldCheck, Trash2, Upload, X, XCircle, Zap } from "lucide-react";
import { v8Api, type V8Host } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useTaskPolling } from "@/hooks/use-task-polling";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { useToast } from "@/components/ui/toast";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { pickLanguage, useI18n, translate } from "@/i18n";
import "@/i18n/pages/penetration-page";
import { chineseErrorPhrases } from "@/errors/english-phrases";
import { errorMessage } from "@/errors";
import { copyText as copyToClipboard } from "@/lib/clipboard";
import { cn } from "@/lib/utils";
import { panelOrigin } from "@/lib/desktop";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { useConfirm } from "@/components/confirm-dialog";
import {
  exportMappingsToFile,
  formatRate,
  formatRemainingTTL,
  ImportMappingsPanel,
  MappingEditPanel,
  MappingEventsPanel,
  NginxWildcardBox,
  type Mapping,
  type TestResult,
  type ThroughputRate,
} from "@/pages/penetration-extras";
import "@/i18n/pages/pages-penetration-page";

type JsonRecord = Record<string, unknown>;
type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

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

function webPreviewUrl(mapping: Mapping, address: string): string | null {
  if (mapping.mode === "domain" && mapping.domains?.length) {
    const proto = typeof window !== "undefined" && window.location.protocol === "https:" ? "https" : "http";
    return `${proto}://${mapping.domains[0]}`;
  }
  if (!mapping.listenPort) return null;
  if ([80, 3000, 5173, 8000, 8080, 8888, 9000].includes(mapping.targetPort)) {
    return `http://${address}:${mapping.listenPort}`;
  }
  if ([443, 8443].includes(mapping.targetPort)) {
    return `https://${address}:${mapping.listenPort}`;
  }
  return null;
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
  const { t } = useI18n();
  const { toast } = useToast();
  return (
    <div className="flex items-center gap-2 rounded-lg bg-muted/60 px-3 py-1.5 font-mono text-body-sm">
      <span className="min-w-0 flex-1 truncate">{value}</span>
      <PlainButton type="button" className="rounded p-1 text-muted-foreground hover:bg-background hover:text-foreground" onClick={() => { void copyToClipboard(value); toast(t("pagesPenetrationPage.copied")); }} aria-label={t("pagesPenetrationPage.copy")}><Copy className="h-3.5 w-3.5" /></PlainButton>
    </div>
  );
}

function ConnectGuide({ mapping, address }: { mapping: Pick<Mapping, "targetPort" | "listenPort" | "protocol" | "mode" | "domains">; address: string }) {
  const { t, tx } = useI18n();
  if (mapping.mode === "domain") {
    const primary = mapping.domains?.[0] || address;
    return (
      <div className="space-y-3">
        <div className="space-y-1">
          <p className="text-xs text-muted-foreground">{translate("penetration-page.openTheBoundDomain")}</p>
          <CopyLine value={`http://${primary}`} />
        </div>
        <p className="flex items-start gap-1.5 text-micro text-muted-foreground">
          <HelpCircle className="mt-0.5 h-3 w-3 shrink-0" />
          {translate("penetration-page.pointTheDomainVia")}
        </p>
        <NginxWildcardBox panelDomain={address} />
      </div>
    );
  }
  return (
    <div className="space-y-2">
      {connectGuide(mapping.targetPort, address, mapping.listenPort, tx).map((step, index) => (
        <div key={index} className="space-y-1">
          <p className="text-xs text-muted-foreground">{step.text}</p>
          {step.command ? <CopyLine value={step.command} /> : null}
        </div>
      ))}
      <p className="flex items-start gap-1.5 text-micro text-muted-foreground"><HelpCircle className="mt-0.5 h-3 w-3 shrink-0" />{t("pagesPenetrationPage.cannotConnectMakeSure", { p: mapping.listenPort, proto: (mapping.protocol || "tcp").toUpperCase() })}</p>
    </div>
  );
}

function TestOutcome({ result, tx }: { result: TestResult; tx: Tx }) {
  return (
    <div className={cn("space-y-2 rounded-lg border px-3 py-2 text-xs", result.ok ? "border-success/40 bg-success/5" : "border-destructive/40 bg-destructive/5")}>
      <div className="flex items-start gap-2">
        {result.ok ? <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-success" /> : <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-destructive" />}
        <div className="min-w-0">
          <p className="font-medium">{result.ok ? tx("目标服务可以访问 · {ms} ms · 经 {via}", "The service answers · {ms} ms · via {via}", { ms: result.latencyMs, via: result.transport === "agent" ? "Agent" : "SSH" }) : tx("面板连不上目标服务", "The panel cannot reach the service")}</p>
          {result.ok ? <p className="truncate font-mono text-muted-foreground">{result.banner ? tx("服务响应：{b}", "Service greeting: {b}", { b: result.banner }) : tx("已建立连接（该服务不主动发送欢迎信息）", "Connected (the service sends no greeting)")}</p> : <p className="break-all text-muted-foreground">{result.error || tx("请确认服务正在运行、地址和端口填写正确。", "Check that the service runs and the address and port are right.")}</p>}
        </div>
      </div>
      {result.firewallHint ? (
        <div className="space-y-1 border-t border-border/50 pt-1.5">
          <p className="text-micro text-muted-foreground">{translate("penetration-page.panelHostFirewallAllow")}</p>
          <CopyLine value={result.firewallHint} />
        </div>
      ) : null}
    </div>
  );
}

function MappingCard({
  mapping,
  address,
  clientAddress,
  rate,
  isAdmin,
  onChanged,
}: {
  mapping: Mapping;
  address: string;
  clientAddress: string;
  rate?: ThroughputRate;
  isAdmin: boolean;
  onChanged: () => void;
}) {
  const { t, tx, language } = useI18n();
  const isEn = language === "en-US";
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [busy, setBusy] = useState("");
  const [result, setResult] = useState<TestResult | null>(null);
  const [guide, setGuide] = useState(false);
  const [editing, setEditing] = useState(false);
  const [showEvents, setShowEvents] = useState(false);

  const isDomain = mapping.mode === "domain";
  const endpoint = isDomain
    ? (mapping.domains?.join(", ") || address)
    : `${address}:${mapping.listenPort}`;
  const state = !mapping.enabled ? "off" : mapping.listening ? "on" : "error";
  const service = serviceFor(mapping.targetPort);
  const ttlText = formatRemainingTTL(mapping.expiresAt, isEn);
  const preview = webPreviewUrl(mapping, address);
  const needsMyIP = Boolean(
    isAdmin &&
    clientAddress &&
    !mapping.allowFrom.includes("0.0.0.0/0") &&
    !mapping.allowFrom.includes(clientAddress) &&
    !mapping.allowFrom.includes(`${clientAddress}/32`)
  );

  const run = async (action: string, task: () => Promise<unknown>) => {
    setBusy(action);
    try { await task(); onChanged(); } catch (error) { toast(t("pagesPenetrationPage.actionFailed"), errorMessage(error, t)); } finally { setBusy(""); }
  };
  const test = () => run("test", async () => {
    const response = await v8Api.testPortMapping(mapping.id) as unknown as JsonRecord;
    setResult((response.result || null) as TestResult | null);
  });
  const syncMyIP = () => run("myip", async () => {
    await v8Api.call("PATCH", `/api/v8/port-mappings/${encodeURIComponent(mapping.id)}`, {
      allowFrom: [clientAddress],
    });
    toast(translate("penetration-page.allowlistUpdatedTo", { ip: clientAddress }));
  });
  const extendTTL = () => run("ttl", async () => {
    await v8Api.call("PATCH", `/api/v8/port-mappings/${encodeURIComponent(mapping.id)}`, {
      ttlMinutes: 240,
      enabled: true,
    });
    toast(translate("penetration-page.extendedBy4Hours"));
  });

  return (
    <Card data-mapping-id={mapping.id}>
      {confirmDialog}
      <CardContent className="space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <span className={cn("h-2.5 w-2.5 rounded-full", state === "on" ? "bg-success" : state === "error" ? "bg-destructive" : "bg-muted-foreground/40")} />
          <p className="font-medium">{mapping.name}</p>
          {isDomain ? <Badge variant="default">{translate("penetration-page.domain")}</Badge> : null}
          {!isDomain && service ? <Badge variant="secondary">{service.label}</Badge> : null}
          {!isDomain && mapping.protocol === "udp" ? <Badge variant="secondary">UDP</Badge> : null}
          {mapping.hasBasicAuth ? <Badge variant="outline"><Lock className="mr-1 h-3 w-3" />Basic</Badge> : null}
          {ttlText ? (
            <Badge variant={new Date(mapping.expiresAt ?? "").getTime() <= Date.now() ? "danger" : "warning"}>
              <Clock className="mr-1 h-3 w-3" />{ttlText}
            </Badge>
          ) : null}
          {mapping.rateLimitKbps ? <Badge variant="outline">{mapping.rateLimitKbps} KB/s</Badge> : null}
          <span className="ml-auto text-xs text-muted-foreground">{state === "off" ? t("pagesPenetrationPage.disabled") : state === "on" ? t("pagesPenetrationPage.ready") : t("pagesPenetrationPage.listenFailed")}</span>
        </div>

        <div className="grid items-center gap-2 rounded-xl border border-border/70 bg-muted/30 p-3 text-xs sm:grid-cols-[1fr_auto_1fr_auto_1fr]">
          <div className="min-w-0">
            <p className="text-muted-foreground">{t("pagesPenetrationPage.youConnectTo")}</p>
            <p className="break-all font-mono text-body-sm font-semibold">{endpoint}</p>
          </div>
          <ArrowRight className="hidden h-4 w-4 text-muted-foreground sm:block" />
          <div className="min-w-0">
            <p className="text-muted-foreground">{t("pagesPenetrationPage.throughHost")}</p>
            <p className="truncate text-body-sm font-medium">{mapping.hostName || mapping.hostId} <span className="ml-1 text-micro font-normal text-muted-foreground">{mapping.connectionMode === "agent" ? t("pagesPenetrationPage.agentTunnel") : "SSH"}</span></p>
          </div>
          <ArrowRight className="hidden h-4 w-4 text-muted-foreground sm:block" />
          <div className="min-w-0">
            <p className="text-muted-foreground">{t("pagesPenetrationPage.reaches")}</p>
            <p className="break-all font-mono text-body-sm font-semibold">{isDomain ? `${mapping.targetScheme || "http"}://` : ""}{mapping.targetHost}:{mapping.targetPort}</p>
          </div>
        </div>

        <div className="grid grid-cols-2 gap-2 text-xs sm:grid-cols-4">
          <div><p className="text-muted-foreground">{t("pagesPenetrationPage.activeTotal")}</p><p className="font-medium tabular-nums">{mapping.active} / {mapping.total}</p></div>
          <div>
            <p className="text-muted-foreground">{t("pagesPenetrationPage.upDown")}</p>
            <p className="font-medium tabular-nums">{formatBytes(mapping.bytesIn)} / {formatBytes(mapping.bytesOut)}</p>
            {rate && (rate.inBps > 0 || rate.outBps > 0) ? (
              <p className="text-micro text-primary tabular-nums">↑ {formatRate(rate.inBps)} · ↓ {formatRate(rate.outBps)}</p>
            ) : null}
          </div>
          <div><p className="text-muted-foreground">{t("pagesPenetrationPage.rejected")}</p><p className={cn("font-medium tabular-nums", mapping.rejected ? "text-warning" : "")}>{mapping.rejected}</p></div>
          <div><p className="text-muted-foreground">{t("pagesPenetrationPage.lastConnection")}</p><p className="font-medium">{mapping.lastConnectedAt ? formatTimestamp(mapping.lastConnectedAt) : "—"}</p></div>
        </div>

        <div className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
          <ShieldCheck className="h-3.5 w-3.5" />
          <span>{t("pagesPenetrationPage.onlyTheseClientsMay")}</span>
          {mapping.allowFrom.map((item) => <code key={item} className="rounded bg-muted px-1">{item === "0.0.0.0/0" ? t("pagesPenetrationPage.anyone") : item}</code>)}
          {needsMyIP ? (
            <PlainButton
              type="button"
              disabled={busy === "myip"}
              onClick={() => void syncMyIP()}
              className="ml-1 rounded border border-primary/40 bg-primary/5 px-1.5 py-0.5 text-micro font-medium text-primary hover:bg-primary/15"
            >
              {translate("penetration-page.updateToMyIp")}
            </PlainButton>
          ) : null}
        </div>

        {mapping.listenError ? <p className="text-xs text-destructive">{t("pagesPenetrationPage.listenFailed2")}{mapping.listenError}{mapping.enabled ? t("pagesPenetrationPage.thePanelRetriesEvery") : ""}</p> : null}
        {mapping.recovered ? <p className="text-xs text-muted-foreground">{t("pagesPenetrationPage.recoveredOnItsOwn", { n: String(mapping.recovered), at: mapping.recoveredAt ? formatTimestamp(mapping.recoveredAt) : "—" })}</p> : null}
        {mapping.lastError ? <p className="text-xs text-warning">{t("pagesPenetrationPage.lastRelayError")}{pickLanguage(chineseErrorPhrases(mapping.lastError), mapping.lastError)}</p> : null}
        {result ? <TestOutcome result={result} tx={tx} /> : null}
        {guide ? <div className="rounded-xl border border-border/70 p-3"><ConnectGuide mapping={mapping} address={address} /></div> : null}
        {editing ? <MappingEditPanel mapping={mapping} clientAddress={clientAddress} onSaved={onChanged} onClose={() => setEditing(false)} /> : null}
        {showEvents ? <MappingEventsPanel mapping={mapping} isAdmin={isAdmin} onAllowAdded={onChanged} /> : null}

        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={() => setGuide((value) => !value)}><HelpCircle className="h-4 w-4" />{guide ? t("pagesPenetrationPage.hideHowToConnect") : t("pagesPenetrationPage.howToConnect")}</Button>
          {preview && state === "on" ? (
            <Button size="sm" variant="outline" onClick={() => window.open(preview, "_blank", "noopener,noreferrer")}>
              <ExternalLink className="h-4 w-4" />{translate("penetration-page.open")}
            </Button>
          ) : null}
          <Button size="sm" variant="outline" onClick={() => setShowEvents((value) => !value)}>
            <Activity className="h-4 w-4" />{showEvents ? translate("penetration-page.hideLogs") : translate("penetration-page.logs")}
          </Button>
          {isAdmin ? <>
            <Button size="sm" variant="outline" onClick={() => setEditing((value) => !value)}><Pencil className="h-4 w-4" />{translate("penetration-page.edit")}</Button>
            {mapping.expiresAt ? (
              <Button size="sm" variant="outline" loading={busy === "ttl"} onClick={() => void extendTTL()}><Clock className="h-4 w-4" />{translate("penetration-page.n4h")}</Button>
            ) : null}
            <Button size="sm" variant="outline" loading={busy === "test"} onClick={() => void test()}><Zap className="h-4 w-4" />{translate("penetration-page.test")}</Button>
            <Button size="sm" variant="outline" loading={busy === "toggle"} onClick={() => void run("toggle", () => v8Api.updatePortMapping(mapping.id, { enabled: !mapping.enabled }))}>{mapping.enabled ? t("pagesPenetrationPage.disable") : t("pagesPenetrationPage.enable")}</Button>
            <Button size="sm" variant="outline" className="ml-auto text-destructive" loading={busy === "delete"} onClick={() => void confirm(t("pagesPenetrationPage.theMappingIsDeleted", { n: mapping.name }), { title: t("pagesPenetrationPage.deleteTheMapping"), confirmLabel: t("pagesPenetrationPage.delete"), destructive: true }).then((yes) => { if (yes) void run("delete", () => v8Api.deletePortMapping(mapping.id)); })}><Trash2 className="h-4 w-4" />{t("pagesPenetrationPage.delete")}</Button>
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

/** Four steps from "which host" to a verified, ready-to-use mapping (port or domain mode). */
function MappingWizard({ hosts, hostStatuses, clientAddress, address, range, listed, onClose, onCreated }: { hosts: V8Host[]; hostStatuses: Record<string, string>; clientAddress: string; address: string; range: JsonRecord; listed: readonly string[]; onClose: () => void; onCreated: () => void }) {
  const { t, tx } = useI18n();
  const [mode, setMode] = useState<"port" | "domain">("port");
  const [hostId, setHostId] = useState("");
  const [serviceKey, setServiceKey] = useState("");
  const [targetPort, setTargetPort] = useState("");
  const [location, setLocation] = useState<"local" | "lan">("local");
  const [lanAddress, setLanAddress] = useState("");
  const [name, setName] = useState("");
  const [listenPort, setListenPort] = useState("");
  const [domainsText, setDomainsText] = useState("");
  const [targetScheme, setTargetScheme] = useState("http");
  const [skipTlsVerify, setSkipTlsVerify] = useState(false);
  const [authMode, setAuthMode] = useState("none");
  const [basicUser, setBasicUser] = useState("");
  const [basicPass, setBasicPass] = useState("");
  const [access, setAccess] = useState<"me" | "custom" | "anyone">("me");
  const [custom, setCustom] = useState("");
  const [protocol, setProtocol] = useState("tcp");
  const [ttlMinutes, setTtlMinutes] = useState("0");
  const [rateLimitKbps, setRateLimitKbps] = useState("0");
  const [idleTimeoutSec, setIdleTimeoutSec] = useState("0");
  const [maxFlows, setMaxFlows] = useState("0");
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
  const domains = domainsText.split(/[\s,，]+/).map((s) => s.trim()).filter(Boolean);
  const step1 = Boolean(hostId);
  const step2 = step1 && port > 0 && port < 65536 && (location === "local" || /^[0-9a-fA-F.:]+$/.test(targetHost)) && (mode === "port" || domains.length > 0);
  const step3 = step2 && allowFrom.length > 0 && allowFrom.every(Boolean) && (mode === "port" || authMode !== "basic" || (Boolean(basicUser.trim()) && Boolean(basicPass)));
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
      const payload: Record<string, unknown> = {
        hostId,
        mode,
        name: name.trim() || (mode === "domain" ? domains[0] : `${host?.name || ""} ${port}`.trim()),
        targetHost,
        targetPort: port,
        protocol: mode === "domain" ? "tcp" : protocol,
        listenPort: mode === "domain" ? 0 : (listenPort ? Number(listenPort) : 0),
        allowFrom,
        enabled: true,
        ttlMinutes: Number(ttlMinutes) || 0,
        rateLimitKbps: Number(rateLimitKbps) || 0,
        idleTimeoutSec: Number(idleTimeoutSec) || 0,
        maxFlows: Number(maxFlows) || 0,
      };
      if (mode === "domain") {
        payload.domains = domains;
        payload.targetScheme = targetScheme;
        payload.skipTlsVerify = skipTlsVerify;
        payload.authMode = authMode;
        if (authMode === "basic") {
          payload.basicUser = basicUser.trim();
          payload.basicPass = basicPass;
        }
      }
      const response = await v8Api.call("POST", "/api/v8/port-mappings", payload) as unknown as JsonRecord;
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
        <p className="font-medium">{phase === "creating" ? t("pagesPenetrationPage.creatingTheMapping") : t("pagesPenetrationPage.checkingThatThePanel", { via: host?.connectionMode === "agent" ? "Agent" : "SSH", t: `${targetHost}:${port}` })}</p>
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
              <p className="font-semibold">{ok ? t("pagesPenetrationPage.theMappingIsCreated") : t("pagesPenetrationPage.theMappingIsCreated2")}</p>
              <p className="mt-0.5 text-sm text-muted-foreground">{ok ? t("pagesPenetrationPage.connectFromYourComputer") : translate("penetration-page.seeWhichCheckFailed")}</p>
            </div>
          </div>
          <div className="space-y-2 text-sm">
            <p className="flex items-center gap-2">{listening ? <CheckCircle2 className="h-4 w-4 text-success" /> : <XCircle className="h-4 w-4 text-destructive" />}{created.mode === "domain" ? translate("penetration-page.domainRoutingActive", { d: (created.domains || []).join(", ") }) : listening ? t("pagesPenetrationPage.thePanelListensOn", { p: created.listenPort }) : t("pagesPenetrationPage.thePanelCouldNot", { e: created.listenError || "" })}</p>
            {result ? <TestOutcome result={result} tx={tx} /> : null}
          </div>
          {ok ? <div className="rounded-xl border border-border/70 p-4"><p className="mb-2 text-sm font-medium">{t("pagesPenetrationPage.howToConnect")}</p><ConnectGuide mapping={created} address={address} /></div> : null}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => { setPhase("form"); setCreated(null); setResult(null); setServiceKey(""); setTargetPort(""); setName(""); setDomainsText(""); }}>{t("pagesPenetrationPage.createAnother")}</Button>
            <Button onClick={onClose}>{t("pagesPenetrationPage.done")}</Button>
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
            <CardTitle className="flex items-center gap-2 text-base"><Plus className="h-4 w-4" />{translate("penetration-page.newIntranetMapping")}</CardTitle>
            <CardDescription className="mt-1">{translate("penetration-page.supportsPortModeAny")}</CardDescription>
          </div>
          <PlainButton type="button" onClick={onClose} className="rounded p-1 text-muted-foreground hover:bg-muted" aria-label={t("pagesPenetrationPage.close")}><X className="h-4 w-4" /></PlainButton>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="grid gap-2 sm:grid-cols-2">
          <PlainButton
            type="button"
            onClick={() => setMode("port")}
            className={cn("rounded-xl border p-3 text-left transition-colors", mode === "port" ? "border-primary bg-primary/10" : "hover:bg-muted/60")}
          >
            <span className="block text-sm font-medium">{translate("penetration-page.portModeTcpUdp")}</span>
            <span className="block text-xs text-muted-foreground">{translate("penetration-page.allocatesAPanelPort")}</span>
          </PlainButton>
          <PlainButton
            type="button"
            onClick={() => { setMode("domain"); if (!targetPort) { setServiceKey("web"); setTargetPort("80"); } }}
            className={cn("rounded-xl border p-3 text-left transition-colors", mode === "domain" ? "border-primary bg-primary/10" : "hover:bg-muted/60")}
          >
            <span className="block text-sm font-medium">{translate("penetration-page.domainModeHttpHttps")}</span>
            <span className="block text-xs text-muted-foreground">{translate("penetration-page.routesByHostHeader")}</span>
          </PlainButton>
        </div>

        <Step index={1} title={t("pagesPenetrationPage.whichHostRunsThe")} done={step1} active={!step1}>
          <div className="grid gap-2 [grid-template-columns:repeat(auto-fill,minmax(200px,1fr))]">
            {hosts.filter((item) => item.enabled !== false).map((item) => {
              const online = hostStatuses[item.id] === "online";
              return (
                <PlainButton key={item.id} type="button" onClick={() => setHostId(item.id)} className={cn("flex items-center gap-2.5 rounded-lg border px-3 py-2 text-left transition-colors", hostId === item.id ? "border-primary bg-primary/10" : "hover:bg-muted/60")}>
                  <Server className="h-4 w-4 shrink-0 text-muted-foreground" />
                  <span className="min-w-0 flex-1"><span className="block truncate text-sm font-medium">{item.name || item.address}</span><span className="block text-micro text-muted-foreground">{item.connectionMode === "agent" ? t("pagesPenetrationPage.agentTunnel") : t("pagesPenetrationPage.sshForwarding")} · {/windows/i.test(item.os || "") ? "Windows" : "Linux"}</span></span>
                  <span className={cn("h-2 w-2 shrink-0 rounded-full", online ? "bg-success" : hostStatuses[item.id] ? "bg-muted-foreground/40" : "bg-warning")} title={online ? t("pagesPenetrationPage.online") : t("pagesPenetrationPage.offlineOrUnknown")} />
                </PlainButton>
              );
            })}
          </div>
        </Step>

        <Step index={2} title={mode === "domain" ? translate("penetration-page.webTargetBoundDomain") : t("pagesPenetrationPage.whichServiceOnIt")} done={step2} active={step1 && !step2}>
          <div className="space-y-3">
            {mode === "port" ? (
              <div className="grid gap-2 [grid-template-columns:repeat(auto-fill,minmax(150px,1fr))]">
                {SERVICES.map((service) => (
                  <PlainButton key={service.key} type="button" disabled={!step1} onClick={() => chooseService(service)} className={cn("rounded-lg border px-3 py-2 text-left transition-colors disabled:opacity-50", serviceKey === service.key ? "border-primary bg-primary/10" : "hover:bg-muted/60")}>
                    <span className="block text-sm font-medium">{service.label} <span className="font-mono text-xs text-muted-foreground">{service.port}</span></span>
                    <span className="block text-micro text-muted-foreground">{tx(service.hint[0], service.hint[1])}</span>
                  </PlainButton>
                ))}
                <PlainButton type="button" disabled={!step1} onClick={() => chooseService(null)} className={cn("rounded-lg border border-dashed px-3 py-2 text-left transition-colors disabled:opacity-50", serviceKey === "custom" ? "border-primary bg-primary/10" : "hover:bg-muted/60")}>
                  <span className="block text-sm font-medium">{t("pagesPenetrationPage.otherPort")}</span>
                  <span className="block text-micro text-muted-foreground">{t("pagesPenetrationPage.enterThePortYourself")}</span>
                </PlainButton>
              </div>
            ) : null}

            {(serviceKey || mode === "domain") ? (
              <div className="grid gap-3 md:grid-cols-2">
                {mode === "domain" ? (
                  <label className="space-y-1 text-xs md:col-span-2">
                    <span className="font-medium text-muted-foreground">{translate("penetration-page.domainsCommaSeparatedE")}</span>
                    <Input className={`w-auto ${field}`} value={domainsText} onChange={(e) => setDomainsText(e.target.value)} placeholder={`app.${address || "panel.example.com"}`} />
                  </label>
                ) : null}
                <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{t("pagesPenetrationPage.servicePort")}</span><Input className={`w-auto ${field}`} inputMode="numeric" value={targetPort} onChange={(event) => setTargetPort(event.target.value.replace(/\D/g, ""))} placeholder={mode === "domain" ? "3000" : "22"} /></label>
                <div className="space-y-1 text-xs">
                  <span className="font-medium text-muted-foreground">{t("pagesPenetrationPage.theServiceRunsOn")}</span>
                  <div className="flex gap-0.5 rounded-lg bg-muted p-0.5">
                    <PlainButton type="button" onClick={() => setLocation("local")} className={cn("h-8 flex-1 rounded-md text-xs", location === "local" ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{t("pagesPenetrationPage.thisHostItself")}</PlainButton>
                    <PlainButton type="button" onClick={() => setLocation("lan")} className={cn("h-8 flex-1 rounded-md text-xs", location === "lan" ? "bg-card font-medium shadow-elev1" : "text-muted-foreground")}>{t("pagesPenetrationPage.anotherDeviceOnIts")}</PlainButton>
                  </div>
                </div>
                {location === "lan" ? <label className="space-y-1 text-xs md:col-span-2"><span className="font-medium text-muted-foreground">{t("pagesPenetrationPage.thatDeviceSPrivate")}</span><Input className={`w-auto ${field}`} value={lanAddress} onChange={(event) => setLanAddress(event.target.value)} placeholder="192.168.1.20" /></label> : null}
                {mode === "domain" ? (
                  <>
                    <label className="space-y-1 text-xs">
                      <span className="font-medium text-muted-foreground">{translate("penetration-page.targetScheme")}</span>
                      <Select className={`w-auto ${field}`} value={targetScheme} onChange={(e) => setTargetScheme(e.target.value)}>
                        <option value="http">HTTP</option>
                        <option value="https">HTTPS</option>
                      </Select>
                    </label>
                    <label className="space-y-1 text-xs">
                      <span className="font-medium text-muted-foreground">{translate("penetration-page.accessAuth")}</span>
                      <Select className={`w-auto ${field}`} value={authMode} onChange={(e) => setAuthMode(e.target.value)}>
                        <option value="none">{translate("penetration-page.none")}</option>
                        <option value="basic">{translate("penetration-page.httpBasicAuth")}</option>
                      </Select>
                    </label>
                    {authMode === "basic" ? (
                      <>
                        <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{translate("penetration-page.basicUsername")}</span><Input className={`w-auto ${field}`} value={basicUser} onChange={(e) => setBasicUser(e.target.value)} placeholder="ops" /></label>
                        <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{translate("penetration-page.basicPassword")}</span><Input type="password" className={`w-auto ${field}`} value={basicPass} onChange={(e) => setBasicPass(e.target.value)} /></label>
                      </>
                    ) : null}
                    {targetScheme === "https" ? (
                      <label className="flex items-center gap-2 text-xs md:col-span-2">
                        <Checkbox checked={skipTlsVerify} onChange={(e) => setSkipTlsVerify(e.target.checked)} />
                        <span className="text-muted-foreground">{translate("penetration-page.skipSelfSignedUpstream")}</span>
                      </label>
                    ) : null}
                  </>
                ) : null}
              </div>
            ) : null}
          </div>
        </Step>

        <Step index={3} title={translate("penetration-page.whoMayConnectTtl")} done={step3} active={step2 && !step3}>
          <div className="space-y-3">
            <div className="grid gap-2 md:grid-cols-3">
              {([
                ["me", t("pagesPenetrationPage.onlyMe"), translate("penetration-page.yourCurrentPublicIp", { ip: clientAddress || "—" })],
                ["custom", t("pagesPenetrationPage.specificIps"), t("pagesPenetrationPage.allowedIpsOrRanges")],
                ["anyone", t("pagesPenetrationPage.anyone2"), t("pagesPenetrationPage.anyoneWithTheAddress")],
              ] as const).map(([key, label, hint]) => (
                <PlainButton key={key} type="button" disabled={!step2} onClick={() => setAccess(key)} className={cn("rounded-lg border px-3 py-2 text-left transition-colors disabled:opacity-50", access === key ? key === "anyone" ? "border-warning bg-warning/10" : "border-primary bg-primary/10" : "hover:bg-muted/60")}>
                  <span className="block text-sm font-medium">{label}</span>
                  <span className="block text-micro text-muted-foreground">{hint}</span>
                </PlainButton>
              ))}
            </div>
            {access === "custom" ? <Input className={`w-auto ${field}`} value={custom} onChange={(event) => setCustom(event.target.value)} placeholder="1.2.3.4, 10.0.0.0/8" /> : null}
            <div className="grid gap-3 md:grid-cols-2">
              <label className="space-y-1 text-xs">
                <span className="font-medium text-muted-foreground">{translate("penetration-page.autoExpireTtl")}</span>
                <Select className={`w-auto ${field}`} value={ttlMinutes} onChange={(e) => setTtlMinutes(e.target.value)}>
                  <option value="0">{translate("penetration-page.permanent")}</option>
                  <option value="60">{translate("penetration-page.autoDisableAfter1")}</option>
                  <option value="240">{translate("penetration-page.autoDisableAfter4")}</option>
                  <option value="1440">{translate("penetration-page.autoDisableAfter24")}</option>
                  <option value="10080">{translate("penetration-page.autoDisableAfter7")}</option>
                </Select>
              </label>
              <label className="space-y-1 text-xs">
                <span className="font-medium text-muted-foreground">{t("pagesPenetrationPage.name")}</span>
                <Input className={`w-auto ${field}`} value={name} onChange={(event) => setName(event.target.value)} placeholder={t("pagesPenetrationPage.eGHomeNas")} />
              </label>
            </div>
            <PlainButton type="button" className="flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground" onClick={() => setAdvanced((value) => !value)}><ChevronDown className={cn("h-3.5 w-3.5 transition-transform", advanced ? "" : "-rotate-90")} />{translate("penetration-page.advancedPortProtocolRate")}</PlainButton>
            {advanced ? (
              <div className="grid gap-3 md:grid-cols-3">
                {mode === "port" ? (
                  <>
                    <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{t("pagesPenetrationPage.panelPort", { min: String(range.min ?? "—"), max: String(range.max ?? "—") })}</span><Input className={`w-auto ${field}`} inputMode="numeric" placeholder={t("pagesPenetrationPage.emptyAutomatic")} value={listenPort} onChange={(event) => setListenPort(event.target.value.replace(/\D/g, ""))} /></label>
                    <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{t("pagesPenetrationPage.protocol")}</span><Select className={`w-auto ${field}`} value={protocol} onChange={(event) => setProtocol(event.target.value)}><option value="tcp">{t("pagesPenetrationPage.tcpMostServices")}</option><option value="udp" disabled={host?.connectionMode !== "agent"}>{t("pagesPenetrationPage.udpAgentHostsOnly")}</option></Select></label>
                  </>
                ) : null}
                <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{translate("penetration-page.rateLimitKbS")}</span><Input className={`w-auto ${field}`} inputMode="numeric" value={rateLimitKbps} onChange={(e) => setRateLimitKbps(e.target.value.replace(/\D/g, ""))} /></label>
                <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{translate("penetration-page.idleTimeoutSec0")}</span><Input className={`w-auto ${field}`} inputMode="numeric" value={idleTimeoutSec} onChange={(e) => setIdleTimeoutSec(e.target.value.replace(/\D/g, ""))} /></label>
                <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{translate("penetration-page.maxFlows0128")}</span><Input className={`w-auto ${field}`} inputMode="numeric" value={maxFlows} onChange={(e) => setMaxFlows(e.target.value.replace(/\D/g, ""))} /></label>
              </div>
            ) : null}
          </div>
        </Step>

        <Step index={4} title={t("pagesPenetrationPage.createAndVerify")} done={false} active={step3}>
          <div className="space-y-3">
            {step3 ? (
              <div className="flex flex-wrap items-center gap-2 rounded-lg bg-muted/40 px-3 py-2 text-sm">
                <Globe className="h-4 w-4 text-muted-foreground" />
                <span className="font-mono">{mode === "domain" ? domains.join(", ") : `${address}:${listenPort || t("pagesPenetrationPage.auto")}`}</span>
                <ArrowRight className="h-4 w-4 text-muted-foreground" />
                <span>{host?.name || host?.address}</span>
                <ArrowRight className="h-4 w-4 text-muted-foreground" />
                <span className="font-mono">{targetHost}:{port}</span>
              </div>
            ) : <p className="text-xs text-muted-foreground">{t("pagesPenetrationPage.theRouteAppearsHere")}</p>}
            <p className="text-xs text-muted-foreground">{translate("penetration-page.rightAfterCreatingThe")}</p>
            {error ? <p className="text-sm text-destructive">{error}</p> : null}
            <Button disabled={!step3} onClick={() => void submit()}><Zap className="h-4 w-4" />{t("pagesPenetrationPage.createAndVerify")}</Button>
          </div>
        </Step>
      </CardContent>
    </Card>
  );
}

export function PenetrationPage() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { dedupKey: "hosts-list" });
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const fleet = useV8Query((signal) => v8Api.getMonitoringOverview({ signal }), [], { passSignal: true, dedupKey: "dashboard-monitoring-overview", cacheTtlMs: 15_000 });
  const isAdmin = session.data?.user.role === "admin";
  const mappings = useV8Query((signal) => v8Api.listPortMappings({ signal }) as unknown as Promise<JsonRecord>, [], { passSignal: true });
  useTaskPolling({ enabled: true, intervalMs: 5000, onPoll: mappings.reload });
  const [creating, setCreating] = useState(false);
  const [importing, setImporting] = useState(false);
  const [disablingAll, setDisablingAll] = useState(false);
  const [searchText, setSearchText] = useState("");
  const [hostFilter, setHostFilter] = useState("");
  const [statusFilter, setStatusFilter] = useState<"all" | "ready" | "broken" | "disabled" | "domain" | "port">("all");

  const items = useMemo(() => ((mappings.data?.mappings as Mapping[] | undefined) || []), [mappings.data]);
  const listedIds = useMemo(() => items.map((item) => item.id), [items]);
  const closeWizard = useCallback(() => setCreating(false), []);

  // Real-time throughput rate calculation across polls (P2-2)
  const prevSnapRef = useRef<Map<string, { inBytes: number; outBytes: number; ts: number }>>(new Map());
  const [rates, setRates] = useState<Record<string, ThroughputRate>>({});
  useEffect(() => {
    const now = Date.now();
    const nextRates: Record<string, ThroughputRate> = {};
    const nextSnap = new Map<string, { inBytes: number; outBytes: number; ts: number }>();
    for (const item of items) {
      const prev = prevSnapRef.current.get(item.id);
      if (prev && now > prev.ts) {
        const dt = (now - prev.ts) / 1000;
        if (dt > 0.5) {
          nextRates[item.id] = {
            inBps: Math.max(0, (item.bytesIn - prev.inBytes) / dt),
            outBps: Math.max(0, (item.bytesOut - prev.outBytes) / dt),
          };
        }
      }
      nextSnap.set(item.id, { inBytes: item.bytesIn, outBytes: item.bytesOut, ts: now });
    }
    prevSnapRef.current = nextSnap;
    setRates(nextRates);
  }, [items]);

  const filteredItems = useMemo(() => {
    const q = searchText.trim().toLowerCase();
    return items.filter((item) => {
      if (hostFilter && item.hostId !== hostFilter) return false;
      if (statusFilter === "ready" && !(item.enabled && item.listening)) return false;
      if (statusFilter === "broken" && !(item.enabled && !item.listening)) return false;
      if (statusFilter === "disabled" && item.enabled) return false;
      if (statusFilter === "domain" && item.mode !== "domain") return false;
      if (statusFilter === "port" && item.mode === "domain") return false;
      if (q) {
        const hay = [
          item.name,
          item.hostName,
          item.targetHost,
          String(item.targetPort),
          String(item.listenPort || ""),
          ...(item.domains || []),
        ].join(" ").toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [items, hostFilter, statusFilter, searchText]);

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

  async function handleDisableAll() {
    const ok = await confirm(
      translate("penetration-page.immediatelyDisablesAllEnabled"),
      { title: translate("penetration-page.disableAllMappings"), confirmLabel: translate("penetration-page.disableAll"), destructive: true }
    );
    if (!ok) return;
    setDisablingAll(true);
    try {
      const res = await v8Api.call<{ success: boolean; disabled?: number }>("POST", "/api/v8/port-mappings/disable-all", {});
      toast(translate("penetration-page.disabledMappings", { n: res.disabled ?? 0 }));
      mappings.reload();
    } catch (err) {
      toast(t("pagesPenetrationPage.actionFailed"), errorMessage(err, t));
    } finally {
      setDisablingAll(false);
    }
  }

  return (
    <div className="space-y-4">
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-2">
        <div className="grid flex-1 gap-3 [grid-template-columns:repeat(auto-fit,minmax(150px,1fr))]">
          <div className="rounded-xl border bg-card px-4 py-3"><p className="text-xs text-muted-foreground">{t("pagesPenetrationPage.mappings")}</p><p className="text-xl font-semibold tabular-nums">{items.length}</p></div>
          <div className="rounded-xl border bg-card px-4 py-3"><p className="text-xs text-muted-foreground">{t("pagesPenetrationPage.ready")}</p><p className="text-xl font-semibold tabular-nums text-success">{ready}</p></div>
          <div className="rounded-xl border bg-card px-4 py-3"><p className="text-xs text-muted-foreground">{t("pagesPenetrationPage.problems")}</p><p className={cn("text-xl font-semibold tabular-nums", broken ? "text-destructive" : "")}>{broken}</p></div>
          <div className="rounded-xl border bg-card px-4 py-3"><p className="text-xs text-muted-foreground">{t("pagesPenetrationPage.yourPublicIp")}</p><p className="truncate font-mono text-sm font-semibold">{clientAddress || "—"}</p></div>
        </div>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-sm text-muted-foreground">{translate("penetration-page.supportsPortForwardingTcp")}</p>
        <PageActions primary={isAdmin && !creating ? <Button size="sm" onClick={() => setCreating(true)}><Plus className="h-4 w-4" />{translate("penetration-page.newMapping")}</Button> : null}>
          <Button size="sm" variant="outline" loading={mappings.refreshing} onClick={mappings.reload}><RefreshCw className="h-4 w-4" />{t("pagesPenetrationPage.refresh")}</Button>
          {items.length > 0 ? (
            <Button size="sm" variant="outline" onClick={() => exportMappingsToFile(items)}><Download className="h-4 w-4" />{translate("penetration-page.export")}</Button>
          ) : null}
          {isAdmin ? (
            <Button size="sm" variant="outline" onClick={() => setImporting((v) => !v)}><Upload className="h-4 w-4" />{translate("penetration-page.import")}</Button>
          ) : null}
          {isAdmin && ready > 0 ? (
            <Button size="sm" variant="outline" className="text-destructive" loading={disablingAll} onClick={() => void handleDisableAll()}>
              <PowerOff className="h-4 w-4" />{translate("penetration-page.stopAll")}
            </Button>
          ) : null}
        </PageActions>
      </div>

      {items.length > 0 ? (
        <div className="flex flex-wrap items-center gap-2">
          <div className="relative min-w-[200px] flex-1">
            <Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
            <Input
              value={searchText}
              onChange={(e) => setSearchText(e.target.value)}
              placeholder={translate("penetration-page.searchNameHostPort")}
              className="pl-8"
            />
          </div>
          <Select value={hostFilter} onChange={(e) => setHostFilter(e.target.value)} className="w-44">
            <option value="">{translate("penetration-page.allHosts")}</option>
            {allHosts.map((h) => (
              <option key={h.id} value={h.id}>{h.name || h.address}</option>
            ))}
          </Select>
          <Select value={statusFilter} onChange={(e) => setStatusFilter(e.target.value as typeof statusFilter)} className="w-40">
            <option value="all">{translate("penetration-page.allStatuses")}</option>
            <option value="ready">{translate("penetration-page.ready")}</option>
            <option value="broken">{translate("penetration-page.problems")}</option>
            <option value="disabled">{t("pagesPenetrationPage.disabled")}</option>
            <option value="port">{translate("penetration-page.portMode")}</option>
            <option value="domain">{translate("penetration-page.domainMode")}</option>
          </Select>
        </div>
      ) : null}

      {isAdmin && importing ? <ImportMappingsPanel onImported={mappings.reload} onClose={() => setImporting(false)} /> : null}
      {isAdmin && creating ? <MappingWizard hosts={allHosts} hostStatuses={hostStatuses} clientAddress={clientAddress} address={address} range={range} listed={listedIds} onClose={closeWizard} onCreated={mappings.reload} /> : null}
      {mappings.error ? <ErrorNotice error={mappings.error} onRetry={mappings.reload} compact /> : null}
      {!mappings.loading && !items.length && !creating ? (
        <Card><CardContent className="flex flex-col items-center gap-3 py-12 text-center">
          <Globe className="h-8 w-8 text-muted-foreground" />
          <p className="font-medium">{translate("penetration-page.noIntranetMappingsYet")}</p>
          <p className="max-w-md text-sm text-muted-foreground">{translate("penetration-page.wantToReachSsh")}</p>
          {isAdmin ? <Button onClick={() => setCreating(true)}><Plus className="h-4 w-4" />{translate("penetration-page.newMapping")}</Button> : null}
        </CardContent></Card>
      ) : null}
      <div className="grid gap-3 xl:grid-cols-2">
        {filteredItems.map((item) => (
          <MappingCard
            key={item.id}
            mapping={item}
            address={address}
            clientAddress={clientAddress}
            rate={rates[item.id]}
            isAdmin={isAdmin}
            onChanged={mappings.reload}
          />
        ))}
      </div>
    </div>
  );
}
