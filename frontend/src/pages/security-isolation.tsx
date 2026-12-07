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
import "@/i18n/pages/security-isolation";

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
  const { t } = useI18n();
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
      toast(t("securityIsolation.isIsolated", { n: name }), t("securityIsolation.onlyThePanelAnd"));
      setOpen(false);
      setTyped("");
      setTick((value) => value + 1);
      onChanged?.();
    } catch (error) {
      toast(t("securityIsolation.isolationFailed"), errorMessage(error, t));
      setTick((value) => value + 1);
    } finally {
      setBusy(false);
    }
  }
  async function lift() {
    if (!await confirm(t("securityIsolation.liftTheIsolationOf", { n: name }), { title: t("securityIsolation.liftIsolation"), confirmLabel: t("securityIsolation.lift") })) return;
    setBusy(true);
    try {
      await v8Api.call("DELETE", `/api/v8/security/hosts/${encodeURIComponent(hostId)}/isolation`);
      toast(t("securityIsolation.isolationLifted"), name);
      setTick((value) => value + 1);
      onChanged?.();
    } catch (error) {
      toast(t("securityIsolation.couldNotLiftIt"), errorMessage(error, t));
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
          <CardTitle className="flex items-center gap-2 text-base"><Unplug className="h-4 w-4" />{active ? t("securityIsolation.hostIsolated") : t("securityIsolation.isolateHost")}</CardTitle>
          <CardDescription>{t("securityIsolation.forAHostYou")}</CardDescription>
        </div>
        {status.loading && !state ? <LoadingState className="py-4" /> : active ? (
          <Button size="sm" variant="outline" disabled={busy} onClick={() => void lift()}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <ShieldOff className="h-4 w-4" />}{t("securityIsolation.liftIsolation")}</Button>
        ) : (
          <Button size="sm" variant="outline" className="border-destructive/50 text-destructive hover:bg-destructive/10" disabled={busy || Boolean(status.error)} onClick={() => setOpen(true)}><Unplug className="h-4 w-4" />{t("securityIsolation.isolateHost")}</Button>
        )}
      </CardHeader>
      <CardContent className="text-sm">
        {status.error ? <ErrorNotice error={status.error} onRetry={status.reload} compact />
          : active && state ? (
            <div className="space-y-1">
              <p>{t("securityIsolation.isolatedByAt", { by: state.by || t("securityIsolation.unknown"), at: formatTimestamp(state.at) })}{state.note ? ` · ${state.note}` : ""}</p>
              <p className="text-xs text-muted-foreground">{t("securityIsolation.stillReachable", { a: state.allowed.join(listSep()) || "—" })}</p>
            </div>
          ) : state?.note ? <p className="text-xs text-muted-foreground">{state.note}</p> : <p className="text-xs text-muted-foreground">{t("securityIsolation.notIsolated")}</p>}
      </CardContent>
      <Dialog open={open} onOpenChange={(value) => !busy && setOpen(value)}>
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <DialogTitle>{t("securityIsolation.isolate", { n: name })}</DialogTitle>
            <DialogDescription>{t("securityIsolation.thePanelSAddresses")}</DialogDescription>
          </DialogHeader>
          <DialogBody className="space-y-3 text-sm">
            <label className="block space-y-1">
              <span className="text-xs text-muted-foreground">{t("securityIsolation.extraIpv4AddressesTo")}</span>
              <Textarea value={keepText} onChange={(event) => setKeepText(event.target.value)} rows={2} className="w-full rounded-lg border bg-background px-3 py-2 font-mono text-sm" placeholder="203.0.113.10" />
              {invalid.length ? <span className="text-xs text-destructive">{t("securityIsolation.invalid", { v: invalid.join(", ") })}</span> : null}
            </label>
            <label className="block space-y-1">
              <span className="text-xs text-muted-foreground">{t("securityIsolation.reasonGoesToThe")}</span>
              <Input value={note} onChange={(event) => setNote(event.target.value)} maxLength={300} className="h-9 w-full rounded-lg border bg-background px-3" />
            </label>
            <label className="block space-y-1">
              <span className="text-xs text-muted-foreground">{t("securityIsolation.typeTheHostName", { n: name })}</span>
              <Input value={typed} onChange={(event) => setTyped(event.target.value)} className="h-9 w-full rounded-lg border bg-background px-3" autoComplete="off" />
            </label>
          </DialogBody>
          <DialogFooter>
            <Button variant="outline" disabled={busy} onClick={() => setOpen(false)}>{t("securityIsolation.cancel")}</Button>
            <Button variant="destructive" disabled={busy || typed.trim() !== name || invalid.length > 0 || keep.length > 10} onClick={() => void isolate()}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Unplug className="h-4 w-4" />}{t("securityIsolation.isolate2")}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </Card>
  );
}

/** A notice of the hosts the panel last left isolated, each opening its page. */
export function IsolatedHostsBanner({ refreshKey, onOpenHost }: { refreshKey: number; onOpenHost: (hostId: string) => void }) {
  const { t } = useI18n();
  const list = useV8Query((signal) => v8Api.call<{ items: Isolation[] }>("GET", "/api/v8/security/isolation", undefined, { signal }).then((response) => response.items || []), [refreshKey], { passSignal: true, dedupKey: `security-isolations:${refreshKey}` });
  const items = list.data || [];
  if (!items.length) return null;
  return (
    <div role="status" className="flex flex-wrap items-center gap-2 rounded-xl border border-destructive/50 bg-destructive/5 px-4 py-2.5 text-sm">
      <Unplug className="h-4 w-4 text-destructive" />
      <span className="font-medium">{t("securityIsolation.hostsAreIsolated", { n: items.length })}</span>
      {items.map((item) => <Button key={item.hostId} size="sm" variant="ghost" className="h-7 px-2" onClick={() => onOpenHost(item.hostId)} title={formatTimestamp(item.at)}>{item.hostName || item.hostId}</Button>)}
    </div>
  );
}
