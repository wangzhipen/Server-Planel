import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Loader2, Monitor, RefreshCw, Settings2, Square, Wifi, WifiOff } from "lucide-react";
import RFB from "@novnc/novnc";
import { v8Api, v8DesktopWebSocketURL, type DesktopTarget, type V8RemoteDesktopStatus } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { useI18n } from "@/i18n";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";

type DesktopProtocol = "auto" | "rdp" | "vnc";
type DesktopQuality = "auto" | "balanced" | "low" | "high";
type DesktopPhase = "idle" | "preparing" | "connecting" | "authenticating" | "receiving" | "connected" | "stopping" | "error";

function capability(value: unknown) { return value && typeof value === "object" ? value as Record<string, unknown> : {}; }
function qualitySettings(mode: DesktopQuality) {
  if (mode === "low") return { qualityLevel: 2, compressionLevel: 9 };
  if (mode === "high") return { qualityLevel: 9, compressionLevel: 1 };
  return { qualityLevel: 6, compressionLevel: 2 };
}
function statusMessage(status: V8RemoteDesktopStatus | undefined, t: (key: string, values?: Record<string, string>) => string) {
  if (!status) return t("remoteDesktop.loading");
  if (status.reason) return status.reason;
  const messages: Record<string, string> = {
    AGENT_OFFLINE: t("remoteDesktop.agentOffline"), RELAY_OFFLINE: t("remoteDesktop.relayOffline"), TARGET_INVALID: t("remoteDesktop.targetInvalid"),
    NO_GUI: t("remoteDesktop.noGui"), RDP_UNSUPPORTED: t("remoteDesktop.rdpUnsupported"), VNC_NOT_INSTALLED: t("remoteDesktop.vncNotInstalled"),
    VNC_SERVICE_STOPPED: t("remoteDesktop.vncServiceStopped"), VNC_LISTENER_MISSING: t("remoteDesktop.vncListenerMissing"),
  };
  return messages[status.reasonCode] || t("remoteDesktop.unavailable");
}

export function RemoteDesktopPage() {
  const { t } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useV8Query("desktop-hosts", (signal) => v8Api.listHosts({ signal }), [], { passSignal: true, retry: 0 });
  const hostId = selectedHostId || hosts.data?.hosts[0]?.id || "";
  useEffect(() => { if (!selectedHostId && hosts.data?.hosts[0]) setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false }); }, [hosts.data, selectedHostId, setSelectedHostId]);
  const [targetMode, setTargetMode] = useState<DesktopTarget["mode"]>("local");
  const [targetHost, setTargetHost] = useState("");
  const [targetPort, setTargetPort] = useState("");
  const [protocol, setProtocol] = useState<DesktopProtocol>("auto");
  const [quality, setQuality] = useState<DesktopQuality>("auto");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [domain, setDomain] = useState("");
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [session, setSession] = useState<{ id: string; protocol: string; websocketPath: string } | null>(null);
  const sessionRef = useRef<typeof session>(null);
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
  const targetQuery = useMemo(() => ({ targetMode, targetHost: targetMode === "lan" ? targetHost.trim() : "", targetPort: targetPort ? Number(targetPort) : undefined }), [targetMode, targetHost, targetPort]);
  const status = useV8Query(`desktop-status:${hostId}:${targetMode}:${targetHost.trim()}:${targetPort}`, (signal) => hostId ? v8Api.getDesktopStatus(hostId, { signal, query: targetQuery }) : Promise.resolve(undefined as V8RemoteDesktopStatus | undefined), [hostId, targetMode, targetHost, targetPort], { enabled: Boolean(hostId), passSignal: true, retry: 0, staleWhileRevalidate: false, timeoutMs: 5000 });
  const statusData = status.data;
  const rdp = capability(statusData?.rdp);
  const vnc = capability(statusData?.vnc);
  const rdpReady = targetMode === "lan" || (rdp.supported === true && rdp.listener === true);
  const vncReady = targetMode === "lan" || (vnc.supported === true && vnc.listener === true);
  const recommended = statusData?.recommendedProtocol === "rdp" ? "RDP" : "VNC";
  const readyToConnect = Boolean(hostId && statusData?.desktopReady && (protocol === "auto" ? true : protocol === "rdp" ? rdpReady : vncReady) && !busy && !session);

  const stopTimers = useCallback(() => {
    if (canvasWatchRef.current !== null) window.clearInterval(canvasWatchRef.current);
    if (connectTimeoutRef.current !== null) window.clearTimeout(connectTimeoutRef.current);
    if (framebufferTimeoutRef.current !== null) window.clearTimeout(framebufferTimeoutRef.current);
    canvasWatchRef.current = null; connectTimeoutRef.current = null; framebufferTimeoutRef.current = null;
  }, []);
  const closeSession = useCallback(async () => {
    const current = sessionRef.current;
    attemptRef.current += 1; stopTimers(); setPhase(current ? "stopping" : "idle");
    abortRef.current?.abort(); abortRef.current = null;
    rfbRef.current?.disconnect(); rfbRef.current = null; sessionRef.current = null; setSession(null); setBusy(false); setConnection(current ? "closed" : "idle"); setPhase("idle");
    if (current) await v8Api.closeDesktopSession(current.id).catch(() => undefined);
  }, [stopTimers]);
  useEffect(() => () => { void closeSession(); }, [closeSession]);
  useEffect(() => { void closeSession(); }, [hostId, targetMode]);
  useEffect(() => { if (!startedAt || !busy) return; const timer = window.setInterval(() => setElapsedMs(Math.max(0, performance.now() - startedAt)), 250); return () => window.clearInterval(timer); }, [busy, startedAt]);
  useEffect(() => {
    // Keep the port implicit while the Agent is offline. Once the backend has
    // selected a real protocol, mirror its default so AUTO does not pin the
    // browser to an arbitrary VNC port from an offline placeholder response.
    if (targetMode === "local" && statusData?.recommendedProtocol && statusData.target.port && !targetPort) setTargetPort(String(statusData.target.port));
  }, [statusData, targetMode, targetPort]);

  const watchCanvas = useCallback((attempt: number, started: number) => {
    if (canvasWatchRef.current !== null) window.clearInterval(canvasWatchRef.current);
    framebufferReadyRef.current = false;
    canvasWatchRef.current = window.setInterval(() => {
      if (attemptRef.current !== attempt) return;
      const canvas = displayRef.current?.querySelector("canvas");
      if (!canvas || canvas.width <= 0 || canvas.height <= 0) return;
      setCanvasSize((previous) => previous?.width === canvas.width && previous.height === canvas.height ? previous : { width: canvas.width, height: canvas.height });
      setPhase((value) => value === "connected" ? value : "receiving");
      try {
        const pixels = canvas.getContext("2d")?.getImageData(0, 0, Math.min(48, canvas.width), Math.min(48, canvas.height)).data;
        if (pixels && Array.from(pixels).some((value) => value !== 0)) { framebufferReadyRef.current = true; if (framebufferTimeoutRef.current !== null) window.clearTimeout(framebufferTimeoutRef.current); setFirstVisibleMs((value) => value ?? Math.max(0, performance.now() - started)); setPhase("connected"); }
      } catch { /* canvas security/readback is optional */ }
    }, 100);
  }, []);
  const connectVNC = useCallback(async (created: { id: string; websocketPath?: string }, credential: { username: string; password: string; domain: string }, attempt: number, started: number) => {
    const target = displayRef.current; if (!target || attemptRef.current !== attempt) return;
    target.replaceChildren(); const settings = qualitySettings(quality);
    const rfb = new RFB(target, created.websocketPath ? new URL(created.websocketPath, window.location.origin).toString().replace(/^http/, "ws") : v8DesktopWebSocketURL(created.id), { credentials: credential.password ? credential : undefined });
    rfb.scaleViewport = true; rfb.resizeSession = false; rfb.showDotCursor = true; rfb.qualityLevel = settings.qualityLevel; rfb.compressionLevel = settings.compressionLevel;
    rfb.addEventListener("connect", () => { if (attemptRef.current !== attempt) return; if (connectTimeoutRef.current !== null) window.clearTimeout(connectTimeoutRef.current); setConnection("connected"); setPhase("receiving"); watchCanvas(attempt, started); framebufferTimeoutRef.current = window.setTimeout(() => { if (attemptRef.current !== attempt || framebufferReadyRef.current) return; setMessage(t("remoteDesktop.framebufferTimeout")); setConnection("error"); setPhase("error"); void closeSession(); }, 30_000); });
    rfb.addEventListener("credentialsrequired", () => { if (attemptRef.current === attempt) { setPhase("authenticating"); setMessage(t("remoteDesktop.credentialsRequired")); } });
    rfb.addEventListener("securityfailure", () => { if (attemptRef.current === attempt) { setMessage(t("remoteDesktop.vncAuthFailed")); setConnection("error"); setPhase("error"); void closeSession(); } });
    rfb.addEventListener("disconnect", () => { if (attemptRef.current === attempt && connection !== "error") { stopTimers(); setBusy(false); setConnection("closed"); setPhase("idle"); } });
    rfbRef.current = rfb; connectTimeoutRef.current = window.setTimeout(() => { if (attemptRef.current !== attempt) return; setMessage(t("remoteDesktop.greetingTimeout")); setConnection("error"); setPhase("error"); void closeSession(); }, 60_000);
  }, [closeSession, connection, quality, stopTimers, t, watchCanvas]);

  async function start() {
    if (!readyToConnect) return;
    const attempt = attemptRef.current + 1; attemptRef.current = attempt; const started = performance.now();
    const controller = new AbortController(); abortRef.current = controller;
    setStartedAt(started); setElapsedMs(0); setCanvasSize(null); setFirstVisibleMs(null); setMessage(""); setBusy(true); setConnection("connecting"); setPhase("preparing");
    try {
      const target: DesktopTarget = { mode: targetMode, host: targetMode === "lan" ? targetHost.trim() : undefined, port: targetPort ? Number(targetPort) : 0 };
      const response = await v8Api.createDesktopSession(hostId, { protocol, username, password, domain, width: 1280, height: 720, target }, { signal: controller.signal });
      if (attemptRef.current !== attempt) return; setPassword("");
      if (response.success !== true || !response.session?.id) throw new Error(t("remoteDesktop.createFailed"));
      if (response.session.protocol === "rdp") { await v8Api.closeDesktopSession(response.session.id).catch(() => undefined); throw new Error(t("remoteDesktop.rdpRendererRequired")); }
      const created = { id: response.session.id, protocol: response.session.protocol, websocketPath: response.session.websocketPath }; sessionRef.current = created; setSession(created); setPhase("connecting");
      await connectVNC(created, { username, password, domain }, attempt, started);
    } catch (error) { if (attemptRef.current !== attempt || controller.signal.aborted) return; setPassword(""); setBusy(false); setConnection("error"); setPhase("error"); setMessage(error instanceof Error ? error.message : t("remoteDesktop.createFailed")); }
    finally { if (attemptRef.current === attempt && abortRef.current === controller) abortRef.current = null; }
  }
  const phaseLabel: Record<DesktopPhase, string> = { idle: "", preparing: t("remoteDesktop.phasePreparing"), connecting: t("remoteDesktop.phaseConnecting"), authenticating: t("remoteDesktop.phaseAuthenticating"), receiving: t("remoteDesktop.phaseReceiving"), connected: t("remoteDesktop.phaseConnected"), stopping: t("remoteDesktop.phaseStopping"), error: t("remoteDesktop.phaseError") };
  return <div className="mx-auto max-w-4xl space-y-3">
    <Card className="border-muted shadow-sm"><CardHeader className="flex-row items-center justify-between space-y-0 px-4 py-3"><CardTitle className="flex items-center gap-2 text-base"><Monitor className="h-4 w-4" />{t("remoteDesktop.title")}</CardTitle><Badge variant={statusData?.desktopReady ? "default" : "outline"}>{statusData?.desktopReady ? <Wifi className="mr-1 h-3 w-3" /> : <WifiOff className="mr-1 h-3 w-3" />}{statusData?.desktopReady ? t("remoteDesktop.ready") : statusData?.reasonCode || t("remoteDesktop.checking")}</Badge></CardHeader>
      <CardContent className="space-y-3 px-4 pb-4">
        <div className="grid gap-2 sm:grid-cols-[1.2fr_0.8fr_0.8fr]"><label className="space-y-1 text-xs"><span>{t("remoteDesktop.host")}</span><select className="h-9 w-full rounded-md border bg-background px-2 text-sm" value={hostId} disabled={busy || Boolean(session)} onChange={(event) => setSelectedHostId(event.target.value, { syncUrl: false })}>{hosts.data?.hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address || host.id}</option>)}</select></label><label className="space-y-1 text-xs"><span>{t("remoteDesktop.targetMode")}</span><select className="h-9 w-full rounded-md border bg-background px-2 text-sm" value={targetMode} disabled={busy || Boolean(session)} onChange={(event) => { setTargetMode(event.target.value as DesktopTarget["mode"]); setTargetPort(""); }}><option value="local">{t("remoteDesktop.localTarget")}</option><option value="lan">{t("remoteDesktop.lanTarget")}</option></select></label><label className="space-y-1 text-xs"><span>{t("remoteDesktop.protocol")}</span><select className="h-9 w-full rounded-md border bg-background px-2 text-sm" value={protocol} disabled={busy || Boolean(session)} onChange={(event) => setProtocol(event.target.value as DesktopProtocol)}><option value="auto">{t("remoteDesktop.auto")} · {recommended}</option><option value="vnc" disabled={!vncReady}>VNC{vncReady ? "" : " · " + t("remoteDesktop.unavailable")}</option><option value="rdp" disabled={!rdpReady}>RDP{rdpReady ? "" : " · " + t("remoteDesktop.unavailable")}</option></select></label></div>
        {targetMode === "lan" && <div className="grid gap-2 sm:grid-cols-[1fr_10rem]"><label className="space-y-1 text-xs"><span>{t("remoteDesktop.targetHost")}</span><input className="h-9 w-full rounded-md border bg-background px-2 text-sm" value={targetHost} disabled={busy || Boolean(session)} placeholder="192.168.x.x 或 hostname" onChange={(event) => setTargetHost(event.target.value)} /></label><label className="space-y-1 text-xs"><span>{t("remoteDesktop.targetPort")}</span><input className="h-9 w-full rounded-md border bg-background px-2 text-sm" type="number" min={1} max={65535} value={targetPort} disabled={busy || Boolean(session)} placeholder={statusData?.target.port ? String(statusData.target.port) : "5900"} onChange={(event) => setTargetPort(event.target.value)} /></label></div>}
        {status.loading && <div className="text-xs text-muted-foreground"><Loader2 className="mr-1 inline h-3 w-3 animate-spin" />{t("remoteDesktop.loading")}</div>}
        {!status.loading && <div className={`rounded-md border px-3 py-2 text-xs ${statusData?.desktopReady ? "border-emerald-500/30 bg-emerald-500/10" : "border-amber-500/30 bg-amber-500/10"}`} role="status">{statusMessage(statusData, t)}{statusData?.updatedAt && <span className="ml-2 text-muted-foreground">{statusData.transport || "agent"} · {statusData.recommendedProtocol?.toUpperCase()} · {new Date(statusData.updatedAt).toLocaleTimeString()}</span>}</div>}
        {settingsOpen && <div className="grid gap-2 rounded-md border bg-muted/20 p-3 sm:grid-cols-3"><input className="h-9 rounded-md border bg-background px-2 text-sm" aria-label={t("remoteDesktop.username")} placeholder={t("remoteDesktop.username")} disabled={busy || Boolean(session)} value={username} onChange={(event) => setUsername(event.target.value)} /><input className="h-9 rounded-md border bg-background px-2 text-sm" aria-label={t("remoteDesktop.domain")} placeholder={t("remoteDesktop.domain")} disabled={busy || Boolean(session)} value={domain} onChange={(event) => setDomain(event.target.value)} /><input className="h-9 rounded-md border bg-background px-2 text-sm" aria-label={t("remoteDesktop.password")} placeholder={t("remoteDesktop.password")} type="password" autoComplete="off" disabled={busy || Boolean(session)} value={password} onChange={(event) => setPassword(event.target.value)} /><label className="space-y-1 text-xs"><span>{t("remoteDesktop.quality")}</span><select className="h-9 w-full rounded-md border bg-background px-2 text-sm" value={quality} disabled={busy || Boolean(session)} onChange={(event) => setQuality(event.target.value as DesktopQuality)}><option value="auto">{t("remoteDesktop.qualityAuto")}</option><option value="balanced">{t("remoteDesktop.qualityBalanced")}</option><option value="low">{t("remoteDesktop.qualityLow")}</option><option value="high">{t("remoteDesktop.qualityHigh")}</option></select></label></div>}
        {message && <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs" role="alert">{message}</div>}
        {(busy || phase === "connected" || phase === "receiving") && <div className="flex flex-wrap gap-x-3 text-xs text-muted-foreground" aria-live="polite"><span>{phaseLabel[phase]}</span>{busy && <span>{t("remoteDesktop.elapsed", { value: (elapsedMs / 1000).toFixed(1) + "s" })}</span>}{canvasSize && <span>{t("remoteDesktop.canvas", { value: canvasSize.width + "×" + canvasSize.height })}</span>}{firstVisibleMs !== null && <span>{t("remoteDesktop.firstVisible", { value: (firstVisibleMs / 1000).toFixed(1) + "s" })}</span>}</div>}
        <div className="flex flex-wrap items-center gap-2"><Button type="button" size="sm" disabled={!readyToConnect} onClick={() => void start()}>{busy && <Loader2 className="mr-1 h-3 w-3 animate-spin" />}{busy ? phaseLabel[phase] || t("remoteDesktop.connecting") : t("remoteDesktop.connect")}</Button>{(session || busy) && <Button type="button" size="sm" variant="destructive" onClick={() => void closeSession()}><Square className="mr-1 h-3 w-3" />{t("remoteDesktop.disconnect")}</Button>}<Button type="button" size="sm" variant="outline" onClick={() => status.reload()}><RefreshCw className="mr-1 h-3 w-3" />{t("remoteDesktop.diagnose")}</Button><Button type="button" size="sm" variant="ghost" onClick={() => setSettingsOpen((value) => !value)}><Settings2 className="mr-1 h-3 w-3" />{t("remoteDesktop.settings")}</Button></div>
      </CardContent>
    </Card>
    {(session || busy) && <Card className="border-muted shadow-sm"><CardContent className="p-2"><div ref={displayRef} className="aspect-video max-h-[min(62vh,620px)] min-h-[220px] overflow-hidden rounded-md bg-slate-950" aria-label={t("remoteDesktop.display")} /></CardContent></Card>}
  </div>;
}
