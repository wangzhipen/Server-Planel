import { observeVNCFrame } from "@/lib/vnc-frame";
import { uiLocale } from "@/lib/formatters";
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Camera, ClipboardPaste, Copy, Download, Eye, FolderSync, Keyboard, Loader2, Maximize2, Monitor, MousePointer2, RefreshCw, Scaling, Settings2, ShieldCheck, Square, X } from "lucide-react";
import type RFB from "@novnc/novnc";
import { v8Api, v8DesktopWebSocketURL, type DesktopTarget, type V8RemoteDesktopStatus } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { canConnectDesktop, type DesktopProtocol as RenderableDesktopProtocol } from "@/lib/remote-desktop-readiness";
import { desktopPost, isDesktop } from "@/lib/desktop";
import { KEY, openRDP, type RDPHandle, type RDPStats } from "@/lib/rdp-client";
import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { copyText as copyToClipboard } from "@/lib/clipboard";
import { DesktopAccounts } from "./desktop-accounts";
import { LinuxDesktopGuide } from "./linux-desktop-guide";
import { desktopReason, rdpMissingReason } from "./remote-desktop-reasons";
import { HostPicker } from "./host-workspace/shared";
import { DesktopRecordingsButton, RecordingNotice } from "./desktop-recordings";
import { ForwardedRdpButton, RdpOptionsPicker, type RdpOptions } from "@/desktop/forwards-dialog";
import { useRemembered } from "@/lib/remembered";
import { textKeysyms } from "@/lib/keysyms";
import { PageBarSlotContext } from "@/components/page-bar-actions";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
const DesktopFiles = lazy(() => import("./file-manager-page").then(module => ({ default: module.FileManagerPage })));

type DesktopProtocol = "auto" | "rdp" | "vnc";
type DesktopQuality = "auto" | "balanced" | "low" | "high";
type DesktopPhase = "idle" | "preparing" | "connecting" | "authenticating" | "receiving" | "connected" | "stopping" | "error";

// Import noVNC through an explicit file glob so Vite serves its native ESM
// entry directly in development. A bare package import is pre-bundled by
// esbuild before Vite applies the ES2022 target and fails on noVNC's optional
// top-level await feature detection.
const noVncModules = import.meta.glob("/node_modules/@novnc/novnc/core/rfb.js", { eager: true, import: "default" }) as Record<string, typeof RFB>;
const RFBConstructor = noVncModules["/node_modules/@novnc/novnc/core/rfb.js"];

function capability(value: unknown) { return value && typeof value === "object" ? value as Record<string, unknown> : {}; }
function qualitySettings(mode: DesktopQuality) {
  if (mode === "low") return { qualityLevel: 2, compressionLevel: 9 };
  if (mode === "high") return { qualityLevel: 9, compressionLevel: 1 };
  return { qualityLevel: 6, compressionLevel: 2 };
}
/** The bridge's RDP presets: effects off unless "best"; 16-bit colour for "fast". */
function rdpQuality(mode: DesktopQuality) {
  return mode === "low" ? "fast" : mode === "high" ? "best" : "balanced";
}

// Shortcuts the browser keeps for itself (or that a keyboard lacks), sent
// to the remote desktop from the toolbar.
const SHORTCUTS: Array<{ id: string; zh: string; en: string; keys: number[] }> = [
  { id: "cad", zh: "Ctrl+Alt+Del（解锁 / 安全选项）", en: "Ctrl+Alt+Del (unlock / security)", keys: [KEY.CONTROL, KEY.ALT, KEY.DELETE] },
  { id: "win", zh: "Win（开始菜单）", en: "Win (Start menu)", keys: [KEY.SUPER] },
  { id: "run", zh: "Win+R（运行）", en: "Win+R (Run)", keys: [KEY.SUPER, KEY.R] },
  { id: "explorer", zh: "Win+E（资源管理器）", en: "Win+E (Explorer)", keys: [KEY.SUPER, KEY.E] },
  { id: "desktop", zh: "Win+D（显示桌面）", en: "Win+D (Show desktop)", keys: [KEY.SUPER, KEY.D] },
  { id: "lock", zh: "Win+L（锁定）", en: "Win+L (Lock)", keys: [KEY.SUPER, KEY.L] },
  { id: "taskmgr", zh: "Ctrl+Shift+Esc（任务管理器）", en: "Ctrl+Shift+Esc (Task Manager)", keys: [KEY.CONTROL, KEY.SHIFT, KEY.ESCAPE] },
  { id: "alttab", zh: "Alt+Tab（切换窗口）", en: "Alt+Tab (switch windows)", keys: [KEY.ALT, KEY.TAB] },
  { id: "altf4", zh: "Alt+F4（关闭窗口）", en: "Alt+F4 (close window)", keys: [KEY.ALT, KEY.F4] },
  { id: "esc", zh: "Esc", en: "Esc", keys: [KEY.ESCAPE] },
  { id: "print", zh: "PrintScreen（截屏）", en: "PrintScreen", keys: [KEY.PRINT] },
];

function statusMessage(status: V8RemoteDesktopStatus | undefined, t: (key: string, values?: Record<string, string>) => string) {
  if (!status) return t("remoteDesktop.loading");
  const messages: Record<string, string> = {
    AGENT_OFFLINE: t("remoteDesktop.agentOffline"), RELAY_OFFLINE: t("remoteDesktop.relayOffline"), TARGET_INVALID: t("remoteDesktop.targetInvalid"),
    TARGET_UNREACHABLE: t("remoteDesktop.targetUnreachable"), VNC_AUTH_FAILED: t("remoteDesktop.vncAuthFailed"),
    NO_GUI: t("remoteDesktop.noGui"), RDP_UNSUPPORTED: t("remoteDesktop.rdpUnsupported"), VNC_NOT_INSTALLED: t("remoteDesktop.vncNotInstalled"),
    VNC_SERVICE_STOPPED: t("remoteDesktop.vncServiceStopped"), VNC_LISTENER_MISSING: t("remoteDesktop.vncListenerMissing"),
  };
  return messages[status.reasonCode] || desktopReason(status.reason, t) || t("remoteDesktop.unavailable");
}

function statusTone(status: V8RemoteDesktopStatus | undefined): "ready" | "offline" | "error" | "degraded" {
  if (!status) return "degraded";
  if (status.desktopReady) return "ready";
  if (["AGENT_OFFLINE", "RELAY_OFFLINE", "VNC_SERVICE_STOPPED", "VNC_LISTENER_MISSING"].includes(status.reasonCode)) return "offline";
  if (["TARGET_INVALID", "TARGET_UNREACHABLE", "VNC_AUTH_FAILED", "NO_GUI", "RDP_UNSUPPORTED", "VNC_NOT_INSTALLED"].includes(status.reasonCode)) return "error";
  return "degraded";
}

export function RemoteDesktopPage() {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useV8Query("hosts-list", (signal) => v8Api.listHosts({ signal }), [], { passSignal: true, retry: 0 });
  const hostId = selectedHostId || "";
  const [targetMode, setTargetMode] = useState<"local" | "lan">("local");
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
  const [viewOnly, setViewOnly] = useState(false);
  const [scaled, setScaled] = useState(true);
  const [remoteClipboard, setRemoteClipboard] = useState("");
  const [stats, setStats] = useState<RDPStats | null>(null);
  const [pasteOpen, setPasteOpen] = useState(false);
  const [pasteText, setPasteText] = useState("");
  const [filesOpen, setFilesOpen] = useState(false);
  const [filesMounted, setFilesMounted] = useState(false);
  const [clipboardFiles, setClipboardFiles] = useState<File[]>([]);
  const openFilesRef = useRef<(files?: File[]) => void>(() => undefined);
  const [vncPassword, setVncPassword] = useState("");
  const [desktopKind, setDesktopKind] = useState<"light" | "xfce">("light");
  const [provisioning, setProvisioning] = useState(false);
  const displayRef = useRef<HTMLDivElement | null>(null);
  const rfbRef = useRef<RFB | null>(null);
  const rdpRef = useRef<RDPHandle | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const attemptRef = useRef(0);
  const canvasWatchRef = useRef<number | null>(null);
  const connectTimeoutRef = useRef<number | null>(null);
  const framebufferTimeoutRef = useRef<number | null>(null);
  const reconnectTimeoutRef = useRef<number | null>(null);
  const statsTimerRef = useRef<number | null>(null);
  const framebufferReadyRef = useRef(false);
  const lastCredentialRef = useRef({ username: "", password: "", domain: "" });
  // Automatic reconnect after an unexpected drop (not after Disconnect).
  const userClosedRef = useRef(false);
  const connectedOnceRef = useRef(false);
  const retriesRef = useRef(0);
  const startRef = useRef<(reuse?: boolean) => Promise<void>>(async () => undefined);
  const autoReconnect = useCallback(() => {
    if (userClosedRef.current || !connectedOnceRef.current || retriesRef.current >= 3) return false;
    retriesRef.current += 1;
    const attempt = retriesRef.current;
    setMessage(tx("连接中断，正在自动重连（第 {n}/3 次）…", "Connection dropped; reconnecting ({n}/3)…", { n: attempt }));
    if (reconnectTimeoutRef.current !== null) window.clearTimeout(reconnectTimeoutRef.current);
    reconnectTimeoutRef.current = window.setTimeout(() => { reconnectTimeoutRef.current = null; if (!userClosedRef.current) void startRef.current(true); }, 1500 * attempt);
    return true;
  }, [tx]);
  const targetQuery = useMemo(() => ({ targetMode, targetHost: targetMode === "lan" ? targetHost.trim() : "", targetPort: targetPort ? Number(targetPort) : undefined }), [targetMode, targetHost, targetPort]);
  const status = useV8Query(`desktop-status:${hostId}:${targetMode}:${targetHost.trim()}:${targetPort}`, (signal) => hostId ? v8Api.getDesktopStatus(hostId, { signal, query: targetQuery }) : Promise.resolve(undefined as V8RemoteDesktopStatus | undefined), [hostId, targetMode, targetHost, targetPort], { enabled: Boolean(hostId), passSignal: true, retry: 0, staleWhileRevalidate: true, timeoutMs: 15000 });
  const statusData = status.data;
  const direct = statusData?.transport === "direct";
  const provisioningActive = statusData?.state === "provisioning";
  const rdp = capability(statusData?.rdp);
  const [rdpOptions, setRdpOptions] = useRemembered<RdpOptions>("rdp.native", { multimon: false, drives: false });
  const vnc = capability(statusData?.vnc);
  const rdpRenderer = statusData?.rdpRenderer === true;
  const availableRenderers = useMemo<ReadonlySet<RenderableDesktopProtocol>>(() => {
    const renderers = new Set<RenderableDesktopProtocol>();
    if (RFBConstructor) renderers.add("vnc");
    if (rdpRenderer) renderers.add("rdp");
    return renderers;
  }, [rdpRenderer]);
  const hostProtocolReady = { rdp: rdp.supported === true && rdp.listener === true, vnc: vnc.supported === true && vnc.listener === true };
  const recommendedProtocol: RenderableDesktopProtocol = statusData?.recommendedProtocol === "rdp" ? "rdp" : "vnc";
  const rdpReady = availableRenderers.has("rdp") && hostProtocolReady.rdp;
  const vncReady = availableRenderers.has("vnc") && (targetMode === "lan" ? statusData?.desktopReady === true && recommendedProtocol === "vnc" : hostProtocolReady.vnc);
  const recommended = statusData?.recommendedProtocol === "rdp" ? "RDP" : "VNC";
  const effectiveProtocol = protocol === "auto" ? recommendedProtocol : protocol;
  // A scaled VNC picture keeps the remote screen's proportions, so the
  // viewer matches it instead of leaving wide black bands (RDP resizes the
  // remote session to the viewer instead).
  const fitAspect = scaled && effectiveProtocol !== "rdp" && canvasSize !== null;
  const rendererUnavailable = statusData?.desktopReady === true && effectiveProtocol === "rdp" && !availableRenderers.has("rdp");
  const readyToConnect = Boolean(hostId && canConnectDesktop({ selection: protocol, recommendedProtocol, desktopReady: statusData?.desktopReady === true, targetMode, availableRenderers, hostProtocolReady }) && !busy && !session);
  const canProvision = direct && !statusData?.desktopReady && ["VNC_NOT_INSTALLED", "VNC_SERVICE_STOPPED", "VNC_LISTENER_MISSING"].includes(statusData?.reasonCode || ""); const noGui = !direct && Boolean(statusData?.agentOnline) && !statusData?.desktopReady && statusData?.reasonCode === "NO_GUI";

  useEffect(() => {
    if (!provisioningActive) return;
    const timer = window.setInterval(() => status.reload(), 5000);
    return () => window.clearInterval(timer);
  }, [provisioningActive, status]);

  const stopTimers = useCallback(() => {
    if (canvasWatchRef.current !== null) window.clearInterval(canvasWatchRef.current);
    if (connectTimeoutRef.current !== null) window.clearTimeout(connectTimeoutRef.current);
    if (framebufferTimeoutRef.current !== null) window.clearTimeout(framebufferTimeoutRef.current);
    if (reconnectTimeoutRef.current !== null) window.clearTimeout(reconnectTimeoutRef.current);
    if (statsTimerRef.current !== null) window.clearInterval(statsTimerRef.current);
    canvasWatchRef.current = null; connectTimeoutRef.current = null; framebufferTimeoutRef.current = null; reconnectTimeoutRef.current = null; statsTimerRef.current = null;
  }, []);
  const closeSession = useCallback(async (byUser = true) => {
    if (byUser) userClosedRef.current = true;
    const current = sessionRef.current;
    attemptRef.current += 1; stopTimers(); setPhase(current ? "stopping" : "idle");
    abortRef.current?.abort(); abortRef.current = null;
    rfbRef.current?.disconnect(); rfbRef.current = null; rdpRef.current?.disconnect(); rdpRef.current = null; sessionRef.current = null; setSession(null); setBusy(false); setConnection(current ? "closed" : "idle"); setPhase("idle");
    if (current) await v8Api.closeDesktopSession(current.id).catch(() => undefined);
  }, [stopTimers]);
  useEffect(() => () => { void closeSession(); }, [closeSession]);
  useEffect(() => { void closeSession(); }, [hostId, targetMode]);
  useEffect(() => { if (!startedAt || !busy) return; const timer = window.setInterval(() => setElapsedMs(Math.max(0, performance.now() - startedAt)), 250); return () => window.clearInterval(timer); }, [busy, startedAt]);
  useEffect(() => {
    if (targetMode === "local" && statusData?.recommendedProtocol && statusData.target.port && !targetPort && !direct) setTargetPort(String(statusData.target.port));
  }, [statusData, targetMode, targetPort, direct]);
  useEffect(() => { if (rfbRef.current) rfbRef.current.viewOnly = viewOnly; rdpRef.current?.setViewOnly(viewOnly); }, [viewOnly]);
  useEffect(() => {
    rdpRef.current?.setScaled(scaled);
    const rfb = rfbRef.current;
    if (!rfb) return;

    rfb.scaleViewport = scaled;
    rfb.clipViewport = !scaled;
  }, [scaled]);

  const watchCanvas = useCallback((attempt: number, started: number) => {
    if (canvasWatchRef.current !== null) window.clearInterval(canvasWatchRef.current);
    framebufferReadyRef.current = false;
    canvasWatchRef.current = window.setInterval(() => {
      if (attemptRef.current !== attempt) return;
      const canvas = displayRef.current?.querySelector("canvas");
      if (!canvas || canvas.width <= 0 || canvas.height <= 0) return;
      // The remote screen size: noVNC's framebuffer when known (in 1:1 mode
      // its canvas is only the visible part), else the canvas.
      const framebuffer = rfbRef.current as unknown as { _fbWidth?: number; _fbHeight?: number } | null;
      const width = framebuffer?._fbWidth || canvas.width, height = framebuffer?._fbHeight || canvas.height;
      setCanvasSize((previous) => previous?.width === width && previous.height === height ? previous : { width, height });
      setPhase((value) => value === "connected" ? value : "receiving");

    }, 100);
  }, []);
  const connectVNC = useCallback(async (created: { id: string; websocketPath?: string }, credential: { username: string; password: string; domain: string }, attempt: number, started: number) => {
    const target = displayRef.current; if (!target || attemptRef.current !== attempt) return;
    target.replaceChildren(); const settings = qualitySettings(quality);
    if (!RFBConstructor) throw new Error(t("remoteDesktop.createFailed"));
    const rfb = new RFBConstructor(target, created.websocketPath ? new URL(created.websocketPath, window.location.origin).toString().replace(/^http/, "ws") : v8DesktopWebSocketURL(created.id), { credentials: credential.password ? credential : undefined });
    let updates = 0;
    let sampledAt = performance.now();
    const detachFrame = observeVNCFrame(rfb, () => {
      if (attemptRef.current !== attempt) return;
      framebufferReadyRef.current = true;
      if (framebufferTimeoutRef.current !== null) window.clearTimeout(framebufferTimeoutRef.current);
      setFirstVisibleMs((value) => value ?? Math.max(0, performance.now() - started));
      setPhase("connected");
    }, () => { updates += 1; });
    if (statsTimerRef.current !== null) window.clearInterval(statsTimerRef.current);
    const statsTimer = window.setInterval(() => {
      const now = performance.now();
      if (attemptRef.current === attempt) setStats({ rttMs: null, fps: Math.round(updates * 1000 / Math.max(1, now - sampledAt)) });
      updates = 0; sampledAt = now;
    }, 1000);
    statsTimerRef.current = statsTimer;
    rfb.addEventListener("disconnect", () => { window.clearInterval(statsTimer); if (statsTimerRef.current === statsTimer) statsTimerRef.current = null; detachFrame(); }, { once: true });
    rfb.scaleViewport = scaled; rfb.clipViewport = !scaled; rfb.resizeSession = false; rfb.showDotCursor = false; rfb.viewOnly = viewOnly; rfb.focusOnClick = true; rfb.qualityLevel = settings.qualityLevel; rfb.compressionLevel = settings.compressionLevel;
    rfb.addEventListener("connect", () => { if (attemptRef.current !== attempt) return; connectedOnceRef.current = true; retriesRef.current = 0; if (connectTimeoutRef.current !== null) window.clearTimeout(connectTimeoutRef.current); setConnection("connected"); setPhase("receiving"); watchCanvas(attempt, started); framebufferTimeoutRef.current = window.setTimeout(() => { if (attemptRef.current !== attempt || framebufferReadyRef.current) return; setMessage(t("remoteDesktop.framebufferTimeout")); setConnection("error"); setPhase("error"); void closeSession(); }, 30_000); });
    rfb.addEventListener("credentialsrequired", () => { if (attemptRef.current === attempt) { setPhase("authenticating"); setMessage(t("remoteDesktop.credentialsRequired")); setSettingsOpen(true); } });
    rfb.addEventListener("securityfailure", () => { if (attemptRef.current === attempt) { setMessage(t("remoteDesktop.vncAuthFailed")); setConnection("error"); setPhase("error"); void closeSession(); } });
    rfb.addEventListener("clipboard", (event: Event) => { const text = (event as CustomEvent<{ text?: string }>).detail?.text; if (typeof text === "string") setRemoteClipboard(text); });
    // Pointing at the picture gives it the keyboard; text pasted there goes
    // to the host's clipboard as well.
    target.onpointerenter = () => { if (rfbRef.current === rfb && !rfb.viewOnly) rfb.focus(); };
    target.onpaste = (event) => {
      if (rfbRef.current !== rfb || rfb.viewOnly) return;
      const files = Array.from(event.clipboardData?.files || []);
      if (files.length) { event.preventDefault(); openFilesRef.current(files); return; }
      const text = event.clipboardData?.getData("text/plain");
      if (text) { event.preventDefault(); rfb.clipboardPasteFrom(text); }
    };
    rfb.addEventListener("disconnect", () => { if (attemptRef.current === attempt) { stopTimers(); setBusy(false); setConnection("closed"); setPhase("idle"); const dropped = sessionRef.current; sessionRef.current = null; setSession(null); if (dropped) void v8Api.closeDesktopSession(dropped.id).catch(() => undefined); autoReconnect(); } });
    rfbRef.current = rfb; connectTimeoutRef.current = window.setTimeout(() => { if (attemptRef.current !== attempt) return; setMessage(t("remoteDesktop.greetingTimeout")); setConnection("error"); setPhase("error"); void closeSession(); }, 60_000);
  }, [autoReconnect, closeSession, quality, scaled, stopTimers, t, viewOnly, watchCanvas]);

  const connectRDP = useCallback(async (created: { id: string; websocketPath?: string }, attempt: number, started: number) => {
    const target = displayRef.current; if (!target || attemptRef.current !== attempt) return;
    // Start at the viewer's own size so the first frame already fits.
    const width = Math.max(800, Math.min(3840, Math.round(target.clientWidth || 1280)));
    const height = Math.max(600, Math.min(2160, Math.round(target.clientHeight || width * 9 / 16)));
    const url = created.websocketPath ? new URL(created.websocketPath, window.location.origin).toString().replace(/^http/, "ws") : v8DesktopWebSocketURL(created.id);
    const handle = await openRDP({
      container: target, url, width, height, quality: rdpQuality(quality),
      onConnected: (displayWidth, displayHeight) => {
        if (attemptRef.current !== attempt) return;
        if (connectTimeoutRef.current !== null) window.clearTimeout(connectTimeoutRef.current);
        connectedOnceRef.current = true; retriesRef.current = 0;
        setConnection("connected"); setPhase("receiving");
        framebufferTimeoutRef.current = window.setTimeout(() => { if (attemptRef.current !== attempt || framebufferReadyRef.current) return; setMessage(t("remoteDesktop.framebufferTimeout")); setConnection("error"); setPhase("error"); void closeSession(); }, 30_000);
        if (displayWidth && displayHeight) setCanvasSize({ width: displayWidth, height: displayHeight });
      },
      onFirstFrame: () => {
        if (attemptRef.current !== attempt) return;
        framebufferReadyRef.current = true;
        if (framebufferTimeoutRef.current !== null) window.clearTimeout(framebufferTimeoutRef.current);
        setFirstVisibleMs((value) => value ?? Math.max(0, performance.now() - started));
        setPhase("connected");
      },
      onClosed: () => { if (attemptRef.current !== attempt) return; stopTimers(); rdpRef.current = null; setBusy(false); setConnection((value) => value === "error" ? value : "closed"); setPhase((value) => value === "error" ? value : "idle"); const dropped = sessionRef.current; sessionRef.current = null; setSession(null); if (dropped) void v8Api.closeDesktopSession(dropped.id).catch(() => undefined); autoReconnect(); },
      onError: (text) => { if (attemptRef.current !== attempt) return; setMessage(tx(`RDP 连接失败：${text}`, `RDP connection failed: ${text}`)); setConnection("error"); setPhase("error"); },
      onClipboard: (text) => { if (attemptRef.current === attempt) setRemoteClipboard(text); },
      onFiles: (files) => { if (attemptRef.current === attempt) openFilesRef.current(files); },
      onStats: (value) => { if (attemptRef.current === attempt) setStats(value); },
    });
    if (attemptRef.current !== attempt) { handle.disconnect(); return; }
    rdpRef.current = handle; handle.setViewOnly(viewOnly); handle.setScaled(scaled);
    if (!connectedOnceRef.current) connectTimeoutRef.current = window.setTimeout(() => { if (attemptRef.current !== attempt || connectedOnceRef.current) return; setMessage(t("remoteDesktop.greetingTimeout")); setConnection("error"); setPhase("error"); void closeSession(); }, 60_000);
  }, [autoReconnect, closeSession, quality, scaled, stopTimers, t, tx, viewOnly]);

  async function start(reuseCredential = false) {
    if (!readyToConnect) return;
    setStats(null); framebufferReadyRef.current = false;
    userClosedRef.current = false;
    if (!reuseCredential) { retriesRef.current = 0; connectedOnceRef.current = false; }
    const credential = reuseCredential ? lastCredentialRef.current : { username, password, domain };
    lastCredentialRef.current = credential;
    const attempt = attemptRef.current + 1; attemptRef.current = attempt; const started = performance.now();
    const controller = new AbortController(); abortRef.current = controller;
    setStartedAt(started); setElapsedMs(0); setCanvasSize(null); setFirstVisibleMs(null); setMessage(""); setSettingsOpen(false); setBusy(true); setConnection("connecting"); setPhase("preparing"); setRemoteClipboard("");
    try {
      const target: DesktopTarget = { mode: targetMode, host: targetMode === "lan" ? targetHost.trim() : undefined, port: targetPort && !direct ? Number(targetPort) : 0 };
      const response = await v8Api.createDesktopSession(hostId, { protocol, username: credential.username, password: credential.password, domain: credential.domain, width: 1280, height: 720, target }, { signal: controller.signal });
      if (attemptRef.current !== attempt) return; setPassword("");
      if (response.success !== true || !response.session?.id) throw new Error(t("remoteDesktop.createFailed"));
      const created = { id: response.session.id, protocol: response.session.protocol, websocketPath: response.session.websocketPath }; sessionRef.current = created; setSession(created); setPhase("connecting");
      if (created.protocol === "rdp") await connectRDP(created, attempt, started);
      else await connectVNC(created, credential, attempt, started);
    } catch (error) { if (attemptRef.current !== attempt || controller.signal.aborted) return; setPassword(""); setBusy(false); setConnection("error"); setPhase("error"); setMessage(errorMessage(error, t)); }
    finally { if (attemptRef.current === attempt && abortRef.current === controller) abortRef.current = null; }
  }

  startRef.current = start;

  async function reconnect() {
    await closeSession(false);
    retriesRef.current = 0;
    if (reconnectTimeoutRef.current !== null) window.clearTimeout(reconnectTimeoutRef.current);
    reconnectTimeoutRef.current = window.setTimeout(() => { reconnectTimeoutRef.current = null; void startRef.current(true); }, 300);
  }

  async function provision() {
    if (vncPassword.length < 6 || vncPassword.length > 8) {
      toast(tx("VNC 密码需要 6–8 位", "The VNC password must be 6–8 characters"));
      return;
    }
    setProvisioning(true);
    try {
      const result = await v8Api.provisionDesktop(hostId, { provider: "vnc", confirm: true, password: vncPassword, desktop: desktopKind });
      if (result.success !== true) throw new Error(result.message || tx("安装请求失败", "Install request failed"));
      setPassword(vncPassword);
      setVncPassword("");
      toast(tx("已开始安装 VNC 桌面", "VNC desktop installation started"), tx("安装完成后即可连接，密码已填入连接设置。", "Connect when it finishes; the password is pre-filled."));
      status.reload();
    } catch (error) {
      toast(tx("安装失败", "Install failed"), errorMessage(error, t));
    } finally {
      setProvisioning(false);
    }
  }

  function sendPaste() {
    const rfb = rfbRef.current;
    const rdpClient = rdpRef.current;
    if ((!rfb && !rdpClient) || !pasteText) return;
    if (rdpClient) rdpClient.sendText(pasteText); else rfb?.clipboardPasteFrom(pasteText);
    toast(tx("已发送到远程剪贴板", "Sent to the remote clipboard"), tx("在远程桌面中按 Ctrl+V 粘贴。", "Press Ctrl+V on the remote desktop to paste."));
    setPasteOpen(false);
    setPasteText("");
  }

  // Types the text as key presses: usable on the Windows sign-in screen,
  // where the clipboard is not available.
  function typePaste() {
    const rfb = rfbRef.current;
    const rdpClient = rdpRef.current;
    if ((!rfb && !rdpClient) || !pasteText) return;
    if (rdpClient) rdpClient.typeText(pasteText);
    else for (const key of textKeysyms(pasteText)) rfb?.sendKey(key, null);
    toast(tx("已输入到远程桌面", "Typed on the remote desktop"));
    setPasteOpen(false);
    setPasteText("");
  }

  async function pasteFromLocalClipboard() {
    try {
      const text = await navigator.clipboard.readText();
      if (text) setPasteText(text);
    } catch {
      toast(tx("无法读取本地剪贴板", "Cannot read the local clipboard"), tx("请手动粘贴到输入框。", "Paste it into the box manually."));
    }
  }

  function screenshot() {
    const canvas = displayRef.current?.querySelector("canvas");
    const image = rdpRef.current ? rdpRef.current.screenshot() : canvas ? canvas.toDataURL("image/png") : null;
    if (!image) return;
    try {
      const anchor = document.createElement("a");
      anchor.href = image;
      anchor.download = `desktop-${hostLabel}-${new Date().toISOString().replace(/[:.]/g, "-")}.png`;
      anchor.click();
    } catch {
      toast(tx("截图失败", "Screenshot failed"));
    }
  }

  const phaseLabel: Record<DesktopPhase, string> = { idle: "", preparing: t("remoteDesktop.phasePreparing"), connecting: t("remoteDesktop.phaseConnecting"), authenticating: t("remoteDesktop.phaseAuthenticating"), receiving: t("remoteDesktop.phaseReceiving"), connected: t("remoteDesktop.phaseConnected"), stopping: t("remoteDesktop.phaseStopping"), error: t("remoteDesktop.phaseError") };
  const tone = provisioningActive ? "degraded" : rendererUnavailable ? "degraded" : statusTone(statusData);
  const toneStyles = { ready: "bg-emerald-500", offline: "bg-slate-400", error: "bg-red-500", degraded: "bg-amber-400" } as const;
  const selectedHost = hosts.data?.hosts.find((host) => host.id === hostId);
  const hostLabel = selectedHost?.name || selectedHost?.address || hostId || t("remoteDesktop.host");
  const [fullscreen, setFullscreen] = useState(false);
  useEffect(() => {
    const sync = () => setFullscreen(document.fullscreenElement === displayRef.current?.parentElement);
    document.addEventListener("fullscreenchange", sync);
    return () => document.removeEventListener("fullscreenchange", sync);
  }, []);
  const toggleFullscreen = async () => {
    const element = displayRef.current?.parentElement;
    if (!element) return;
    try {
      if (document.fullscreenElement === element) await document.exitFullscreen();
      else {
        if (!element.requestFullscreen) throw new Error(tx("当前环境不支持全屏", "Full screen is unavailable"));
        await element.requestFullscreen({ navigationUI: "hide" });
        rfbRef.current?.focus(); rdpRef.current?.focus();
      }
    } catch (value) { toast(tx("无法切换全屏", "Cannot switch full screen"), errorMessage(value, t)); }
  };
  openFilesRef.current = (files = []) => {
    if (document.fullscreenElement === displayRef.current?.parentElement) void document.exitFullscreen().catch(() => undefined);
    if (files.length) setClipboardFiles(files);
    setFilesMounted(true); setFilesOpen(true);
  };
  useEffect(() => { setClipboardFiles([]); setFilesMounted(false); setFilesOpen(false); }, [hostId]);
  const connected = Boolean(session || busy);
  const statusLabel = provisioningActive ? tx("正在安装 VNC 桌面…", "Installing the VNC desktop…") : status.error ? t("remoteDesktop.statusUnavailable") : rendererUnavailable ? t("remoteDesktop.rdpRendererUnavailable") : statusData?.desktopReady ? t("remoteDesktop.ready") : statusMessage(statusData, t);
  const transportLabel = direct ? tx("SSH 隧道（VNC 仅监听本机，不对外暴露）", "SSH tunnel (VNC listens on localhost only)") : t("remoteDesktop.secureConnection");
  const field = "h-9 w-full rounded-lg border border-border/80 bg-background px-2.5 text-sm";
  const passwordField = <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{direct ? tx("VNC 密码", "VNC password") : t("remoteDesktop.passwordLabel")}</span><Input className={`w-auto ${field}`} type="password" autoComplete="off" disabled={busy || Boolean(session)} value={password} onChange={(event) => setPassword(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") void start(); }} /><span className="mt-1 flex items-center gap-1 text-micro text-muted-foreground"><ShieldCheck className="h-3 w-3" />{t("remoteDesktop.credentialHint")}</span></label>;
  // The Agent's built-in screen server is reached only through the
  // authenticated tunnel and has no password; asking for one only confuses.
  const builtinScreen = !direct && targetMode !== "lan" && vnc.provider === "agent-screen";
  const credentialFields = builtinScreen ? <div className="flex items-start gap-2 rounded-lg border border-emerald-500/30 bg-emerald-500/5 p-3 text-xs text-muted-foreground" data-ai-avoid-ai><ShieldCheck className="mt-0.5 h-4 w-4 shrink-0 text-emerald-600" /><span>{tx("Agent 内置屏幕共享：无需安装 VNC、无需密码，画面只经过已认证的 Agent 加密通道传输，主机上不开放任何端口。", "Agent built-in screen sharing: no VNC install and no password. The picture travels only through the authenticated, encrypted Agent channel; no port is opened on the host.")}</span></div> : <div className="grid gap-3 rounded-lg border border-border/60 bg-muted/15 p-3 sm:grid-cols-3" data-ai-avoid-ai>
    {!direct && <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{t("remoteDesktop.usernameLabel")}</span><Input className={`w-auto ${field}`} placeholder={t("remoteDesktop.optional")} disabled={busy || Boolean(session)} value={username} onChange={(event) => setUsername(event.target.value)} /></label>}
    {!direct && <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{t("remoteDesktop.domainLabel")}</span><Input className={`w-auto ${field}`} placeholder={t("remoteDesktop.optional")} disabled={busy || Boolean(session)} value={domain} onChange={(event) => setDomain(event.target.value)} /></label>}
    {passwordField}
    <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{t("remoteDesktop.quality")}</span><Select className={`w-auto ${field}`} value={quality} disabled={busy || Boolean(session)} onChange={(event) => setQuality(event.target.value as DesktopQuality)}><option value="auto">{t("remoteDesktop.qualityAuto")}</option><option value="balanced">{t("remoteDesktop.qualityBalanced")}</option><option value="low">{t("remoteDesktop.qualityLow")}</option><option value="high">{t("remoteDesktop.qualityHigh")}</option></Select></label>
  </div>;
  const diagnostics = <details className="group rounded-lg border border-border/60 bg-muted/10" data-ai-avoid-ai><summary className="cursor-pointer list-none px-3 py-2 text-xs font-medium text-muted-foreground"><span className="mr-2 inline-block transition group-open:rotate-90">›</span>{t("remoteDesktop.viewDiagnostics")}</summary><div className="grid gap-2 border-t border-border/50 px-3 py-3 text-xs sm:grid-cols-2 lg:grid-cols-4">
    {direct ? <span className="flex items-center gap-1.5"><span className={`h-1.5 w-1.5 rounded-full ${statusData?.relayOnline ? "bg-emerald-500" : "bg-slate-400"}`} />{tx("SSH 连接", "SSH connection")}: {statusData?.relayOnline ? t("remoteDesktop.ok") : tx("不可用", "unavailable")}</span> : <>
      <span className="flex items-center gap-1.5"><span className={`h-1.5 w-1.5 rounded-full ${statusData?.agentOnline ? "bg-emerald-500" : "bg-slate-400"}`} />{t("remoteDesktop.agentStatus")}: {statusData?.agentOnline ? t("remoteDesktop.ok") : t("remoteDesktop.agentOffline")}</span>
      <span className="flex items-center gap-1.5"><span className={`h-1.5 w-1.5 rounded-full ${statusData?.relayOnline ? "bg-emerald-500" : "bg-slate-400"}`} />{t("remoteDesktop.secureChannel")}: {statusData?.relayOnline ? t("remoteDesktop.ok") : t("remoteDesktop.relayOffline")}</span>
    </>}
    <span className="flex items-center gap-1.5"><span className={`h-1.5 w-1.5 rounded-full ${vnc.listener === true ? "bg-emerald-500" : "bg-slate-400"}`} />VNC: {vnc.listener === true ? `${t("remoteDesktop.ok")} · 127.0.0.1:${String(vnc.port || statusData?.target.port || "")}` : vnc.installed === true ? tx("已安装，未运行", "installed, not running") : tx("未安装", "not installed")}</span>
    <span className="flex items-center gap-1.5"><span className={`h-1.5 w-1.5 rounded-full ${rdp.listener === true && rdpRenderer ? "bg-emerald-500" : "bg-slate-400"}`} />RDP: {rdp.listener === true ? `${t("remoteDesktop.ok")} · 127.0.0.1:${String(rdp.port || 3389)}` : tx("主机未提供 RDP 服务", "no RDP service on the host")}{rdpRenderer ? "" : ` · ${tx("面板服务器未运行 guacd，浏览器无法显示 RDP", "guacd is not running on the panel server, so RDP cannot be shown")}`}</span>
    {statusData?.reason && <span className="text-muted-foreground sm:col-span-2 lg:col-span-4">{desktopReason(statusData.reason, t)}</span>}
    {statusData?.updatedAt && <span className="text-muted-foreground sm:col-span-2">{t("remoteDesktop.lastChecked")}: {new Date(statusData.updatedAt).toLocaleTimeString(uiLocale())}</span>}
  </div></details>;
  const config = <><div className="grid gap-3 sm:grid-cols-[1.15fr_0.85fr]" data-ai-avoid-ai>
    {!direct && <div className="min-w-0 space-y-1.5 text-xs"><span className="font-medium text-muted-foreground">{t("remoteDesktop.targetMode")}</span><div className="grid h-9 grid-cols-2 rounded-lg border border-border/80 bg-muted/30 p-0.5" role="group"><PlainButton type="button" disabled={busy || Boolean(session)} aria-pressed={targetMode === "local"} className={`rounded-md px-2 text-xs transition ${targetMode === "local" ? "bg-background font-medium text-foreground shadow-sm" : "text-muted-foreground hover:text-foreground"}`} onClick={() => { setTargetMode("local"); setTargetPort(""); }}>{t("remoteDesktop.localTarget")}</PlainButton><PlainButton type="button" disabled={busy || Boolean(session)} aria-pressed={targetMode === "lan"} className={`rounded-md px-2 text-xs transition ${targetMode === "lan" ? "bg-background font-medium text-foreground shadow-sm" : "text-muted-foreground hover:text-foreground"}`} onClick={() => { setTargetMode("lan"); setTargetPort(""); }}>{t("remoteDesktop.lanTarget")}</PlainButton></div></div>}
    <label className="min-w-0 space-y-1.5 text-xs"><span className="font-medium text-muted-foreground">{t("remoteDesktop.protocol")}</span><Select className={`w-auto ${field}`} value={protocol} disabled={busy || Boolean(session)} onChange={(event) => setProtocol(event.target.value as DesktopProtocol)}><option value="auto">{t("remoteDesktop.auto")}</option><option value="vnc" disabled={!vncReady}>VNC{vncReady ? "" : " · " + t("remoteDesktop.unavailable")}</option><option value="rdp" disabled={!rdpReady}>RDP{rdpReady ? "" : " · " + t("remoteDesktop.unavailable")}</option></Select><span className="block truncate text-micro text-muted-foreground">{t("remoteDesktop.recommended", { value: recommended })}</span></label>
  </div>{targetMode === "lan" && !direct && <div className="grid gap-3 rounded-lg border border-border/60 bg-muted/15 p-3 sm:grid-cols-[1fr_10rem]" data-ai-avoid-ai><label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{t("remoteDesktop.targetHost")}</span><Input className={`w-auto ${field}`} value={targetHost} disabled={busy || Boolean(session)} placeholder={tx("192.168.x.x 或主机名", "192.168.x.x or a hostname")} onChange={(event) => setTargetHost(event.target.value)} /></label><label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{t("remoteDesktop.targetPort")}</span><Input className={`w-auto ${field}`} type="number" min={1} max={65535} value={targetPort} disabled={busy || Boolean(session)} placeholder={statusData?.target.port ? String(statusData.target.port) : "5900"} onChange={(event) => setTargetPort(event.target.value)} /></label></div>}{isDesktop() && !direct && rdp.listener === true && selectedHost?.address && <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground" data-ai-avoid-ai><Button type="button" size="sm" variant="outline" onClick={() => desktopPost({ t: "mstsc", address: `${selectedHost.address}:${String(rdp.port || 3389)}`, ...rdpOptions })}>{tx("用 Windows 远程桌面打开", "Open in Windows Remote Desktop")}</Button><span>{tx("直连主机的 RDP 端口，需要这台电脑能访问到它。", "Connects straight to the host's RDP port, which this computer must be able to reach.")}</span></div>}{isDesktop() && rdp.listener === true && selectedHost && <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground" data-ai-avoid-ai><ForwardedRdpButton hostId={selectedHost.id} hostName={selectedHost.name || selectedHost.address || selectedHost.id} port={Number(rdp.port || 3389)} options={rdpOptions} /><RdpOptionsPicker value={rdpOptions} onChange={setRdpOptions} /><span>{tx("本机端口转发到主机的 RDP，这台电脑不能直连主机时也能用；需要管理员账号。", "Forwards a local port to the host's RDP, so it works even when this computer cannot reach the host; needs an administrator account.")}</span></div>}</>;
  const provisionPanel = canProvision && <div className="space-y-3 rounded-lg border border-primary/30 bg-primary/5 p-3" data-ai-avoid-ai>
    <div>
      <p className="text-sm font-medium">{tx("一键安装 VNC 桌面", "Install a VNC desktop")}</p>
      <p className="mt-1 text-xs text-muted-foreground">{tx("将在主机上安装 TigerVNC，只监听 127.0.0.1:5901，并通过 SSH 隧道连接，不会对外开放端口。需要以 root 登录的 SSH 凭据。", "Installs TigerVNC listening only on 127.0.0.1:5901 and reached through SSH; no port is opened. Requires a root SSH login.")}</p>
    </div>
    <div className="grid gap-3 sm:grid-cols-[1fr_1fr_auto] sm:items-end">
      <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{tx("设置 VNC 密码（6–8 位）", "VNC password (6–8 characters)")}</span><Input className={`w-auto ${field}`} type="password" autoComplete="new-password" maxLength={8} value={vncPassword} onChange={(event) => setVncPassword(event.target.value)} /></label>
      <label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{tx("桌面环境", "Desktop")}</span><Select className={`w-auto ${field}`} value={desktopKind} onChange={(event) => setDesktopKind(event.target.value as "light" | "xfce")}><option value="light">{tx("轻量（终端窗口，安装快）", "Light (terminal window, fast)")}</option><option value="xfce">{tx("完整 Xfce 桌面（约 200–400MB）", "Full Xfce desktop (about 200–400 MB)")}</option></Select></label>
      <Button size="sm" onClick={() => void provision()} disabled={provisioning || vncPassword.length < 6}>{provisioning && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{tx("安装并启动", "Install and start")}</Button>
    </div>
  </div>;
  const toolbarButton = "h-8 px-2.5 text-xs";
  // The two ways in, side by side: native RDP where the host serves 3389
  // (Windows Pro/Server, Linux xrdp), VNC screen sharing everywhere else
  // (Windows Home).
  const rdpWhyNot = !rdpRenderer ? tx("面板服务器没有运行 guacd", "guacd is not running on the panel server") : rdp.listener !== true ? rdpMissingReason(selectedHost?.os, t) : "";
  const modeOptions = [
    { value: "rdp" as const, title: tx("RDP 直连", "RDP"), detail: tx("连接主机原生 3389：独立会话、画面最流畅，需要账号密码", "Native 3389: its own session, the smoothest picture; needs an account"), ready: rdpReady, why: rdpWhyNot },
    { value: "vnc" as const, title: tx("VNC 屏幕共享", "VNC screen sharing"), detail: builtinScreen ? tx("显示主机当前屏幕（含登录界面），家庭版也可用，无需密码", "Shows the current screen (sign-in included); works on Windows Home, no password") : tx("显示主机当前屏幕，使用 VNC 密码", "Shows the current screen with a VNC password"), ready: vncReady, why: vncReady ? "" : tx("主机没有可用的 VNC 服务", "no VNC service on the host") },
  ];
  const balanced = quality === "auto" || quality === "balanced";
  const modePicker = !direct && targetMode === "local" && statusData && (
    <div className="space-y-2" data-ai-avoid-ai>
      <div className="grid gap-2 sm:grid-cols-2" role="radiogroup" aria-label={t("remoteDesktop.protocol")}>
        {modeOptions.map((item) => {
          const chosen = effectiveProtocol === item.value;
          return (
            <PlainButton key={item.value} type="button" role="radio" aria-checked={chosen} disabled={!item.ready || busy || Boolean(session)} onClick={() => setProtocol(item.value)}
              className={`rounded-xl border p-3 text-left transition disabled:cursor-not-allowed disabled:opacity-60 ${chosen && item.ready ? "border-primary/60 bg-primary/5 ring-2 ring-primary/15" : "border-border/70 hover:bg-muted/40"}`}>
              <span className="flex items-center gap-2 text-sm font-medium">
                <span className={`h-2 w-2 rounded-full ${item.ready ? "bg-emerald-500" : "bg-slate-400"}`} />{item.title}
                {recommendedProtocol === item.value && item.ready && <span className="rounded bg-primary/10 px-1.5 text-micro text-primary">{tx("推荐", "Recommended")}</span>}
              </span>
              <span className="mt-1 block text-xs text-muted-foreground">{item.ready ? item.detail : tx("不可用：{why}", "Unavailable: {why}", { why: item.why })}</span>
            </PlainButton>
          );
        })}
      </div>
      <div className="flex flex-wrap items-center gap-2 text-xs">
        <span className="text-muted-foreground">{t("remoteDesktop.quality")}</span>
        <div className="inline-flex rounded-lg border border-border/80 bg-muted/30 p-0.5" role="group">
          {([["low", tx("流畅", "Fast")], ["auto", tx("均衡", "Balanced")], ["high", tx("高清", "Sharp")]] as const).map(([value, label]) => {
            const active = value === "auto" ? balanced : quality === value;
            return <PlainButton key={value} type="button" disabled={busy || Boolean(session)} aria-pressed={active} onClick={() => setQuality(value)} className={`h-7 rounded-md px-3 ${active ? "bg-background font-medium shadow-sm" : "text-muted-foreground hover:text-foreground"}`}>{label}</PlainButton>;
          })}
        </div>
        <span className="text-micro text-muted-foreground">{quality === "low" ? tx("16 位色、关闭动画与特效，网络慢时用", "16-bit colour, no animations; for slow links") : quality === "high" ? tx("真彩色、保留系统特效，带宽占用最高", "True colour with effects; most bandwidth") : tx("真彩色、关闭动画与特效（推荐）", "True colour without animations (recommended)")}</span>
      </div>
    </div>
  );
  const sendCombo = (id: string) => {
    const shortcut = SHORTCUTS.find((item) => item.id === id);
    if (!shortcut || viewOnly) return;
    if (rdpRef.current) { rdpRef.current.sendKeys(shortcut.keys); return; }
    const rfb = rfbRef.current;
    if (!rfb) return;
    for (const key of shortcut.keys) rfb.sendKey(key, "", true);
    for (const key of [...shortcut.keys].reverse()) rfb.sendKey(key, "", false);
    rfb.focus();
  };
  const shortcutMenu = (dark: boolean) => (
    <Select aria-label={tx("发送快捷键", "Send a shortcut")} value="" disabled={viewOnly} onChange={(event) => { sendCombo(event.target.value); event.target.value = ""; }}
      className={`w-auto ${dark ? "h-7 rounded-md border border-white/20 bg-slate-900 px-2 text-xs text-white" : "h-8 rounded-md border border-border/80 bg-background px-2 text-xs"}`}>
      <option value="">{tx("快捷键…", "Shortcuts…")}</option>
      {SHORTCUTS.map((item) => <option key={item.id} value={item.id}>{tx(item.zh, item.en)}</option>)}
    </Select>
  );
  return <div className={`mx-auto w-full ${connected ? "max-w-[1600px]" : "max-w-5xl"} space-y-3`}>
    <Card className="overflow-hidden border-border/70 shadow-sm">
      <CardContent className="space-y-4 p-4 md:p-5">
        {!connected ? <>
          <div className="flex flex-wrap items-start justify-between gap-3 border-b border-border/50 pb-3" data-ai-avoid-ai><div className="min-w-0"><div className="flex items-center gap-2 text-sm font-semibold">{provisioningActive ? <Loader2 className="h-3.5 w-3.5 animate-spin text-amber-500" /> : <span className={`h-2 w-2 rounded-full ${toneStyles[tone]}`} aria-hidden="true" />}{statusLabel}</div><p className="mt-1 text-xs text-muted-foreground">{provisioningActive ? statusData?.reason : statusData?.desktopReady ? `${recommended} · ${transportLabel}` : direct ? tx("SSH 直连主机：远程桌面通过 SSH 隧道连接主机本地的 VNC 服务。", "Direct SSH host: the desktop is tunnelled to the host's local VNC server over SSH.") : statusData?.reasonCode === "AGENT_OFFLINE" ? t("remoteDesktop.agentDisconnected") : t("remoteDesktop.summary")}</p></div><HostPicker hostId={hostId} hosts={hosts.data?.hosts || []} onChange={(id) => { if (id) setSelectedHostId(id); }} /></div>
          {status.loading && !statusData && <div className="flex items-center gap-1.5 text-xs text-muted-foreground" role="status"><Loader2 className="h-3 w-3 animate-spin" />{t("remoteDesktop.loading")}</div>}
          {provisionPanel}
          {noGui && hostId && <LinuxDesktopGuide hostId={hostId} onReady={() => status.reload()} />}
          {!settingsOpen && modePicker}
          {settingsOpen && <div className="space-y-3">{config}{credentialFields}</div>}
          {!settingsOpen && statusData?.desktopReady && (effectiveProtocol === "rdp" ? <div className="grid max-w-xl gap-3 sm:grid-cols-2" data-ai-avoid-ai><label className="space-y-1 text-xs"><span className="font-medium text-muted-foreground">{t("remoteDesktop.usernameLabel")}</span><Input className={`w-auto ${field}`} autoComplete="username" disabled={busy || Boolean(session)} value={username} onChange={(event) => setUsername(event.target.value)} /></label>{passwordField}</div> : builtinScreen ? <p className="flex max-w-xl items-start gap-1.5 text-xs text-muted-foreground" data-ai-avoid-ai><ShieldCheck className="mt-0.5 h-3.5 w-3.5 shrink-0 text-emerald-600" />{tx("Agent 内置屏幕共享，无需密码；连接后显示主机当前屏幕（含登录界面）。", "Agent built-in screen sharing, no password: the host screen is shown as it is, sign-in screen included.")}</p> : <div className="max-w-xs">{passwordField}</div>)}
          {message && <div className="rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs" role="alert">{message}</div>}
          <div className="flex flex-wrap items-center gap-2" data-ai-avoid-ai><Button type="button" size="sm" disabled={!readyToConnect} onClick={() => void start()}>{busy && <Loader2 className="h-3 w-3 animate-spin" />}{busy ? phaseLabel[phase] || t("remoteDesktop.connecting") : t("remoteDesktop.connect")}</Button><Button type="button" size="sm" variant="outline" onClick={() => status.reload()}><RefreshCw className="h-3 w-3" />{t("remoteDesktop.diagnose")}</Button><Button type="button" size="sm" variant="ghost" aria-expanded={settingsOpen} onClick={() => setSettingsOpen((value) => !value)}><Settings2 className="h-3 w-3" />{t("remoteDesktop.settings")}</Button><DesktopRecordingsButton hostId={hostId || undefined} /></div>
          {diagnostics}
          {hostId && !direct && targetMode === "local" && statusData?.agentOnline && <DesktopAccounts hostId={hostId} hideInstall={noGui} protocol={effectiveProtocol === "rdp" ? "rdp" : "vnc"} onUse={(name, secret, windows) => { setSettingsOpen(false); setMessage(""); if (windows && effectiveProtocol !== "rdp") { toast(tx("账号 {n} 可用", "{n} is ready", { n: name }), tx("VNC 显示主机当前屏幕：点击“连接”，在 Windows 登录界面选择 {n} 并输入密码（锁屏时可先点 Ctrl+Alt+Del）。", "VNC shows the host screen: click Connect, then pick {n} on the Windows sign-in screen and type the password (use Ctrl+Alt+Del on a locked screen).", { n: name })); return; } setUsername(name); setPassword(secret); setDomain(""); toast(tx("已填入账号 {n}", "Signed in as {n} for the next connection", { n: name }), tx("点击“连接”开始远程桌面。", "Click Connect to start.")); }} />}
        </> : <>
          <div className="flex flex-wrap items-center justify-between gap-3" data-ai-avoid-ai>
            <div className="flex min-w-0 items-center gap-2"><Monitor className="h-4 w-4 text-primary" /><div className="min-w-0"><p className="truncate text-sm font-semibold">{hostLabel}</p><p className="text-xs text-muted-foreground"><span className="mr-1.5 inline-block h-1.5 w-1.5 rounded-full bg-emerald-500" />{phaseLabel[phase] || t("remoteDesktop.phaseConnected")} · {(session?.protocol || recommended).toUpperCase()} · {transportLabel}{canvasSize ? ` · ${canvasSize.width}×${canvasSize.height}` : ""}{firstVisibleMs !== null ? ` · ${tx("首帧", "first frame")} ${(firstVisibleMs / 1000).toFixed(1)}s` : busy ? ` · ${(elapsedMs / 1000).toFixed(1)}s` : ""}</p></div></div>
            <div className="flex flex-wrap items-center gap-1.5">
              {session?.protocol === "rdp" && <RecordingNotice />}
              <Button size="sm" variant="outline" className={toolbarButton} onClick={() => { if (rdpRef.current) rdpRef.current.sendCtrlAltDel(); else rfbRef.current?.sendCtrlAltDel(); }} disabled={viewOnly} title="Ctrl+Alt+Del"><Keyboard className="h-3.5 w-3.5" />Ctrl+Alt+Del</Button>
              {shortcutMenu(false)}
              <Button size="sm" variant="outline" className={toolbarButton} onClick={() => setPasteOpen((value) => !value)} disabled={viewOnly}><ClipboardPaste className="h-3.5 w-3.5" />{tx("发送文本", "Send text")}</Button>
              <Button size="sm" variant="outline" className={toolbarButton} onClick={() => openFilesRef.current()}><FolderSync className="h-3.5 w-3.5" />{tx("文件传输", "Files")}</Button>
              <Button size="sm" variant={viewOnly ? "default" : "outline"} className={toolbarButton} onClick={() => setViewOnly((value) => !value)} aria-pressed={viewOnly}>{viewOnly ? <Eye className="h-3.5 w-3.5" /> : <MousePointer2 className="h-3.5 w-3.5" />}{viewOnly ? tx("只读中", "View only") : tx("可操作", "Interactive")}</Button>
              <Button size="sm" variant="outline" className={toolbarButton} onClick={() => setScaled((value) => !value)}><Scaling className="h-3.5 w-3.5" />{scaled ? tx("适应窗口", "Fit") : tx("原始大小", "1:1")}</Button>
              <Button size="sm" variant="outline" className={toolbarButton} onClick={screenshot}><Camera className="h-3.5 w-3.5" />{tx("截图", "Screenshot")}</Button>
              <Button size="sm" variant="outline" className={toolbarButton} onClick={toggleFullscreen}><Maximize2 className="h-3.5 w-3.5" />{t("remoteDesktop.fullscreen")}</Button>
              <Button size="sm" variant="outline" className={toolbarButton} onClick={() => void reconnect()}><RefreshCw className="h-3.5 w-3.5" />{tx("重连", "Reconnect")}</Button>
              {stats && connection === "connected" && <LinkStats stats={stats} />}
              <Button size="sm" variant="destructive" className={toolbarButton} onClick={() => void closeSession()}><Square className="h-3.5 w-3.5" />{t("remoteDesktop.disconnect")}</Button>
            </div>
          </div>
          {pasteOpen && <div className="space-y-2 rounded-lg border bg-muted/20 p-3" data-ai-avoid-ai>
            <p className="text-xs text-muted-foreground">{tx("“直接输入”会把文字逐字键入到远程当前焦点处（登录界面输入密码也可用）；“发送到剪贴板”写入远程剪贴板，再在远程按 Ctrl+V 粘贴。", "Type enters the text key by key where the remote focus is (works for a password on the sign-in screen); Send to clipboard places it on the remote clipboard for Ctrl+V.")}</p>
            <Textarea value={pasteText} onChange={(event) => setPasteText(event.target.value)} rows={3} className="w-full rounded-lg border bg-background p-2 font-mono text-xs" />
            <div className="flex flex-wrap gap-2"><Button size="sm" onClick={typePaste} disabled={!pasteText}>{tx("直接输入", "Type")}</Button><Button size="sm" variant="outline" onClick={sendPaste} disabled={!pasteText}>{tx("发送到剪贴板", "Send to clipboard")}</Button><Button size="sm" variant="outline" onClick={() => void pasteFromLocalClipboard()}>{tx("读取本地剪贴板", "Read local clipboard")}</Button></div>
          </div>}
          {remoteClipboard && <div className="flex items-center gap-2 rounded-lg border bg-muted/20 px-3 py-2 text-xs" data-ai-avoid-ai><span className="shrink-0 text-muted-foreground">{tx("远程剪贴板：", "Remote clipboard:")}</span><code className="min-w-0 flex-1 truncate">{remoteClipboard}</code><Button size="sm" variant="ghost" className="h-7" onClick={() => void copyToClipboard(remoteClipboard).then(() => toast(tx("已复制到本地", "Copied locally")))}><Copy className="h-3.5 w-3.5" />{tx("复制", "Copy")}</Button></div>}
          {message && <div className="rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs" role="alert">{message}</div>}
        </>}
      </CardContent>
    </Card>
    {filesMounted && <Card hidden={!filesOpen} className={!filesOpen ? "hidden" : undefined}><CardContent className="space-y-3 p-4"><div className="flex items-center justify-between"><span className="text-sm font-semibold">{tx("文件传输", "Files")}</span><Button size="sm" variant="ghost" onClick={() => setFilesOpen(false)} aria-label={tx("收起文件传输", "Hide files")}><X className="h-4 w-4" /></Button></div><PageBarSlotContext.Provider value={undefined}><Suspense fallback={<Loader2 className="h-4 w-4 animate-spin" />}><DesktopFiles key={hostId} hostId={hostId} compact desktopClipboard clipboardFiles={clipboardFiles} onClipboardFilesConsumed={() => setClipboardFiles([])} /></Suspense></PageBarSlotContext.Provider></CardContent></Card>}
    {connected && <section data-keyboard-surface className="relative overflow-hidden rounded-xl border border-border/70 bg-slate-950 shadow-sm [&:fullscreen]:rounded-none [&:fullscreen]:border-0" data-ai-avoid-ai><div ref={displayRef} style={fullscreen ? { height: "100dvh", maxHeight: "none", width: "100vw" } : fitAspect && canvasSize ? { aspectRatio: `${canvasSize.width} / ${canvasSize.height}` } : undefined} className={`${fitAspect ? "max-h-[calc(100dvh-13rem)] min-h-[200px] [&_canvas]:!mt-0" : scaled ? "h-[max(360px,calc(100dvh-13rem))] min-h-[260px] [&_canvas]:!mt-0" : "h-[calc(100dvh-13rem)] min-h-[260px] overflow-auto"} w-full bg-black`} aria-label={t("remoteDesktop.display")} />{fullscreen && <div className="absolute left-1/2 top-2 z-10 flex -translate-x-1/2 gap-1.5 rounded-lg bg-slate-900/80 p-1 opacity-30 shadow-lg transition-opacity hover:opacity-100 focus-within:opacity-100" data-ai-avoid-ai>
      <Button size="sm" variant="ghost" className="h-7 text-xs text-white hover:bg-white/15 hover:text-white" onClick={() => { if (rdpRef.current) rdpRef.current.sendCtrlAltDel(); else rfbRef.current?.sendCtrlAltDel(); }} disabled={viewOnly}><Keyboard className="h-3.5 w-3.5" />Ctrl+Alt+Del</Button>
      {shortcutMenu(true)}
      <Button size="sm" variant="ghost" className="h-7 text-xs text-white hover:bg-white/15 hover:text-white" onClick={() => openFilesRef.current()}><FolderSync className="h-3.5 w-3.5" />{tx("文件传输", "Files")}</Button>
      <Button size="sm" variant="ghost" className="h-7 text-xs text-white hover:bg-white/15 hover:text-white" onClick={toggleFullscreen}><Maximize2 className="h-3.5 w-3.5" />{tx("退出全屏", "Exit full screen")}</Button>
      <Button size="sm" variant="ghost" className="h-7 text-xs text-red-300 hover:bg-white/15 hover:text-red-200" onClick={() => { void document.exitFullscreen?.(); void closeSession(); }}><Square className="h-3.5 w-3.5" />{t("remoteDesktop.disconnect")}</Button>
    </div>}</section>}
    <p className="text-center text-micro text-muted-foreground"><Download className="mr-1 inline h-3 w-3" />{tx("提示：鼠标移到画面上即可直接打字；Ctrl+V 会先把本机剪贴板同步到远程再粘贴；全屏时 Win、Alt+Tab、Esc 也会发送到远程（Chrome / Edge）；其他系统快捷键在「快捷键…」里。", "Tip: point at the picture and type; Ctrl+V syncs your clipboard to the host first; in full screen Win, Alt+Tab and Esc go to the host too (Chrome / Edge); other system shortcuts are under Shortcuts….")}</p>
  </div>;
}

/** Round trip to the panel and frames per second, so a slow session shows
 * whether the network or the host is the cause. */
function LinkStats({ stats }: { stats: RDPStats }) {
  const { tx } = useI18n();
  const rtt = stats.rttMs;
  const tone = rtt === null ? "text-muted-foreground" : rtt < 80 ? "text-success" : rtt < 200 ? "text-warning" : "text-destructive";
  const hint = rtt === null ? "" : rtt < 80 ? tx("网络很好", "good network") : rtt < 200 ? tx("网络一般，可切到「流畅」画质", "fair network; try Fluent quality") : tx("网络延迟高，建议「流畅」画质或检查到面板的网络", "high latency; use Fluent quality or check the network to the panel");
  return (
    <span className="inline-flex h-8 items-center gap-1.5 rounded-md border px-2 text-xs tabular-nums" title={tx("浏览器到面板的往返延迟，以及每秒画面更新次数（静止画面时为 0 属正常）。", "Round trip from the browser to the panel and screen updates per second (0 is normal for a still screen).") + (hint ? " " + hint : "")}>
      <span className={cn("h-1.5 w-1.5 rounded-full bg-current", tone)} />
      <span className={tone}>{rtt === null ? "—" : rtt + " ms"}</span>
      <span className="text-muted-foreground">· {stats.fps} fps</span>
    </span>
  );
}
