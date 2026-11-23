import { useEffect, useRef, useState } from "react";
import { Terminal as XTerm } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { loadTerminalPrefs, terminalFonts, terminalThemes } from "@/lib/terminal-prefs";
import { Bug, RefreshCw } from "lucide-react";

import { Button } from "@/components/ui/button";
import { localize } from "@/i18n";
import type { K8sCluster } from "./k8s-format";
import { readClipboard } from "@/pages/terminal/terminal-shared";
import { copyText } from "@/lib/clipboard";
import { Select } from "@/components/ui/select";

function terminalURL(clusterId: string, params: Record<string, string>) {
  const scheme = window.location.protocol === "https:" ? "wss:" : "ws:";
  return `${scheme}//${window.location.host}/ws/v8/k8s/clusters/${encodeURIComponent(clusterId)}/terminal?${new URLSearchParams(params)}`;
}

/** Images without a shell fail to exec; a debug container is the way in. */
const NO_SHELL = /no such file|executable file not found|not found in \$PATH|exec: "\/bin\/sh"|OCI runtime exec failed/i;

/** A shell in a container, or in a temporary debug container next to it. */
export function K8sTerminal({ cluster, namespace, pod, containers, canDebug }: { cluster: K8sCluster; namespace: string; pod: string; containers: string[]; canDebug: boolean }) {
  const [container, setContainer] = useState(containers[0] || "");
  useEffect(() => {
    setContainer((current) => (current && containers.includes(current) ? current : containers[0] || ""));
  }, [containers]);
  const [debug, setDebug] = useState(false);
  const [session, setSession] = useState(0);
  const [status, setStatus] = useState<{ state: "connecting" | "open" | "closed"; message?: string; noShell?: boolean }>({ state: "connecting" });
  const host = useRef<HTMLDivElement>(null);
  const [palette] = useState(() => terminalThemes[loadTerminalPrefs().theme] ?? terminalThemes.stone);
  useEffect(() => {
    if (!host.current) return;
    const term = new XTerm({ cursorBlink: true, fontSize: 13, fontFamily: terminalFonts[loadTerminalPrefs().font]?.family || terminalFonts.default.family, theme: palette.theme, scrollback: 5000 });
    term.open(host.current);
    let disposed = false;
    let fit: { fit: () => void; proposeDimensions: () => { cols: number; rows: number } | undefined } | null = null;
    const params: Record<string, string> = { namespace, pod, container };
    if (debug) params.debug = "1";
    setStatus({ state: "connecting" });
    term.writeln(debug ? localize("正在创建临时调试容器（busybox），首次需要拉取镜像…", "Starting a debug container (busybox)…") : localize("正在连接…", "Connecting…"));
    const socket = new WebSocket(terminalURL(cluster.id, params));
    socket.binaryType = "arraybuffer";
    const decoder = new TextDecoder();
    const sendResize = () => {
      const size = fit?.proposeDimensions();
      if (size && socket.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: "resize", cols: size.cols, rows: size.rows }));
    };
    void import("@xterm/addon-fit").then(({ FitAddon }) => {
      if (disposed) return;
      const addon = new FitAddon();
      term.loadAddon(addon);
      fit = addon;
      addon.fit();
      sendResize();
    });
    socket.onmessage = (message) => {
      if (message.data instanceof ArrayBuffer) {
        term.write(decoder.decode(new Uint8Array(message.data), { stream: true }));
        return;
      }
      let event: { type: string; message?: string; container?: string };
      try { event = JSON.parse(message.data); } catch { return; }
      if (event.type === "ready") {
        term.clear();
        setStatus({ state: "open" });
        fit?.fit();
        sendResize();
        term.focus();
      } else if (event.type === "exit" || event.type === "error") {
        const text = event.message || "";
        term.writeln(`\r\n\x1b[90m${localize("会话已结束", "Session ended")}${text ? `：${text}` : ""}\x1b[0m`);
        setStatus({ state: "closed", message: text, noShell: NO_SHELL.test(text) });
      }
    };
    socket.onclose = () => setStatus((current) => current.state === "closed" ? current : { state: "closed" });
    const send = (data: string) => { if (socket.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: "input", data })); };
    const input = term.onData(send);
    // Paste and copy as in the host terminal (found in acceptance, r390, where
    // Ctrl+V sent ^V): Ctrl+V lets the browser's paste event through, Ctrl+C
    // with a selection copies, and right-click copies a selection or pastes.
    term.attachCustomKeyEventHandler((event) => {
      if (event.type !== "keydown") return true;
      const key = event.key.toLowerCase();
      const modifier = event.ctrlKey || event.metaKey;
      if (modifier && key === "v") return false;
      if (modifier && !event.shiftKey && key === "c" && term.hasSelection()) {
        window.setTimeout(() => term.clearSelection(), 0);
        return false;
      }
      return true;
    });
    const contextMenu = (event: MouseEvent) => {
      event.preventDefault();
      const selection = term.getSelection();
      if (selection) {
        void copyText(selection).catch(() => undefined);
        term.clearSelection();
      } else {
        void readClipboard().then((text) => { if (text) send(text); });
      }
    };
    const element = host.current;
    element.addEventListener("contextmenu", contextMenu);
    const observer = new ResizeObserver(() => { fit?.fit(); sendResize(); });
    observer.observe(host.current);
    return () => { disposed = true; element.removeEventListener("contextmenu", contextMenu); observer.disconnect(); input.dispose(); socket.close(); term.dispose(); };
  }, [cluster.id, namespace, pod, container, debug, session]);
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-2 text-xs">
        {containers.length > 1 && (
          <Select className="w-auto h-8 rounded-md border bg-background px-2 text-xs" value={container} onChange={(event) => setContainer(event.target.value)} aria-label={localize("容器", "Container")}>
            {containers.map((name) => <option key={name} value={name}>{name}</option>)}
          </Select>
        )}
        <span className="text-muted-foreground">{debug ? localize("临时调试容器（共享目标容器的进程，可以看到它的文件：/proc/1/root）", "Debug container (shares the target's processes; its files are under /proc/1/root)") : localize("容器内的 shell", "Shell in the container")}</span>
        <Button size="sm" variant="ghost" className="ml-auto" onClick={() => setSession((n) => n + 1)}><RefreshCw className="h-4 w-4" />{localize("重新连接", "Reconnect")}</Button>
        {canDebug && !debug && <Button size="sm" variant="outline" onClick={() => setDebug(true)}><Bug className="h-4 w-4" />{localize("用调试容器进入", "Debug container")}</Button>}
      </div>
      <div ref={host} className="h-[55vh] overflow-hidden rounded-lg p-2" style={{ background: palette.background }} />
      {status.state === "closed" && status.noShell && !debug && canDebug && (
        <p className="rounded-md bg-warning/10 px-3 py-2 text-xs">
          {localize("这个镜像里没有 shell。可以改用临时调试容器：它和目标容器共享进程，用完 Pod 重建时会消失。", "This image has no shell. Use a debug container: it shares the target's processes and disappears when the pod is recreated.")}
          <Button size="sm" variant="outline" className="ml-2" onClick={() => setDebug(true)}><Bug className="h-4 w-4" />{localize("用调试容器进入", "Debug container")}</Button>
        </p>
      )}
    </div>
  );
}
