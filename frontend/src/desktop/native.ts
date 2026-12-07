import { useEffect, useSyncExternalStore } from "react";
import { desktopPost } from "@/lib/desktop";
import { loadPreferences, lookOf } from "@/lib/preferences";

// The line to the program around the interface: what it does for the page goes
// out through desktopPost, what it knows and tells comes in through __spNative.

export type NativePanel = { id: string; name: string; url: string; icon?: string; addresses?: string[]; pinned?: boolean; grants?: string[]; current: boolean };
/** One release in the panel's changelog; area is panel, agent or client. */
export type ReleaseNote = { release: number; date: string; items: Array<{ area: string; zh: string; en: string }> };
/** available: a newer version is on offer with its notes, waiting for the person to take it. */
export type UpdateState = { state: "idle" | "checking" | "latest" | "available" | "downloading" | "ready" | "failed"; version?: string; notes?: ReleaseNote[]; notesFailed?: boolean; downloadFailed?: boolean; waitingFor?: number; required?: boolean; minVersion?: string };
export type ClientSettings = { closeAction: "ask" | "tray" | "quit"; autostart: boolean; notify: boolean; hotkey: boolean; hotkeyShow: string; hotkeyPalette: string; hotkeyDrop: string; hotkeyAI: string; hotkeyFailed: string[]; zoom: number; updateChannel: "stable" | "beta"; prevVersion: string; proxy: string; mutedUntil: number; lock: LockSettings; miniHosts: string[] | null; downloadConcurrency: number; downloadRateKB: number };
export type LockSettings = { enabled: boolean; idleMinutes: number; withWindows: boolean };
/** What the panel last said about its hosts, for when it can't be asked. */
export type LastKnown = { at: number; hosts?: Array<{ id: string; name: string; online: boolean }> };
export type NativeState = {
  maximized: boolean;
  fullscreen: boolean;
  focused: boolean;
  panels: NativePanel[];
  windows: number;
  detached: boolean;
  pinned: boolean;
  canAdopt: boolean;
  adoptTo: string;
  lastKnown?: LastKnown;
  update: UpdateState;
  settings: ClientSettings;
  /** The client is covered until Windows Hello lets the person back in. */
  locked: boolean;
  /** This window is the mini monitor. */
  mini: boolean;
  /** Local ports forwarded to hosts of this window's panel. */
  forwards: ForwardState[];
  /** The assistant on this computer (client settings): its channel, folders, shell, allowed sites and terminals. */
  ai?: AIClientState;
};
/** shell is the person's choice (auto, bash, powershell, cmd); defaultShell what auto comes to. */
export type AIClientState = { connected: boolean; since?: number; deviceId: string; bash: boolean; shell: string; defaultShell: string; folders: Array<{ id: string; path: string }>; sites: string[]; terminals: Array<{ id: string; name: string; folder: string; shell: string; keep: boolean; created: number }>; agentsDir?: string; agents?: string[]; extensionsDir?: string; skills?: string[]; mcpServers?: string[] };
/** One forward: 127.0.0.1:localPort here to port on the host (or target on its network). */
export type ForwardState = { id: string; hostId: string; hostName?: string; name?: string; target?: string; port: number; localPort: number; enabled: boolean; listening: boolean; active: number; total: number; latencyMs?: number; error: string };
export type NativeEvent = { t: string } & Record<string, unknown>;

const initial: NativeState = {
  maximized: false,
  fullscreen: false,
  focused: true,
  panels: [],
  windows: 1,
  detached: false,
  pinned: false,
  canAdopt: false,
  adoptTo: "main",
  update: { state: "idle" },
  locked: false,
  mini: false,
  forwards: [],
  settings: { closeAction: "ask", autostart: false, notify: true, hotkey: true, hotkeyShow: "Ctrl+Alt+P", hotkeyPalette: "Ctrl+Alt+K", hotkeyDrop: "Ctrl+F12", hotkeyAI: "Ctrl+Alt+I", hotkeyFailed: [], zoom: 1, updateChannel: "stable", prevVersion: "", proxy: "", mutedUntil: 0, lock: { enabled: false, idleMinutes: 15, withWindows: true }, miniHosts: null, downloadConcurrency: 3, downloadRateKB: 0 },
};

let state = initial;
const stateListeners = new Set<() => void>();
const eventListeners = new Set<(event: NativeEvent) => void>();

declare global {
  interface Window {
    __spNative?: (event: NativeEvent) => void;
  }
}

/** Starts listening and tells the program the page can hear it. */
export function connectNative() {
  window.__spNative = (event) => {
    if (event.t === "state") {
      const { t: _type, ...next } = event;
      state = { ...state, ...(next as Partial<NativeState>) };
      // The panel may have moved to another of its addresses since the page loaded.
      const boot = window.__SP_DESKTOP__;
      const current = state.panels.find((panel) => panel.current);
      if (boot?.panel && current) boot.panel.url = current.url;
      stateListeners.forEach((listener) => listener());
      return;
    }
    eventListeners.forEach((listener) => listener(event));
  };
  desktopPost({ t: "ready" });
}

export function useNativeState() {
  return useSyncExternalStore(
    (listener) => {
      stateListeners.add(listener);
      return () => stateListeners.delete(listener);
    },
    () => state,
  );
}

/** For code outside React: every event from the program, until the returned function runs. */
export function onNativeEvent(listener: (event: NativeEvent) => void) {
  eventListeners.add(listener);
  return () => { eventListeners.delete(listener); };
}

/** Runs handler for events of one type from the program. */
export function useNativeEvent(type: string, handler: (event: NativeEvent) => void) {
  useEffect(() => {
    const listener = (event: NativeEvent) => {
      if (event.t === type) handler(event);
    };
    eventListeners.add(listener);
    return () => { eventListeners.delete(listener); };
  });
}

/** The page's base colour: the body's, or the page's under a backdrop theme,
 * where the body is see-through. */
export function pageColour(body: string, page: string): number[] | null {
  for (const value of [body, page]) {
    const parts = value.match(/\d+(\.\d+)?/g);
    if (!parts || parts.length < 3) continue;
    if (parts.length >= 4 && Number(parts[3]) === 0) continue;
    return parts.slice(0, 3).map((part) => Math.round(Number(part)));
  }
  return null;
}

/** Tells the program what the page looks like, so the window paints to match
 * and every other page of the client takes the same look. */
export function reportTheme() {
  let last = "";
  const send = () => {
    if (!document.body) return;
    const rgb = pageColour(getComputedStyle(document.body).backgroundColor, getComputedStyle(document.documentElement).backgroundColor);
    if (!rgb) return;
    const look = lookOf(loadPreferences());
    const text = JSON.stringify([rgb, look]);
    if (text === last) return;
    last = text;
    desktopPost({ t: "theme", rgb, dark: document.documentElement.classList.contains("dark"), look });
  };
  send();
  new MutationObserver(send).observe(document.documentElement, { attributes: true, attributeFilter: ["class", "style", "data-palette", "data-theme", "data-backdrop", "data-ai-answer", "data-photo"] });
}

export function isTerminalTarget(target: EventTarget | null) {
  return Boolean((target as HTMLElement | null)?.closest?.(".xterm, [data-keyboard-surface]"));
}

/** Inside the code editor, F5, Ctrl+W, Ctrl+Tab and Ctrl+B are the editor's
 * (debug, close a file, next file, the side bar), as in desktop IDEs. */
export function isEditorKeysTarget(target: EventTarget | null) {
  return Boolean((target as HTMLElement | null)?.closest?.("[data-editor-keys]"));
}
