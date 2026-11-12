import { useEffect, useState } from "react";
import { BarChart3, Loader2, ShieldCheck } from "lucide-react";
import { v8Api, type V8HostOperationRequest } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { EmptyState, LoadingState } from "@/components/ui/states";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatBytes } from "@/lib/formatters";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";

/** The access rules of a site, as the website list reports them. */
export type SiteAccess = { authUser?: string; allow?: string[]; rateLimit?: number };

async function websiteCall(hostId: string, action: string, extra: Record<string, unknown>) {
  const response = await v8Api.runHostOperation(hostId, "website", { area: "website", action, ...extra } as V8HostOperationRequest);
  const result = (response.result || {}) as Record<string, unknown>;
  if (!response.success || result.status !== "completed") throw new Error(String(result.error || result.output || (response as unknown as Record<string, unknown>).message || "failed"));
  return String(result.output ?? "");
}

const addressPattern = /^(\d{1,3}(\.\d{1,3}){3}(\/\d{1,2})?|[0-9a-fA-F:]+(\/\d{1,3})?)$/;

/**
 * IP allowlist, Basic Auth and a per-address rate limit for one site. The
 * rules sit in the site's own include file, so editing the site keeps them.
 */
export function WebsiteAccessDialog({ hostId, domain, access, onClose, onSaved }: { hostId: string; domain: string; access: SiteAccess; onClose: () => void; onSaved: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [allowText, setAllowText] = useState((access.allow || []).join("\n"));
  const [authOn, setAuthOn] = useState(Boolean(access.authUser));
  const [authUser, setAuthUser] = useState(access.authUser || "admin");
  const [password, setPassword] = useState("");
  const [rate, setRate] = useState(access.rateLimit ? String(access.rateLimit) : "");
  const [busy, setBusy] = useState(false);
  const allow = allowText.split(/[\s,]+/).map((value) => value.trim()).filter(Boolean);
  const badAddress = allow.find((value) => !addressPattern.test(value));
  const rateValue = rate.trim() ? Number(rate) : 0;
  const problem = badAddress ? tx("不是有效的 IP 或网段：{v}", "Not a valid address or network: {v}", { v: badAddress })
    : allow.length > 50 ? tx("最多 50 条", "At most 50 entries")
    : authOn && !/^[A-Za-z0-9._-]{1,32}$/.test(authUser) ? tx("用户名只能用字母、数字和 . _ -", "The user name may use letters, digits and . _ -")
    : authOn && !access.authUser && password.length < 6 ? tx("请设置至少 6 位的密码", "Set a password of at least 6 characters")
    : password && password.length < 6 ? tx("密码至少 6 位", "The password needs at least 6 characters")
    : !Number.isInteger(rateValue) || rateValue < 0 || rateValue > 10000 ? tx("限流填 1–10000 的整数，留空表示不限", "Use a whole number from 1 to 10000, or leave it empty")
    : "";
  const save = async () => {
    if (problem) return;
    setBusy(true);
    try {
      await websiteCall(hostId, "access", { domain, confirm: true, allow, authUser: authOn ? authUser : "", authPassword: authOn ? password : "", rateLimit: rateValue });
      toast(tx("访问规则已生效", "Access rules applied"), domain);
      onSaved();
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  const field = "h-9 w-full rounded-lg border bg-background px-3 text-sm";
  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><ShieldCheck className="h-5 w-5" />{tx("访问控制", "Access control")} · {domain}</DialogTitle>
          <DialogDescription>{tx("限制谁能访问这个网站。保存前会用 nginx -t 校验，不通过就保持原样。", "Limit who can reach this site. nginx -t checks the result first; if it fails nothing changes.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-4 text-sm">
          <>
            <label className="block space-y-1.5">
              <span className="font-medium">{tx("IP 白名单", "IP allowlist")}</span>
              <span className="block text-xs text-muted-foreground">{tx("每行一个 IP 或网段（如 203.0.113.7、10.0.0.0/8）。留空表示不限制来源。", "One address or network per line (e.g. 203.0.113.7, 10.0.0.0/8). Empty means anyone.")}</span>
              <Textarea value={allowText} onChange={(event) => setAllowText(event.target.value)} rows={4} className="w-full rounded-lg border bg-background px-3 py-2 font-mono text-xs" />
            </label>
            <div className="space-y-2">
              <label className="flex items-center gap-2 font-medium"><Checkbox checked={authOn} onChange={(event) => setAuthOn(event.target.checked)} />{tx("密码保护（Basic Auth）", "Password protection (Basic Auth)")}</label>
              {authOn && <div className="grid gap-2 sm:grid-cols-2">
                <Input value={authUser} onChange={(event) => setAuthUser(event.target.value.trim())} placeholder={tx("用户名", "User name")} aria-label={tx("用户名", "User name")} className={`w-auto ${field}`} />
                <Input type="password" autoComplete="new-password" value={password} onChange={(event) => setPassword(event.target.value)} placeholder={access.authUser ? tx("留空则保留原密码", "Leave empty to keep it") : tx("密码", "Password")} aria-label={tx("密码", "Password")} className={`w-auto ${field}`} />
              </div>}
              {authOn && <p className="text-xs text-muted-foreground">{tx("密码在面板里加密成哈希后才写到服务器。没有 HTTPS 时浏览器会明文发送密码，建议先开启 HTTPS。", "The panel stores only a hash on the server. Without HTTPS the browser sends the password in clear, so turn HTTPS on first.")}</p>}
            </div>
            <label className="block space-y-1.5">
              <span className="font-medium">{tx("限流（每个 IP 每秒请求数）", "Rate limit (requests per second per address)")}</span>
              <Input type="number" min={1} max={10000} value={rate} onChange={(event) => setRate(event.target.value)} placeholder={tx("不限", "No limit")} className={`${field} w-40`} />
              <span className="block text-xs text-muted-foreground">{tx("允许短时突发到两倍，超出返回 429。", "Short bursts up to twice the rate pass; beyond that the answer is 429.")}</span>
            </label>
            {problem && <p className="text-xs text-destructive">{problem}</p>}
          </>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>{tx("取消", "Cancel")}</Button>
          <Button onClick={() => void save()} disabled={busy || Boolean(problem)}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{tx("保存", "Save")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

type Stats = { file: string; total: number; bytes: number; status: Array<[string, number]>; ips: Array<[string, number]>; urls: Array<[string, number]>; hours: Array<[string, number]> };

export function parseAccessStats(output: string): Stats | null {
  const stats: Stats = { file: "", total: 0, bytes: 0, status: [], ips: [], urls: [], hours: [] };
  for (const line of output.replace(/\r/g, "").split("\n")) {
    const [kind, ...rest] = line.trim().split(" ");
    if (kind === "none") return null;
    if (kind === "file") stats.file = rest.join(" ");
    else if (kind === "total") stats.total = Number(rest[0]) || 0;
    else if (kind === "bytes") stats.bytes = Number(rest[0]) || 0;
    else if (kind === "status" && rest.length >= 2) stats.status.push([rest[0], Number(rest[1]) || 0]);
    else if (kind === "ip" && rest.length >= 2) stats.ips.push([rest.slice(1).join(" "), Number(rest[0]) || 0]);
    else if (kind === "url" && rest.length >= 2) stats.urls.push([rest.slice(1).join(" "), Number(rest[0]) || 0]);
    else if (kind === "hour" && rest.length >= 2) stats.hours.push([rest[0], Number(rest[1]) || 0]);
  }
  const months: Record<string, string> = { Jan: "01", Feb: "02", Mar: "03", Apr: "04", May: "05", Jun: "06", Jul: "07", Aug: "08", Sep: "09", Oct: "10", Nov: "11", Dec: "12" };
  const sortable = (key: string) => { const match = /^(\d{2})\/(\w{3})\/(\d{4}):(\d{2})$/.exec(key); return match ? `${match[3]}${months[match[2]] || "00"}${match[1]}${match[4]}` : key; };
  stats.hours.sort((a, b) => sortable(a[0]).localeCompare(sortable(b[0])));
  stats.hours = stats.hours.slice(-24);
  stats.status.sort((a, b) => b[1] - a[1]);
  return stats;
}

/** What the last 20000 requests of a site looked like. */
export function WebsiteStatsDialog({ hostId, domain, onClose }: { hostId: string; domain: string; onClose: () => void }) {
  const { t, tx } = useI18n();
  const [state, setState] = useState<{ loading: boolean; error?: string; stats?: Stats | null }>({ loading: true });
  useEffect(() => {
    let alive = true;
    websiteCall(hostId, "access_stats", { domain })
      .then((output) => alive && setState({ loading: false, stats: parseAccessStats(output) }))
      .catch((error) => alive && setState({ loading: false, error: errorMessage(error, t) }));
    return () => { alive = false; };
  }, [hostId, domain, t]);
  const stats = state.stats;
  const peak = Math.max(1, ...(stats?.hours.map(([, count]) => count) || [1]));
  const share = (count: number) => (stats?.total ? `${Math.round((count / stats.total) * 1000) / 10}%` : "");
  const statusClass = (code: string) => code.startsWith("5") ? "text-destructive" : code.startsWith("4") ? "text-warning" : "";
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><BarChart3 className="h-5 w-5" />{tx("访问统计", "Traffic")} · {domain}</DialogTitle>
          <DialogDescription>{tx("最近 20000 条访问记录的汇总。", "A summary of the last 20000 requests.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-4 text-sm">
          {state.loading ? <LoadingState /> : state.error ? <p className="text-destructive">{state.error}</p> : !stats || !stats.total ? <EmptyState title={tx("还没有访问记录", "No requests yet")} /> : <>
            {stats.file.endsWith("/access.log") && <p className="rounded-lg bg-warning/10 px-3 py-2 text-xs">{tx("这个网站还没有单独的日志（在面板里保存一次网站即可开启），下面是整台服务器的访问汇总。", "This site has no log of its own yet (save the site once in the panel to start one); below is the whole server's traffic.")}</p>}
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
              <div className="rounded-lg border p-2.5"><p className="text-xs text-muted-foreground">{tx("请求", "Requests")}</p><p className="num text-lg font-semibold">{stats.total}</p></div>
              <div className="rounded-lg border p-2.5"><p className="text-xs text-muted-foreground">{tx("流量", "Traffic")}</p><p className="num text-lg font-semibold">{formatBytes(stats.bytes)}</p></div>
              <div className="rounded-lg border p-2.5"><p className="text-xs text-muted-foreground">{tx("独立 IP（前 10）", "Addresses (top 10)")}</p><p className="num text-lg font-semibold">{stats.ips.length}</p></div>
              <div className="rounded-lg border p-2.5"><p className="text-xs text-muted-foreground">{tx("错误占比", "Errors")}</p><p className="num text-lg font-semibold">{share(stats.status.filter(([code]) => /^[45]/.test(code)).reduce((sum, [, count]) => sum + count, 0)) || "0%"}</p></div>
            </div>
            {stats.hours.length > 1 && <div>
              <p className="mb-1 text-xs text-muted-foreground">{tx("每小时请求数", "Requests per hour")}</p>
              <div className="flex h-24 items-end gap-0.5" role="img" aria-label={tx("每小时请求数", "Requests per hour")}>
                {stats.hours.map(([hour, count]) => <div key={hour} className="flex-1 rounded-t bg-primary/70" style={{ height: `${Math.max(3, (count / peak) * 100)}%` }} title={`${hour}:00 · ${count}`} />)}
              </div>
            </div>}
            <div className="grid gap-4 sm:grid-cols-2">
              <div><p className="mb-1 text-xs text-muted-foreground">{tx("状态码", "Status codes")}</p>{stats.status.map(([code, count]) => <p key={code} className="flex justify-between font-mono text-xs"><span className={statusClass(code)}>{code}</span><span>{count} · {share(count)}</span></p>)}</div>
              <div><p className="mb-1 text-xs text-muted-foreground">{tx("访问最多的 IP", "Busiest addresses")}</p>{stats.ips.map(([ip, count]) => <p key={ip} className="flex justify-between gap-2 font-mono text-xs"><span className="truncate">{ip}</span><span>{count}</span></p>)}</div>
            </div>
            <div><p className="mb-1 text-xs text-muted-foreground">{tx("访问最多的路径", "Busiest paths")}</p>{stats.urls.map(([url, count]) => <p key={url} className="flex justify-between gap-2 font-mono text-xs"><span className="truncate" title={url}>{url}</span><span>{count}</span></p>)}</div>
          </>}
        </DialogBody>
      </DialogContent>
    </Dialog>
  );
}
