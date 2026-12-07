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
import "@/i18n/pages/website-access";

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
  const { t } = useI18n();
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
  const problem = badAddress ? t("websiteAccess.notAValidAddress", { v: badAddress })
    : allow.length > 50 ? t("websiteAccess.atMost50Entries")
    : authOn && !/^[A-Za-z0-9._-]{1,32}$/.test(authUser) ? t("websiteAccess.theUserNameMay")
    : authOn && !access.authUser && password.length < 6 ? t("websiteAccess.setAPasswordOf")
    : password && password.length < 6 ? t("websiteAccess.thePasswordNeedsAt")
    : !Number.isInteger(rateValue) || rateValue < 0 || rateValue > 10000 ? t("websiteAccess.useAWholeNumber")
    : "";
  const save = async () => {
    if (problem) return;
    setBusy(true);
    try {
      await websiteCall(hostId, "access", { domain, confirm: true, allow, authUser: authOn ? authUser : "", authPassword: authOn ? password : "", rateLimit: rateValue });
      toast(t("websiteAccess.accessRulesApplied"), domain);
      onSaved();
    } catch (error) {
      toast(t("websiteAccess.saveFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  const field = "h-9 w-full rounded-lg border bg-background px-3 text-sm";
  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><ShieldCheck className="h-5 w-5" />{t("websiteAccess.accessControl")} · {domain}</DialogTitle>
          <DialogDescription>{t("websiteAccess.limitWhoCanReach")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-4 text-sm">
          <>
            <label className="block space-y-1.5">
              <span className="font-medium">{t("websiteAccess.ipAllowlist")}</span>
              <span className="block text-xs text-muted-foreground">{t("websiteAccess.oneAddressOrNetwork")}</span>
              <Textarea value={allowText} onChange={(event) => setAllowText(event.target.value)} rows={4} className="w-full rounded-lg border bg-background px-3 py-2 font-mono text-xs" />
            </label>
            <div className="space-y-2">
              <label className="flex items-center gap-2 font-medium"><Checkbox checked={authOn} onChange={(event) => setAuthOn(event.target.checked)} />{t("websiteAccess.passwordProtectionBasicAuth")}</label>
              {authOn && <div className="grid gap-2 sm:grid-cols-2">
                <Input value={authUser} onChange={(event) => setAuthUser(event.target.value.trim())} placeholder={t("websiteAccess.userName")} aria-label={t("websiteAccess.userName")} className={`w-auto ${field}`} />
                <Input type="password" autoComplete="new-password" value={password} onChange={(event) => setPassword(event.target.value)} placeholder={access.authUser ? t("websiteAccess.leaveEmptyToKeep") : t("websiteAccess.password")} aria-label={t("websiteAccess.password")} className={`w-auto ${field}`} />
              </div>}
              {authOn && <p className="text-xs text-muted-foreground">{t("websiteAccess.thePanelStoresOnly")}</p>}
            </div>
            <label className="block space-y-1.5">
              <span className="font-medium">{t("websiteAccess.rateLimitRequestsPer")}</span>
              <Input type="number" min={1} max={10000} value={rate} onChange={(event) => setRate(event.target.value)} placeholder={t("websiteAccess.noLimit")} className={`${field} w-40`} />
              <span className="block text-xs text-muted-foreground">{t("websiteAccess.shortBurstsUpTo")}</span>
            </label>
            {problem && <p className="text-xs text-destructive">{problem}</p>}
          </>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>{t("websiteAccess.cancel")}</Button>
          <Button onClick={() => void save()} disabled={busy || Boolean(problem)}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("websiteAccess.save")}</Button>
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
  const { t } = useI18n();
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
          <DialogTitle className="flex items-center gap-2"><BarChart3 className="h-5 w-5" />{t("websiteAccess.traffic")} · {domain}</DialogTitle>
          <DialogDescription>{t("websiteAccess.aSummaryOfThe")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-4 text-sm">
          {state.loading ? <LoadingState /> : state.error ? <p className="text-destructive">{state.error}</p> : !stats || !stats.total ? <EmptyState title={t("websiteAccess.noRequestsYet")} /> : <>
            {stats.file.endsWith("/access.log") && <p className="rounded-lg bg-warning/10 px-3 py-2 text-xs">{t("websiteAccess.thisSiteHasNo")}</p>}
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
              <div className="rounded-lg border p-2.5"><p className="text-xs text-muted-foreground">{t("websiteAccess.requests")}</p><p className="num text-lg font-semibold">{stats.total}</p></div>
              <div className="rounded-lg border p-2.5"><p className="text-xs text-muted-foreground">{t("websiteAccess.traffic2")}</p><p className="num text-lg font-semibold">{formatBytes(stats.bytes)}</p></div>
              <div className="rounded-lg border p-2.5"><p className="text-xs text-muted-foreground">{t("websiteAccess.addressesTop10")}</p><p className="num text-lg font-semibold">{stats.ips.length}</p></div>
              <div className="rounded-lg border p-2.5"><p className="text-xs text-muted-foreground">{t("websiteAccess.errors")}</p><p className="num text-lg font-semibold">{share(stats.status.filter(([code]) => /^[45]/.test(code)).reduce((sum, [, count]) => sum + count, 0)) || "0%"}</p></div>
            </div>
            {stats.hours.length > 1 && <div>
              <p className="mb-1 text-xs text-muted-foreground">{t("websiteAccess.requestsPerHour")}</p>
              <div className="flex h-24 items-end gap-0.5" role="img" aria-label={t("websiteAccess.requestsPerHour")}>
                {stats.hours.map(([hour, count]) => <div key={hour} className="flex-1 rounded-t bg-primary/70" style={{ height: `${Math.max(3, (count / peak) * 100)}%` }} title={`${hour}:00 · ${count}`} />)}
              </div>
            </div>}
            <div className="grid gap-4 sm:grid-cols-2">
              <div><p className="mb-1 text-xs text-muted-foreground">{t("websiteAccess.statusCodes")}</p>{stats.status.map(([code, count]) => <p key={code} className="flex justify-between font-mono text-xs"><span className={statusClass(code)}>{code}</span><span>{count} · {share(count)}</span></p>)}</div>
              <div><p className="mb-1 text-xs text-muted-foreground">{t("websiteAccess.busiestAddresses")}</p>{stats.ips.map(([ip, count]) => <p key={ip} className="flex justify-between gap-2 font-mono text-xs"><span className="truncate">{ip}</span><span>{count}</span></p>)}</div>
            </div>
            <div><p className="mb-1 text-xs text-muted-foreground">{t("websiteAccess.busiestPaths")}</p>{stats.urls.map(([url, count]) => <p key={url} className="flex justify-between gap-2 font-mono text-xs"><span className="truncate" title={url}>{url}</span><span>{count}</span></p>)}</div>
          </>}
        </DialogBody>
      </DialogContent>
    </Dialog>
  );
}
