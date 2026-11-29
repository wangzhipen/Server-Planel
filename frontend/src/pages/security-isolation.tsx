import { LoadingState } from "@/components/ui/states";
import { ErrorNotice } from "@/components/error-notice";
import { useState } from "react";
import { Loader2, ShieldOff, Unplug } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { useI18n, listSep } from "@/i18n";
import { errorMessage } from "@/errors";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";

/* Host isolation: cut a host off the network except for the panel while a
   compromise is investigated, and lift it again. */

export type Isolation = { hostId: string; hostName?: string; active: boolean; allowed: string[]; by: string; note?: string; at: string };

const IPV4 = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}$/;

/** The extra addresses typed in (one per line or comma-separated) and the invalid ones. */
export function parseKeep(text: string) {
  const items = [...new Set(text.split(/[\s,，]+/).map((item) => item.trim()).filter(Boolean))];
  return { keep: items.filter((item) => IPV4.test(item) && !item.startsWith("127.")), invalid: items.filter((item) => !IPV4.test(item) || item.startsWith("127.")) };
}

export function IsolationCard({ hostId, hostName, onChanged }: { hostId: string; hostName: string; onChanged?: () => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [tick, setTick] = useState(0);
  const [open, setOpen] = useState(false);
  const [keepText, setKeepText] = useState("");
  const [note, setNote] = useState("");
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const status = useV8Query((signal) => v8Api.call<{ isolation: Isolation }>("GET", `/api/v8/security/hosts/${encodeURIComponent(hostId)}/isolation`, undefined, { signal }).then((response) => response.isolation), [hostId, tick], { passSignal: true, dedupKey: `security-isolation:${hostId}:${tick}` });
  const state = status.data;
  const { keep, invalid } = parseKeep(keepText);
  const name = hostName || hostId;
  async function isolate() {
    setBusy(true);
    try {
      await v8Api.call("POST", `/api/v8/security/hosts/${encodeURIComponent(hostId)}/isolation`, { keep, note: note.trim(), confirm: true });
      toast(tx("已隔离 {n}", "{n} is isolated", { n: name }), tx("只有面板和保留的地址还能连通。", "Only the panel and the kept addresses still get through."));
      setOpen(false);
      setTyped("");
      setTick((value) => value + 1);
      onChanged?.();
    } catch (error) {
      toast(tx("隔离失败", "Isolation failed"), errorMessage(error, t));
      setTick((value) => value + 1);
    } finally {
      setBusy(false);
    }
  }
  async function lift() {
    if (!await confirm(tx("解除 {n} 的隔离？主机恢复原来的网络访问。", "Lift the isolation of {n}? The host gets its normal network access back.", { n: name }), { title: tx("解除隔离", "Lift isolation"), confirmLabel: tx("解除", "Lift") })) return;
    setBusy(true);
    try {
      await v8Api.call("DELETE", `/api/v8/security/hosts/${encodeURIComponent(hostId)}/isolation`);
      toast(tx("已解除隔离", "Isolation lifted"), name);
      setTick((value) => value + 1);
      onChanged?.();
    } catch (error) {
      toast(tx("解除失败", "Could not lift it"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  const active = Boolean(state?.active);
  return (
    <Card className={cn(active && "border-destructive/60 bg-destructive/5")}>
      {confirmDialog}
      <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3 space-y-0">
        <div>
          <CardTitle className="flex items-center gap-2 text-base"><Unplug className="h-4 w-4" />{active ? tx("主机已隔离", "Host isolated") : tx("隔离主机", "Isolate host")}</CardTitle>
          <CardDescription>{tx("怀疑主机被入侵时使用：除面板和你保留的地址外，断开所有进出连接（包括已建立的连接、IPv6 和容器流量），DNS 查询照常。重启会解除隔离。", "For a host you suspect is compromised: every connection in and out stops (established ones, IPv6 and containers too) except the panel and addresses you keep; DNS lookups still work. A reboot lifts it.")}</CardDescription>
        </div>
        {status.loading && !state ? <LoadingState className="py-4" /> : active ? (
          <Button size="sm" variant="outline" disabled={busy} onClick={() => void lift()}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <ShieldOff className="h-4 w-4" />}{tx("解除隔离", "Lift isolation")}</Button>
        ) : (
          <Button size="sm" variant="outline" className="border-destructive/50 text-destructive hover:bg-destructive/10" disabled={busy || Boolean(status.error)} onClick={() => setOpen(true)}><Unplug className="h-4 w-4" />{tx("隔离主机", "Isolate host")}</Button>
        )}
      </CardHeader>
      <CardContent className="text-sm">
        {status.error ? <ErrorNotice error={status.error} onRetry={status.reload} compact />
          : active && state ? (
            <div className="space-y-1">
              <p>{tx("{by} 于 {at} 隔离", "Isolated by {by} at {at}", { by: state.by || tx("未知", "unknown"), at: formatTimestamp(state.at) })}{state.note ? ` · ${state.note}` : ""}</p>
              <p className="text-xs text-muted-foreground">{tx("仍可连通：{a}", "Still reachable: {a}", { a: state.allowed.join(listSep()) || "—" })}</p>
            </div>
          ) : state?.note ? <p className="text-xs text-muted-foreground">{state.note}</p> : <p className="text-xs text-muted-foreground">{tx("当前未隔离。", "Not isolated.")}</p>}
      </CardContent>
      <Dialog open={open} onOpenChange={(value) => !busy && setOpen(value)}>
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <DialogTitle>{tx("隔离 {n}", "Isolate {n}", { n: name })}</DialogTitle>
            <DialogDescription>{tx("面板的地址会自动保留。主机上的网站和服务对外将不可访问。生效后面板会立即重新连一次主机确认；连不上时主机会在 2 分钟内自动恢复。", "The panel's addresses are kept automatically. Sites and services on the host stop being reachable. The panel reconnects right after to confirm; if it cannot, the host restores itself within 2 minutes.")}</DialogDescription>
          </DialogHeader>
          <DialogBody className="space-y-3 text-sm">
            <label className="block space-y-1">
              <span className="text-xs text-muted-foreground">{tx("额外保留的 IPv4 地址（如你自己的出口 IP，可选，最多 10 个）", "Extra IPv4 addresses to keep (your own, for example; optional, up to 10)")}</span>
              <Textarea value={keepText} onChange={(event) => setKeepText(event.target.value)} rows={2} className="w-full rounded-lg border bg-background px-3 py-2 font-mono text-sm" placeholder="203.0.113.10" />
              {invalid.length ? <span className="text-xs text-destructive">{tx("无效：{v}", "Invalid: {v}", { v: invalid.join(", ") })}</span> : null}
            </label>
            <label className="block space-y-1">
              <span className="text-xs text-muted-foreground">{tx("原因（记入审计）", "Reason (goes to the audit log)")}</span>
              <Input value={note} onChange={(event) => setNote(event.target.value)} maxLength={300} className="h-9 w-full rounded-lg border bg-background px-3" />
            </label>
            <label className="block space-y-1">
              <span className="text-xs text-muted-foreground">{tx("输入主机名 {n} 确认", "Type the host name {n} to confirm", { n: name })}</span>
              <Input value={typed} onChange={(event) => setTyped(event.target.value)} className="h-9 w-full rounded-lg border bg-background px-3" autoComplete="off" />
            </label>
          </DialogBody>
          <DialogFooter>
            <Button variant="outline" disabled={busy} onClick={() => setOpen(false)}>{tx("取消", "Cancel")}</Button>
            <Button variant="destructive" disabled={busy || typed.trim() !== name || invalid.length > 0 || keep.length > 10} onClick={() => void isolate()}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Unplug className="h-4 w-4" />}{tx("隔离", "Isolate")}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </Card>
  );
}

/** A notice of the hosts the panel last left isolated, each opening its page. */
export function IsolatedHostsBanner({ refreshKey, onOpenHost }: { refreshKey: number; onOpenHost: (hostId: string) => void }) {
  const { tx } = useI18n();
  const list = useV8Query((signal) => v8Api.call<{ items: Isolation[] }>("GET", "/api/v8/security/isolation", undefined, { signal }).then((response) => response.items || []), [refreshKey], { passSignal: true, dedupKey: `security-isolations:${refreshKey}` });
  const items = list.data || [];
  if (!items.length) return null;
  return (
    <div role="status" className="flex flex-wrap items-center gap-2 rounded-xl border border-destructive/50 bg-destructive/5 px-4 py-2.5 text-sm">
      <Unplug className="h-4 w-4 text-destructive" />
      <span className="font-medium">{tx("{n} 台主机处于隔离状态：", "{n} hosts are isolated:", { n: items.length })}</span>
      {items.map((item) => <Button key={item.hostId} size="sm" variant="ghost" className="h-7 px-2" onClick={() => onOpenHost(item.hostId)} title={formatTimestamp(item.at)}>{item.hostName || item.hostId}</Button>)}
    </div>
  );
}
