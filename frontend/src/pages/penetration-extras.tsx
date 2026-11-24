import { useEffect, useState } from "react";
import { Ban, Check, Copy, Loader2, Plus, RefreshCw, Save, ShieldAlert, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { copyText as copyToClipboard } from "@/lib/clipboard";
import { formatTimestamp } from "@/lib/formatters";

export interface Mapping {
  id: string;
  hostId: string;
  hostName: string;
  connectionMode: string;
  name: string;
  mode?: string;
  domains?: string[];
  targetScheme?: string;
  preserveHost?: boolean;
  skipTlsVerify?: boolean;
  authMode?: string;
  basicUser?: string;
  hasBasicAuth?: boolean;
  targetHost: string;
  targetPort: number;
  protocol?: string;
  listenPort: number;
  allowFrom: string[];
  enabled: boolean;
  expiresAt?: string;
  rateLimitKbps?: number;
  idleTimeoutSec?: number;
  maxFlows?: number;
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

export interface TestResult {
  ok: boolean;
  latencyMs: number;
  banner?: string;
  error?: string;
  transport: string;
  firewallHint?: string;
}

export interface MappingEvent {
  time: string;
  clientIp: string;
  action: "accepted" | "rejected" | "error" | "expired" | string;
  detail?: string;
}

export interface ThroughputRate {
  inBps: number;
  outBps: number;
}

export function formatRate(bps: number): string {
  if (!bps || bps < 1) return "0 B/s";
  if (bps < 1024) return `${Math.round(bps)} B/s`;
  if (bps < 1024 * 1024) return `${(bps / 1024).toFixed(1)} KB/s`;
  return `${(bps / (1024 * 1024)).toFixed(2)} MB/s`;
}

export function formatRemainingTTL(expiresAt?: string, isEn?: boolean): string {
  if (!expiresAt) return "";
  const ms = new Date(expiresAt).getTime() - Date.now();
  if (Number.isNaN(ms)) return "";
  if (ms <= 0) return isEn ? "Expired" : "已过期";
  const mins = Math.ceil(ms / 60_000);
  if (mins < 60) return isEn ? `${mins}m left` : `剩余 ${mins} 分钟`;
  const hrs = Math.floor(mins / 60);
  const remMins = mins % 60;
  if (hrs < 24) return isEn ? `${hrs}h ${remMins}m left` : `剩余 ${hrs} 小时 ${remMins} 分`;
  const days = Math.floor(hrs / 24);
  return isEn ? `${days}d ${hrs % 24}h left` : `剩余 ${days} 天 ${hrs % 24} 小时`;
}

export function buildWildcardNginxSnippet(panelDomain: string): string {
  const host = (panelDomain || "panel.example.com").replace(/^https?:\/\//, "").split(":")[0];
  return `server {
    listen 80;
    server_name *.${host};

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 3600s;
    }
}`;
}

export function exportMappingsToFile(items: Mapping[]) {
  const payload = items.map((m) => ({
    hostId: m.hostId,
    name: m.name,
    mode: m.mode || "port",
    domains: m.domains || [],
    targetScheme: m.targetScheme || "http",
    targetHost: m.targetHost,
    targetPort: m.targetPort,
    protocol: m.protocol || "tcp",
    listenPort: m.listenPort || 0,
    allowFrom: m.allowFrom,
    rateLimitKbps: m.rateLimitKbps || 0,
    idleTimeoutSec: m.idleTimeoutSec || 0,
    maxFlows: m.maxFlows || 0,
  }));
  const blob = new Blob([JSON.stringify(payload, null, 2)], { type: "application/json;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = `intranet-mappings-${new Date().toISOString().slice(0, 10)}.json`;
  a.click();
  URL.revokeObjectURL(url);
}

export function MappingEditPanel({
  mapping,
  clientAddress,
  onSaved,
  onClose,
}: {
  mapping: Mapping;
  clientAddress: string;
  onSaved: () => void;
  onClose: () => void;
}) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [name, setName] = useState(mapping.name);
  const [allowText, setAllowText] = useState(mapping.allowFrom.join(", "));
  const [targetHost, setTargetHost] = useState(mapping.targetHost);
  const [targetPort, setTargetPort] = useState(String(mapping.targetPort));
  const [ttlChoice, setTtlChoice] = useState("keep");
  const [rateKbps, setRateKbps] = useState(String(mapping.rateLimitKbps || 0));
  const [idleSec, setIdleSec] = useState(String(mapping.idleTimeoutSec || 0));
  const [maxFlows, setMaxFlows] = useState(String(mapping.maxFlows || 0));
  const [domainsText, setDomainsText] = useState((mapping.domains || []).join(", "));
  const [targetScheme, setTargetScheme] = useState(mapping.targetScheme || "http");
  const [skipTls, setSkipTls] = useState(Boolean(mapping.skipTlsVerify));
  const [authMode, setAuthMode] = useState(mapping.authMode || "none");
  const [basicUser, setBasicUser] = useState(mapping.basicUser || "");
  const [basicPass, setBasicPass] = useState("");
  const [saving, setSaving] = useState(false);

  async function save() {
    const allowFrom = allowText.split(/[\s,，]+/).map((s) => s.trim()).filter(Boolean);
    if (!allowFrom.length) {
      toast(tx("来源白名单不能为空", "Allowlist cannot be empty"));
      return;
    }
    const body: Record<string, unknown> = {
      name: name.trim(),
      targetHost: targetHost.trim(),
      targetPort: Number(targetPort),
      allowFrom,
      rateLimitKbps: Math.max(0, Number(rateKbps) || 0),
      idleTimeoutSec: Math.max(0, Number(idleSec) || 0),
      maxFlows: Math.max(0, Number(maxFlows) || 0),
    };
    if (ttlChoice !== "keep") {
      body.ttlMinutes = Number(ttlChoice);
    }
    if (mapping.mode === "domain") {
      body.domains = domainsText.split(/[\s,，]+/).map((s) => s.trim()).filter(Boolean);
      body.targetScheme = targetScheme;
      body.skipTlsVerify = skipTls;
      body.authMode = authMode;
      if (authMode === "basic") {
        body.basicUser = basicUser.trim();
        if (basicPass) body.basicPass = basicPass;
      }
    }
    setSaving(true);
    try {
      await v8Api.call("PATCH", `/api/v8/port-mappings/${encodeURIComponent(mapping.id)}`, body);
      toast(tx("映射配置已热更新", "Mapping updated"));
      onSaved();
      onClose();
    } catch (err) {
      toast(tx("保存失败", "Save failed"), errorMessage(err, t));
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="space-y-3 rounded-xl border border-primary/30 bg-muted/20 p-3 text-xs">
      <div className="flex items-center justify-between">
        <span className="font-medium text-foreground">{tx("热编辑映射（无需重建端口）", "Edit mapping (hot-reload)")}</span>
        <PlainButton type="button" onClick={onClose} className="rounded p-1 text-muted-foreground hover:bg-muted">
          <X className="h-3.5 w-3.5" />
        </PlainButton>
      </div>
      <div className="grid gap-2.5 sm:grid-cols-2">
        <label className="space-y-1">
          <span className="text-muted-foreground">{tx("名称", "Name")}</span>
          <Input value={name} onChange={(e) => setName(e.target.value)} />
        </label>
        <label className="space-y-1">
          <span className="text-muted-foreground">{tx("有效期 (TTL)", "Expiry (TTL)")}</span>
          <Select value={ttlChoice} onChange={(e) => setTtlChoice(e.target.value)}>
            <option value="keep">{tx("保持当前有效期", "Keep current")}</option>
            <option value="0">{tx("永久（不自动过期）", "Permanent")}</option>
            <option value="60">{tx("1 小时后自动停用", "1 hour")}</option>
            <option value="240">{tx("4 小时后自动停用", "4 hours")}</option>
            <option value="1440">{tx("24 小时后自动停用", "24 hours")}</option>
            <option value="10080">{tx("7 天后自动停用", "7 days")}</option>
          </Select>
        </label>
        <label className="space-y-1 sm:col-span-2">
          <div className="flex items-center justify-between">
            <span className="text-muted-foreground">{tx("允许来源 IP / CIDR（逗号分隔）", "Allowed IPs / CIDRs")}</span>
            {clientAddress ? (
              <PlainButton
                type="button"
                className="text-micro text-primary hover:underline"
                onClick={() => setAllowText(clientAddress)}
              >
                {tx("设为当前 IP ({ip})", "Use my IP ({ip})", { ip: clientAddress })}
              </PlainButton>
            ) : null}
          </div>
          <Input value={allowText} onChange={(e) => setAllowText(e.target.value)} placeholder="1.2.3.4, 10.0.0.0/8" />
        </label>
        <label className="space-y-1">
          <span className="text-muted-foreground">{tx("目标主机", "Target host")}</span>
          <Input value={targetHost} onChange={(e) => setTargetHost(e.target.value)} />
        </label>
        <label className="space-y-1">
          <span className="text-muted-foreground">{tx("目标端口", "Target port")}</span>
          <Input inputMode="numeric" value={targetPort} onChange={(e) => setTargetPort(e.target.value.replace(/\D/g, ""))} />
        </label>
        <label className="space-y-1">
          <span className="text-muted-foreground">{tx("限速 (KB/s, 0=不限)", "Rate limit (KB/s, 0=none)")}</span>
          <Input inputMode="numeric" value={rateKbps} onChange={(e) => setRateKbps(e.target.value.replace(/\D/g, ""))} />
        </label>
        <label className="space-y-1">
          <span className="text-muted-foreground">{tx("空闲超时 (秒, 0=默认300)", "Idle timeout (sec, 0=300)")}</span>
          <Input inputMode="numeric" value={idleSec} onChange={(e) => setIdleSec(e.target.value.replace(/\D/g, ""))} />
        </label>
        <label className="space-y-1">
          <span className="text-muted-foreground">{tx("最大并发连接 (0=默认128)", "Max flows (0=128)")}</span>
          <Input inputMode="numeric" value={maxFlows} onChange={(e) => setMaxFlows(e.target.value.replace(/\D/g, ""))} />
        </label>
      </div>

      {mapping.mode === "domain" ? (
        <div className="grid gap-2.5 border-t pt-2.5 sm:grid-cols-2">
          <label className="space-y-1 sm:col-span-2">
            <span className="text-muted-foreground">{tx("绑定域名（逗号分隔）", "Bound domains")}</span>
            <Input value={domainsText} onChange={(e) => setDomainsText(e.target.value)} placeholder="blog.panel.example.com" />
          </label>
          <label className="space-y-1">
            <span className="text-muted-foreground">{tx("上游协议", "Target scheme")}</span>
            <Select value={targetScheme} onChange={(e) => setTargetScheme(e.target.value)}>
              <option value="http">HTTP</option>
              <option value="https">HTTPS</option>
            </Select>
          </label>
          <label className="space-y-1">
            <span className="text-muted-foreground">{tx("访问鉴权", "Access auth")}</span>
            <Select value={authMode} onChange={(e) => setAuthMode(e.target.value)}>
              <option value="none">{tx("无额外鉴权", "None")}</option>
              <option value="basic">{tx("HTTP Basic 账密", "HTTP Basic auth")}</option>
            </Select>
          </label>
          {authMode === "basic" ? (
            <>
              <label className="space-y-1">
                <span className="text-muted-foreground">{tx("Basic 用户名", "Basic username")}</span>
                <Input value={basicUser} onChange={(e) => setBasicUser(e.target.value)} />
              </label>
              <label className="space-y-1">
                <span className="text-muted-foreground">{tx("Basic 密码（留空保持不变）", "Basic password (empty = keep)")}</span>
                <Input type="password" value={basicPass} onChange={(e) => setBasicPass(e.target.value)} />
              </label>
            </>
          ) : null}
          {targetScheme === "https" ? (
            <label className="flex items-center gap-2 sm:col-span-2">
              <Checkbox checked={skipTls} onChange={(e) => setSkipTls(e.target.checked)} />
              <span className="text-muted-foreground">{tx("跳过内网自签名证书校验", "Skip upstream self-signed TLS verification")}</span>
            </label>
          ) : null}
        </div>
      ) : null}

      <div className="flex justify-end gap-2 pt-1">
        <Button size="sm" variant="outline" onClick={onClose}>{tx("取消", "Cancel")}</Button>
        <Button size="sm" loading={saving} onClick={() => void save()}>
          <Save className="h-3.5 w-3.5" />
          {tx("保存生效", "Save")}
        </Button>
      </div>
    </div>
  );
}

export function MappingEventsPanel({
  mapping,
  isAdmin,
  onAllowAdded,
}: {
  mapping: Mapping;
  isAdmin: boolean;
  onAllowAdded: () => void;
}) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [events, setEvents] = useState<MappingEvent[]>([]);
  const [loading, setLoading] = useState(true);
  const [busyKey, setBusyKey] = useState("");

  async function load() {
    setLoading(true);
    try {
      const res = await v8Api.call<{ success: boolean; events?: MappingEvent[] }>(
        "GET",
        `/api/v8/port-mappings/${encodeURIComponent(mapping.id)}/events`
      );
      setEvents(Array.isArray(res.events) ? res.events : []);
    } catch (err) {
      toast(tx("加载日志失败", "Failed to load events"), errorMessage(err, t));
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mapping.id]);

  async function allowIP(ip: string) {
    if (!ip || mapping.allowFrom.includes(ip)) return;
    setBusyKey(`allow:${ip}`);
    try {
      await v8Api.call("PATCH", `/api/v8/port-mappings/${encodeURIComponent(mapping.id)}`, {
        allowFrom: [...mapping.allowFrom, ip],
      });
      toast(tx("已将 {ip} 加入白名单", "Added {ip} to allowlist", { ip }));
      onAllowAdded();
    } catch (err) {
      toast(tx("加白失败", "Allow failed"), errorMessage(err, t));
    } finally {
      setBusyKey("");
    }
  }

  async function banIP(ip: string) {
    setBusyKey(`ban:${ip}`);
    try {
      await v8Api.call("POST", "/api/v8/security/fleet-bans", {
        ip,
        reason: `Port mapping ${mapping.name} rejected source`,
        ttlHours: 24,
      });
      toast(tx("已联动安全中心全舰队封禁 {ip}", "Banned {ip} across fleet", { ip }));
    } catch (err) {
      toast(tx("封禁失败", "Fleet ban failed"), errorMessage(err, t));
    } finally {
      setBusyKey("");
    }
  }

  return (
    <div className="space-y-2 rounded-xl border border-border/70 bg-muted/20 p-3 text-xs">
      <div className="flex items-center justify-between">
        <span className="font-medium">{tx("最近连接与拦截审计（最多 50 条）", "Recent connections & rejections (last 50)")}</span>
        <Button size="sm" variant="ghost" className="h-7 px-2" onClick={() => void load()}>
          <RefreshCw className="h-3.5 w-3.5" />
        </Button>
      </div>
      {loading ? (
        <div className="py-4 text-center"><Loader2 className="mx-auto h-4 w-4 animate-spin" /></div>
      ) : events.length === 0 ? (
        <p className="text-muted-foreground">{tx("暂无连接或拦截记录。", "No events recorded yet.")}</p>
      ) : (
        <div className="max-h-56 space-y-1.5 overflow-y-auto pr-1">
          {events.map((ev, idx) => (
            <div key={`${ev.time}-${idx}`} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border bg-card px-2.5 py-1.5">
              <div className="flex flex-wrap items-center gap-1.5">
                <Badge variant={ev.action === "rejected" || ev.action === "error" ? "danger" : ev.action === "expired" ? "warning" : "secondary"}>
                  {ev.action}
                </Badge>
                <span className="font-mono font-medium">{ev.clientIp || "—"}</span>
                {ev.detail ? <span className="text-muted-foreground">{ev.detail}</span> : null}
              </div>
              <div className="flex items-center gap-1.5">
                <span className="text-micro text-muted-foreground">{formatTimestamp(ev.time)}</span>
                {isAdmin && ev.action === "rejected" && ev.clientIp && ev.clientIp !== "system" ? (
                  <>
                    <PlainButton
                      type="button"
                      disabled={busyKey === `allow:${ev.clientIp}`}
                      className="rounded border px-1.5 py-0.5 text-micro text-primary hover:bg-primary/10"
                      onClick={() => void allowIP(ev.clientIp)}
                    >
                      <Plus className="mr-0.5 inline h-3 w-3" />{tx("加白", "Allow")}
                    </PlainButton>
                    <PlainButton
                      type="button"
                      disabled={busyKey === `ban:${ev.clientIp}`}
                      className="rounded border border-destructive/40 px-1.5 py-0.5 text-micro text-destructive hover:bg-destructive/10"
                      onClick={() => void banIP(ev.clientIp)}
                    >
                      <Ban className="mr-0.5 inline h-3 w-3" />{tx("全舰队封禁", "Fleet ban")}
                    </PlainButton>
                  </>
                ) : null}
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

export function ImportMappingsPanel({
  onImported,
  onClose,
}: {
  onImported: () => void;
  onClose: () => void;
}) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [raw, setRaw] = useState("");
  const [busy, setBusy] = useState(false);

  async function runImport() {
    let parsed: unknown;
    try {
      parsed = JSON.parse(raw);
    } catch {
      toast(tx("JSON 格式无效", "Invalid JSON"));
      return;
    }
    if (!Array.isArray(parsed) || parsed.length === 0) {
      toast(tx("请粘贴非空的映射数组 JSON", "Paste a non-empty JSON array of mappings"));
      return;
    }
    setBusy(true);
    let ok = 0;
    let fail = 0;
    for (const item of parsed) {
      try {
        await v8Api.call("POST", "/api/v8/port-mappings", item);
        ok++;
      } catch {
        fail++;
      }
    }
    setBusy(false);
    toast(
      tx("导入完成：成功 {ok} 条，失败 {fail} 条", "Import finished: {ok} created, {fail} failed", { ok, fail })
    );
    if (ok > 0) onImported();
    if (fail === 0) onClose();
  }

  return (
    <div className="space-y-3 rounded-xl border bg-card p-4 text-xs">
      <div className="flex items-center justify-between">
        <span className="font-medium text-sm">{tx("批量导入映射规则 (JSON)", "Import mappings (JSON)")}</span>
        <PlainButton type="button" onClick={onClose} className="rounded p-1 text-muted-foreground hover:bg-muted">
          <X className="h-4 w-4" />
        </PlainButton>
      </div>
      <Textarea
        rows={6}
        value={raw}
        onChange={(e) => setRaw(e.target.value)}
        placeholder={tx("粘贴由“导出 JSON”生成的映射规则数组…", "Paste exported mapping JSON array...")}
        className="font-mono text-xs"
      />
      <div className="flex justify-end gap-2">
        <Button size="sm" variant="outline" onClick={onClose}>{tx("取消", "Cancel")}</Button>
        <Button size="sm" loading={busy} onClick={() => void runImport()}>
          <Check className="h-3.5 w-3.5" />
          {tx("开始导入", "Import")}
        </Button>
      </div>
    </div>
  );
}

export function NginxWildcardBox({ panelDomain }: { panelDomain: string }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const snippet = buildWildcardNginxSnippet(panelDomain);
  return (
    <div className="space-y-2 rounded-xl border border-border/70 bg-muted/30 p-3 text-xs">
      <div className="flex items-center justify-between gap-2">
        <span className="flex items-center gap-1.5 font-medium">
          <ShieldAlert className="h-3.5 w-3.5 text-primary" />
          {tx("OpenResty / Nginx 通配符反代配置（80/443 免端口访问）", "OpenResty / Nginx wildcard proxy snippet (portless 80/443)")}
        </span>
        <Button
          size="sm"
          variant="outline"
          className="h-7 px-2 text-xs"
          onClick={() => {
            void copyToClipboard(snippet);
            toast(tx("已复制反代配置", "Snippet copied"));
          }}
        >
          <Copy className="mr-1 h-3 w-3" />
          {tx("复制配置", "Copy")}
        </Button>
      </div>
      <pre className="overflow-x-auto rounded-lg bg-background p-2.5 font-mono text-micro text-muted-foreground">{snippet}</pre>
    </div>
  );
}
