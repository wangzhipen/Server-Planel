// DNS records of the stored DNS provider accounts, and DDNS entries that keep
// a name on a host's or the panel's public IP (internal/web/dns_manage.go).
import { useCallback, useEffect, useMemo, useState } from "react";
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
import { LoadingState } from "@/components/ui/states";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { DnsAccountsDialog, kindLabel, useDnsAccounts } from "@/pages/website-ssl-extras";
import "@/i18n/pages/dns-manage";

export type DnsRecord = { id: string; name: string; type: string; value: string; ttl: number; priority?: number; proxied?: boolean; enabled: boolean };
type DdnsEntry = { id: string; account: string; zone: string; name: string; type: "A" | "AAAA"; source: "host" | "panel"; hostId?: string; minutes: number; enabled: boolean; lastIp?: string; lastChanged?: string; lastChecked?: string; lastError?: string };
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
  const [search, setSearch] = useState("");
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

  const shown = useMemo(() => {
    const needle = search.trim().toLowerCase();
    return (list || []).filter((item) => !needle || item.name.toLowerCase().includes(needle) || item.value.toLowerCase().includes(needle));
  }, [list, search]);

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
      setEntries((await ddnsCall({ action: "save", entry: { ...entry, minutes: Number(entry.minutes) || 5 } })).entries);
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
              <Input className={`${field} min-w-0 flex-1`} value={search} placeholder={t("dnsManage.search")} onChange={(event) => setSearch(event.target.value)} />
              <Button size="sm" variant="outline" disabled={!zone} onClick={loadRecords}><RefreshCw className="h-3.5 w-3.5" /></Button>
              <Button size="sm" disabled={!zone} onClick={() => setEditing({ id: "", name: "", type: "A", value: "", ttl: 600, priority: 10, proxied: false, enabled: true })}><Plus className="h-3.5 w-3.5" />{t("dnsManage.add")}</Button>
            </div>
            <div className="max-h-[55vh] overflow-auto rounded-lg border">
              <Table>
                <TableHeader><TableRow><TableHead>{t("dnsManage.name")}</TableHead><TableHead>{t("dnsManage.type")}</TableHead><TableHead>{t("dnsManage.value")}</TableHead><TableHead className="text-right">{t("dnsManage.ttl")}</TableHead><TableHead>{t("dnsManage.status")}</TableHead><TableHead className="text-right">{t("dnsManage.actions")}</TableHead></TableRow></TableHeader>
                <TableBody>
                  {zone && list === null && <TableRow><TableCell colSpan={6} className="text-center"><LoadingState className="py-4" /></TableCell></TableRow>}
                  {shown.map((item) => <TableRow key={item.id}>
                    <TableCell className="font-mono">{item.name}</TableCell>
                    <TableCell className="font-mono text-xs">{item.type}{item.type === "MX" && item.priority ? ` ${item.priority}` : ""}</TableCell>
                    <TableCell className="max-w-[22rem] truncate font-mono text-xs" title={item.value}>{item.value}{item.proxied ? " ☁" : ""}</TableCell>
                    <TableCell className="text-right tabular-nums">{item.ttl === 1 ? "auto" : item.ttl}</TableCell>
                    <TableCell className="text-xs">{item.enabled ? t("dnsManage.enabled") : t("dnsManage.disabled")}</TableCell>
                    <TableCell className="whitespace-nowrap text-right">
                      <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t("dnsManage.edit")} title={t("dnsManage.edit")} onClick={() => setEditing({ ...item })}><Pencil className="h-3.5 w-3.5" /></Button>
                      <Button size="icon" variant="ghost" className="h-7 w-7 text-destructive" aria-label={t("dnsManage.delete")} title={t("dnsManage.delete")} onClick={() => void removeRecord(item)}><Trash2 className="h-3.5 w-3.5" /></Button>
                    </TableCell>
                  </TableRow>)}
                  {list && !shown.length && <TableRow><TableCell colSpan={6} className="text-center text-muted-foreground">{t("dnsManage.noRecords")}</TableCell></TableRow>}
                </TableBody>
              </Table>
            </div>
          </>}

          {tab === "ddns" && !noAccounts && <>
            <div className="flex flex-wrap items-center gap-2">
              <p className="flex-1 text-muted-foreground">{t("dnsManage.ddnsDescription")}</p>
              <Button size="sm" onClick={() => setEntry({ id: "", account: account || accounts.data?.[0]?.id || "", zone: "", name: "@", type: "A", source: "host", hostId: hosts[0]?.id || "", minutes: 5, enabled: true })}><Plus className="h-3.5 w-3.5" />{t("dnsManage.addDdns")}</Button>
            </div>
            <div className="overflow-auto rounded-lg border">
              <Table>
                <TableHeader><TableRow><TableHead>{t("dnsManage.name")}</TableHead><TableHead>{t("dnsManage.source")}</TableHead><TableHead>{t("dnsManage.lastIp")}</TableHead><TableHead>{t("dnsManage.lastChecked")}</TableHead><TableHead>{t("dnsManage.lastChanged")}</TableHead><TableHead className="text-right">{t("dnsManage.actions")}</TableHead></TableRow></TableHeader>
                <TableBody>
                  {entries === null && <TableRow><TableCell colSpan={6} className="text-center"><LoadingState className="py-4" /></TableCell></TableRow>}
                  {entries?.map((item) => <TableRow key={item.id}>
                    <TableCell><span className="font-mono">{item.name === "@" ? item.zone : `${item.name}.${item.zone}`}</span> <span className="text-xs text-muted-foreground">{item.type} · {accountName(item.account)}{item.enabled ? "" : ` · ${t("dnsManage.disabled")}`}</span></TableCell>
                    <TableCell className="text-xs">{item.source === "panel" ? t("dnsManage.sourcePanel") : hostName(item.hostId)} · {item.minutes} min</TableCell>
                    <TableCell className="font-mono text-xs">{item.lastIp || "—"}{item.lastError && <span className="block max-w-[18rem] truncate font-sans text-destructive" title={said(item.lastError)}>{t("dnsManage.error")}: {said(item.lastError)}</span>}</TableCell>
                    <TableCell className="text-xs">{item.lastChecked ? formatTimestamp(item.lastChecked) : t("dnsManage.never")}</TableCell>
                    <TableCell className="text-xs">{item.lastChanged ? formatTimestamp(item.lastChanged) : t("dnsManage.never")}</TableCell>
                    <TableCell className="whitespace-nowrap text-right">
                      <Button size="sm" variant="ghost" disabled={busy} onClick={() => void entryAction("run", item)}>{t("dnsManage.runNow")}</Button>
                      <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t("dnsManage.edit")} title={t("dnsManage.edit")} onClick={() => setEntry({ ...item })}><Pencil className="h-3.5 w-3.5" /></Button>
                      <Button size="icon" variant="ghost" className="h-7 w-7 text-destructive" aria-label={t("dnsManage.delete")} title={t("dnsManage.delete")} disabled={busy} onClick={() => void entryAction("delete", item)}><Trash2 className="h-3.5 w-3.5" /></Button>
                    </TableCell>
                  </TableRow>)}
                  {entries && !entries.length && <TableRow><TableCell colSpan={6} className="text-center text-muted-foreground">{t("dnsManage.noDdns")}</TableCell></TableRow>}
                </TableBody>
              </Table>
            </div>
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
