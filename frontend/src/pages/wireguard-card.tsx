// WireGuard interfaces and their clients on a Linux host
// (internal/web/wireguard.go).
import { useEffect, useRef, useState } from "react";
import { Activity, Loader2, Plus, RefreshCw, Shield } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-messages";
import { useV8Query } from "@/hooks/use-v8-query";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { copyText } from "@/lib/clipboard";
import { save } from "@/lib/chart-export";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { openAppPath } from "@/lib/app-navigate";
import "@/i18n/pages/usability-fixes";
import { Checkbox } from "@/components/ui/checkbox";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { QrImage } from "@/pages/account-settings";
import "@/i18n/pages/wireguard";

type Peer = { name: string; publicKey: string; allowedIps: string; endpoint?: string; latestHandshake?: number; rx?: number; tx?: number };
type Iface = { name: string; address: string; listenPort?: number; endpoint?: string; dns?: string; publicKey?: string; active: boolean; enabled: boolean; peers: Peer[] };
type Status = { installed: boolean; interfaces: Iface[] };
type Sample = { at: number; rx: number; tx: number; handshake: number };

// PeerSpark draws a client's traffic rate between samples taken while the
// card watches live, and marks samples whose last handshake is over three
// minutes old (the client is probably gone).
function PeerSpark({ samples }: { samples: Sample[] }) {
  const { t } = useI18n();
  if (samples.length < 2) return <span className="text-xs text-muted-foreground">{t("wireguard.sparkWaiting")}</span>;
  const rates = samples.slice(1).map((sample, index) => {
    const before = samples[index];
    const seconds = Math.max(1, (sample.at - before.at) / 1000);
    return { at: sample.at, rate: Math.max(0, (sample.rx - before.rx + sample.tx - before.tx) / seconds), stale: !sample.handshake || sample.at / 1000 - sample.handshake > 180 };
  });
  const top = Math.max(1, ...rates.map((item) => item.rate));
  const width = 120;
  const height = 24;
  const step = rates.length > 1 ? width / (rates.length - 1) : width;
  const points = rates.map((item, index) => `${(index * step).toFixed(1)},${(height - 2 - (item.rate / top) * (height - 4)).toFixed(1)}`).join(" ");
  const last = rates[rates.length - 1];
  return <span className="inline-flex items-center gap-1.5" title={t("wireguard.sparkHint")}>
    <svg width={width} height={height} viewBox={`0 0 ${width} ${height}`} className="text-primary" aria-hidden="true">
      {rates.map((item, index) => item.stale ? <rect key={item.at} x={Math.max(0, index * step - step / 2)} y={0} width={step} height={height} className="fill-warning/15" /> : null)}
      <polyline points={points} fill="none" stroke="currentColor" strokeWidth={1.5} />
    </svg>
    <span className="text-xs text-muted-foreground">{formatBytes(last.rate)}/s</span>
  </span>;
}

export function WireGuardCard({ hostId, hostAddress }: { hostId: string; hostAddress?: string }) {
  const { t, language } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const endpoint = `/api/v8/hosts/${encodeURIComponent(hostId)}/wireguard`;
  const status = useV8Query((signal) => v8Api.call<{ status: Status }>("POST", endpoint, { action: "status" }, { signal }).then((result) => result.status), [endpoint], { passSignal: true, timeoutMs: 60000, dedupKey: `wireguard-${hostId}` });
  const [busy, setBusy] = useState("");
  const [creating, setCreating] = useState(false);
  const [adding, setAdding] = useState<Iface | null>(null);
  const [config, setConfig] = useState<{ name: string; text: string } | null>(null);
  const [adopting, setAdopting] = useState<Iface | null>(null);
  const [live, setLive] = useState(false);
  const samples = useRef(new Map<string, Sample[]>());
  const [, setTick] = useState(0);
  useEffect(() => {
    if (!live) return;
    const timer = window.setInterval(() => status.reload(), 15000);
    return () => window.clearInterval(timer);
  }, [live, status.reload]);
  useEffect(() => {
    if (!status.data) return;
    const now = Date.now();
    for (const iface of status.data.interfaces) {
      for (const peer of iface.peers) {
        const key = `${iface.name}/${peer.publicKey}`;
        const list = samples.current.get(key) || [];
        const sample = { at: now, rx: peer.rx || 0, tx: peer.tx || 0, handshake: peer.latestHandshake || 0 };
        const previous = list[list.length - 1];
        const next = previous && (sample.rx < previous.rx || sample.tx < previous.tx) ? [sample] : [...list, sample].slice(-40);
        samples.current.set(key, next);
      }
    }
    setTick((value) => value + 1);
  }, [status.data]);
  const said = (text: string) => (language === "en-US" ? englishServerMessage(text) || text : text);

  async function act(key: string, body: object, after?: (result: { warnings?: string[]; config?: string }) => void) {
    setBusy(key);
    try {
      const result = await v8Api.call<{ warnings?: string[]; config?: string }>("POST", endpoint, body);
      for (const warning of result.warnings || []) toast(said(warning));
      after?.(result);
      status.reload();
      return true;
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
      return false;
    } finally {
      setBusy("");
    }
  }

  const data = status.data;
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div>
            <CardTitle className="flex items-center gap-2"><Shield className="h-4 w-4 text-primary" />{t("wireguard.title")}</CardTitle>
            <CardDescription>{t("wireguard.description")}</CardDescription>
          </div>
          <div className="flex gap-2">
            {data?.interfaces.some((item) => item.peers.length > 0) && <Button size="sm" variant={live ? "default" : "outline"} onClick={() => setLive(!live)} title={t("wireguard.liveHint")}><Activity className="h-4 w-4" />{live ? t("wireguard.liveOn") : t("wireguard.live")}</Button>}
            <Button size="sm" variant="outline" disabled={status.loading} onClick={() => status.reload()}>{status.loading ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{t("wireguard.refresh")}</Button>
            {data?.installed && <Button size="sm" onClick={() => setCreating(true)}><Plus className="h-4 w-4" />{t("wireguard.newInterface")}</Button>}
          </div>
        </div>
      </CardHeader>
      <CardContent className="space-y-4 text-sm">
        {status.error && <p className="text-destructive">{errorMessage(status.error, t)}</p>}
        {data && !data.installed && <div className="flex flex-wrap items-center gap-3"><p className="text-muted-foreground">{t("wireguard.notInstalled")}</p><Button className="ml-auto" variant="outline" size="sm" onClick={() => openAppPath(`/hosts/${encodeURIComponent(hostId)}/software`)}>{t("usabilityFixes.installIt")}</Button></div>}
        {data?.installed && data.interfaces.length === 0 && <p className="text-muted-foreground">{t("wireguard.empty")}</p>}
        {data?.interfaces.map((item) => (
          <div key={item.name} className="space-y-2 rounded-lg border p-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-mono font-medium">{item.name}</span>
                <Badge variant={item.active ? "success" : "secondary"}>{item.active ? t("wireguard.active") : t("wireguard.inactive")}</Badge>
                {item.enabled && <Badge variant="outline">{t("wireguard.autostart")}</Badge>}
                <span className="font-mono text-xs text-muted-foreground">{item.address}{item.listenPort ? ` · UDP ${item.listenPort}` : ""}{item.endpoint ? ` · ${item.endpoint}` : ""}</span>
                {!item.endpoint && <span className="text-xs text-muted-foreground">{t("wireguard.notPanel")}</span>}
                {!item.endpoint && <Button size="sm" variant="link" className="h-auto p-0 text-xs" disabled={Boolean(busy)} onClick={() => setAdopting(item)}>{t("wireguard.adopt")}</Button>}
              </div>
              <div className="flex flex-wrap gap-1.5">
                {item.endpoint && <Button size="sm" variant="outline" disabled={Boolean(busy)} onClick={() => setAdding(item)}><Plus className="h-4 w-4" />{t("wireguard.addPeer")}</Button>}
                {item.active
                  ? <>
                    <Button size="sm" variant="outline" disabled={Boolean(busy)} onClick={() => void act(`restart-${item.name}`, { action: "restart", interface: item.name })}>{busy === `restart-${item.name}` && <Loader2 className="h-4 w-4 animate-spin" />}{t("wireguard.restart")}</Button>
                    <Button size="sm" variant="outline" disabled={Boolean(busy)} onClick={() => void act(`down-${item.name}`, { action: "down", interface: item.name })}>{busy === `down-${item.name}` && <Loader2 className="h-4 w-4 animate-spin" />}{t("wireguard.down")}</Button>
                  </>
                  : <Button size="sm" variant="outline" disabled={Boolean(busy)} onClick={() => void act(`up-${item.name}`, { action: "up", interface: item.name })}>{busy === `up-${item.name}` && <Loader2 className="h-4 w-4 animate-spin" />}{t("wireguard.up")}</Button>}
                <Button size="sm" variant="ghost" className="text-destructive" disabled={Boolean(busy)} onClick={async () => {
                  if (await confirm(t("wireguard.deleteConfirm", { name: item.name }), { destructive: true, requireText: item.name, confirmLabel: t("wireguard.delete") })) void act(`delete-${item.name}`, { action: "delete", interface: item.name });
                }}>{t("wireguard.delete")}</Button>
              </div>
            </div>
            {item.peers.length === 0 ? <p className="text-xs text-muted-foreground">{t("wireguard.noPeers")}</p> : (
              <Table>
                <TableHeader><TableRow>
                  <TableHead>{t("wireguard.peerName")}</TableHead>
                  <TableHead>{t("wireguard.peerAddress2")}</TableHead>
                  <TableHead>{t("wireguard.lastSeen")}</TableHead>
                  <TableHead>{t("wireguard.traffic")}</TableHead>
                  <TableHead className="w-20" />
                </TableRow></TableHeader>
                <TableBody>
                  {item.peers.map((peer) => (
                    <TableRow key={peer.publicKey}>
                      <TableCell><div className="font-medium">{peer.name || "—"}</div><div className="font-mono text-xs text-muted-foreground">{peer.publicKey.slice(0, 16)}…</div></TableCell>
                      <TableCell className="font-mono text-xs">{peer.allowedIps}{peer.endpoint ? <div className="text-muted-foreground">{peer.endpoint}</div> : null}</TableCell>
                      <TableCell className="text-xs">{peer.latestHandshake ? formatTimestamp(new Date(peer.latestHandshake * 1000).toISOString()) : <span className="text-muted-foreground">{t("wireguard.never")}</span>}</TableCell>
                      <TableCell className="text-xs"><div>{formatBytes(peer.rx || 0)} / {formatBytes(peer.tx || 0)}</div>{live && <PeerSpark samples={samples.current.get(`${item.name}/${peer.publicKey}`) || []} />}</TableCell>
                      <TableCell>{item.endpoint && <Button size="sm" variant="ghost" className="text-destructive" disabled={Boolean(busy)} onClick={async () => {
                        if (await confirm(t("wireguard.removeConfirm", { name: peer.name || peer.publicKey.slice(0, 16) }), { destructive: true, confirmLabel: t("wireguard.remove") })) void act(`remove-${peer.publicKey}`, { action: "removePeer", interface: item.name, publicKey: peer.publicKey });
                      }}>{t("wireguard.remove")}</Button>}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </div>
        ))}
      </CardContent>
      {creating && <CreateDialog hostAddress={hostAddress} existing={data?.interfaces || []} busy={busy === "create"} onClose={() => setCreating(false)} onCreate={async (create) => { if (await act("create", { action: "create", create })) setCreating(false); }} />}
      {adding && <AddPeerDialog iface={adding} busy={busy === "addPeer"} onClose={() => setAdding(null)} onAdd={async (peer) => {
        await act("addPeer", { action: "addPeer", peer: { ...peer, interface: adding.name } }, (result) => { if (result.config) { setConfig({ name: peer.name, text: result.config }); setAdding(null); } });
      }} />}
      {config && <ConfigDialog name={config.name} text={config.text} onClose={() => setConfig(null)} />}
      {adopting && <AdoptDialog iface={adopting} hostAddress={hostAddress} busy={busy === "adopt"} onClose={() => setAdopting(null)} onAdopt={async (body) => { if (await act("adopt", { action: "adopt", interface: adopting.name, ...body })) { toast(t("wireguard.adopted", { name: adopting.name })); setAdopting(null); } }} />}
    </Card>
  );
}

function nextFree(existing: Iface[]) {
  for (let third = 8; third < 250; third += 1) {
    const network = `10.${third}.0.`;
    if (!existing.some((item) => item.address.startsWith(network))) return `${network}1/24`;
  }
  return "10.8.0.1/24";
}

function CreateDialog({ hostAddress, existing, busy, onClose, onCreate }: { hostAddress?: string; existing: Iface[]; busy: boolean; onClose: () => void; onCreate: (create: object) => void }) {
  const { t } = useI18n();
  const ports = existing.map((item) => item.listenPort);
  let firstPort = 51820;
  while (ports.includes(firstPort)) firstPort += 1;
  let firstName = 0;
  while (existing.some((item) => item.name === `wg${firstName}`)) firstName += 1;
  const [name, setName] = useState(`wg${firstName}`);
  const [address, setAddress] = useState(nextFree(existing));
  const [port, setPort] = useState(String(firstPort));
  const [peerEndpoint, setPeerEndpoint] = useState(hostAddress ? `${hostAddress}:${firstPort}` : "");
  const [dns, setDns] = useState("1.1.1.1");
  const [nat, setNat] = useState(true);
  const field = (label: string, value: string, change: (value: string) => void, placeholder?: string) => <label className="block space-y-1"><span className="text-muted-foreground">{label}</span><Input className="h-9 font-mono" value={value} placeholder={placeholder} onChange={(event) => change(event.target.value)} /></label>;
  return <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
    <DialogContent className="max-w-lg">
      <DialogHeader><DialogTitle>{t("wireguard.newInterface")}</DialogTitle><DialogDescription>{t("wireguard.cloudHint")}</DialogDescription></DialogHeader>
      <DialogBody className="space-y-3 text-sm">
        <div className="grid gap-3 sm:grid-cols-2">
          {field(t("wireguard.name"), name, setName)}
          {field(t("wireguard.port"), port, (value) => { setPort(value); if (hostAddress && peerEndpoint.startsWith(`${hostAddress}:`)) setPeerEndpoint(`${hostAddress}:${value}`); })}
        </div>
        {field(t("wireguard.address"), address, setAddress, "10.8.0.1/24")}
        <p className="-mt-2 text-xs text-muted-foreground">{t("wireguard.ipv6Hint")}</p>
        {field(t("wireguard.endpoint"), peerEndpoint, setPeerEndpoint, "vpn.example.com:51820")}
        {field(t("wireguard.dns"), dns, setDns)}
        <label className="flex items-center gap-2"><Checkbox checked={nat} onChange={(event) => setNat(event.target.checked)} />{t("wireguard.nat")}</label>
      </DialogBody>
      <DialogFooter>
        <Button variant="outline" disabled={busy} onClick={onClose}>{t("wireguard.close")}</Button>
        <Button disabled={busy || !name.trim() || !address.trim() || !peerEndpoint.trim()} onClick={() => onCreate({ name: name.trim(), address: address.trim(), port: Number(port), endpoint: peerEndpoint.trim(), dns: dns.trim(), nat })}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("wireguard.create")}</Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}

function AddPeerDialog({ iface, busy, onClose, onAdd }: { iface: Iface; busy: boolean; onClose: () => void; onAdd: (peer: { name: string; address: string; allTraffic: boolean }) => void }) {
  const { t } = useI18n();
  const [name, setName] = useState("");
  const [address, setAddress] = useState("");
  const [allTraffic, setAllTraffic] = useState(true);
  return <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
    <DialogContent className="max-w-md">
      <DialogHeader><DialogTitle>{t("wireguard.addPeer")} · {iface.name}</DialogTitle><DialogDescription className="font-mono">{iface.address}</DialogDescription></DialogHeader>
      <DialogBody className="space-y-3 text-sm">
        <label className="block space-y-1"><span className="text-muted-foreground">{t("wireguard.peerName")}</span><Input className="h-9" value={name} placeholder="phone" onChange={(event) => setName(event.target.value)} /></label>
        <label className="block space-y-1"><span className="text-muted-foreground">{t("wireguard.peerAddress")}</span><Input className="h-9 font-mono" value={address} onChange={(event) => setAddress(event.target.value)} /></label>
        <label className="flex items-center gap-2"><Checkbox checked={allTraffic} onChange={(event) => setAllTraffic(event.target.checked)} />{t("wireguard.allTraffic")}</label>
      </DialogBody>
      <DialogFooter>
        <Button variant="outline" disabled={busy} onClick={onClose}>{t("wireguard.close")}</Button>
        <Button disabled={busy || !name.trim()} onClick={() => onAdd({ name: name.trim(), address: address.trim(), allTraffic })}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("wireguard.add")}</Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}

function AdoptDialog({ iface, hostAddress, busy, onClose, onAdopt }: { iface: Iface; hostAddress?: string; busy: boolean; onClose: () => void; onAdopt: (body: { endpoint: string; dns: string }) => void }) {
  const { t } = useI18n();
  const [connect, setConnect] = useState(hostAddress && iface.listenPort ? `${hostAddress}:${iface.listenPort}` : "");
  const [dns, setDns] = useState("");
  return <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
    <DialogContent className="max-w-md">
      <DialogHeader><DialogTitle>{t("wireguard.adoptTitle", { name: iface.name })}</DialogTitle><DialogDescription>{t("wireguard.adoptHint")}</DialogDescription></DialogHeader>
      <DialogBody className="space-y-3 text-sm">
        <label className="block space-y-1"><span className="text-muted-foreground">{t("wireguard.endpoint")}</span><Input className="h-9 font-mono" value={connect} placeholder="vpn.example.com:51820" onChange={(event) => setConnect(event.target.value)} /></label>
        <label className="block space-y-1"><span className="text-muted-foreground">{t("wireguard.dns")}</span><Input className="h-9 font-mono" value={dns} placeholder="1.1.1.1" onChange={(event) => setDns(event.target.value)} /></label>
      </DialogBody>
      <DialogFooter>
        <Button variant="outline" disabled={busy} onClick={onClose}>{t("wireguard.close")}</Button>
        <Button disabled={busy || !connect.trim()} onClick={() => onAdopt({ endpoint: connect.trim(), dns: dns.trim() })}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("wireguard.adoptConfirm")}</Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}

function ConfigDialog({ name, text, onClose }: { name: string; text: string; onClose: () => void }) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  const file = `${name.replace(/[^A-Za-z0-9_.-]+/g, "_") || "client"}.conf`;
  return <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
    <DialogContent className="max-w-2xl">
      <DialogHeader><DialogTitle>{t("wireguard.configTitle", { name })}</DialogTitle><DialogDescription className="text-warning">{t("wireguard.configNote")}</DialogDescription></DialogHeader>
      <DialogBody className="flex flex-col gap-3 sm:flex-row">
        <QrImage text={text} />
        <pre className="min-w-0 flex-1 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-muted p-2 font-mono text-xs">{text}</pre>
      </DialogBody>
      <DialogFooter>
        <Button variant="outline" onClick={() => { void copyText(text).then(() => setCopied(true)); }}>{copied ? t("wireguard.copied") : t("wireguard.copy")}</Button>
        <Button variant="outline" onClick={() => save(new Blob([text], { type: "text/plain" }), file)}>{t("wireguard.download")}</Button>
        <Button onClick={onClose}>{t("wireguard.done")}</Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}
