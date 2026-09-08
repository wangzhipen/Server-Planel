import { useEffect, useRef, useState, type FormEvent } from "react";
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
import { coreApi } from "@/api/core";
import { v8Api } from "@/api/v8";
import { hasCapability } from "@/api/capabilities";
import {
  normalizeTerminalInput,
  terminalOutputFromFrame,
} from "@/api/terminal";
import { useAsync } from "@/hooks/use-async";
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

function wsURL(path: string) {
  return `${window.location.protocol === "https:" ? "wss:" : "ws:"}//${window.location.host}${path}`;
}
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
}: { hostId?: string; hostReady?: boolean; hostReadyMessage?: string } = {}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useAsync(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "terminal-hosts" },
  );
  const hostId = preferredHostId || selectedHostId;
  const host = hosts.data?.hosts.find((item) => item.id === hostId);
  const capabilities = useAsync(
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
      dedupKey: hostId ? `terminal-capabilities:${hostId}` : undefined,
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
  const outputRef = useRef<HTMLPreElement | null>(null);
  const [connected, setConnected] = useState(false);
  const [output, setOutput] = useState("");
  const [input, setInput] = useState("");
  const [error, setError] = useState("");
  const [connecting, setConnecting] = useState(false);
  useEffect(() => {
    if (!preferredHostId && !selectedHostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
  useEffect(() => {
    if (outputRef.current)
      outputRef.current.scrollTop = outputRef.current.scrollHeight;
  }, [output]);
  useEffect(() => {
    disconnect();
    setOutput("");
    setError("");
  }, [hostId]);
  function sendFrame(frame: Record<string, unknown>) {
    if (socketRef.current?.readyState === WebSocket.OPEN)
      socketRef.current.send(JSON.stringify(frame));
  }
  function resize() {
    sendFrame({ type: "resize", cols: 120, rows: 32 });
  }
  function disconnect() {
    socketGenerationRef.current += 1;
    socketRef.current?.close();
    socketRef.current = null;
    setConnected(false);
  }
  function connect() {
    if (!hostId || !ready) return;
    disconnect();
    setConnecting(true);
    setError("");
    const socket = new WebSocket(wsURL(coreApi.terminalURL(hostId, mode)));
    const generation = ++socketGenerationRef.current;
    socketRef.current = socket;
    socket.onopen = () => {
      if (generation !== socketGenerationRef.current || socketRef.current !== socket) return;
      setConnected(true);
      setConnecting(false);
      setOutput(
        (value) => `${value}${value ? "\n" : ""}[${t("core.connected")}]\n`,
      );
      resize();
    };
    socket.onmessage = (event) => {
      if (generation !== socketGenerationRef.current || socketRef.current !== socket) return;
      try {
        const frame = object(JSON.parse(event.data));
        const value = terminalOutputFromFrame(frame);
        if (value !== undefined) setOutput((current) => current + value);
        else if (frame.type === "error")
          setError(String(frame.error || t("core.sessionFailed")));
      } catch {
        setOutput((current) => current + String(event.data));
      }
    };
    socket.onerror = () => {
      if (generation !== socketGenerationRef.current || socketRef.current !== socket) return;
      setConnecting(false);
      setError(t("core.sessionFailed"));
    };
    socket.onclose = () => {
      if (generation !== socketGenerationRef.current || socketRef.current !== socket) return;
      setConnecting(false);
      setConnected(false);
      socketRef.current = null;
    };
  }
  function submit(event: FormEvent) {
    event.preventDefault();
    if (!input) return;
    sendFrame({ type: "input", data: normalizeTerminalInput(input) });
    setInput("");
  }
  function interrupt() {
    sendFrame({ type: "input", data: "\u0003" });
  }
  async function copyOutput() {
    try {
      await navigator.clipboard.writeText(output);
      toast("终端内容已复制");
    } catch {
      toast("复制失败", "浏览器未授予剪贴板权限。");
    }
  }
  useEffect(() => () => disconnect(), []);
  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("nav.terminal.label")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            真实 WebSocket WebShell，支持输入、Ctrl+C、resize、复制和重连。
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
      </div>
      {!ready && (
        <HostAvailabilityNotice state={availabilityState} message={message} />
      )}
      {error && (
        <Card className="border-red-200 bg-red-50">
          <CardContent className="pt-5 text-sm text-red-700">
            {error}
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
                Agent/直连受控通道
              </CardDescription>
            </div>
            <Badge variant={connected ? "success" : "secondary"}>
              {connected ? t("core.connected") : t("core.disconnected")}
            </Badge>
          </div>
        </CardHeader>
        <CardContent>
          <div className="mb-3 flex flex-wrap gap-2">
            <Button size="sm" variant="outline" onClick={() => setOutput("")}>
              <Eraser className="h-4 w-4" />
              清屏
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={() => void copyOutput()}
              disabled={!output}
            >
              <Clipboard className="h-4 w-4" />
              复制
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={resize}
              disabled={!connected}
            >
              <Maximize2 className="h-4 w-4" />
              调整窗口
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
              disabled={!ready || connected}
            >
              <RefreshCw className="h-4 w-4" />
              重连
            </Button>
          </div>
          <pre
            ref={outputRef}
            className="min-h-96 max-h-[60vh] overflow-auto rounded-lg bg-slate-950 p-4 text-xs leading-6 text-slate-200"
          >
            {output || t("core.terminalPlaceholder")}
          </pre>
          <form className="mt-4 flex gap-2" onSubmit={submit}>
            <input
              value={input}
              onChange={(event) => setInput(event.target.value)}
              placeholder={t("core.terminalPlaceholder")}
              className="h-10 flex-1 rounded-md border bg-background px-3 font-mono text-sm"
              disabled={!connected}
            />
            <Button type="submit" disabled={!connected || !input}>
              {t("core.send")}
            </Button>
          </form>
        </CardContent>
      </Card>
    </div>
  );
}
