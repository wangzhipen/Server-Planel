// DNS records of the stored DNS provider accounts, and DDNS entries that keep
// a name on a host's or the panel's public IP (internal/web/dns_manage.go).
import { useCallback, useEffect, useState } from "react";
import { Globe, Loader2, Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-messages";
import { formatTimestamp } from "@/lib/formatters";
import { hostDisplayName } from "@/lib/host-name";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import { DataTable, type DataColumn } from "@/components/data-table";
import { DnsAccountsDialog, kindLabel, useDnsAccounts } from "@/pages/website-ssl-extras";
import "@/i18n/pages/dns-manage";

export type DnsRecord = { id: string; name: string; type: string; value: string; ttl: number; priority?: number; proxied?: boolean; enabled: boolean };
type DdnsEntry = { id: string; account: string; zone: string; name: string; type: "A" | "AAAA"; source: "host" | "panel"; hostId?: string; minutes: number; enabled: boolean; lastIp?: string; lastChanged?: string; lastChecked?: string; lastError?: string; extra?: string[]; extraText?: string; history?: { at: string; from?: string; to: string }[] };
type HostRow = { id: string; name?: string; address?: string; os?: string; enabled?: boolean };

const field = "h-9 rounded-md border bg-background px-3 text-sm";
const recordTypes = ["A", "AAAA", "CNAME", "TXT", "MX", "NS", "SRV", "CAA"];
const records = (body: object) => v8Api.call<{ zones?: string[]; records?: DnsRecord[]; id?: string }>("POST", "/api/v8/dns/records", body);
const ddnsCall = (body: object) => v8Api.call<{ entries: DdnsEntry[] }>("POST", "/api/v8/dns/ddns", body);

/** Records sorted as a zone file reads: the zone first, then by name and type. */
export function sortRecords(list: DnsRecord[]) {
  return [...list].sort((a, b) => (a.name === "@" ? -1 : b.name === "@" ? 1 : a.name.localeCompare(b.name)) || a.type.localeCompare(b.type) || a.value.localeCompare(b.value));
}

export function DnsManagerDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t, language } = useI18n();
  const said = useCallback((text: string) => (language === "en-US" ? englishServerMessage(text) || text : text), [language]);
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const accounts = useDnsAccounts(open);
  const [accountsOpen, setAccountsOpen] = useState(false);
  const [tab, setTab] = useState<"records" | "ddns">("records");
  const [account, setAccount] = useState("");
  const [zones, setZones] = useState<string[] | null>(null);
  const [zone, setZone] = useState("");
  const [list, setList] = useState<DnsRecord[] | null>(null);
  const [editing, setEditing] = useState<DnsRecord | null>(null);
  const [entries, setEntries] = useState<DdnsEntry[] | null>(null);
  const [entry, setEntry] = useState<DdnsEntry | null>(null);
  const [entryZones, setEntryZones] = useState<string[]>([]);
  const [hosts, setHosts] = useState<HostRow[]>([]);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const kind = accounts.data?.find((item) => item.id === account)?.kind;

  useEffect(() => { if (!account && accounts.data?.length) setAccount(accounts.data[0].id); }, [accounts.data, account]);
  useEffect(() => {
    if (!open || !account) return;
    setZones(null); setZone(""); setList(null); setProblem("");
    records({ action: "zones", account }).then((result) => { const found = result.zones || []; setZones(found); setZone(found[0] || ""); }).catch((error) => { setZones([]); setProblem(errorMessage(error, t)); });
  }, [open, account, t]);
  const loadRecords = useCallback(() => {
    if (!account || !zone) return;
    setList(null); setProblem("");
    records({ action: "list", account, zone }).then((result) => setList(sortRecords(result.records || []))).catch((error) => { setList([]); setProblem(errorMessage(error, t)); });
  }, [account, zone, t]);
  useEffect(() => { if (open && tab === "records") loadRecords(); }, [open, tab, loadRecords]);
  const loadEntries = useCallback(() => { ddnsCall({ action: "list" }).then((result) => setEntries(result.entries || [])).catch((error) => setProblem(errorMessage(error, t))); }, [t]);
  useEffect(() => {
    if (!open || tab !== "ddns") return;
    loadEntries();
    v8Api.listHosts().then((result) => setHosts(((result.hosts || []) as HostRow[]).filter((host) => host.enabled !== false && !/windows/i.test(host.os || "")))).catch(() => setHosts([]));
  }, [open, tab, loadEntries]);
  useEffect(() => {
    if (!entry?.account) return;
    records({ action: "zones", account: entry.account }).then((result) => setEntryZones(result.zones || [])).catch(() => setEntryZones([]));
  }, [entry?.account]);


  async function saveRecord() {
    if (!editing) return;
    setBusy(true);
    try {
      await records({ action: "save", account, zone, record: { ...editing, ttl: Number(editing.ttl) || 0, priority: Number(editing.priority) || 0 } });
      toast(t("dnsManage.saved"));
      setEditing(null);
      loadRecords();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  async function removeRecord(item: DnsRecord) {
    if (!await confirm(t("dnsManage.deleteRecord", { name: item.name, type: item.type }), { destructive: true, confirmLabel: t("dnsManage.delete") })) return;
    try {
      await records({ action: "delete", account, zone, id: item.id, record: item });
      toast(t("dnsManage.deleted"));
      loadRecords();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    }
  }

  async function saveEntry() {
    if (!entry) return;
    setBusy(true);
    try {
      setEntries((await ddnsCall({ action: "save", entry: { ...entry, extraText: undefined, minutes: Number(entry.minutes) || 5 } })).entries);
      toast(t("dnsManage.saved"));
      setEntry(null);
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  async function entryAction(action: "run" | "delete", item: DdnsEntry) {
    if (action === "delete" && !await confirm(t("dnsManage.deleteDdns", { name: `${item.name}.${item.zone}` }), { destructive: true, confirmLabel: t("dnsManage.delete") })) return;
    setBusy(true);
    try {
      setEntries((await ddnsCall({ action, id: item.id })).entries);
      toast(action === "run" ? t("dnsManage.checked") : t("dnsManage.deleted"));
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  const accountName = (id: string) => accounts.data?.find((item) => item.id === id)?.name || id;
  const hostName = (id?: string) => hostDisplayName(id, hosts, t);
  const noAccounts = accounts.data && !accounts.data.length;
  const recordColumns: DataColumn<DnsRecord>[] = [
    { key: "name", header: t("dnsManage.name"), required: true, value: (item) => item.name, cell: (item) => <span className="font-mono">{item.name}</span> },
    { key: "type", header: t("dnsManage.type"), value: (item) => item.type, cell: (item) => <span className="font-mono text-xs">{item.type}{item.type === "MX" && item.priority ? ` ${item.priority}` : ""}</span> },
    { key: "value", header: t("dnsManage.value"), width: 320, value: (item) => item.value, cell: (item) => <span className="block max-w-[22rem] truncate font-mono text-xs" title={item.value}>{item.value}{item.proxied ? " ☁" : ""}</span> },
    { key: "ttl", header: t("dnsManage.ttl"), align: "right", value: (item) => item.ttl, cell: (item) => <span className="tabular-nums">{item.ttl === 1 ? "auto" : item.ttl}</span> },
    { key: "status", header: t("dnsManage.status"), value: (item) => (item.enabled ? 1 : 0), cell: (item) => <span className="text-xs">{item.enabled ? t("dnsManage.enabled") : t("dnsManage.disabled")}</span> },
    { key: "actions", header: "", align: "right", cell: (item) => <span className="whitespace-nowrap">
      <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t("dnsManage.edit")} title={t("dnsManage.edit")} onClick={() => setEditing({ ...item })}><Pencil className="h-3.5 w-3.5" /></Button>
      <Button size="icon" variant="ghost" className="h-7 w-7 text-destructive" aria-label={t("dnsManage.delete")} title={t("dnsManage.delete")} onClick={() => void removeRecord(item)}><Trash2 className="h-3.5 w-3.5" /></Button>
    </span> },
  ];
  const ddnsColumns: DataColumn<DdnsEntry>[] = [
    { key: "name", header: t("dnsManage.name"), required: true, value: (item) => `${item.name}.${item.zone}`, cell: (item) => <span><span className="font-mono">{item.name === "@" ? item.zone : `${item.name}.${item.zone}`}</span>{item.extra?.length ? <span className="font-mono text-xs text-muted-foreground" title={item.extra.join(", ")}> +{item.extra.length}</span> : null} <span className="text-xs text-muted-foreground">{item.type} · {accountName(item.account)}{item.enabled ? "" : ` · ${t("dnsManage.disabled")}`}</span></span> },
    { key: "source", header: t("dnsManage.source"), value: (item) => (item.source === "panel" ? t("dnsManage.sourcePanel") : hostName(item.hostId)), cell: (item) => <span className="text-xs">{item.source === "panel" ? t("dnsManage.sourcePanel") : hostName(item.hostId)} · {item.minutes} min</span> },
    { key: "lastIp", header: t("dnsManage.lastIp"), value: (item) => item.lastIp || "", cell: (item) => <span className="font-mono text-xs">{item.lastIp || "—"}{item.lastError && <span className="block max-w-[18rem] truncate font-sans text-destructive" title={said(item.lastError)}>{t("dnsManage.error")}: {said(item.lastError)}</span>}</span> },
    { key: "lastChecked", header: t("dnsManage.lastChecked"), value: (item) => item.lastChecked || "", cell: (item) => <span className="text-xs">{item.lastChecked ? formatTimestamp(item.lastChecked) : t("dnsManage.never")}</span> },
    { key: "lastChanged", header: t("dnsManage.lastChanged"), value: (item) => item.lastChanged || "", cell: (item) => <span className="text-xs" title={(item.history || []).map((change) => `${formatTimestamp(change.at)}  ${change.from || "—"} → ${change.to}`).join("\n") || undefined}>{item.lastChanged ? formatTimestamp(item.lastChanged) : t("dnsManage.never")}{item.history?.length ? <span className="block text-muted-foreground">{t("dnsManage.historyCount", { n: item.history.length })}</span> : null}</span> },
    { key: "actions", header: "", align: "right", cell: (item) => <span className="whitespace-nowrap">
      <Button size="sm" variant="ghost" disabled={busy} onClick={() => void entryAction("run", item)}>{t("dnsManage.runNow")}</Button>
      <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t("dnsManage.edit")} title={t("dnsManage.edit")} onClick={() => setEntry({ ...item })}><Pencil className="h-3.5 w-3.5" /></Button>
      <Button size="icon" variant="ghost" className="h-7 w-7 text-destructive" aria-label={t("dnsManage.delete")} title={t("dnsManage.delete")} disabled={busy} onClick={() => void entryAction("delete", item)}><Trash2 className="h-3.5 w-3.5" /></Button>
    </span> },
  ];
  return <>
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-5xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Globe className="h-5 w-5" />{t("dnsManage.title")}</DialogTitle>
          <DialogDescription>{t("dnsManage.description")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          <div className="flex flex-wrap items-center gap-2">
            <TabBar>{(["records", "ddns"] as const).map((value) => <TabBarItem key={value} active={tab === value} onClick={() => setTab(value)}>{t(`dnsManage.${value}`)}</TabBarItem>)}</TabBar>
            <Button size="sm" variant="ghost" className="ml-auto" onClick={() => setAccountsOpen(true)}>{t("dnsManage.manageAccounts")}</Button>
          </div>
          {noAccounts && <div className="flex flex-wrap items-center gap-3 rounded-lg bg-muted/50 p-3 text-muted-foreground"><span>{t("dnsManage.noAccounts")}</span><Button size="sm" className="ml-auto" onClick={() => setAccountsOpen(true)}><Plus className="h-3.5 w-3.5" />{t("dnsManage.addAccount")}</Button></div>}

          {tab === "records" && !noAccounts && <>
            <div className="flex flex-wrap items-center gap-2">
              <Select className={field} aria-label={t("dnsManage.account")} value={account} onChange={(event) => setAccount(event.target.value)}>{(accounts.data || []).map((item) => <option key={item.id} value={item.id}>{item.name} · {kindLabel(item.kind)}</option>)}</Select>
              {zones === null ? <Loader2 className="h-4 w-4 animate-spin" /> : zones.length ? <Select className={field} aria-label={t("dnsManage.zone")} value={zone} onChange={(event) => setZone(event.target.value)}>{zones.map((item) => <option key={item}>{item}</option>)}</Select> : <span className="text-muted-foreground">{t("dnsManage.noZones")}</span>}
            </div>
            <DataTable
              id="dns-records"
              rows={zone ? list ?? undefined : []}
              rowKey={(item) => item.id}
              loading={Boolean(zone) && list === null}
              emptyTitle={t("dnsManage.noRecords")}
              searchPlaceholder={t("dnsManage.search")}
              searchText={(item) => `${item.name} ${item.value}`}
              filters={[{ key: "type", label: t("dnsManage.type"), value: (item) => item.type }]}
              actions={<>
                <Button size="sm" variant="outline" disabled={!zone} aria-label={t("dnsManage.refresh")} title={t("dnsManage.refresh")} onClick={loadRecords}><RefreshCw className="h-3.5 w-3.5" /></Button>
                <Button size="sm" disabled={!zone} onClick={() => setEditing({ id: "", name: "", type: "A", value: "", ttl: 600, priority: 10, proxied: false, enabled: true })}><Plus className="h-3.5 w-3.5" />{t("dnsManage.add")}</Button>
              </>}
              columns={recordColumns}
            />
          </>}

          {tab === "ddns" && !noAccounts && <>
            <div className="flex flex-wrap items-center gap-2">
              <p className="flex-1 text-muted-foreground">{t("dnsManage.ddnsDescription")}</p>
              <Button size="sm" onClick={() => setEntry({ id: "", account: account || accounts.data?.[0]?.id || "", zone: "", name: "@", type: "A", source: "host", hostId: hosts[0]?.id || "", minutes: 5, enabled: true })}><Plus className="h-3.5 w-3.5" />{t("dnsManage.addDdns")}</Button>
            </div>
            <DataTable
              id="dns-ddns"
              rows={entries ?? undefined}
              rowKey={(item) => item.id}
              loading={entries === null && !problem}
              emptyTitle={t("dnsManage.noDdns")}
              searchable={(entries?.length ?? 0) > 8}
              columns={ddnsColumns}
            />
          </>}
          {problem && <p className="text-destructive">{problem}</p>}
        </DialogBody>
      </DialogContent>
    </Dialog>

    {editing && <Dialog open onOpenChange={(value) => { if (!value && !busy) setEditing(null); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader><DialogTitle>{editing.id ? t("dnsManage.edit") : t("dnsManage.add")} · {zone}</DialogTitle></DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          <div className="grid gap-3 sm:grid-cols-[1fr_8rem]">
            <label className="space-y-1"><span className="text-muted-foreground">{t("dnsManage.name")}</span><Input className="h-9 font-mono" value={editing.name} placeholder="www" onChange={(event) => setEditing({ ...editing, name: event.target.value })} /><span className="text-xs text-muted-foreground">{t("dnsManage.nameHint")}</span></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("dnsManage.type")}</span><Select className={`${field} w-full`} value={editing.type} onChange={(event) => setEditing({ ...editing, type: event.target.value })}>{recordTypes.map((type) => <option key={type}>{type}</option>)}</Select></label>
          </div>
          <label className="block space-y-1"><span className="text-muted-foreground">{t("dnsManage.value")}</span><Input className="h-9 font-mono" value={editing.value} onChange={(event) => setEditing({ ...editing, value: event.target.value })} /></label>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1"><span className="text-muted-foreground">{t("dnsManage.ttl")}</span><Input className="h-9" inputMode="numeric" value={editing.ttl || ""} onChange={(event) => setEditing({ ...editing, ttl: Number(event.target.value.replace(/\D/g, "")) })} /><span className="text-xs text-muted-foreground">{t("dnsManage.ttlHint")}</span></label>
            {editing.type === "MX" && <label className="space-y-1"><span className="text-muted-foreground">{t("dnsManage.priority")}</span><Input className="h-9" inputMode="numeric" value={editing.priority ?? ""} onChange={(event) => setEditing({ ...editing, priority: Number(event.target.value.replace(/\D/g, "")) })} /></label>}
          </div>
          {kind === "cloudflare" && ["A", "AAAA", "CNAME"].includes(editing.type) && <label className="flex items-center gap-2"><Checkbox checked={Boolean(editing.proxied)} onChange={(event) => setEditing({ ...editing, proxied: event.target.checked })} />{t("dnsManage.proxied")}</label>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" disabled={busy} onClick={() => setEditing(null)}>{t("dnsManage.cancel")}</Button>
          <Button disabled={busy || !editing.name.trim() || !editing.value.trim()} onClick={() => void saveRecord()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("dnsManage.save")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>}

    {entry && <Dialog open onOpenChange={(value) => { if (!value && !busy) setEntry(null); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader><DialogTitle>{entry.id ? t("dnsManage.edit") : t("dnsManage.addDdns")}</DialogTitle></DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="space-y-1"><span className="text-muted-foreground">{t("dnsManage.account")}</span><Select className={`${field} w-full`} value={entry.account} onChange={(event) => setEntry({ ...entry, account: event.target.value, zone: "" })}>{(accounts.data || []).map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}</Select></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("dnsManage.zone")}</span><Select className={`${field} w-full`} value={entry.zone} onChange={(event) => setEntry({ ...entry, zone: event.target.value })}><option value="">—</option>{entryZones.map((item) => <option key={item}>{item}</option>)}</Select></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("dnsManage.name")}</span><Input className="h-9 font-mono" value={entry.name} onChange={(event) => setEntry({ ...entry, name: event.target.value })} /></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("dnsManage.type")}</span><Select className={`${field} w-full`} value={entry.type} onChange={(event) => setEntry({ ...entry, type: event.target.value as DdnsEntry["type"] })}><option>A</option><option>AAAA</option></Select></label>
            <label className="space-y-1 sm:col-span-2"><span className="text-muted-foreground">{t("dnsManage.extraNames")}</span><Input className="h-9 font-mono" value={entry.extraText ?? (entry.extra || []).join(", ")} placeholder="www, api" onChange={(event) => setEntry({ ...entry, extraText: event.target.value, extra: event.target.value.split(/[,，\s]+/).filter(Boolean) })} /><span className="block text-xs text-muted-foreground">{t("dnsManage.extraNamesHint")}</span></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("dnsManage.source")}</span><Select className={`${field} w-full`} value={entry.source} onChange={(event) => setEntry({ ...entry, source: event.target.value as DdnsEntry["source"] })}><option value="host">{t("dnsManage.sourceHost")}</option><option value="panel">{t("dnsManage.sourcePanel")}</option></Select></label>
            {entry.source === "host" && <label className="space-y-1"><span className="text-muted-foreground">{t("dnsManage.host")}</span><Select className={`${field} w-full`} value={entry.hostId || ""} onChange={(event) => setEntry({ ...entry, hostId: event.target.value })}><option value="">—</option>{hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}</Select></label>}
            <label className="space-y-1"><span className="text-muted-foreground">{t("dnsManage.minutes")}</span><Input className="h-9" inputMode="numeric" value={entry.minutes || ""} onChange={(event) => setEntry({ ...entry, minutes: Number(event.target.value.replace(/\D/g, "")) })} /></label>
          </div>
          <label className="flex items-center gap-2"><Checkbox checked={entry.enabled} onChange={(event) => setEntry({ ...entry, enabled: event.target.checked })} />{t("dnsManage.enabled")}</label>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" disabled={busy} onClick={() => setEntry(null)}>{t("dnsManage.cancel")}</Button>
          <Button disabled={busy || !entry.zone} onClick={() => void saveEntry()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("dnsManage.save")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>}
    <DnsAccountsDialog open={accountsOpen} onOpenChange={setAccountsOpen} onChanged={() => accounts.reload()} />
    {confirmDialog}
  </>;
}
