import { LoadingState } from "@/components/ui/states";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { hostDisplayName } from "@/lib/host-name";
import { useEffect, useState } from "react";
import { Check, ChevronDown, Copy, History, KeyRound, Loader2, Plug, Plus, RefreshCw, Save, ShieldCheck, SlidersHorizontal, Trash2, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { LoadFailed } from "@/components/load-failed";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n, listSep } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { copyText } from "@/lib/clipboard";
import { cn } from "@/lib/utils";
import { panelOrigin } from "@/lib/desktop";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/mcp-access";

type Policy = { hosts?: string[]; clusters?: string[]; projects?: string[]; tools?: string[]; allowedIps?: string[]; ratePerMinute?: number; approval?: boolean };
type Token = Policy & { id: string; name: string; username?: string; scope: string; prefix: string; createdAt: string; expiresAt?: string; lastUsedAt?: string };
type Server = { id: string; name: string; url: string; enabled: boolean; allowChanges: boolean; headerNames: string[]; toolCount: number; lastError?: string; serverName?: string; toolNames?: string[]; checkedAt?: string };
type Draft = { id?: string; name: string; url: string; enabled: boolean; allowChanges: boolean; headers: Array<{ name: string; value: string; stored: boolean }> };
type HostRow = { id: string; name?: string; address?: string };
type ClusterRow = { id: string; name: string };
export type CallStats = {
  since?: string; calls: number; failed: number; limited: number; denied: number;
  tools: Array<{ tool: string; calls: number; failed: number; avgMs: number; maxMs: number }>;
  tokens: Array<{ token: string; calls: number; failed: number; limited: number; denied: number }>;
  reasons: Array<{ reason: string; count: number; tools: string[] }>;
};

/** "12%" of a part, or "—" when there is nothing to divide. */
export function percent(part: number, whole: number) {
  return whole > 0 ? `${Math.round((part / whole) * 100)}%` : "—";
}

/** Success rate, slowest tools and the commonest failures of the recent calls. */
function CallStatsView({ stats }: { stats: CallStats }) {
  const { t } = useI18n();
  const seconds = (ms: number) => ms >= 1000 ? `${(ms / 1000).toFixed(1)}s` : `${ms}ms`;
  return (
    <div className="space-y-3">
      <div className="grid gap-2 text-xs [grid-template-columns:repeat(auto-fit,minmax(120px,1fr))]">
        <div className="rounded-lg border p-2"><p className="text-muted-foreground">{t("mcpAccess.calls")}</p><p className="text-base font-semibold tabular-nums">{stats.calls}</p></div>
        <div className="rounded-lg border p-2"><p className="text-muted-foreground">{t("mcpAccess.successRate")}</p><p className="text-base font-semibold tabular-nums">{percent(stats.calls - stats.failed, stats.calls)}</p></div>
        <div className="rounded-lg border p-2"><p className="text-muted-foreground">{t("mcpAccess.failed")}</p><p className={cn("text-base font-semibold tabular-nums", stats.failed && "text-destructive")}>{stats.failed}</p></div>
        <div className="rounded-lg border p-2"><p className="text-muted-foreground">{t("mcpAccess.rateLimitedRefused")}</p><p className={cn("text-base font-semibold tabular-nums", (stats.limited || stats.denied) && "text-warning")}>{stats.limited} / {stats.denied}</p></div>
      </div>
      {stats.since && <p className="text-micro text-muted-foreground">{t("mcpAccess.coversRecentCallsSince", { since: formatTimestamp(stats.since) })}</p>}
      <div className="grid gap-3 lg:grid-cols-2">
        {stats.tools.length > 0 && <div className="overflow-x-auto">
          <Table dense>
            <TableHeader><TableRow><TableHead>{t("mcpAccess.tool")}</TableHead><TableHead>{t("mcpAccess.calls2")}</TableHead><TableHead>{t("mcpAccess.failureRate")}</TableHead><TableHead>{t("mcpAccess.average")}</TableHead><TableHead>{t("mcpAccess.longest")}</TableHead></TableRow></TableHeader>
            <TableBody>{stats.tools.slice(0, 12).map((tool) => <TableRow key={tool.tool}><TableCell className="font-mono">{tool.tool}</TableCell><TableCell className="tabular-nums">{tool.calls}</TableCell><TableCell className={cn("tabular-nums", tool.failed && "text-destructive")}>{percent(tool.failed, tool.calls)}</TableCell><TableCell className="tabular-nums">{seconds(tool.avgMs)}</TableCell><TableCell className="tabular-nums">{seconds(tool.maxMs)}</TableCell></TableRow>)}</TableBody>
          </Table>
        </div>}
        <div className="space-y-3">
          {stats.reasons.length > 0 && <div className="rounded-lg border p-2">
            <p className="mb-1 text-xs font-medium">{t("mcpAccess.commonestFailures")}</p>
            <ul className="space-y-1 text-xs">{stats.reasons.map((reason) => <li key={reason.reason} className="flex gap-2"><span className="w-8 shrink-0 text-right tabular-nums text-destructive">{reason.count}×</span><span className="min-w-0 flex-1 break-words">{reason.reason === "unrecorded" ? t("mcpAccess.reasonNotRecordedAn") : reason.reason}<span className="ml-1 font-mono text-muted-foreground">{reason.tools.join(", ")}</span></span></li>)}</ul>
          </div>}
          {stats.tokens.length > 1 && <div className="rounded-lg border p-2">
            <p className="mb-1 text-xs font-medium">{t("mcpAccess.byToken")}</p>
            <ul className="space-y-0.5 text-xs">{stats.tokens.map((token) => <li key={token.token} className="flex justify-between gap-2"><span className="truncate">{token.token}</span><span className="shrink-0 tabular-nums text-muted-foreground">{t("mcpAccess.callsFailed", { calls: token.calls, failed: token.failed })}{token.limited ? t("mcpAccess.limited", { n: token.limited }) : ""}{token.denied ? t("mcpAccess.refused", { n: token.denied }) : ""}</span></li>)}</ul>
          </div>}
        </div>
      </div>
    </div>
  );
}

type Call = { id: string; action: string; tool: string; hostId?: string; outcome: string; message?: string; elapsedMs?: number; createdAt: string };
type Approval = { id: string; tokenName: string; username?: string; tool: string; arguments: Record<string, unknown>; summary?: string; risk: string; hostIds?: string[]; status: string; result?: unknown; error?: string; createdAt: string; decidedBy?: string };

const field = "h-9 rounded-lg border bg-background px-2.5 text-sm";
const DAY = 24 * 60 * 60 * 1000;

function splitList(value: string) {
  return value.split(/[\s,，;；]+/).map((item) => item.trim()).filter(Boolean);
}

/** Days until a token expires (negative once expired), or null. */
function daysLeft(token: Token) {
  return token.expiresAt ? Math.ceil((new Date(token.expiresAt).getTime() - Date.now()) / DAY) : null;
}

/** The restrictions of a token: hosts, tools, addresses, rate, approval. */
function PolicyEditor({ value, onChange, hosts, clusters, operate }: { value: Policy; onChange: (value: Policy) => void; hosts: HostRow[]; clusters: ClusterRow[]; operate: boolean }) {
  const { t } = useI18n();
  const [tools, setTools] = useState((value.tools || []).join(", "));
  const [ips, setIps] = useState((value.allowedIps || []).join(", "));
  const [projects, setProjects] = useState((value.projects || []).join(", "));
  const chosen = new Set(value.hosts || []);
  const chosenClusters = new Set(value.clusters || []);
  return (
    <div className="space-y-3 rounded-lg border border-border/70 bg-muted/20 p-3 text-sm">
      <div>
        <p className="font-medium">{t("mcpAccess.hosts")}</p>
        <p className="text-xs text-muted-foreground">{t("mcpAccess.noneTickedMeansEvery")}</p>
        <div className="mt-1.5 flex flex-wrap gap-1.5">
          {hosts.map((host) => (
            <label key={host.id} className={cn("inline-flex cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-xs", chosen.has(host.id) ? "border-primary/40 bg-primary/10" : "border-border/70 text-muted-foreground")}>
              <Checkbox className="h-3 w-3" checked={chosen.has(host.id)} onChange={() => { const next = new Set(chosen); if (next.has(host.id)) next.delete(host.id); else next.add(host.id); onChange({ ...value, hosts: [...next] }); }} />
              {host.name || host.address || host.id}
            </label>
          ))}
        </div>
      </div>
      {clusters.length > 0 && (
        <div>
          <p className="font-medium">{t("mcpAccess.k8sClustersAndProjects")}</p>
          <p className="text-xs text-muted-foreground">{t("mcpAccess.withClustersTickedOr")}</p>
          <div className="mt-1.5 flex flex-wrap gap-1.5">
            {clusters.map((cluster) => (
              <label key={cluster.id} className={cn("inline-flex cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-xs", chosenClusters.has(cluster.id) ? "border-primary/40 bg-primary/10" : "border-border/70 text-muted-foreground")}>
                <Checkbox className="h-3 w-3" checked={chosenClusters.has(cluster.id)} onChange={() => { const next = new Set(chosenClusters); if (next.has(cluster.id)) next.delete(cluster.id); else next.add(cluster.id); onChange({ ...value, clusters: [...next] }); }} />
                {cluster.name || cluster.id}
              </label>
            ))}
          </div>
          <Input className={cn(field, "mt-1.5 w-full font-mono text-xs")} value={projects} onChange={(event) => { setProjects(event.target.value); onChange({ ...value, projects: splitList(event.target.value) }); }} placeholder={t("mcpAccess.projectsNamespacesCommaSeparated")} />
        </div>
      )}
      <label className="block">
        <span className="font-medium">{t("mcpAccess.tools")}</span>
        <span className="block text-xs text-muted-foreground">{t("mcpAccess.toolNamesSeparatedBy")}</span>
        <Input className={cn(field, "mt-1 w-full font-mono text-xs")} value={tools} onChange={(event) => { setTools(event.target.value); onChange({ ...value, tools: splitList(event.target.value) }); }} placeholder="host_metrics, host_service_logs" />
      </label>
      <label className="block">
        <span className="font-medium">{t("mcpAccess.allowedAddresses")}</span>
        <span className="block text-xs text-muted-foreground">{t("mcpAccess.ipsOrCidrRanges")}</span>
        <Input className={cn(field, "mt-1 w-full font-mono text-xs")} value={ips} onChange={(event) => { setIps(event.target.value); onChange({ ...value, allowedIps: splitList(event.target.value) }); }} placeholder="203.0.113.5, 10.0.0.0/8" />
      </label>
      <div className="flex flex-wrap items-center gap-4">
        <label className="flex items-center gap-2">
          <span className="font-medium">{t("mcpAccess.rateLimit")}</span>
          <Input type="number" min={1} max={1000} className={cn(field, "h-8 w-20")} value={value.ratePerMinute || ""} placeholder="60" onChange={(event) => onChange({ ...value, ratePerMinute: Number(event.target.value) || 0 })} />
          <span className="text-xs text-muted-foreground">{t("mcpAccess.perMinute")}</span>
        </label>
        {operate && (
          <label className="flex items-center gap-2">
            <Checkbox checked={Boolean(value.approval)} onChange={(event) => onChange({ ...value, approval: event.target.checked })} />
            <span className="font-medium">{t("mcpAccess.changesNeedApprovalIn")}</span>
          </label>
        )}
      </div>
      {operate && value.approval && <p className="text-xs text-muted-foreground">{t("mcpAccess.changesFromTheExternal")}</p>}
    </div>
  );
}

function policyBadges(token: Token, tx: (zh: string, en: string, values?: Record<string, string | number>) => string) {
  const badges: string[] = [];
  if (token.hosts?.length) badges.push(tx("{n} 台主机", "{n} hosts", { n: token.hosts.length }));
  if (token.clusters?.length || token.projects?.length) badges.push(tx("限 K8s：{n} 个集群", "K8s only: {n} clusters", { n: token.clusters?.length || 0 }));
  if (token.tools?.length) badges.push(tx("{n} 个工具", "{n} tools", { n: token.tools.length }));
  if (token.allowedIps?.length) badges.push(tx("限来源地址", "Address-limited"));
  badges.push(tx("{n} 次/分", "{n}/min", { n: token.ratePerMinute || 60 }));
  if (token.approval) badges.push(tx("修改需批准", "Changes need approval"));
  return badges;
}

/** Changes external clients asked for under tokens that need approval. */
export function MCPApprovals() {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const approvals = useV8Query("mcp-approvals", () => v8Api.call<{ approvals: Approval[] }>("GET", "/api/v8/mcp/approvals"), [], { retry: 0 });
  const hosts = useV8Query("mcp-hosts", () => v8Api.call<{ hosts: HostRow[] }>("GET", "/api/v8/hosts"), [], { retry: 0 });
  const hostNames = Object.fromEntries((hosts.data?.hosts || []).map((host) => [host.id, host.name || host.id]));
  const rows = approvals.data?.approvals || [];
  const pending = rows.filter((item) => item.status === "pending" || item.status === "running");
  useEffect(() => {
    if (!pending.length) return;
    const timer = window.setInterval(() => approvals.reload(), 8000);
    return () => window.clearInterval(timer);
    // Poll only while something is waiting or running.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pending.length]);
  async function decide(item: Approval, approve: boolean) {
    try {
      await v8Api.call("POST", `/api/v8/mcp/approvals/${encodeURIComponent(item.id)}`, { approve });
      toast(approve ? t("mcpAccess.approvedRunning") : t("mcpAccess.rejected"));
    } catch (error) {
      toast(t("mcpAccess.failed2"), errorMessage(error, t));
    }
    approvals.reload();
  }
  const statusLabel: Record<string, [string, string]> = {
    pending: ["待批准", "Pending"], running: ["执行中", "Running"], done: ["已执行", "Done"], failed: ["执行失败", "Failed"], rejected: ["已拒绝", "Rejected"], expired: ["已过期", "Expired"],
  };
  const statusVariant: Record<string, "warning" | "secondary" | "success" | "danger"> = { pending: "warning", done: "success", failed: "danger" };
  return (
    <div className="space-y-2">
      <div className="flex items-center gap-2">
        <p className="flex items-center gap-1.5 text-sm font-medium"><ShieldCheck className="h-4 w-4 text-primary" />{pending.length ? t("mcpAccess.pendingApproval") : t("mcpAccess.approvalHistory")}</p>
        {pending.length > 0 && <Badge variant="warning">{pending.length}</Badge>}
        <Button size="icon" variant="ghost" className="ml-auto h-7 w-7" onClick={() => approvals.reload()} aria-label={t("mcpAccess.refresh")}><RefreshCw className="h-3.5 w-3.5" /></Button>
      </div>
      {approvals.error && !rows.length ? <LoadFailed error={approvals.error} onRetry={approvals.reload} /> : !rows.length ? <p className="text-xs text-muted-foreground">{t("mcpAccess.nothingToApproveL3")}</p> : (
        <div className="divide-y rounded-lg border">
          {rows.slice(0, 30).map((item) => {
            const [zh, en] = statusLabel[item.status] || [item.status, item.status];
            const variant = statusVariant[item.status] || "secondary";
            return (
              <div key={item.id} className="space-y-1 px-3 py-2 text-sm">
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant={variant}>{tx(zh, en)}</Badge>
                  <code className="font-mono text-xs">{item.tool}</code>
                  {item.risk === "L3" && <Badge variant="danger">{t("mcpAccess.l3")}</Badge>}
                  <span className="text-xs text-muted-foreground">{t("mcpAccess.token")} {item.tokenName}{item.hostIds?.length ? ` · ${item.hostIds.map((id) => hostNames[id] || id).join(", ")}` : ""} · {formatTimestamp(item.createdAt)}{item.decidedBy ? ` · ${t("mcpAccess.by")} ${item.decidedBy}` : ""}</span>
                  {item.status === "pending" && (
                    <span className="ml-auto flex gap-1.5">
                      <Button size="sm" onClick={() => void decide(item, true)}><Check className="h-3.5 w-3.5" />{t("mcpAccess.approve")}</Button>
                      <Button size="sm" variant="outline" onClick={() => void decide(item, false)}><X className="h-3.5 w-3.5" />{t("mcpAccess.reject")}</Button>
                    </span>
                  )}
                </div>
                <pre className="max-h-40 overflow-auto whitespace-pre-wrap break-words rounded bg-muted/40 p-2 font-mono text-micro">{item.summary || JSON.stringify(item.arguments, null, 2)}</pre>
                {item.error && <p className="text-xs text-destructive">{item.error}</p>}
                {item.status === "done" && item.result !== undefined && <pre className="max-h-32 overflow-auto whitespace-pre-wrap break-words rounded bg-success/5 p-2 font-mono text-micro text-muted-foreground">{typeof item.result === "string" ? item.result : JSON.stringify(item.result, null, 2)}</pre>}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}

/** Recent MCP tool calls (all tokens, or one). */
export function MCPCalls({ tokenId, tokenName, onClear }: { tokenId?: string; tokenName?: string; onClear: () => void }) {
  const { t } = useI18n();
  const calls = useV8Query(`mcp-calls:${tokenId || ""}`, () => v8Api.call<{ calls: Call[]; stats?: CallStats }>("GET", `/api/v8/mcp/calls${tokenId ? `?tokenId=${encodeURIComponent(tokenId)}` : ""}`), [tokenId], { retry: 0 });
  const hosts = useV8Query("mcp-hosts", () => v8Api.call<{ hosts: HostRow[] }>("GET", "/api/v8/hosts"), [], { retry: 0 });
  const hostName = (id: string) => hostDisplayName(id, hosts.data?.hosts, t);
  const rows = calls.data?.calls || [];
  return (
    <div className="space-y-2">
      <div className="flex items-center gap-2">
        <p className="flex items-center gap-1.5 text-sm font-medium"><History className="h-4 w-4 text-primary" />{tokenName ? t("mcpAccess.callsBy", { name: tokenName }) : t("mcpAccess.recentCalls")}</p>
        {tokenId && <Button size="sm" variant="ghost" className="h-7 text-xs" onClick={onClear}>{t("mcpAccess.showAll")}</Button>}
        <Button size="icon" variant="ghost" className="ml-auto h-7 w-7" onClick={() => calls.reload()} aria-label={t("mcpAccess.refresh")}><RefreshCw className="h-3.5 w-3.5" /></Button>
      </div>
      {calls.data?.stats && (calls.data.stats.calls > 0 || calls.data.stats.limited > 0 || calls.data.stats.denied > 0) && <CallStatsView stats={calls.data.stats} />}
      {calls.loading && !rows.length ? <LoadingState className="py-4" /> : calls.error && !rows.length ? <LoadFailed error={calls.error} onRetry={calls.reload} /> : !rows.length ? <p className="text-xs text-muted-foreground">{t("mcpAccess.noCallsYet")}</p> : (
        <div className="max-h-[60vh] overflow-y-auto rounded-lg border">
          <Table wrapper={{ className: "overflow-visible rounded-none border-0" }} dense>
            <TableHeader className="sticky top-0 bg-card"><TableRow><TableHead>{t("mcpAccess.time")}</TableHead><TableHead>{t("mcpAccess.tool")}</TableHead><TableHead>{t("mcpAccess.host")}</TableHead><TableHead>{t("mcpAccess.outcome")}</TableHead><TableHead>{t("mcpAccess.took")}</TableHead><TableHead>{t("mcpAccess.source")}</TableHead></TableRow></TableHeader>
            <TableBody>
              {rows.map((call) => (
                <TableRow key={call.id}>
                  <TableCell className="whitespace-nowrap">{formatTimestamp(call.createdAt)}</TableCell>
                  <TableCell className="font-mono">{call.action === "mcp.server.denied" ? t("mcpAccess.addressRefused") : call.action === "mcp.server.limited" ? t("mcpAccess.rateLimited") : call.tool}</TableCell>
                  <TableCell className="max-w-[8rem] truncate" title={call.hostId}>{call.hostId ? hostName(call.hostId) : "—"}</TableCell>
                  <TableCell><Badge variant={call.outcome === "success" ? "success" : "danger"}>{call.outcome === "success" ? t("mcpAccess.ok") : t("mcpAccess.failed")}</Badge></TableCell>
                  <TableCell className="tabular-nums">{call.elapsedMs ? `${(call.elapsedMs / 1000).toFixed(1)}s` : "—"}</TableCell>
                  <TableCell className="max-w-[12rem] truncate text-muted-foreground" title={call.message}>{call.message?.replace(/^MCP token /, "").replace(/\s*\[[^\]]{8,}\]/i, "")}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  );
}

/** The panel's own MCP endpoint (tokens for external clients). */
type ClientKey = "claude-code" | "cursor" | "vscode" | "claude-desktop";

/** How to connect each common client. The first three speak HTTP themselves;
 * Claude Desktop goes through the mcp-remote bridge. */
function clientConfig(client: ClientKey, endpoint: string, token: string) {
  const headers = { Authorization: `Bearer ${token}` };
  switch (client) {
    case "claude-code":
      return { where: "", text: `claude mcp add --transport http server-panel ${endpoint} --header "Authorization: Bearer ${token}"` };
    case "cursor":
      return { where: "~/.cursor/mcp.json", text: JSON.stringify({ mcpServers: { "server-panel": { url: endpoint, headers } } }, null, 2) };
    case "vscode":
      return { where: ".vscode/mcp.json", text: JSON.stringify({ servers: { "server-panel": { type: "http", url: endpoint, headers } } }, null, 2) };
    default:
      return { where: "claude_desktop_config.json", text: JSON.stringify({ mcpServers: { "server-panel": { command: "npx", args: ["-y", "mcp-remote", endpoint, ...(endpoint.startsWith("http://") ? ["--allow-http"] : []), "--header", `Authorization: Bearer ${token}`] } } }, null, 2) };
  }
}

/** Calls the endpoint the way a client would: initialize, then list the tools. */
async function testConnection(endpoint: string, token: string) {
  const call = async (id: number, method: string, params: unknown) => {
    const response = await fetch(endpoint, { method: "POST", credentials: "omit", headers: { "Content-Type": "application/json", Accept: "application/json, text/event-stream", Authorization: `Bearer ${token}` }, body: JSON.stringify({ jsonrpc: "2.0", id, method, params }) });
    if (!response.ok) throw new Error(`HTTP ${response.status}`);
    const payload = (await response.json()) as { result?: Record<string, unknown>; error?: { message?: string } };
    if (payload.error) throw new Error(payload.error.message || method);
    return payload.result || {};
  };
  const init = await call(1, "initialize", { protocolVersion: "2025-03-26", capabilities: {}, clientInfo: { name: "server-panel-test", version: "1" } });
  const tools = await call(2, "tools/list", {});
  return { version: String(init.protocolVersion || ""), tools: Array.isArray(tools.tools) ? tools.tools.length : 0 };
}

export function MCPAccessTokens({ onShowCalls }: { onShowCalls?: (token: { id: string; name: string }) => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const tokens = useV8Query("mcp-tokens", () => v8Api.call<{ tokens: Token[]; endpoint: string }>("GET", "/api/v8/mcp/tokens"), [], { retry: 0 });
  const hosts = useV8Query("mcp-hosts", () => v8Api.call<{ hosts: HostRow[] }>("GET", "/api/v8/hosts"), [], { retry: 0 });
  const clusters = useV8Query("mcp-clusters", () => v8Api.call<{ clusters: ClusterRow[] }>("GET", "/api/v8/k8s/clusters"), [], { retry: 0 });
  const [name, setName] = useState("");
  const [scope, setScope] = useState("read");
  const [days, setDays] = useState("90");
  const [policy, setPolicy] = useState<Policy>({ approval: true });
  const [advanced, setAdvanced] = useState(false);
  const [secret, setSecret] = useState("");
  const [copied, setCopied] = useState("");
  const [editing, setEditing] = useState<{ id: string; policy: Policy } | null>(null);
  const [client, setClient] = useState<ClientKey>("claude-code");
  const [testState, setTestState] = useState<{ running?: boolean; ok?: boolean; message?: string }>({});
  const endpoint = `${panelOrigin()}${tokens.data?.endpoint || "/mcp"}`;
  const hostRows = hosts.data?.hosts || [];
  const clusterRows = clusters.data?.clusters || [];
  async function create() {
    try {
      const response = await v8Api.call<{ secret: string }>("POST", "/api/v8/mcp/tokens", { name: name.trim(), scope, days: Number(days || 0), ...policy, approval: scope === "operate" && Boolean(policy.approval) });
      setSecret(response.secret);
      setTestState({});
      setName("");
      setPolicy({ approval: true });
      setAdvanced(false);
      tokens.reload();
    } catch (error) {
      toast(t("mcpAccess.createFailed"), errorMessage(error, t));
    }
  }
  async function savePolicy() {
    if (!editing) return;
    try {
      await v8Api.call("PATCH", `/api/v8/mcp/tokens/${encodeURIComponent(editing.id)}`, editing.policy);
      toast(t("mcpAccess.restrictionsSaved"));
      setEditing(null);
      tokens.reload();
    } catch (error) {
      toast(t("mcpAccess.saveFailed"), errorMessage(error, t));
    }
  }
  async function remove(token: Token) {
    if (!(await confirm(t("mcpAccess.revokeClientsUsingIt", { name: token.name }), { destructive: true, confirmLabel: t("mcpAccess.revoke") }))) return;
    await v8Api.call("DELETE", `/api/v8/mcp/tokens/${encodeURIComponent(token.id)}`).catch((error) => toast(t("mcpAccess.revokeFailed"), errorMessage(error, t)));
    tokens.reload();
  }
  async function copy(value: string, key: string) {
    await copyText(value).catch(() => undefined);
    setCopied(key);
    window.setTimeout(() => setCopied(""), 1500);
  }
  async function runTest() {
    setTestState({ running: true });
    try {
      const result = await testConnection(endpoint, secret);
      setTestState({ ok: true, message: t("mcpAccess.connectedProtocolToolsAvailable", { version: result.version, count: result.tools }) });
    } catch (error) {
      setTestState({ ok: false, message: t("mcpAccess.connectionFailed", { reason: error instanceof Error ? error.message : String(error) }) });
    }
  }
  const config = clientConfig(client, endpoint, secret || t("mcpAccess.token2"));
  const clients: Array<[ClientKey, string]> = [["claude-code", "Claude Code"], ["cursor", "Cursor"], ["vscode", "VS Code"], ["claude-desktop", "Claude Desktop"]];
  const rows = tokens.data?.tokens || [];
  const expiring = rows.filter((token) => { const left = daysLeft(token); return left !== null && left <= 7; });
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base"><KeyRound className="h-4 w-4 text-primary" />{t("mcpAccess.letExternalAiUse")}</CardTitle>
        <CardDescription>{t("mcpAccess.createATokenAnd")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="flex items-center gap-2 rounded-lg bg-muted/50 px-3 py-2 text-sm">
          <span className="text-muted-foreground">{t("mcpAccess.endpoint")}</span>
          <code className="flex-1 truncate font-mono text-xs">{endpoint}</code>
          <Button size="icon" variant="ghost" className="h-7 w-7" onClick={() => void copy(endpoint, "endpoint")} aria-label={t("mcpAccess.copy")}>{copied === "endpoint" ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}</Button>
        </div>
        {expiring.length > 0 && (
          <p className="rounded-lg border border-warning/40 bg-warning/5 px-3 py-2 text-xs">{t("mcpAccess.tokensHaveExpiredOr", { n: expiring.length, names: expiring.map((token) => token.name).join(listSep()) })}</p>
        )}
        <div className="space-y-2">
          <div className="flex flex-wrap items-center gap-2">
            <Input className={cn(field, "min-w-0 flex-1")} placeholder={t("mcpAccess.tokenNameEG")} value={name} onChange={(event) => setName(event.target.value)} />
            <Select className={`w-auto ${field}`} value={scope} onChange={(event) => setScope(event.target.value)}>
              <option value="read">{t("mcpAccess.readOnly")}</option>
              <option value="operate">{t("mcpAccess.operateL2")}</option>
            </Select>
            <Select className={`w-auto ${field}`} value={days} onChange={(event) => setDays(event.target.value)}>
              <option value="30">{t("mcpAccess.n30Days")}</option>
              <option value="90">{t("mcpAccess.n90Days")}</option>
              <option value="365">{t("mcpAccess.n1Year")}</option>
              <option value="0">{t("mcpAccess.noExpiry")}</option>
            </Select>
            <Button variant="outline" onClick={() => setAdvanced((value) => !value)}><SlidersHorizontal className="h-4 w-4" />{t("mcpAccess.restrictions")}<ChevronDown className={cn("h-3.5 w-3.5 transition-transform", advanced && "rotate-180")} /></Button>
            <Button onClick={() => void create()} disabled={!name.trim()}><Plus className="h-4 w-4" />{t("mcpAccess.createToken")}</Button>
          </div>
          {advanced && <PolicyEditor value={policy} onChange={setPolicy} hosts={hostRows} clusters={clusterRows} operate={scope === "operate"} />}
        </div>
        {secret && (
          <div className="space-y-2 rounded-lg border border-warning/50 bg-warning/5 p-3 text-sm">
            <p className="font-medium">{t("mcpAccess.thisTokenIsShown")}</p>
            <div className="flex items-center gap-2">
              <code className="flex-1 break-all rounded bg-background px-2 py-1 font-mono text-xs">{secret}</code>
              <Button size="sm" variant="outline" onClick={() => void copy(secret, "secret")}>{copied === "secret" ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}{t("mcpAccess.copy")}</Button>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Button size="sm" variant="outline" disabled={testState.running} onClick={() => void runTest()}>{testState.running ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Plug className="h-3.5 w-3.5" />}{t("mcpAccess.testConnection")}</Button>
              {testState.message && <span className={cn("text-xs", testState.ok ? "text-success" : "text-destructive")}>{testState.message}</span>}
              <Button size="sm" variant="ghost" className="ml-auto" onClick={() => { setSecret(""); setTestState({}); }}>{t("mcpAccess.iSavedIt")}</Button>
            </div>
          </div>
        )}
        <div className="space-y-2 rounded-lg border p-3">
          <div className="flex flex-wrap items-center gap-1">
            <span className="mr-1 text-xs text-muted-foreground">{t("mcpAccess.clientSetup")}</span>
            {clients.map(([key, label]) => (
              <PlainButton key={key} type="button" aria-pressed={client === key} onClick={() => setClient(key)} className={cn("rounded-md px-2 py-1 text-xs transition-colors", client === key ? "bg-primary/10 font-medium text-primary" : "text-muted-foreground hover:bg-muted")}>{label}</PlainButton>
            ))}
            <Button size="sm" variant="ghost" className="ml-auto h-7 px-2 text-xs" onClick={() => void copy(config.text, "config")}>{copied === "config" ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}{t("mcpAccess.copy")}</Button>
          </div>
          {config.where && <p className="text-micro text-muted-foreground">{t("mcpAccess.goesIn", { file: config.where })}</p>}
          <pre className="max-h-56 overflow-auto rounded bg-muted/40 p-2 font-mono text-micro leading-5">{config.text}</pre>
          {!secret && <p className="text-micro text-muted-foreground">{t("mcpAccess.theTokenIsFilled")}</p>}
        </div>
        <div className="divide-y rounded-lg border">
          {tokens.loading && !tokens.data ? <div className="p-3"><Loader2 className="h-4 w-4 animate-spin" /></div> : null}
          {tokens.error && !tokens.data ? <LoadFailed error={tokens.error} onRetry={tokens.reload} /> : null}
          {rows.length === 0 && !tokens.loading && !tokens.error ? <p className="p-3 text-sm text-muted-foreground">{t("mcpAccess.noTokensYet")}</p> : null}
          {rows.map((token) => {
            const left = daysLeft(token);
            return (
              <div key={token.id} className="space-y-2 px-3 py-2 text-sm">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{token.name}</span>
                  <Badge variant={token.scope === "operate" ? "warning" : "secondary"}>{token.scope === "operate" ? t("mcpAccess.operate") : t("mcpAccess.read")}</Badge>
                  {left !== null && left <= 0 && <Badge variant="danger">{t("mcpAccess.expired")}</Badge>}
                  {left !== null && left > 0 && left <= 7 && <Badge variant="warning">{t("mcpAccess.expiresInDays", { n: left })}</Badge>}
                  {policyBadges(token, tx).map((badge) => <span key={badge} className="rounded-full bg-muted px-2 py-0.5 text-micro text-muted-foreground">{badge}</span>)}
                  <code className="font-mono text-xs text-muted-foreground">{token.prefix}…</code>
                  <span className="ml-auto flex gap-1">
                    <Button size="sm" variant="ghost" onClick={() => onShowCalls?.({ id: token.id, name: token.name })}><History className="h-3.5 w-3.5" />{t("mcpAccess.calls3")}</Button>
                    <Button size="sm" variant="ghost" onClick={() => setEditing(editing?.id === token.id ? null : { id: token.id, policy: { hosts: token.hosts, clusters: token.clusters, projects: token.projects, tools: token.tools, allowedIps: token.allowedIps, ratePerMinute: token.ratePerMinute, approval: token.approval } })}><SlidersHorizontal className="h-3.5 w-3.5" />{t("mcpAccess.restrictions")}</Button>
                    <Button size="sm" variant="ghost" className="text-destructive" onClick={() => void remove(token)}><Trash2 className="h-3.5 w-3.5" />{t("mcpAccess.revoke")}</Button>
                  </span>
                </div>
                <p className="text-xs text-muted-foreground">{token.username} · {t("mcpAccess.lastUsed")} {token.lastUsedAt ? formatTimestamp(token.lastUsedAt) : t("mcpAccess.never")}{token.expiresAt ? ` · ${t("mcpAccess.expires")} ${formatTimestamp(token.expiresAt)}` : ` · ${t("mcpAccess.noExpiry")}`}</p>
                {editing?.id === token.id && (
                  <div className="space-y-2">
                    <PolicyEditor value={editing.policy} onChange={(next) => setEditing({ id: token.id, policy: next })} hosts={hostRows} clusters={clusterRows} operate={token.scope === "operate"} />
                    <div className="flex justify-end gap-2">
                      <Button size="sm" variant="outline" onClick={() => setEditing(null)}>{t("mcpAccess.cancel")}</Button>
                      <Button size="sm" onClick={() => void savePolicy()}><Save className="h-3.5 w-3.5" />{t("mcpAccess.saveRestrictions")}</Button>
                    </div>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      </CardContent>
    </Card>
  );
}

/** External MCP servers whose tools the panel's AI may use. */
export function MCPExternalServers() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const servers = useV8Query("mcp-servers", () => v8Api.call<{ servers: Server[] }>("GET", "/api/v8/mcp/servers"), [], { retry: 0 });
  const [draft, setDraft] = useState<Draft | null>(null);
  const [busy, setBusy] = useState("");
  function edit(server?: Server) {
    setDraft(server ? { id: server.id, name: server.name, url: server.url, enabled: server.enabled, allowChanges: server.allowChanges, headers: server.headerNames.map((name) => ({ name, value: "", stored: true })) } : { name: "", url: "", enabled: true, allowChanges: false, headers: [{ name: "Authorization", value: "", stored: false }] });
  }
  async function save() {
    if (!draft) return;
    setBusy("save");
    try {
      const headers: Record<string, string> = {};
      const keep: string[] = [];
      for (const header of draft.headers) {
        if (!header.name.trim()) continue;
        if (header.value) headers[header.name.trim()] = header.value;
        else if (header.stored) keep.push(header.name.trim());
      }
      const body = { name: draft.name, url: draft.url, enabled: draft.enabled, allowChanges: draft.allowChanges, headers, keepHeaders: keep };
      const response = await v8Api.call<{ server: Server }>(draft.id ? "PUT" : "POST", draft.id ? `/api/v8/mcp/servers/${encodeURIComponent(draft.id)}` : "/api/v8/mcp/servers", body);
      setDraft(null);
      await test(response.server.id);
    } catch (error) {
      toast(t("mcpAccess.saveFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
      servers.reload();
    }
  }
  async function test(id: string) {
    setBusy(id);
    try {
      const response = await v8Api.call<{ server: Server; error?: string }>("POST", `/api/v8/mcp/servers/${encodeURIComponent(id)}/test`);
      if (response.error) toast(t("mcpAccess.connectionFailed2"), response.error);
      else toast(t("mcpAccess.connected"), t("mcpAccess.toolsFound", { n: response.server.toolNames?.length || 0 }));
    } catch (error) {
      toast(t("mcpAccess.connectionFailed2"), errorMessage(error, t));
    } finally {
      setBusy("");
      servers.reload();
    }
  }
  async function remove(server: Server) {
    if (!(await confirm(t("mcpAccess.deleteMcpServer", { name: server.name }), { destructive: true, confirmLabel: t("mcpAccess.delete") }))) return;
    await v8Api.call("DELETE", `/api/v8/mcp/servers/${encodeURIComponent(server.id)}`).catch((error) => toast(t("mcpAccess.deleteFailed"), errorMessage(error, t)));
    servers.reload();
  }
  const rows = servers.data?.servers || [];
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div>
            <CardTitle className="flex items-center gap-2 text-base"><Plug className="h-4 w-4 text-primary" />{t("mcpAccess.giveTheAiExternal")}</CardTitle>
            <CardDescription>{t("mcpAccess.connectExternalMcpServers")}</CardDescription>
          </div>
          <Button size="sm" onClick={() => edit()}><Plus className="h-4 w-4" />{t("mcpAccess.addServer")}</Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        {draft && (
          <div className="space-y-2 rounded-xl border p-3">
            <div className="flex flex-wrap gap-2">
              <Input className={`w-auto ${cn(field, "w-40")}`} placeholder={t("mcpAccess.name")} value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} />
              <Input className={cn(field, "min-w-0 flex-1")} placeholder="https://example.com/mcp" value={draft.url} onChange={(event) => setDraft({ ...draft, url: event.target.value })} />
            </div>
            {draft.headers.map((header, index) => (
              <div key={index} className="flex gap-2">
                <Input className={`w-auto ${cn(field, "w-44")}`} placeholder={t("mcpAccess.header")} value={header.name} onChange={(event) => setDraft({ ...draft, headers: draft.headers.map((item, other) => (other === index ? { ...item, name: event.target.value } : item)) })} />
                <Input type="password" autoComplete="off" className={cn(field, "min-w-0 flex-1")} placeholder={header.stored ? t("mcpAccess.savedLeaveBlankTo") : t("mcpAccess.valueEGBearer")} value={header.value} onChange={(event) => setDraft({ ...draft, headers: draft.headers.map((item, other) => (other === index ? { ...item, value: event.target.value } : item)) })} />
                <Button size="icon" variant="ghost" className="h-9 w-9" onClick={() => setDraft({ ...draft, headers: draft.headers.filter((_, other) => other !== index) })} aria-label={t("mcpAccess.remove")}><Trash2 className="h-3.5 w-3.5" /></Button>
              </div>
            ))}
            <div className="flex flex-wrap items-center gap-4 text-sm">
              <Button size="sm" variant="ghost" onClick={() => setDraft({ ...draft, headers: [...draft.headers, { name: "", value: "", stored: false }] })}><Plus className="h-3.5 w-3.5" />{t("mcpAccess.header")}</Button>
              <label className="flex items-center gap-1.5"><Checkbox checked={draft.enabled} onChange={(event) => setDraft({ ...draft, enabled: event.target.checked })} />{t("mcpAccess.enabled")}</label>
              <label className="flex items-center gap-1.5"><Checkbox checked={draft.allowChanges} onChange={(event) => setDraft({ ...draft, allowChanges: event.target.checked })} />{t("mcpAccess.allowNonReadOnly")}</label>
              <span className="ml-auto flex gap-2">
                <Button size="sm" variant="outline" onClick={() => setDraft(null)}>{t("mcpAccess.cancel")}</Button>
                <Button size="sm" onClick={() => void save()} disabled={busy === "save" || !draft.name.trim() || !draft.url.trim()}>{busy === "save" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Save className="h-3.5 w-3.5" />}{t("mcpAccess.saveAndTest")}</Button>
              </span>
            </div>
          </div>
        )}
        {servers.loading && !servers.data ? <LoadingState className="py-4" /> : null}
        {servers.error && !servers.data ? <LoadFailed error={servers.error} onRetry={servers.reload} /> : null}
        {rows.length === 0 && !servers.loading && !servers.error && !draft ? <p className="text-sm text-muted-foreground">{t("mcpAccess.noExternalMcpServers")}</p> : null}
        {rows.map((server) => (
          <div key={server.id} className="rounded-xl border p-3 text-sm">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium">{server.name}</span>
              {!server.enabled ? <Badge variant="secondary">{t("mcpAccess.disabled")}</Badge> : server.lastError ? <Badge variant="danger">{t("mcpAccess.failing")}</Badge> : <Badge variant="success">{t("mcpAccess.tools2", { n: server.toolCount })}</Badge>}
              {server.allowChanges && <Badge variant="warning">{t("mcpAccess.changesAllowed")}</Badge>}
              <code className="truncate font-mono text-xs text-muted-foreground">{server.url}</code>
              <span className="ml-auto flex gap-1">
                <Button size="sm" variant="ghost" onClick={() => void test(server.id)} disabled={busy === server.id}>{busy === server.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}{t("mcpAccess.test")}</Button>
                <Button size="sm" variant="ghost" onClick={() => edit(server)}>{t("mcpAccess.edit")}</Button>
                <Button size="sm" variant="ghost" className="text-destructive" onClick={() => void remove(server)}><Trash2 className="h-3.5 w-3.5" /></Button>
              </span>
            </div>
            {server.lastError && <p className="mt-1 text-xs text-destructive">{server.lastError}</p>}
            {server.toolNames?.length ? <p className="mt-1 text-xs text-muted-foreground">{server.serverName ? `${server.serverName} · ` : ""}{server.toolNames.join(", ")}</p> : null}
          </div>
        ))}
      </CardContent>
    </Card>
  );
}
