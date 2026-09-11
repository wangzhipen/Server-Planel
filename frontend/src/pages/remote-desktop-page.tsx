import { useEffect, useRef, useState } from "react";
import { Loader2, Monitor, RefreshCw, Send, Square, Wifi, WifiOff } from "lucide-react";
import RFB from "@novnc/novnc";
import { v8Api, v8DesktopWebSocketURL } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { useI18n } from "@/i18n";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";

type DesktopProtocol = "auto" | "rdp" | "vnc";

function capabilityReady(value: unknown) {
  const item = value && typeof value === "object" ? value as Record<string, unknown> : {};
  return item.supported === true && item.listener === true;
}

export function RemoteDesktopPage() {
  const { t } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], { passSignal: true, dedupKey: "desktop-hosts" });
  const hostId = selectedHostId || hosts.data?.hosts[0]?.id || "";
  useEffect(() => {
    if (!selectedHostId && hosts.data?.hosts[0]) setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, selectedHostId, setSelectedHostId]);
  const capabilities = useV8Query(
    (signal) => hostId ? v8Api.getDesktopCapabilities(hostId, { signal }) : Promise.resolve(undefined),
    [hostId],
    { enabled: Boolean(hostId), passSignal: true, dedupKey: hostId ? `desktop-capabilities:${hostId}` : undefined, cacheTtlMs: 5000 },
  );
  const protocolMap = (capabilities.data?.protocols || {}) as Record<string, unknown>;
  const rdpReady = capabilityReady(protocolMap.rdp);
  const vncReady = capabilityReady(protocolMap.vnc);
  const [protocol, setProtocol] = useState<DesktopProtocol>("auto");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [domain, setDomain] = useState("");
  const [session, setSession] = useState<{ id: string; protocol: string; websocketPath: string; status: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [connection, setConnection] = useState<"idle" | "connecting" | "connected" | "closed" | "error">("idle");
  const [message, setMessage] = useState("");
  const displayRef = useRef<HTMLDivElement | null>(null);
  const rfbRef = useRef<RFB | null>(null);

  useEffect(() => {
    if (protocol === "rdp" && !rdpReady) setProtocol(vncReady ? "vnc" : "auto");
    if (protocol === "vnc" && !vncReady) setProtocol(rdpReady ? "rdp" : "auto");
  }, [protocol, rdpReady, vncReady]);

  useEffect(() => () => { rfbRef.current?.disconnect(); rfbRef.current = null; }, []);

  async function start() {
    if (!hostId || busy) return;
    setBusy(true); setMessage(""); setConnection("connecting");
    try {
      const credential = { username, password };
      const response = await v8Api.createDesktopSession(hostId, { protocol, username, password, domain, width: 1280, height: 720 });
      setPassword("");
      if (response.success !== true || !response.session?.id) throw new Error(t("remoteDesktop.createFailed"));
      setSession({ id: response.session.id, protocol: response.session.protocol, websocketPath: response.session.websocketPath, status: response.session.status });
      if (response.session.protocol === "rdp") {
        setConnection("error");
        setMessage(t("remoteDesktop.rdpRendererRequired"));
        return;
      }
      await connectVNC(response.session.id, response.session.websocketPath, credential);
    } catch (error) {
      setPassword(""); setConnection("error"); setMessage(error instanceof Error ? error.message : t("remoteDesktop.createFailed"));
    } finally { setBusy(false); }
  }

  async function connectVNC(sessionId: string, path?: string, credential?: { username: string; password: string }) {
    const target = displayRef.current;
    if (!target) return;
    rfbRef.current?.disconnect();
    target.replaceChildren();
    setConnection("connecting");
    const rfb = new RFB(target, path ? new URL(path, window.location.origin).toString().replace(/^http/, "ws") : v8DesktopWebSocketURL(sessionId), { credentials: credential?.password ? credential : undefined });
    rfb.scaleViewport = true; rfb.resizeSession = true; rfb.showDotCursor = true;
    rfb.addEventListener("connect", () => setConnection("connected"));
    rfb.addEventListener("disconnect", () => setConnection((current) => current === "error" ? current : "closed"));
    rfb.addEventListener("credentialsrequired", () => {
      setConnection("error");
      setMessage(t("remoteDesktop.credentialsRequired"));
    });
    rfb.addEventListener("securityfailure", (event) => {
      const detail = (event as CustomEvent<{ status?: number; reason?: string }>).detail;
      // TightVNC reports failed VNC authentication as an RFB security
      // failure. Keep the provider-specific classification in the UI so a
      // bad password is never mistaken for an Agent or Relay outage.
      if (detail?.status !== undefined || detail?.reason) {
        setConnection("error");
        setMessage(t("remoteDesktop.vncAuthFailed"));
      }
    });
    rfbRef.current = rfb;
  }

  async function closeSession() {
    const current = session;
    rfbRef.current?.disconnect(); rfbRef.current = null; setConnection("closed");
    if (current) { await v8Api.closeDesktopSession(current.id).catch(() => undefined); }
    setSession(null);
  }

  const options = [
    { value: "auto" as const, label: t("remoteDesktop.auto"), ready: rdpReady || vncReady },
    { value: "rdp" as const, label: "RDP", ready: rdpReady },
    { value: "vnc" as const, label: "VNC", ready: vncReady },
  ];

  return <div className="space-y-4">
    <Card>
      <CardHeader className="pb-3"><div className="flex items-center justify-between gap-3"><div><CardTitle className="flex items-center gap-2"><Monitor className="h-5 w-5" />{t("remoteDesktop.title")}</CardTitle><CardDescription>{t("remoteDesktop.description")}</CardDescription></div><Badge variant={connection === "connected" ? "default" : "outline"}>{connection === "connected" ? <Wifi className="mr-1 h-3 w-3" /> : <WifiOff className="mr-1 h-3 w-3" />}{connection}</Badge></div></CardHeader>
      <CardContent className="space-y-4">
        <div className="grid gap-3 md:grid-cols-[1fr_1fr]">
          <label className="space-y-1 text-sm"><span>{t("remoteDesktop.host")}</span><select className="h-9 w-full rounded-md border bg-background px-3 text-sm" value={hostId} onChange={(event) => setSelectedHostId(event.target.value, { syncUrl: false })}>{hosts.data?.hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address || host.id}</option>)}</select></label>
          <label className="space-y-1 text-sm"><span>{t("remoteDesktop.protocol")}</span><select className="h-9 w-full rounded-md border bg-background px-3 text-sm" value={protocol} onChange={(event) => setProtocol(event.target.value as DesktopProtocol)}>{options.map((item) => <option key={item.value} value={item.value} disabled={!item.ready}>{item.label}{item.ready ? "" : ` · ${t("remoteDesktop.unavailable")}`}</option>)}</select></label>
        </div>
        <div className="grid gap-3 md:grid-cols-3"><input className="h-9 rounded-md border bg-background px-3 text-sm" aria-label={t("remoteDesktop.username")} placeholder={t("remoteDesktop.username")} value={username} onChange={(event) => setUsername(event.target.value)} /><input className="h-9 rounded-md border bg-background px-3 text-sm" aria-label={t("remoteDesktop.domain")} placeholder={t("remoteDesktop.domain")} value={domain} onChange={(event) => setDomain(event.target.value)} /><input className="h-9 rounded-md border bg-background px-3 text-sm" aria-label={t("remoteDesktop.password")} placeholder={t("remoteDesktop.password")} type="password" autoComplete="off" value={password} onChange={(event) => setPassword(event.target.value)} /></div>
        {capabilities.loading && <div className="text-sm text-muted-foreground"><Loader2 className="mr-2 inline h-4 w-4 animate-spin" />{t("remoteDesktop.loading")}</div>}
        {!capabilities.loading && !capabilities.error && !rdpReady && !vncReady && <div className="rounded-md border border-amber-500/30 bg-amber-500/10 p-3 text-sm">{capabilities.data?.reason || t("remoteDesktop.unavailable")}</div>}
        {message && <div className="rounded-md border border-destructive/30 bg-destructive/10 p-3 text-sm">{message}</div>}
        <div className="flex flex-wrap gap-2"><Button type="button" disabled={busy || !hostId || !(rdpReady || vncReady)} onClick={() => void start()}>{busy ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Send className="mr-2 h-4 w-4" />}{t("remoteDesktop.connect")}</Button><Button type="button" variant="outline" onClick={() => capabilities.reload()}><RefreshCw className="mr-2 h-4 w-4" />{t("remoteDesktop.refresh")}</Button>{session && <Button type="button" variant="destructive" onClick={() => void closeSession()}><Square className="mr-2 h-4 w-4" />{t("remoteDesktop.disconnect")}</Button>}</div>
      </CardContent>
    </Card>
    <Card><CardContent className="p-2"><div ref={displayRef} className="aspect-video min-h-[320px] overflow-hidden rounded-md bg-slate-950" aria-label={t("remoteDesktop.display")} /></CardContent></Card>
  </div>;
}
