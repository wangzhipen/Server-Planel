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
  const { tx } = useI18n();
  const seconds = (ms: number) => ms >= 1000 ? `${(ms / 1000).toFixed(1)}s` : `${ms}ms`;
  return (
    <div className="space-y-3">
      <div className="grid gap-2 text-xs [grid-template-columns:repeat(auto-fit,minmax(120px,1fr))]">
        <div className="rounded-lg border p-2"><p className="text-muted-foreground">{tx("调用", "Calls")}</p><p className="text-base font-semibold tabular-nums">{stats.calls}</p></div>
        <div className="rounded-lg border p-2"><p className="text-muted-foreground">{tx("成功率", "Success rate")}</p><p className="text-base font-semibold tabular-nums">{percent(stats.calls - stats.failed, stats.calls)}</p></div>
        <div className="rounded-lg border p-2"><p className="text-muted-foreground">{tx("失败", "Failed")}</p><p className={cn("text-base font-semibold tabular-nums", stats.failed && "text-destructive")}>{stats.failed}</p></div>
        <div className="rounded-lg border p-2"><p className="text-muted-foreground">{tx("被限速 / 来源被拒", "Rate-limited / refused")}</p><p className={cn("text-base font-semibold tabular-nums", (stats.limited || stats.denied) && "text-warning")}>{stats.limited} / {stats.denied}</p></div>
      </div>
      {stats.since && <p className="text-micro text-muted-foreground">{tx("统计范围：{since} 以来最近的调用（限速每个令牌每分钟最多记一次）", "Covers recent calls since {since} (rate limiting is logged at most once a minute per token)", { since: formatTimestamp(stats.since) })}</p>}
      <div className="grid gap-3 lg:grid-cols-2">
        {stats.tools.length > 0 && <div className="overflow-x-auto">
          <Table dense>
            <TableHeader><TableRow><TableHead>{tx("工具", "Tool")}</TableHead><TableHead>{tx("次数", "Calls")}</TableHead><TableHead>{tx("失败率", "Failure rate")}</TableHead><TableHead>{tx("平均", "Average")}</TableHead><TableHead>{tx("最长", "Longest")}</TableHead></TableRow></TableHeader>
            <TableBody>{stats.tools.slice(0, 12).map((tool) => <TableRow key={tool.tool}><TableCell className="font-mono">{tool.tool}</TableCell><TableCell className="tabular-nums">{tool.calls}</TableCell><TableCell className={cn("tabular-nums", tool.failed && "text-destructive")}>{percent(tool.failed, tool.calls)}</TableCell><TableCell className="tabular-nums">{seconds(tool.avgMs)}</TableCell><TableCell className="tabular-nums">{seconds(tool.maxMs)}</TableCell></TableRow>)}</TableBody>
          </Table>
        </div>}
        <div className="space-y-3">
          {stats.reasons.length > 0 && <div className="rounded-lg border p-2">
            <p className="mb-1 text-xs font-medium">{tx("常见失败原因", "Commonest failures")}</p>
            <ul className="space-y-1 text-xs">{stats.reasons.map((reason) => <li key={reason.reason} className="flex gap-2"><span className="w-8 shrink-0 text-right tabular-nums text-destructive">{reason.count}×</span><span className="min-w-0 flex-1 break-words">{reason.reason === "unrecorded" ? tx("（未记录原因，较早的调用）", "(reason not recorded; an older call)") : reason.reason}<span className="ml-1 font-mono text-muted-foreground">{reason.tools.join(", ")}</span></span></li>)}</ul>
          </div>}
          {stats.tokens.length > 1 && <div className="rounded-lg border p-2">
            <p className="mb-1 text-xs font-medium">{tx("按令牌", "By token")}</p>
            <ul className="space-y-0.5 text-xs">{stats.tokens.map((token) => <li key={token.token} className="flex justify-between gap-2"><span className="truncate">{token.token}</span><span className="shrink-0 tabular-nums text-muted-foreground">{tx("{calls} 次 · 失败 {failed}", "{calls} calls · {failed} failed", { calls: token.calls, failed: token.failed })}{token.limited ? tx(" · 限速 {n}", " · limited {n}", { n: token.limited }) : ""}{token.denied ? tx(" · 被拒 {n}", " · refused {n}", { n: token.denied }) : ""}</span></li>)}</ul>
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
  const { tx } = useI18n();
  const [tools, setTools] = useState((value.tools || []).join(", "));
  const [ips, setIps] = useState((value.allowedIps || []).join(", "));
  const [projects, setProjects] = useState((value.projects || []).join(", "));
  const chosen = new Set(value.hosts || []);
  const chosenClusters = new Set(value.clusters || []);
  return (
    <div className="space-y-3 rounded-lg border border-border/70 bg-muted/20 p-3 text-sm">
      <div>
        <p className="font-medium">{tx("可访问的主机", "Hosts")}</p>
        <p className="text-xs text-muted-foreground">{tx("不选表示全部主机；选了之后，只列出针对单台主机的工具，全局查看类工具也会隐藏。", "None ticked means every host; with any ticked, only per-host tools are offered and fleet-wide views are hidden.")}</p>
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
          <p className="font-medium">{tx("K8s 集群与项目", "K8s clusters and projects")}</p>
          <p className="text-xs text-muted-foreground">{tx("选了集群或填了项目后，令牌只能使用 K8s 工具，且只能访问这些集群和项目（命名空间）；只读令牌在集群里以只读身份访问。", "With clusters ticked or projects set, the token may use only the K8s tools, for those clusters and projects (namespaces); a read-only token acts as read-only in the cluster.")}</p>
          <div className="mt-1.5 flex flex-wrap gap-1.5">
            {clusters.map((cluster) => (
              <label key={cluster.id} className={cn("inline-flex cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-xs", chosenClusters.has(cluster.id) ? "border-primary/40 bg-primary/10" : "border-border/70 text-muted-foreground")}>
                <Checkbox className="h-3 w-3" checked={chosenClusters.has(cluster.id)} onChange={() => { const next = new Set(chosenClusters); if (next.has(cluster.id)) next.delete(cluster.id); else next.add(cluster.id); onChange({ ...value, clusters: [...next] }); }} />
                {cluster.name || cluster.id}
              </label>
            ))}
          </div>
          <Input className={cn(field, "mt-1.5 w-full font-mono text-xs")} value={projects} onChange={(event) => { setProjects(event.target.value); onChange({ ...value, projects: splitList(event.target.value) }); }} placeholder={tx("项目（命名空间），逗号分隔，留空表示全部", "Projects (namespaces), comma-separated; empty means all")} />
        </div>
      )}
      <label className="block">
        <span className="font-medium">{tx("可用的工具", "Tools")}</span>
        <span className="block text-xs text-muted-foreground">{tx("工具名，用逗号或空格分隔；留空表示全部（例如只给 host_metrics, host_service_logs）。", "Tool names separated by commas or spaces; empty means all (e.g. host_metrics, host_service_logs).")}</span>
        <Input className={cn(field, "mt-1 w-full font-mono text-xs")} value={tools} onChange={(event) => { setTools(event.target.value); onChange({ ...value, tools: splitList(event.target.value) }); }} placeholder="host_metrics, host_service_logs" />
      </label>
      <label className="block">
        <span className="font-medium">{tx("允许的来源地址", "Allowed addresses")}</span>
        <span className="block text-xs text-muted-foreground">{tx("IP 或网段（CIDR），留空表示不限制，例如 203.0.113.5, 10.0.0.0/8。", "IPs or CIDR ranges; empty means any, e.g. 203.0.113.5, 10.0.0.0/8.")}</span>
        <Input className={cn(field, "mt-1 w-full font-mono text-xs")} value={ips} onChange={(event) => { setIps(event.target.value); onChange({ ...value, allowedIps: splitList(event.target.value) }); }} placeholder="203.0.113.5, 10.0.0.0/8" />
      </label>
      <div className="flex flex-wrap items-center gap-4">
        <label className="flex items-center gap-2">
          <span className="font-medium">{tx("频率上限", "Rate limit")}</span>
          <Input type="number" min={1} max={1000} className={cn(field, "h-8 w-20")} value={value.ratePerMinute || ""} placeholder="60" onChange={(event) => onChange({ ...value, ratePerMinute: Number(event.target.value) || 0 })} />
          <span className="text-xs text-muted-foreground">{tx("次/分钟", "per minute")}</span>
        </label>
        {operate && (
          <label className="flex items-center gap-2">
            <Checkbox checked={Boolean(value.approval)} onChange={(event) => onChange({ ...value, approval: event.target.checked })} />
            <span className="font-medium">{tx("修改需在面板批准", "Changes need approval in the panel")}</span>
          </label>
        )}
      </div>
      {operate && value.approval && <p className="text-xs text-muted-foreground">{tx("外部 AI 发起的修改会先进入下方「待批准」，管理员批准后才执行；客户端用 mcp_approval_status 查询结果。", "Changes from the external AI wait under Pending approval below and run only once an administrator approves; the client checks with mcp_approval_status.")}</p>}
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
      toast(approve ? tx("已批准，正在执行", "Approved; running") : tx("已拒绝", "Rejected"));
    } catch (error) {
      toast(tx("操作失败", "Failed"), errorMessage(error, t));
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
        <p className="flex items-center gap-1.5 text-sm font-medium"><ShieldCheck className="h-4 w-4 text-primary" />{pending.length ? tx("待批准的修改", "Pending approval") : tx("批准记录", "Approval history")}</p>
        {pending.length > 0 && <Badge variant="warning">{pending.length}</Badge>}
        <Button size="icon" variant="ghost" className="ml-auto h-7 w-7" onClick={() => approvals.reload()} aria-label={tx("刷新", "Refresh")}><RefreshCw className="h-3.5 w-3.5" /></Button>
      </div>
      {approvals.error && !rows.length ? <LoadFailed error={approvals.error} onRetry={approvals.reload} /> : !rows.length ? <p className="text-xs text-muted-foreground">{tx("没有待批准的修改。外部 AI 的高危（L3）操作，以及开启「修改需在面板批准」的令牌发起的修改，会出现在这里，30 分钟内未处理自动过期。", "Nothing to approve. L3 actions from external AI, and every change under tokens with \"Changes need approval\", wait here and expire after 30 minutes.")}</p> : (
        <div className="divide-y rounded-lg border">
          {rows.slice(0, 30).map((item) => {
            const [zh, en] = statusLabel[item.status] || [item.status, item.status];
            const variant = statusVariant[item.status] || "secondary";
            return (
              <div key={item.id} className="space-y-1 px-3 py-2 text-sm">
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant={variant}>{tx(zh, en)}</Badge>
                  <code className="font-mono text-xs">{item.tool}</code>
                  {item.risk === "L3" && <Badge variant="danger">{tx("L3 高危", "L3")}</Badge>}
                  <span className="text-xs text-muted-foreground">{tx("令牌", "Token")} {item.tokenName}{item.hostIds?.length ? ` · ${item.hostIds.map((id) => hostNames[id] || id).join(", ")}` : ""} · {formatTimestamp(item.createdAt)}{item.decidedBy ? ` · ${tx("处理人", "by")} ${item.decidedBy}` : ""}</span>
                  {item.status === "pending" && (
                    <span className="ml-auto flex gap-1.5">
                      <Button size="sm" onClick={() => void decide(item, true)}><Check className="h-3.5 w-3.5" />{tx("批准执行", "Approve")}</Button>
                      <Button size="sm" variant="outline" onClick={() => void decide(item, false)}><X className="h-3.5 w-3.5" />{tx("拒绝", "Reject")}</Button>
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
  const { t, tx } = useI18n();
  const calls = useV8Query(`mcp-calls:${tokenId || ""}`, () => v8Api.call<{ calls: Call[]; stats?: CallStats }>("GET", `/api/v8/mcp/calls${tokenId ? `?tokenId=${encodeURIComponent(tokenId)}` : ""}`), [tokenId], { retry: 0 });
  const hosts = useV8Query("mcp-hosts", () => v8Api.call<{ hosts: HostRow[] }>("GET", "/api/v8/hosts"), [], { retry: 0 });
  const hostName = (id: string) => hostDisplayName(id, hosts.data?.hosts, t);
  const rows = calls.data?.calls || [];
  return (
    <div className="space-y-2">
      <div className="flex items-center gap-2">
        <p className="flex items-center gap-1.5 text-sm font-medium"><History className="h-4 w-4 text-primary" />{tokenName ? tx("「{name}」的调用记录", "Calls by \"{name}\"", { name: tokenName }) : tx("最近的调用记录", "Recent calls")}</p>
        {tokenId && <Button size="sm" variant="ghost" className="h-7 text-xs" onClick={onClear}>{tx("看全部", "Show all")}</Button>}
        <Button size="icon" variant="ghost" className="ml-auto h-7 w-7" onClick={() => calls.reload()} aria-label={tx("刷新", "Refresh")}><RefreshCw className="h-3.5 w-3.5" /></Button>
      </div>
      {calls.data?.stats && (calls.data.stats.calls > 0 || calls.data.stats.limited > 0 || calls.data.stats.denied > 0) && <CallStatsView stats={calls.data.stats} />}
      {calls.loading && !rows.length ? <LoadingState className="py-4" /> : calls.error && !rows.length ? <LoadFailed error={calls.error} onRetry={calls.reload} /> : !rows.length ? <p className="text-xs text-muted-foreground">{tx("还没有调用记录", "No calls yet")}</p> : (
        <div className="max-h-[60vh] overflow-y-auto rounded-lg border">
          <Table wrapper={{ className: "overflow-visible rounded-none border-0" }} dense>
            <TableHeader className="sticky top-0 bg-card"><TableRow><TableHead>{tx("时间", "Time")}</TableHead><TableHead>{tx("工具", "Tool")}</TableHead><TableHead>{tx("主机", "Host")}</TableHead><TableHead>{tx("结果", "Outcome")}</TableHead><TableHead>{tx("耗时", "Took")}</TableHead><TableHead>{tx("来源", "Source")}</TableHead></TableRow></TableHeader>
            <TableBody>
              {rows.map((call) => (
                <TableRow key={call.id}>
                  <TableCell className="whitespace-nowrap">{formatTimestamp(call.createdAt)}</TableCell>
                  <TableCell className="font-mono">{call.action === "mcp.server.denied" ? tx("（来源地址被拒）", "(address refused)") : call.action === "mcp.server.limited" ? tx("（超过速率限制）", "(rate limited)") : call.tool}</TableCell>
                  <TableCell className="max-w-[8rem] truncate" title={call.hostId}>{call.hostId ? hostName(call.hostId) : "—"}</TableCell>
                  <TableCell><Badge variant={call.outcome === "success" ? "success" : "danger"}>{call.outcome === "success" ? tx("成功", "OK") : tx("失败", "Failed")}</Badge></TableCell>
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
      toast(tx("创建失败", "Create failed"), errorMessage(error, t));
    }
  }
  async function savePolicy() {
    if (!editing) return;
    try {
      await v8Api.call("PATCH", `/api/v8/mcp/tokens/${encodeURIComponent(editing.id)}`, editing.policy);
      toast(tx("限制已保存", "Restrictions saved"));
      setEditing(null);
      tokens.reload();
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    }
  }
  async function remove(token: Token) {
    if (!(await confirm(tx("吊销令牌「{name}」？使用它的客户端会立即失去访问权限。", "Revoke \"{name}\"? Clients using it lose access at once.", { name: token.name }), { destructive: true, confirmLabel: tx("吊销", "Revoke") }))) return;
    await v8Api.call("DELETE", `/api/v8/mcp/tokens/${encodeURIComponent(token.id)}`).catch((error) => toast(tx("吊销失败", "Revoke failed"), errorMessage(error, t)));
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
      setTestState({ ok: true, message: tx("连接正常：协议 {version}，这个令牌可用 {count} 个工具", "Connected: protocol {version}, {count} tools available to this token", { version: result.version, count: result.tools }) });
    } catch (error) {
      setTestState({ ok: false, message: tx("连接失败：{reason}", "Connection failed: {reason}", { reason: error instanceof Error ? error.message : String(error) }) });
    }
  }
  const config = clientConfig(client, endpoint, secret || tx("<令牌>", "<token>"));
  const clients: Array<[ClientKey, string]> = [["claude-code", "Claude Code"], ["cursor", "Cursor"], ["vscode", "VS Code"], ["claude-desktop", "Claude Desktop"]];
  const rows = tokens.data?.tokens || [];
  const expiring = rows.filter((token) => { const left = daysLeft(token); return left !== null && left <= 7; });
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base"><KeyRound className="h-4 w-4 text-primary" />{tx("让外部 AI 使用面板", "Let external AI use the panel")}</CardTitle>
        <CardDescription>{tx("创建令牌，把下面的配置填进客户端即可。令牌可以限定主机、工具、来源地址和频率；高危（L3）操作一律先等你批准，所有调用都记入审计。", "Create a token and put the configuration below into your client. Tokens can be limited to hosts, tools, addresses and a rate; high-risk (L3) actions always wait for your approval, and every call is audited.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="flex items-center gap-2 rounded-lg bg-muted/50 px-3 py-2 text-sm">
          <span className="text-muted-foreground">{tx("地址", "Endpoint")}</span>
          <code className="flex-1 truncate font-mono text-xs">{endpoint}</code>
          <Button size="icon" variant="ghost" className="h-7 w-7" onClick={() => void copy(endpoint, "endpoint")} aria-label={tx("复制", "Copy")}>{copied === "endpoint" ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}</Button>
        </div>
        {expiring.length > 0 && (
          <p className="rounded-lg border border-warning/40 bg-warning/5 px-3 py-2 text-xs">{tx("有 {n} 个令牌已过期或 7 天内到期：{names}。到期后客户端会被拒绝，请提前创建新令牌并更新客户端配置。", "{n} tokens have expired or expire within 7 days: {names}. Create replacements and update the clients before then.", { n: expiring.length, names: expiring.map((token) => token.name).join(listSep()) })}</p>
        )}
        <div className="space-y-2">
          <div className="flex flex-wrap items-center gap-2">
            <Input className={cn(field, "min-w-0 flex-1")} placeholder={tx("令牌名称，例如 cursor-笔记本", "Token name, e.g. cursor-laptop")} value={name} onChange={(event) => setName(event.target.value)} />
            <Select className={`w-auto ${field}`} value={scope} onChange={(event) => setScope(event.target.value)}>
              <option value="read">{tx("只读", "Read only")}</option>
              <option value="operate">{tx("可操作（L2）", "Operate (L2)")}</option>
            </Select>
            <Select className={`w-auto ${field}`} value={days} onChange={(event) => setDays(event.target.value)}>
              <option value="30">{tx("30 天", "30 days")}</option>
              <option value="90">{tx("90 天", "90 days")}</option>
              <option value="365">{tx("1 年", "1 year")}</option>
              <option value="0">{tx("不过期", "No expiry")}</option>
            </Select>
            <Button variant="outline" onClick={() => setAdvanced((value) => !value)}><SlidersHorizontal className="h-4 w-4" />{tx("限制", "Restrictions")}<ChevronDown className={cn("h-3.5 w-3.5 transition-transform", advanced && "rotate-180")} /></Button>
            <Button onClick={() => void create()} disabled={!name.trim()}><Plus className="h-4 w-4" />{tx("创建令牌", "Create token")}</Button>
          </div>
          {advanced && <PolicyEditor value={policy} onChange={setPolicy} hosts={hostRows} clusters={clusterRows} operate={scope === "operate"} />}
        </div>
        {secret && (
          <div className="space-y-2 rounded-lg border border-warning/50 bg-warning/5 p-3 text-sm">
            <p className="font-medium">{tx("令牌只显示这一次，请立即复制保存：", "This token is shown only once. Copy it now:")}</p>
            <div className="flex items-center gap-2">
              <code className="flex-1 break-all rounded bg-background px-2 py-1 font-mono text-xs">{secret}</code>
              <Button size="sm" variant="outline" onClick={() => void copy(secret, "secret")}>{copied === "secret" ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}{tx("复制", "Copy")}</Button>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Button size="sm" variant="outline" disabled={testState.running} onClick={() => void runTest()}>{testState.running ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Plug className="h-3.5 w-3.5" />}{tx("测试连接", "Test connection")}</Button>
              {testState.message && <span className={cn("text-xs", testState.ok ? "text-success" : "text-destructive")}>{testState.message}</span>}
              <Button size="sm" variant="ghost" className="ml-auto" onClick={() => { setSecret(""); setTestState({}); }}>{tx("我已保存", "I saved it")}</Button>
            </div>
          </div>
        )}
        <div className="space-y-2 rounded-lg border p-3">
          <div className="flex flex-wrap items-center gap-1">
            <span className="mr-1 text-xs text-muted-foreground">{tx("客户端配置", "Client setup")}</span>
            {clients.map(([key, label]) => (
              <PlainButton key={key} type="button" aria-pressed={client === key} onClick={() => setClient(key)} className={cn("rounded-md px-2 py-1 text-xs transition-colors", client === key ? "bg-primary/10 font-medium text-primary" : "text-muted-foreground hover:bg-muted")}>{label}</PlainButton>
            ))}
            <Button size="sm" variant="ghost" className="ml-auto h-7 px-2 text-xs" onClick={() => void copy(config.text, "config")}>{copied === "config" ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}{tx("复制", "Copy")}</Button>
          </div>
          {config.where && <p className="text-micro text-muted-foreground">{tx("写入 {file}", "Goes in {file}", { file: config.where })}</p>}
          <pre className="max-h-56 overflow-auto rounded bg-muted/40 p-2 font-mono text-micro leading-5">{config.text}</pre>
          {!secret && <p className="text-micro text-muted-foreground">{tx("创建令牌后，这里会自动填入令牌。", "The token is filled in here once you create one.")}</p>}
        </div>
        <div className="divide-y rounded-lg border">
          {tokens.loading && !tokens.data ? <div className="p-3"><Loader2 className="h-4 w-4 animate-spin" /></div> : null}
          {tokens.error && !tokens.data ? <LoadFailed error={tokens.error} onRetry={tokens.reload} /> : null}
          {rows.length === 0 && !tokens.loading && !tokens.error ? <p className="p-3 text-sm text-muted-foreground">{tx("还没有令牌", "No tokens yet")}</p> : null}
          {rows.map((token) => {
            const left = daysLeft(token);
            return (
              <div key={token.id} className="space-y-2 px-3 py-2 text-sm">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{token.name}</span>
                  <Badge variant={token.scope === "operate" ? "warning" : "secondary"}>{token.scope === "operate" ? tx("可操作", "Operate") : tx("只读", "Read")}</Badge>
                  {left !== null && left <= 0 && <Badge variant="danger">{tx("已过期", "Expired")}</Badge>}
                  {left !== null && left > 0 && left <= 7 && <Badge variant="warning">{tx("{n} 天后到期", "Expires in {n} days", { n: left })}</Badge>}
                  {policyBadges(token, tx).map((badge) => <span key={badge} className="rounded-full bg-muted px-2 py-0.5 text-micro text-muted-foreground">{badge}</span>)}
                  <code className="font-mono text-xs text-muted-foreground">{token.prefix}…</code>
                  <span className="ml-auto flex gap-1">
                    <Button size="sm" variant="ghost" onClick={() => onShowCalls?.({ id: token.id, name: token.name })}><History className="h-3.5 w-3.5" />{tx("调用记录", "Calls")}</Button>
                    <Button size="sm" variant="ghost" onClick={() => setEditing(editing?.id === token.id ? null : { id: token.id, policy: { hosts: token.hosts, clusters: token.clusters, projects: token.projects, tools: token.tools, allowedIps: token.allowedIps, ratePerMinute: token.ratePerMinute, approval: token.approval } })}><SlidersHorizontal className="h-3.5 w-3.5" />{tx("限制", "Restrictions")}</Button>
                    <Button size="sm" variant="ghost" className="text-destructive" onClick={() => void remove(token)}><Trash2 className="h-3.5 w-3.5" />{tx("吊销", "Revoke")}</Button>
                  </span>
                </div>
                <p className="text-xs text-muted-foreground">{token.username} · {tx("最近使用", "Last used")} {token.lastUsedAt ? formatTimestamp(token.lastUsedAt) : tx("从未", "never")}{token.expiresAt ? ` · ${tx("到期", "Expires")} ${formatTimestamp(token.expiresAt)}` : ` · ${tx("不过期", "No expiry")}`}</p>
                {editing?.id === token.id && (
                  <div className="space-y-2">
                    <PolicyEditor value={editing.policy} onChange={(next) => setEditing({ id: token.id, policy: next })} hosts={hostRows} clusters={clusterRows} operate={token.scope === "operate"} />
                    <div className="flex justify-end gap-2">
                      <Button size="sm" variant="outline" onClick={() => setEditing(null)}>{tx("取消", "Cancel")}</Button>
                      <Button size="sm" onClick={() => void savePolicy()}><Save className="h-3.5 w-3.5" />{tx("保存限制", "Save restrictions")}</Button>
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
  const { tx, t } = useI18n();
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
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setBusy("");
      servers.reload();
    }
  }
  async function test(id: string) {
    setBusy(id);
    try {
      const response = await v8Api.call<{ server: Server; error?: string }>("POST", `/api/v8/mcp/servers/${encodeURIComponent(id)}/test`);
      if (response.error) toast(tx("连接失败", "Connection failed"), response.error);
      else toast(tx("连接成功", "Connected"), tx("发现 {n} 个工具", "{n} tools found", { n: response.server.toolNames?.length || 0 }));
    } catch (error) {
      toast(tx("连接失败", "Connection failed"), errorMessage(error, t));
    } finally {
      setBusy("");
      servers.reload();
    }
  }
  async function remove(server: Server) {
    if (!(await confirm(tx("删除 MCP 服务器「{name}」？", "Delete MCP server \"{name}\"?", { name: server.name }), { destructive: true, confirmLabel: tx("删除", "Delete") }))) return;
    await v8Api.call("DELETE", `/api/v8/mcp/servers/${encodeURIComponent(server.id)}`).catch((error) => toast(tx("删除失败", "Delete failed"), errorMessage(error, t)));
    servers.reload();
  }
  const rows = servers.data?.servers || [];
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div>
            <CardTitle className="flex items-center gap-2 text-base"><Plug className="h-4 w-4 text-primary" />{tx("给 AI 接入外部工具", "Give the AI external tools")}</CardTitle>
            <CardDescription>{tx("接入外部 MCP 服务器（Streamable HTTP），其工具会出现在 AI 助手中。标记为只读的工具直接可用；其余工具仅在允许变更时提供给管理员，且每次调用都需要确认。请求头里的密钥加密保存，不会回显。", "Connect external MCP servers (Streamable HTTP); their tools appear in the assistant. Read-only tools run directly; others are offered to administrators only when changes are allowed, and each call needs approval. Header secrets are encrypted and never shown again.")}</CardDescription>
          </div>
          <Button size="sm" onClick={() => edit()}><Plus className="h-4 w-4" />{tx("添加服务器", "Add server")}</Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        {draft && (
          <div className="space-y-2 rounded-xl border p-3">
            <div className="flex flex-wrap gap-2">
              <Input className={`w-auto ${cn(field, "w-40")}`} placeholder={tx("名称", "Name")} value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} />
              <Input className={cn(field, "min-w-0 flex-1")} placeholder="https://example.com/mcp" value={draft.url} onChange={(event) => setDraft({ ...draft, url: event.target.value })} />
            </div>
            {draft.headers.map((header, index) => (
              <div key={index} className="flex gap-2">
                <Input className={`w-auto ${cn(field, "w-44")}`} placeholder={tx("请求头", "Header")} value={header.name} onChange={(event) => setDraft({ ...draft, headers: draft.headers.map((item, other) => (other === index ? { ...item, name: event.target.value } : item)) })} />
                <Input type="password" autoComplete="off" className={cn(field, "min-w-0 flex-1")} placeholder={header.stored ? tx("已保存（留空不修改）", "Saved (leave blank to keep)") : tx("值，例如 Bearer xxx", "Value, e.g. Bearer xxx")} value={header.value} onChange={(event) => setDraft({ ...draft, headers: draft.headers.map((item, other) => (other === index ? { ...item, value: event.target.value } : item)) })} />
                <Button size="icon" variant="ghost" className="h-9 w-9" onClick={() => setDraft({ ...draft, headers: draft.headers.filter((_, other) => other !== index) })} aria-label={tx("移除", "Remove")}><Trash2 className="h-3.5 w-3.5" /></Button>
              </div>
            ))}
            <div className="flex flex-wrap items-center gap-4 text-sm">
              <Button size="sm" variant="ghost" onClick={() => setDraft({ ...draft, headers: [...draft.headers, { name: "", value: "", stored: false }] })}><Plus className="h-3.5 w-3.5" />{tx("请求头", "Header")}</Button>
              <label className="flex items-center gap-1.5"><Checkbox checked={draft.enabled} onChange={(event) => setDraft({ ...draft, enabled: event.target.checked })} />{tx("启用", "Enabled")}</label>
              <label className="flex items-center gap-1.5"><Checkbox checked={draft.allowChanges} onChange={(event) => setDraft({ ...draft, allowChanges: event.target.checked })} />{tx("允许非只读工具（需确认）", "Allow non-read-only tools (with approval)")}</label>
              <span className="ml-auto flex gap-2">
                <Button size="sm" variant="outline" onClick={() => setDraft(null)}>{tx("取消", "Cancel")}</Button>
                <Button size="sm" onClick={() => void save()} disabled={busy === "save" || !draft.name.trim() || !draft.url.trim()}>{busy === "save" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Save className="h-3.5 w-3.5" />}{tx("保存并测试", "Save and test")}</Button>
              </span>
            </div>
          </div>
        )}
        {servers.loading && !servers.data ? <LoadingState className="py-4" /> : null}
        {servers.error && !servers.data ? <LoadFailed error={servers.error} onRetry={servers.reload} /> : null}
        {rows.length === 0 && !servers.loading && !servers.error && !draft ? <p className="text-sm text-muted-foreground">{tx("还没有接入外部 MCP 服务器", "No external MCP servers yet")}</p> : null}
        {rows.map((server) => (
          <div key={server.id} className="rounded-xl border p-3 text-sm">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium">{server.name}</span>
              {!server.enabled ? <Badge variant="secondary">{tx("已停用", "Disabled")}</Badge> : server.lastError ? <Badge variant="danger">{tx("连接失败", "Failing")}</Badge> : <Badge variant="success">{tx("{n} 个工具", "{n} tools", { n: server.toolCount })}</Badge>}
              {server.allowChanges && <Badge variant="warning">{tx("允许变更", "Changes allowed")}</Badge>}
              <code className="truncate font-mono text-xs text-muted-foreground">{server.url}</code>
              <span className="ml-auto flex gap-1">
                <Button size="sm" variant="ghost" onClick={() => void test(server.id)} disabled={busy === server.id}>{busy === server.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}{tx("测试", "Test")}</Button>
                <Button size="sm" variant="ghost" onClick={() => edit(server)}>{tx("编辑", "Edit")}</Button>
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
