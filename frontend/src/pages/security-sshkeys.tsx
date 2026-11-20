import { useMemo, useState } from "react";
import { EmptyState, SkeletonRows } from "@/components/ui/states";
import { ErrorNotice } from "@/components/error-notice";
import { Copy, KeyRound, Loader2, Play, RefreshCw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { copyText } from "@/lib/clipboard";
import { formatTimestamp } from "@/lib/formatters";
import { useI18n, listSep } from "@/i18n";
import { errorMessage } from "@/errors";
import { TaskProgress } from "@/pages/security-fleet";
import { HostLink } from "@/components/host-link";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

/* SSH key audit: every login key across the hosts, which accounts accept
   it, and when it was last used, from each host's latest SSH check. */

export type KeyPlacement = { hostId: string; hostName: string; user: string; lastUsed?: string; from?: string };
export type KeyRow = { fingerprint: string; type: string; bits: number; comments: string[]; weak: boolean; root: boolean; placements: KeyPlacement[] };
export type KeyHost = { hostId: string; hostName: string; checkedAt?: string; keys: number; missing: boolean };

export function readKeyAudit(value: unknown): { keys: KeyRow[]; hosts: KeyHost[] } {
  const data = (value && typeof value === "object" ? (value as Record<string, unknown>).audit : null) as { keys?: unknown; hosts?: unknown } | null;
  return { keys: Array.isArray(data?.keys) ? data.keys as KeyRow[] : [], hosts: Array.isArray(data?.hosts) ? data.hosts as KeyHost[] : [] };
}

/** Keys matching a search over fingerprint, comment, host and account. */
export function filterKeys(keys: KeyRow[], query: string, only: "" | "weak" | "root" | "wide" | "unused") {
  const needle = query.trim().toLowerCase();
  return keys.filter((key) => {
    if (only === "weak" && !key.weak) return false;
    if (only === "root" && !key.root) return false;
    if (only === "wide" && key.placements.length < 3) return false;
    if (only === "unused" && key.placements.some((item) => item.lastUsed)) return false;
    if (!needle) return true;
    return [key.fingerprint, key.type, ...key.comments, ...key.placements.flatMap((item) => [item.hostName, item.user, `${item.user}@${item.hostName}`])].some((text) => text.toLowerCase().includes(needle));
  });
}

export function SSHKeyAuditPanel({ onOpenHost }: { onOpenHost: (hostId: string) => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [tick, setTick] = useState(0);
  const audit = useV8Query((signal) => v8Api.call<unknown>("GET", "/api/v8/security/ssh-keys", undefined, { signal }).then(readKeyAudit), [], { passSignal: true, refresh: tick, dedupKey: "security-ssh-keys" });
  const [query, setQuery] = useState("");
  const [only, setOnly] = useState<"" | "weak" | "root" | "wide" | "unused">("");
  const [taskId, setTaskId] = useState("");
  const [busy, setBusy] = useState(false);
  const keys = audit.data?.keys || [];
  const hosts = audit.data?.hosts || [];
  const missing = hosts.filter((host) => host.missing);
  const visible = useMemo(() => filterKeys(keys, query, only), [keys, query, only]);
  const check = async (hostIds: string[]) => {
    if (!hostIds.length) return;
    if (!await confirm(tx("对 {n} 台主机运行只读的 SSH 与登录检查，读取 authorized_keys 和近 24 小时登录记录，不修改主机。", "Run the read-only SSH and login check on {n} hosts: reads authorized_keys and the last 24 hours of logins, changes nothing.", { n: hostIds.length }), { title: tx("检查 SSH 公钥", "Check SSH keys"), confirmLabel: tx("开始检查", "Check") })) return;
    setBusy(true);
    try {
      const task = (await v8Api.startSecurityBatch({ action: "ssh", hostIds }) as { task?: { id?: string } }).task;
      if (task?.id) setTaskId(String(task.id));
    } catch (error) {
      toast(tx("无法开始", "Could not start"), errorMessage(error, t));
    } finally { setBusy(false); }
  };
  const select = "h-9 rounded-lg border bg-background px-2 text-sm";
  return (
    <div className="space-y-4">
      {confirmDialog}
      {taskId ? <TaskProgress taskId={taskId} onFinished={() => setTick((value) => value + 1)} onStep={() => setTick((value) => value + 1)} onReplace={setTaskId} /> : null}
      <Card>
        <CardHeader className="pb-3">
          <CardTitle className="flex items-center gap-2 text-base"><KeyRound className="h-4 w-4" />{tx("SSH 公钥审计", "SSH key audit")}</CardTitle>
          <CardDescription>{tx("每台主机上每个账号接受哪些登录公钥、最近 24 小时是否用过。同一把公钥出现在多台主机、root 可用、或长度不足的弱密钥会排在前面。数据来自每台主机最近一次 SSH 检查。", "Which login keys each account on each host accepts, and whether they were used in the last 24 hours. Weak keys and keys trusted widely or by root come first. From each host's latest SSH check.")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <Input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={tx("搜索指纹、备注、主机或账号", "Search fingerprint, comment, host or account")} className="h-9 min-w-[220px] flex-1 rounded-lg border bg-background px-3 text-sm" />
            <Select className={`w-auto ${select}`} value={only} onChange={(event) => setOnly(event.target.value as typeof only)} aria-label={tx("筛选", "Filter")}>
              <option value="">{tx("全部公钥", "All keys")}</option>
              <option value="weak">{tx("弱密钥", "Weak keys")}</option>
              <option value="root">{tx("root 可用", "Accepted by root")}</option>
              <option value="wide">{tx("出现在 3 处及以上", "In 3 or more places")}</option>
              <option value="unused">{tx("24 小时内未使用", "Not used in 24h")}</option>
            </Select>
            <Button size="sm" variant="outline" onClick={() => setTick((value) => value + 1)}><RefreshCw className="h-4 w-4" />{tx("刷新", "Refresh")}</Button>
            <Button size="sm" variant="outline" disabled={busy || !hosts.length} onClick={() => void check(hosts.map((host) => host.hostId))}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{tx("重新检查全部主机", "Check all hosts again")}</Button>
          </div>
          {missing.length > 0 && (
            <div className="flex flex-wrap items-center gap-2 rounded-lg border border-warning/40 bg-warning/5 px-3 py-2 text-xs">
              <span className="flex-1">{tx("{n} 台主机还没有公钥数据（未检查过，或上次检查早于此功能）：{names}", "{n} hosts have no key data yet (never checked, or checked before this feature): {names}", { n: missing.length, names: missing.slice(0, 6).map((host) => host.hostName).join(listSep()) + (missing.length > 6 ? "…" : "") })}</span>
              <Button size="sm" variant="outline" disabled={busy} onClick={() => void check(missing.map((host) => host.hostId))}>{tx("检查这些主机", "Check these hosts")}</Button>
            </div>
          )}
          {audit.error && !audit.data ? <ErrorNotice error={audit.error} onRetry={() => setTick((value) => value + 1)} compact />
            : audit.loading && !audit.data ? <SkeletonRows rows={4} />
            : !visible.length ? <EmptyState title={keys.length ? tx("没有符合条件的公钥", "No keys match") : tx("还没有发现任何登录公钥", "No login keys found yet")} hint={keys.length ? tx("换个筛选条件或清空搜索。", "Change the filter or clear the search.") : tx("对主机运行一次 SSH 检查后，这里会列出每把公钥在哪些主机和账户上。", "Run the SSH check on your hosts to list every key and where it is accepted.")} className="py-6" />
            : (
              <div className="divide-y rounded-lg border">
                {visible.map((key) => (
                  <div key={key.fingerprint} className="space-y-1.5 px-3 py-2.5 text-sm">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="font-medium">{key.comments[0] || tx("（无备注）", "(no comment)")}</span>
                      {key.comments.length > 1 && <span className="text-xs text-muted-foreground">{tx("另有备注：{c}", "also: {c}", { c: key.comments.slice(1).join(listSep()) })}</span>}
                      <Badge variant="outline">{key.type} {key.bits}</Badge>
                      {key.weak && <Badge variant="danger">{tx("弱密钥", "Weak")}</Badge>}
                      {key.root && <Badge variant="warning">root</Badge>}
                      <Badge variant="secondary">{tx("{n} 处", "{n} places", { n: key.placements.length })}</Badge>
                    </div>
                    <div className="flex items-center gap-1 font-mono text-xs text-muted-foreground">
                      <span className="truncate">{key.fingerprint}</span>
                      <PlainButton type="button" className="shrink-0 rounded p-0.5 hover:bg-muted" title={tx("复制指纹", "Copy fingerprint")} aria-label={tx("复制指纹", "Copy fingerprint")} onClick={() => void copyText(key.fingerprint)}><Copy className="h-3 w-3" /></PlainButton>
                    </div>
                    <div className="flex flex-wrap gap-1.5">
                      {key.placements.map((item) => (
                        <PlainButton key={`${item.hostId}|${item.user}`} type="button" onClick={() => onOpenHost(item.hostId)} title={item.lastUsed ? tx("最近使用：{t}，来自 {ip}", "Last used {t} from {ip}", { t: item.lastUsed, ip: item.from || "?" }) : tx("24 小时内没有用这把公钥登录", "Not used to log in during the last 24 hours")} className="rounded-md border px-2 py-0.5 text-xs hover:bg-muted">
                          {item.user}@{item.hostName}{item.lastUsed ? <span className="ml-1 text-success">●</span> : null}
                        </PlainButton>
                      ))}
                    </div>
                  </div>
                ))}
              </div>
            )}
          {hosts.length > 0 && (
            <details className="text-xs">
              <summary className="cursor-pointer text-primary">{tx("各主机检查时间", "When each host was checked")}</summary>
              <div className="mt-1 grid gap-0.5 sm:grid-cols-2">
                {hosts.map((host) => <div key={host.hostId} className="flex justify-between gap-2"><HostLink hostId={host.hostId} name={host.hostName} /><span className="text-muted-foreground">{host.missing ? tx("无数据", "no data") : `${tx("{n} 把", "{n} keys", { n: host.keys })} · ${formatTimestamp(host.checkedAt)}`}</span></div>)}
              </div>
            </details>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
