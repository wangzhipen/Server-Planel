import { useCallback, useEffect, useRef, useState } from "react";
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
type DesktopQuality = "auto" | "balanced" | "low" | "high";
type DesktopPhase = "idle" | "preparing" | "connecting" | "authenticating" | "initializing" | "receiving" | "connected" | "stopping" | "error";

function capabilityReady(value: unknown) {
  const item = value && typeof value === "object" ? value as Record<string, unknown> : {};
  return item.supported === true && item.listener === true;
}

function qualitySettings(mode: DesktopQuality) {
  if (mode === "low") return { qualityLevel: 2, compressionLevel: 9 };
  if (mode === "high") return { qualityLevel: 9, compressionLevel: 1 };
  return { qualityLevel: 6, compressionLevel: 2 };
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
    { enabled: Boolean(hostId), passSignal: true, dedupKey: hostId ? "desktop-capabilities:" + hostId : undefined, cacheTtlMs: 5000 },
  );
  const protocolMap = (capabilities.data?.protocols || {}) as Record<string, unknown>;
  const rdpReady = capabilityReady(protocolMap.rdp);
  const vncReady = capabilityReady(protocolMap.vnc);
  const [protocol, setProtocol] = useState<DesktopProtocol>("auto");
  const [quality, setQuality] = useState<DesktopQuality>("auto");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [domain, setDomain] = useState("");
  const [session, setSession] = useState<{ id: string; protocol: string; websocketPath: string; status: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [connection, setConnection] = useState<"idle" | "connecting" | "connected" | "closed" | "error">("idle");
  const [phase, setPhase] = useState<DesktopPhase>("idle");
  const [message, setMessage] = useState("");
  const [startedAt, setStartedAt] = useState<number | null>(null);
  const [elapsedMs, setElapsedMs] = useState(0);
  const [canvasSize, setCanvasSize] = useState<{ width: number; height: number } | null>(null);
  const [firstVisibleMs, setFirstVisibleMs] = useState<number | null>(null);
  const displayRef = useRef<HTMLDivElement | null>(null);
  const rfbRef = useRef<RFB | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const attemptRef = useRef(0);
  const canvasWatchRef = useRef<number | null>(null);
  const connectTimeoutRef = useRef<number | null>(null);
  const framebufferTimeoutRef = useRef<number | null>(null);
  const framebufferReadyRef = useRef(false);

  const stopCanvasWatch = useCallback(() => {
    if (canvasWatchRef.current !== null) window.clearInterval(canvasWatchRef.current);
    canvasWatchRef.current = null;
  }, []);

  const stopConnectTimeout = useCallback(() => {
    if (connectTimeoutRef.current !== null) window.clearTimeout(connectTimeoutRef.current);
    connectTimeoutRef.current = null;
  }, []);

  const stopFramebufferTimeout = useCallback(() => {
    if (framebufferTimeoutRef.current !== null) window.clearTimeout(framebufferTimeoutRef.current);
    framebufferTimeoutRef.current = null;
  }, []);

  const closeSession = useCallback(async () => {
    const current = session;
    attemptRef.current += 1;
    abortRef.current?.abort();
    abortRef.current = null;
    stopCanvasWatch();
    stopConnectTimeout();
    stopFramebufferTimeout();
    setBusy(false);
    setPhase(current ? "stopping" : "idle");
    rfbRef.current?.disconnect();
    rfbRef.current = null;
    if (current) await v8Api.closeDesktopSession(current.id).catch(() => undefined);
    setSession(null);
    setConnection("closed");
    setPhase("idle");
  }, [session, stopCanvasWatch, stopConnectTimeout, stopFramebufferTimeout]);

  useEffect(() => () => {
    abortRef.current?.abort();
    stopCanvasWatch();
    stopConnectTimeout();
    stopFramebufferTimeout();
    rfbRef.current?.disconnect();
  }, [stopCanvasWatch, stopConnectTimeout, stopFramebufferTimeout]);

  useEffect(() => {
    if (!startedAt || (!busy && phase !== "connecting" && phase !== "authenticating" && phase !== "initializing" && phase !== "receiving")) return;
    const timer = window.setInterval(() => setElapsedMs(Math.max(0, performance.now() - startedAt)), 250);
    return () => window.clearInterval(timer);
  }, [busy, phase, startedAt]);

  useEffect(() => {
    if (protocol === "rdp" && !rdpReady) setProtocol(vncReady ? "vnc" : "auto");
    if (protocol === "vnc" && !vncReady) setProtocol(rdpReady ? "rdp" : "auto");
  }, [protocol, rdpReady, vncReady]);

  function isCurrent(attempt: number) {
    return attemptRef.current === attempt;
  }

  function watchCanvas(attempt: number, started: number) {
    stopCanvasWatch();
    framebufferReadyRef.current = false;
    canvasWatchRef.current = window.setInterval(() => {
      if (!isCurrent(attempt)) return;
      const canvas = displayRef.current?.querySelector("canvas");
      if (!canvas || canvas.width <= 0 || canvas.height <= 0) return;
      setCanvasSize((previous) => previous?.width === canvas.width && previous.height === canvas.height ? previous : { width: canvas.width, height: canvas.height });
      setPhase((current) => current === "connected" ? current : "receiving");
      try {
        const pixels = canvas.getContext("2d")?.getImageData(0, 0, Math.min(64, canvas.width), Math.min(64, canvas.height)).data;
        if (pixels && Array.from(pixels).some((value) => value !== 0)) {
          framebufferReadyRef.current = true;
          stopFramebufferTimeout();
          setFirstVisibleMs((previous) => previous ?? Math.max(0, performance.now() - started));
          setPhase((current) => current === "receiving" ? "connected" : current);
        }
      } catch {
        // Size and noVNC events still provide useful feedback if the canvas is tainted.
      }
    }, 100);
  }

  async function start() {
    if (!hostId || busy || !(rdpReady || vncReady)) return;
    if (session) await closeSession();
    const attempt = attemptRef.current + 1;
    attemptRef.current = attempt;
    const started = performance.now();
    const controller = new AbortController();
    abortRef.current = controller;
    setStartedAt(started);
    setElapsedMs(0);
    setCanvasSize(null);
    setFirstVisibleMs(null);
    framebufferReadyRef.current = false;
    setBusy(true);
    setMessage("");
    setConnection("connecting");
    setPhase("preparing");
    try {
      const credential = { username, password };
      const response = await v8Api.createDesktopSession(hostId, { protocol, username, password, domain, width: 1280, height: 720 }, { signal: controller.signal });
      if (!isCurrent(attempt)) return;
      setPassword("");
      if (response.success !== true || !response.session?.id) throw new Error(t("remoteDesktop.createFailed"));
      const created = response.session;
      setSession({ id: created.id, protocol: created.protocol, websocketPath: created.websocketPath, status: created.status });
      if (created.protocol === "rdp") {
        await v8Api.closeDesktopSession(created.id).catch(() => undefined);
        throw new Error(t("remoteDesktop.rdpRendererRequired"));
      }
      setPhase("connecting");
      await connectVNC(created.id, created.websocketPath, credential, attempt, started);
    } catch (error) {
      if (!isCurrent(attempt) || controller.signal.aborted) return;
      setPassword("");
      setBusy(false);
      setConnection("error");
      setPhase("error");
      setMessage(error instanceof Error ? error.message : t("remoteDesktop.createFailed"));
    } finally {
      if (isCurrent(attempt)) {
        abortRef.current = null;
        setBusy(false);
      }
    }
  }

  async function connectVNC(sessionId: string, path: string | undefined, credential: { username: string; password: string }, attempt: number, started: number) {
    const target = displayRef.current;
    if (!target || !isCurrent(attempt)) return;
    rfbRef.current?.disconnect();
    target.replaceChildren();
    stopConnectTimeout();
    const settings = qualitySettings(quality);
    const rfb = new RFB(target, path ? new URL(path, window.location.origin).toString().replace(/^http/, "ws") : v8DesktopWebSocketURL(sessionId), { credentials: credential.password ? credential : undefined });
    rfb.scaleViewport = true;
    rfb.resizeSession = false;
    rfb.clipViewport = false;
    rfb.showDotCursor = true;
    rfb.qualityLevel = settings.qualityLevel;
    rfb.compressionLevel = settings.compressionLevel;
    rfb.addEventListener("connect", () => {
      if (!isCurrent(attempt)) return;
      stopConnectTimeout();
      setConnection("connected");
      setPhase("initializing");
      watchCanvas(attempt, started);
      stopFramebufferTimeout();
      framebufferTimeoutRef.current = window.setTimeout(() => {
        if (!isCurrent(attempt) || framebufferReadyRef.current) return;
        rfb.disconnect();
        stopCanvasWatch();
        setBusy(false);
        setConnection("error");
        setPhase("error");
        setMessage(t("remoteDesktop.framebufferTimeout"));
        setSession((current) => current?.id === sessionId ? null : current);
        rfbRef.current = null;
        void v8Api.closeDesktopSession(sessionId).catch(() => undefined);
      }, 30_000);
    });
    rfb.addEventListener("disconnect", () => {
      if (!isCurrent(attempt)) return;
      stopConnectTimeout();
      stopFramebufferTimeout();
      stopCanvasWatch();
      setBusy(false);
      setConnection((current) => current === "error" ? current : "closed");
      setPhase((current) => current === "error" ? current : "idle");
    });
    rfb.addEventListener("credentialsrequired", () => {
      if (!isCurrent(attempt)) return;
      setPhase("authenticating");
      setMessage(t("remoteDesktop.credentialsRequired"));
    });
    rfb.addEventListener("securityfailure", (event) => {
      if (!isCurrent(attempt)) return;
      const detail = (event as CustomEvent<{ status?: number; reason?: string }>).detail;
      if (detail?.status !== undefined || detail?.reason) {
        stopConnectTimeout();
        stopFramebufferTimeout();
        stopCanvasWatch();
        setBusy(false);
        setConnection("error");
        setPhase("error");
        setMessage(t("remoteDesktop.vncAuthFailed"));
        setSession((current) => current?.id === sessionId ? null : current);
        rfbRef.current = null;
        void v8Api.closeDesktopSession(sessionId).catch(() => undefined);
      }
    });
    rfbRef.current = rfb;
    connectTimeoutRef.current = window.setTimeout(() => {
      if (!isCurrent(attempt)) return;
      rfb.disconnect();
      stopCanvasWatch();
      setBusy(false);
      setConnection("error");
      setPhase("error");
      setMessage(t("remoteDesktop.greetingTimeout"));
      setSession((current) => current?.id === sessionId ? null : current);
      rfbRef.current = null;
      void v8Api.closeDesktopSession(sessionId).catch(() => undefined);
    }, 60_000);
  }

  const options = [
    { value: "auto" as const, label: t("remoteDesktop.auto"), ready: rdpReady || vncReady },
    { value: "rdp" as const, label: "RDP", ready: rdpReady },
    { value: "vnc" as const, label: "VNC", ready: vncReady },
  ];
  const phaseLabel = {
    idle: "",
    preparing: t("remoteDesktop.phasePreparing"),
    connecting: t("remoteDesktop.phaseConnecting"),
    authenticating: t("remoteDesktop.phaseAuthenticating"),
    initializing: t("remoteDesktop.phaseInitializing"),
    receiving: t("remoteDesktop.phaseReceiving"),
    connected: t("remoteDesktop.phaseConnected"),
    stopping: t("remoteDesktop.phaseStopping"),
    error: t("remoteDesktop.phaseError"),
  }[phase];
  const readyToConnect = Boolean(hostId && hosts.data?.hosts.length && (rdpReady || vncReady) && !capabilities.loading && !session);

  return <div className="space-y-4">
    <Card>
      <CardHeader className="pb-3"><div className="flex items-center justify-between gap-3"><div><CardTitle className="flex items-center gap-2"><Monitor className="h-5 w-5" />{t("remoteDesktop.title")}</CardTitle><CardDescription>{t("remoteDesktop.description")}</CardDescription></div><Badge variant={connection === "connected" ? "default" : "outline"}>{connection === "connected" ? <Wifi className="mr-1 h-3 w-3" /> : <WifiOff className="mr-1 h-3 w-3" />}{phaseLabel || connection}</Badge></div></CardHeader>
      <CardContent className="space-y-4">
        <div className="grid gap-3 md:grid-cols-[1fr_1fr]">
          <label className="space-y-1 text-sm"><span>{t("remoteDesktop.host")}</span><select className="h-9 w-full rounded-md border bg-background px-3 text-sm" value={hostId} disabled={busy} onChange={(event) => { if (session) void closeSession(); setSelectedHostId(event.target.value, { syncUrl: false }); }}>{hosts.data?.hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address || host.id}</option>)}</select></label>
          <label className="space-y-1 text-sm"><span>{t("remoteDesktop.protocol")}</span><select className="h-9 w-full rounded-md border bg-background px-3 text-sm" value={protocol} disabled={busy} onChange={(event) => setProtocol(event.target.value as DesktopProtocol)}>{options.map((item) => <option key={item.value} value={item.value} disabled={!item.ready}>{item.label}{item.ready ? "" : " · " + t("remoteDesktop.unavailable")}</option>)}</select></label>
        </div>
        <div className="grid gap-3 md:grid-cols-4"><input className="h-9 rounded-md border bg-background px-3 text-sm" aria-label={t("remoteDesktop.username")} placeholder={t("remoteDesktop.username")} disabled={busy} value={username} onChange={(event) => setUsername(event.target.value)} /><input className="h-9 rounded-md border bg-background px-3 text-sm" aria-label={t("remoteDesktop.domain")} placeholder={t("remoteDesktop.domain")} disabled={busy} value={domain} onChange={(event) => setDomain(event.target.value)} /><input className="h-9 rounded-md border bg-background px-3 text-sm" aria-label={t("remoteDesktop.password")} placeholder={t("remoteDesktop.password")} type="password" autoComplete="off" disabled={busy} value={password} onChange={(event) => setPassword(event.target.value)} /><label className="space-y-1 text-sm"><span>{t("remoteDesktop.quality")}</span><select className="h-9 w-full rounded-md border bg-background px-3 text-sm" value={quality} disabled={busy} onChange={(event) => setQuality(event.target.value as DesktopQuality)}><option value="auto">{t("remoteDesktop.qualityAuto")}</option><option value="balanced">{t("remoteDesktop.qualityBalanced")}</option><option value="low">{t("remoteDesktop.qualityLow")}</option><option value="high">{t("remoteDesktop.qualityHigh")}</option></select></label></div>
        {capabilities.loading && <div className="text-sm text-muted-foreground"><Loader2 className="mr-2 inline h-4 w-4 animate-spin" />{t("remoteDesktop.loading")}</div>}
        {!capabilities.loading && !capabilities.error && !rdpReady && !vncReady && <div className="rounded-md border border-amber-500/30 bg-amber-500/10 p-3 text-sm">{capabilities.data?.reason || t("remoteDesktop.unavailable")}</div>}
        {message && <div className="rounded-md border border-destructive/30 bg-destructive/10 p-3 text-sm" role="alert">{message}</div>}
        {(busy || phase === "connected" || phase === "receiving") && <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground" aria-live="polite"><span>{phaseLabel}</span>{(busy || phase === "receiving") && <span>{t("remoteDesktop.elapsed", { value: (elapsedMs / 1000).toFixed(1) + "s" })}</span>}{canvasSize && <span>{t("remoteDesktop.canvas", { value: canvasSize.width + "×" + canvasSize.height })}</span>}{firstVisibleMs !== null && <span>{t("remoteDesktop.firstVisible", { value: (firstVisibleMs / 1000).toFixed(1) + "s" })}</span>}</div>}
        <div className="flex flex-wrap gap-2"><Button type="button" disabled={busy || !readyToConnect} onClick={() => void start()}>{busy ? <Loader2 className="mr-2 h-4 w-4 animate-spin" /> : <Send className="mr-2 h-4 w-4" />}{busy ? phaseLabel || t("remoteDesktop.connecting") : t("remoteDesktop.connect")}</Button><Button type="button" variant="outline" onClick={() => capabilities.reload()}><RefreshCw className="mr-2 h-4 w-4" />{t("remoteDesktop.refresh")}</Button>{(session || busy) && <Button type="button" variant="destructive" onClick={() => void closeSession()}><Square className="mr-2 h-4 w-4" />{t("remoteDesktop.disconnect")}</Button>}</div>
      </CardContent>
    </Card>
    <Card><CardContent className="p-2"><div ref={displayRef} className="aspect-video min-h-[320px] overflow-hidden rounded-md bg-slate-950" aria-label={t("remoteDesktop.display")} /></CardContent></Card>
  </div>;
}
