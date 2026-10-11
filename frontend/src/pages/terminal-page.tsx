import { useEffect, useRef, useState } from "react";
import {
  Clipboard,
  Eraser,
  Loader2,
  Maximize2,
  RefreshCw,
  TerminalSquare,
  Wifi,
  XCircle,
} from "lucide-react";

import { v8Api, v8TerminalURL } from "@/api/v8";
import { hasCapability } from "@/api/capabilities";
import { terminalOutputFromFrame } from "@/api/terminal";
import { Terminal as XTerm } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import {
  hostAvailabilityMessage,
  resolveHostAvailability,
  readHostStatus,
} from "@/lib/host-availability";
import { useWorkbenchVisible, useWorkbenchFocused } from "@/layouts/workbench-context";
import { v8WebSocketURL } from "@/lib/network";

const wsURL = v8WebSocketURL;
function object(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}
function requireSuccess<T extends { success?: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export function TerminalPage({
  hostId: preferredHostId,
  hostReady: requestedReady,
  hostReadyMessage: requestedMessage,
  compact = false,
}: { hostId?: string; hostReady?: boolean; hostReadyMessage?: string; compact?: boolean } = {}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const visible = useWorkbenchVisible();
  const focused = useWorkbenchFocused();
  const focusedRef = useRef(focused);
  focusedRef.current = focused;
  const visibleRef = useRef(visible);
  visibleRef.current = visible;
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useV8Query(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "hosts-list" },
  );
  const hostId = preferredHostId || selectedHostId;
  const host = hosts.data?.hosts.find((item) => item.id === hostId);
  const capabilities = useV8Query(
    (signal) =>
      hostId
        ? v8Api
            .getHostCapabilities(hostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [hostId],
    {
      enabled: Boolean(hostId && hosts.data && host),
      passSignal: true,
      dedupKey: hostId ? `host-capabilities:${hostId}` : undefined,
      cacheTtlMs: 5000,
    },
  );
  const mode = String(host?.connectionMode || "agent").toLowerCase();
  const capabilityReady = Boolean(
    hostId &&
    capabilities.data &&
    !capabilities.error &&
    (mode === "direct" || capabilities.data.agent.status === "online") &&
    (mode === "direct" ||
      hasCapability(capabilities.data.agent.capabilities, "terminal")),
  );
  const ready = requestedReady ?? capabilityReady;
  const availabilityState = resolveHostAvailability({
    hostsLoaded: hosts.data !== undefined,
    hostsCount: hosts.data?.hosts.length ?? 0,
    selectedHostId: hostId,
    selectedHostExists: hostId ? Boolean(host) : undefined,
    connectionMode: mode,
    hostStatus: readHostStatus(host),
    agentStatus: capabilities.data?.agent.status,
    capabilityReady: ready,
    capabilityKnown: Boolean(capabilities.data && !capabilities.error),
  });
  const message =
    requestedMessage ||
    (capabilities.loading
      ? t("core.loading")
      : capabilities.error
        ? hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "terminal", connectionMode: mode }) || errorMessage(capabilities.error, t)
        : hostAvailabilityMessage(availabilityState, t, {
            isAdmin: true,
            capability: "terminal",
            connectionMode: mode,
          }));
  const socketRef = useRef<WebSocket | null>(null);
  const socketGenerationRef = useRef(0);
  const terminalContainerRef = useRef<HTMLDivElement | null>(null);
  const terminalRef = useRef<XTerm | null>(null);
  const fitAddonRef = useRef<{ fit: () => void } | null>(null);
  const [connected, setConnected] = useState(false);
  const [error, setError] = useState("");
  const [connecting, setConnecting] = useState(false);
  const [sessionState, setSessionState] = useState("尚未连接");
  const [sessionId, setSessionId] = useState("");
  const [channel, setChannel] = useState("");
  const inputReadyRef = useRef(false);
  const connectionTimer = useRef<ReturnType<typeof setTimeout>>();
  const resizeTimer = useRef<ReturnType<typeof setTimeout>>();
  useEffect(() => {
    if (!preferredHostId && !selectedHostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
  useEffect(() => {
    const container = terminalContainerRef.current;
    if (!container) return;
    const terminal = new XTerm({
      cursorBlink: true,
      convertEol: true,
      scrollback: 5000,
      fontFamily: "\"JetBrains Mono\", \"Cascadia Mono\", \"Cascadia Code\", Consolas, ui-monospace, SFMono-Regular, Menlo, monospace",
      fontSize: 13,
      lineHeight: 1.25,
      theme: {
        background: "#0b1020",
        foreground: "#d7dcf2",
        cursor: "#a5b4ff",
        cursorAccent: "#0b1020",
        selectionBackground: "#4f5bea55",
        black: "#1b2135", red: "#ff6b81", green: "#4ade80", yellow: "#fbbf24", blue: "#7c9cff", magenta: "#c084fc", cyan: "#22d3ee", white: "#d7dcf2",
        brightBlack: "#5b6485", brightRed: "#ff8fa0", brightGreen: "#86efac", brightYellow: "#fcd34d", brightBlue: "#a5b4ff", brightMagenta: "#d8b4fe", brightCyan: "#67e8f9", brightWhite: "#ffffff",
      },
    });
    terminal.open(container);
    terminalRef.current = terminal;
    let disposed = false;
    void import("@xterm/addon-fit").then(({ FitAddon }) => {
      if (disposed) return;
      const fit = new FitAddon();
      terminal.loadAddon(fit);
      fitAddonRef.current = fit;
      fit.fit();
    });
    const resizeObserver = new ResizeObserver(() => {
      if (!visibleRef.current) return;
      clearTimeout(resizeTimer.current);
      resizeTimer.current = setTimeout(resize, 100);
    });
    resizeObserver.observe(container);
    const dataSubscription = terminal.onData((data) => {
      if (focusedRef.current && inputReadyRef.current && socketRef.current?.readyState === WebSocket.OPEN)
        socketRef.current.send(JSON.stringify({ type: "input", data }));
    });
    return () => {
      disposed = true;
      resizeObserver.disconnect();
      clearTimeout(resizeTimer.current);
      dataSubscription.dispose();
      terminal.dispose();
      terminalRef.current = null;
      fitAddonRef.current = null;
    };
  }, [hostId]);
  useEffect(() => {
    disconnect();
    setError("");
    terminalRef.current?.clear();
  }, [hostId]);
  function sendFrame(frame: Record<string, unknown>) {
    if (socketRef.current?.readyState === WebSocket.OPEN)
      socketRef.current.send(JSON.stringify(frame));
  }
  function resize() {
    try {
      fitAddonRef.current?.fit();
    } catch {
      // A hidden terminal can be measured as zero; the next resize retries.
    }
    const terminal = terminalRef.current;
    if (terminal) sendFrame({ type: "resize", cols: terminal.cols, rows: terminal.rows });
  }
  function disconnect() {
    clearTimeout(connectionTimer.current);
    inputReadyRef.current = false;
    setConnecting(false);
    setSessionState("已断开，可重新连接；不会重放命令");
    socketGenerationRef.current += 1;
    socketRef.current?.close();
    socketRef.current = null;
    setConnected(false);
  }
  function connect() {
    if (!hostId || !ready || socketRef.current) return;
    disconnect();
    setConnecting(true);
    setSessionState("连接中，等待目标会话确认");
    setSessionId("");
    setChannel("");
    setError("");
    const socket = new WebSocket(wsURL(v8TerminalURL(hostId, mode)));
    const generation = ++socketGenerationRef.current;
    socketRef.current = socket;
    connectionTimer.current = setTimeout(() => {
      if (generation !== socketGenerationRef.current || inputReadyRef.current) return;
      disconnect();
      setSessionState("连接超时");
      setError("目标会话未在30秒内就绪，请检查主机连接状态后重试。");
    }, 30000);
    socket.onopen = () => {
      if (generation !== socketGenerationRef.current || socketRef.current !== socket) return;
      setSessionState("传输已连接，等待终端就绪");
    };
    socket.onmessage = (event) => {
      if (generation !== socketGenerationRef.current || socketRef.current !== socket) return;
      try {
        const frame = object(JSON.parse(event.data));
        if (frame.type === "opened") {
          clearTimeout(connectionTimer.current);
          inputReadyRef.current = true;
          setConnected(true);
          setConnecting(false);
          setSessionState("可输入");
          setSessionId(String(frame.sessionId || ""));
          setChannel(String(frame.transport || (mode === "direct" ? "Direct SSH" : "Agent Tunnel")));
          resize();
          if (focusedRef.current) terminalRef.current?.focus();
        }
        if (frame.type === "closed" || frame.type === "exit") {
          inputReadyRef.current = false;
          setConnected(false);
          setConnecting(false);
          clearTimeout(connectionTimer.current);
          socket.close();
          setSessionState(frame.type === "exit" ? `已退出${frame.exitCode !== undefined ? ` (${frame.exitCode})` : ""}` : "目标会话结束");
        }
        const value = terminalOutputFromFrame(frame);
        if (value !== undefined) terminalRef.current?.write(value);
        else if (frame.type === "error") {
          clearTimeout(connectionTimer.current);
          inputReadyRef.current = false;
          setConnecting(false);
          setConnected(false);
          setSessionState("连接失败");
          setError(String(frame.error || t("core.sessionFailed")));
          socket.close();
        }
      } catch {
        terminalRef.current?.write(String(event.data));
      }
    };
    socket.onerror = () => {
      if (generation !== socketGenerationRef.current || socketRef.current !== socket) return;
      clearTimeout(connectionTimer.current);
      inputReadyRef.current = false;
      setConnecting(false);
      setSessionState("浏览器连接失败");
      setError("WebSocket连接失败；请检查网络或会话认证，重新读取主机能力后连接。");
    };
    socket.onclose = () => {
      if (generation !== socketGenerationRef.current || socketRef.current !== socket) return;
      clearTimeout(connectionTimer.current);
      inputReadyRef.current = false;
      setConnecting(false);
      setConnected(false);
      setSessionState((current) => current.startsWith("已退出") || current === "目标会话结束" || current === "连接失败" ? current : "连接已中断；请检查主机状态后重连");
      socketRef.current = null;
    };
  }
  useEffect(() => { if (visible) resize(); }, [visible]);
  function interrupt() {
    sendFrame({ type: "input", data: "\u0003" });
  }
  async function copyOutput() {
    try {
      const value = terminalRef.current?.getSelection() || "";
      if (!value) {
        toast("请先在终端中选择文本", "拖动选择后再复制。");
        return;
      }
      await navigator.clipboard.writeText(value);
      toast("终端内容已复制");
    } catch {
      toast("复制失败", "浏览器未授予剪贴板权限。");
    }
  }
  function toggleFullscreen() {
    const container = terminalContainerRef.current?.parentElement;
    if (!container) return;
    if (document.fullscreenElement) void document.exitFullscreen();
    else void container.requestFullscreen();
  }
  useEffect(() => () => disconnect(), []);
  return (
    <div className="space-y-6">
      {!compact && <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("nav.terminal.label")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            真实交互式终端，支持输入、Ctrl+C、调整大小、复制和重连。
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          {!preferredHostId && (
            <select
              aria-label={t("common.selectHost")}
              value={hostId}
              onChange={(event) => setSelectedHostId(event.target.value)}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="">{t("common.selectHost")}</option>
              {hosts.data?.hosts.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.name || item.address}
                </option>
              ))}
            </select>
          )}
          <Button
            onClick={connect}
            disabledReason={!ready ? message : connecting ? "正在等待会话确认" : connected ? "会话已建立" : undefined}
            disabled={!ready || connected || connecting}
          >
            <Wifi className="h-4 w-4" />
            {connecting ? t("core.loading") : t("core.connect")}
          </Button>
          <Button variant="outline" onClick={disconnect} disabled={!connected}>
            <XCircle className="h-4 w-4" />
            {t("core.disconnect")}
          </Button>
        </div>
      </div>}
      {!ready && (
        <HostAvailabilityNotice state={availabilityState} message={message} />
      )}
      {error && (
        <Card className="border-destructive/30 bg-destructive/5">
          <CardContent className="pt-5 text-sm text-destructive">
            {error}
            <Button size="sm" variant="outline" className="ml-2" onClick={() => { capabilities.reload(); hosts.reload(); }} loading={capabilities.loading || capabilities.refreshing}>重新检查主机状态</Button>
          </CardContent>
        </Card>
      )}
      <Card>
        <CardHeader>
          <div className="flex items-center justify-between">
            <div>
              <CardTitle className="flex items-center gap-2">
                <TerminalSquare className="h-4 w-4 text-primary" />
                {t("core.terminalOutput")}
              </CardTitle>
              <CardDescription>
                {host?.name || host?.address || t("core.chooseHost")} ·
                {channel || (mode === "direct" ? "Direct SSH（待确认）" : "Agent Tunnel（待确认）")}
              </CardDescription>
            </div>
            <div className="flex shrink-0 items-center gap-2">
              {compact && <>
                <Button size="sm" onClick={connect} disabled={!ready || connected || connecting}>
                  {connecting ? <Loader2 className="h-4 w-4 animate-spin" /> : <Wifi className="h-4 w-4" />}
                  {connecting ? t("core.loading") : connected ? t("core.connected") : t("core.connect")}
                </Button>
                <Button size="sm" variant="outline" onClick={disconnect} disabled={!connected}>
                  <XCircle className="h-4 w-4" />
                  {t("core.disconnect")}
                </Button>
              </>}
              <Badge data-testid="terminal-connection-status" variant={connected ? "success" : "secondary"}>
                {sessionState}
              </Badge>
            </div>
          </div>
        </CardHeader>
        <CardContent>
          <div className="mb-3 flex flex-wrap gap-2">
            <Button size="sm" variant="outline" onClick={() => terminalRef.current?.clear()}>
              <Eraser className="h-4 w-4" />
              清屏
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={() => void copyOutput()}
              disabled={!connected}
            >
              <Clipboard className="h-4 w-4" />
              复制
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={toggleFullscreen}
              disabled={!connected}
            >
              <Maximize2 className="h-4 w-4" />
              {t("core.fullscreen")}
            </Button>
            <Button
              size="sm"
              variant="destructive"
              onClick={interrupt}
              disabled={!connected}
            >
              Ctrl+C
            </Button>
            <Button
              size="sm"
              variant="ghost"
              onClick={connect}
              disabled={!ready || connected || connecting}
            >
              <RefreshCw className="h-4 w-4" />
              重连
            </Button>
          </div>
          <div
            ref={terminalContainerRef}
            role="application"
            aria-label={t("core.terminalOutput")}
            className="h-[min(52vh,520px)] min-h-48 max-h-[70vh] overflow-hidden rounded-lg bg-slate-950 p-2 focus-within:ring-2 focus-within:ring-primary/50"
            onClick={() => visible && terminalRef.current?.focus()}
          />
          {sessionId && <p className="mt-2 truncate text-xs text-muted-foreground" title={sessionId}>会话：{sessionId}</p>}
          <p className="mt-3 text-xs text-muted-foreground">直接点击终端输入。支持 Tab、方向键、Ctrl+C/Ctrl+D/Ctrl+L、复制粘贴、交互程序和窗口缩放。</p>
        </CardContent>
      </Card>
    </div>
  );
}
