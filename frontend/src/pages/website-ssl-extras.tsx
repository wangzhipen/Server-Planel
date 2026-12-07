import { ErrorNotice } from "@/components/error-notice";
import { hostDisplayName } from "@/lib/host-name";
import { useState } from "react";
import { Copy, Globe, Loader2, Plus, ShieldCheck, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { localize, useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-messages";
import { useV8Query } from "@/hooks/use-v8-query";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { daysLeft, type SiteCert } from "@/pages/website-ssl";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/website-ssl-extras";

/* DNS accounts for DNS-01 validation, every certificate across hosts by
   expiry, and copying one certificate to other sites. */

export type DnsAccount = { id: string; name: string; kind: "aliyun" | "tencent" | "cloudflare"; hint: string; createdAt: string };

export const DNS_KINDS = [
  { kind: "aliyun", zh: "阿里云 DNS", en: "Alibaba Cloud DNS" },
  { kind: "tencent", zh: "腾讯云 DNSPod", en: "Tencent Cloud DNSPod" },
  { kind: "cloudflare", zh: "Cloudflare", en: "Cloudflare" },
] as const;

const field = "h-9 w-full rounded-md border bg-background px-3 text-sm";

export function kindLabel(kind: string) {
  const item = DNS_KINDS.find((entry) => entry.kind === kind);
  return item ? localize(item.zh, item.en) : kind;
}

function serverText(text?: string) {
  return text ? localize(text, englishServerMessage(text) || text) : "";
}

/** The certificates sorted for the overview: soonest expiry first, failed
    and expired ones on top. */
export function sortByExpiry(certs: SiteCert[]) {
  const key = (cert: SiteCert) => (cert.notAfter ? daysLeft(cert.notAfter) ?? 99999 : -99999);
  return [...certs].sort((a, b) => key(a) - key(b) || a.domain.localeCompare(b.domain));
}

/** Domains a copy can go to: the certificate's names, with wildcards shown
    as an example subdomain to edit. */
export function copySuggestions(cert: SiteCert) {
  return cert.names.map((name) => (name.startsWith("*.") ? "app." + name.slice(2) : name));
}

export function useDnsAccounts(enabled = true) {
  return useV8Query((signal) => v8Api.call<{ accounts: DnsAccount[] }>("GET", "/api/v8/site-ssl/dns-accounts", undefined, { signal }).then((response) => response.accounts ?? []), [], { enabled, passSignal: true, dedupKey: "ssl-dns-accounts" });
}

export function DnsAccountsDialog({ open, onOpenChange, onChanged }: { open: boolean; onOpenChange: (open: boolean) => void; onChanged?: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const accounts = useDnsAccounts(open);
  const [draft, setDraft] = useState({ name: "", kind: "aliyun", id: "", secret: "", token: "" });
  const [busy, setBusy] = useState(false);
  const [zones, setZones] = useState<{ name: string; zones: string[] } | null>(null);
  const add = async () => {
    setBusy(true);
    try {
      const response = await v8Api.call<{ account: DnsAccount; zones: string[] }>("POST", "/api/v8/site-ssl/dns-accounts", draft);
      setZones({ name: response.account.name, zones: response.zones });
      setDraft({ name: "", kind: draft.kind, id: "", secret: "", token: "" });
      accounts.reload();
      onChanged?.();
    } catch (error) {
      toast(t("websiteSslExtras.couldNotAddIt"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  const remove = async (account: DnsAccount) => {
    if (!await confirm(t("websiteSslExtras.thePanelForgetsThese"), { title: t("websiteSslExtras.deleteDnsAccount"), confirmLabel: t("websiteSslExtras.delete"), destructive: true })) return;
    try {
      await v8Api.call("DELETE", `/api/v8/site-ssl/dns-accounts/${encodeURIComponent(account.id)}`);
      accounts.reload();
      onChanged?.();
    } catch (error) {
      toast(t("websiteSslExtras.deleteFailed"), errorMessage(error, t));
    }
  };
  const cloudflare = draft.kind === "cloudflare";
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Globe className="h-5 w-5" />{t("websiteSslExtras.dnsAccounts")}</DialogTitle>
          <DialogDescription>{t("websiteSslExtras.answerLetSEncrypt")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-1.5">
          {accounts.loading && !accounts.data && <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />}
          {accounts.error && <p className="text-sm text-destructive">{errorMessage(accounts.error, t)}</p>}
          {accounts.data?.length === 0 && <p className="text-sm text-muted-foreground">{t("websiteSslExtras.noDnsAccountsYet")}</p>}
          {accounts.data?.map((account) => (
            <div key={account.id} className="flex items-center gap-2 rounded-md border px-3 py-2 text-sm">
              <span className="font-medium">{account.name}</span>
              <Badge variant="outline">{kindLabel(account.kind)}</Badge>
              <span className="font-mono text-xs text-muted-foreground">{account.hint}</span>
              <Button size="sm" variant="ghost" className="ml-auto" onClick={() => void remove(account)} aria-label={t("websiteSslExtras.delete")}><Trash2 className="h-4 w-4" /></Button>
            </div>
          ))}
        </div>
        <div className="space-y-2 rounded-xl border p-3">
          <p className="text-sm font-medium">{t("websiteSslExtras.addAnAccount")}</p>
          <div className="grid gap-2 sm:grid-cols-2">
            <Input className={`w-auto ${field}`} value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} placeholder={t("websiteSslExtras.nameEGMain")} />
            <Select className={`w-auto ${field}`} value={draft.kind} onChange={(event) => setDraft({ ...draft, kind: event.target.value })}>{DNS_KINDS.map((item) => <option key={item.kind} value={item.kind}>{tx(item.zh, item.en)}</option>)}</Select>
            {cloudflare ? <Input className={cn(field, "font-mono sm:col-span-2")} type="password" autoComplete="off" value={draft.token} onChange={(event) => setDraft({ ...draft, token: event.target.value })} placeholder={t("websiteSslExtras.apiTokenZoneRead")} /> : <>
              <Input className={`w-auto ${cn(field, "font-mono")}`} autoComplete="off" value={draft.id} onChange={(event) => setDraft({ ...draft, id: event.target.value })} placeholder={draft.kind === "tencent" ? "SecretId" : "AccessKey ID"} />
              <Input className={`w-auto ${cn(field, "font-mono")}`} type="password" autoComplete="off" value={draft.secret} onChange={(event) => setDraft({ ...draft, secret: event.target.value })} placeholder={draft.kind === "tencent" ? "SecretKey" : "AccessKey Secret"} />
            </>}
          </div>
          <div className="flex items-center justify-between gap-2">
            <p className="text-xs text-muted-foreground">{t("websiteSslExtras.theCredentialsAreChecked")}</p>
            <Button size="sm" onClick={() => void add()} disabled={busy || !draft.name.trim() || (cloudflare ? !draft.token.trim() : !draft.id.trim() || !draft.secret.trim())}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plus className="h-4 w-4" />}{t("websiteSslExtras.checkAndAdd")}</Button>
          </div>
          {zones && <p className="rounded-md bg-muted p-2 text-xs">{t("websiteSslExtras.addedItManages", { name: zones.name })}<span className="font-mono">{zones.zones.length ? zones.zones.join(", ") : t("websiteSslExtras.none")}</span></p>}
        </div>
        {confirmDialog}
      </DialogContent>
    </Dialog>
  );
}

export function CopyCertDialog({ cert, open, onOpenChange, onDone }: { cert: SiteCert; open: boolean; onOpenChange: (open: boolean) => void; onDone?: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { enabled: open, passSignal: true, dedupKey: "hosts-list" });
  const [rows, setRows] = useState<{ hostId: string; domain: string }[]>(() => [{ hostId: "", domain: copySuggestions(cert).find((name) => name !== cert.domain) || "" }]);
  const [busy, setBusy] = useState(false);
  const [results, setResults] = useState<{ hostId: string; domain: string; error?: string }[] | null>(null);
  const hostList = hosts.data?.hosts ?? [];
  const hostName = (id: string) => hostDisplayName(id, hosts.data?.hosts, t);
  const setRow = (index: number, patch: Partial<{ hostId: string; domain: string }>) => setRows((current) => current.map((row, i) => (i === index ? { ...row, ...patch } : row)));
  const send = async () => {
    setBusy(true);
    try {
      const targets = rows.filter((row) => row.domain.trim()).map((row) => ({ hostId: row.hostId || hostList[0]?.id || "", domain: row.domain.trim().toLowerCase() }));
      const response = await v8Api.call<{ results: { hostId: string; domain: string; error?: string }[] }>("POST", "/api/v8/site-ssl/copy", { id: cert.id, targets });
      setResults(response.results);
      onDone?.();
    } catch (error) {
      toast(t("websiteSslExtras.copyFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Copy className="h-5 w-5" />{t("websiteSslExtras.deployToOtherSites")} · {cert.domain}</DialogTitle>
          <DialogDescription>{t("websiteSslExtras.installThisCertificateOn")}</DialogDescription>
        </DialogHeader>
        <p className="text-xs text-muted-foreground">{t("websiteSslExtras.certificateNames")}<span className="font-mono">{cert.names.join(", ")}</span></p>
        <div className="space-y-1.5">
          {rows.map((row, index) => (
            <div key={index} className="flex items-center gap-2">
              <Select className={`w-auto ${cn(field, "w-48")}`} value={row.hostId || hostList[0]?.id || ""} onChange={(event) => setRow(index, { hostId: event.target.value })} aria-label={t("websiteSslExtras.host")}>{hostList.map((host) => <option key={host.id} value={host.id}>{host.name}</option>)}</Select>
              <Input className={`w-auto ${cn(field, "font-mono")}`} value={row.domain} onChange={(event) => setRow(index, { domain: event.target.value })} placeholder="app.example.com" aria-label={t("websiteSslExtras.siteDomain")} />
              <Button size="sm" variant="ghost" onClick={() => setRows((current) => current.filter((_, i) => i !== index))} disabled={rows.length === 1} aria-label={t("websiteSslExtras.delete")}><Trash2 className="h-4 w-4" /></Button>
            </div>
          ))}
          <Button size="sm" variant="outline" onClick={() => setRows((current) => [...current, { hostId: "", domain: "" }])} disabled={rows.length >= 50}><Plus className="h-4 w-4" />{t("websiteSslExtras.addSite")}</Button>
        </div>
        {results && <div className="space-y-1 rounded-md bg-muted/50 p-2 text-sm">{results.map((result) => <p key={result.hostId + result.domain} className={result.error ? "text-destructive" : "text-emerald-600 dark:text-emerald-400"}>{result.domain}（{hostName(result.hostId)}）：{result.error ? serverText(result.error) : t("websiteSslExtras.installed")}</p>)}</div>}
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={() => onOpenChange(false)}>{t("websiteSslExtras.close")}</Button>
          <Button onClick={() => void send()} disabled={busy || !hostList.length || !rows.some((row) => row.domain.trim())}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Copy className="h-4 w-4" />}{t("websiteSslExtras.deploy")}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

export function CertOverviewDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useI18n();
  const certs = useV8Query((signal) => v8Api.call<{ certs: SiteCert[] }>("GET", "/api/v8/site-ssl/certs", undefined, { signal }).then((response) => sortByExpiry(response.certs ?? [])), [], { enabled: open, passSignal: true, dedupKey: "ssl-all-certs" });
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { enabled: open, passSignal: true, dedupKey: "hosts-list" });
  const accounts = useDnsAccounts(open);
  const [copying, setCopying] = useState<SiteCert | null>(null);
  const [dnsOpen, setDnsOpen] = useState(false);
  const hostName = (id: string) => hostDisplayName(id, hosts.data?.hosts, t);
  const accountName = (id?: string) => accounts.data?.find((account) => account.id === id)?.name || id;
  const list = certs.data ?? [];
  const soon = list.filter((cert) => (daysLeft(cert.notAfter) ?? 999) <= 14).length;
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-4xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><ShieldCheck className="h-5 w-5" />{t("websiteSslExtras.allCertificates")}</DialogTitle>
          <DialogDescription>{t("websiteSslExtras.everyPanelManagedSite")}</DialogDescription>
        </DialogHeader>
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <Badge variant="outline">{t("websiteSslExtras.total", { n: list.length })}</Badge>
          {soon > 0 && <Badge variant="outline" className="border-amber-500/40 text-amber-600 dark:text-amber-400">{t("websiteSslExtras.expireWithin14Days", { n: soon })}</Badge>}
          <Button size="sm" variant="outline" className="ml-auto" onClick={() => setDnsOpen(true)}><Globe className="h-4 w-4" />{t("websiteSslExtras.dnsAccounts")}</Button>
        </div>
        {certs.loading && !certs.data && <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />}
        {certs.error && <ErrorNotice error={certs.error} onRetry={certs.reload} compact />}
        {certs.data?.length === 0 && <p className="text-sm text-muted-foreground">{t("websiteSslExtras.noCertificatesYet")}</p>}
        <div className="divide-y rounded-xl border">
          {list.map((cert) => {
            const days = daysLeft(cert.notAfter);
            const tone = days === undefined ? "text-destructive" : days < 0 ? "text-destructive" : days <= 14 ? "text-amber-600 dark:text-amber-400" : "text-emerald-600 dark:text-emerald-400";
            return (
              <div key={cert.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-sm">
                <div className="min-w-0 flex-1 basis-64">
                  <p className="truncate font-medium">{cert.domain}{cert.wildcard && <Badge variant="outline" className="ml-2">{t("websiteSslExtras.wildcard")}</Badge>}</p>
                  <p className="truncate text-xs text-muted-foreground">{hostName(cert.hostId)} · {cert.source === "copy" ? t("websiteSslExtras.copyOf", { id: cert.copyOf || "" }) : cert.source === "upload" ? t("websiteSslExtras.uploaded") : cert.dnsAccount ? t("websiteSslExtras.dns", { a: accountName(cert.dnsAccount) || "" }) : t("websiteSslExtras.http")}{cert.copiedTo?.length ? ` · ${t("websiteSslExtras.onOtherSites", { n: cert.copiedTo.length })}` : ""}{cert.autoRenew ? ` · ${t("websiteSslExtras.autoRenew")}` : ""}</p>
                  {cert.lastError && <p className="truncate text-xs text-destructive" title={cert.lastError}>{serverText(cert.lastError)}</p>}
                </div>
                <span className={cn("num w-28 text-right text-xs", tone)}>{cert.state === "issuing" ? t("websiteSslExtras.issuing") : days === undefined ? t("websiteSslExtras.notIssued") : days < 0 ? t("websiteSslExtras.expired") : t("websiteSslExtras.daysLeft", { n: days })}</span>
                {cert.notAfter && cert.source !== "copy" && <Button size="sm" variant="ghost" onClick={() => setCopying(cert)}><Copy className="h-4 w-4" />{t("websiteSslExtras.deployElsewhere")}</Button>}
              </div>
            );
          })}
        </div>
        {copying && <CopyCertDialog cert={copying} open onOpenChange={(value) => { if (!value) setCopying(null); }} onDone={() => certs.reload()} />}
        <DnsAccountsDialog open={dnsOpen} onOpenChange={setDnsOpen} onChanged={() => accounts.reload()} />
      </DialogContent>
    </Dialog>
  );
}
