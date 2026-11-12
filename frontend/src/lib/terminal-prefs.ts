import type { ITheme } from "@xterm/xterm";

// Terminal colour themes and the per-browser terminal preferences, shared
// by the terminal page and Settings → Terminal without loading xterm.

export const terminalThemes: Record<string, { label: [string, string]; theme: ITheme; background: string }> = {
  // Warm stone: the panel's own palette (warm charcoal ground, sage cursor).
  stone: {
    label: ["暖石深色（默认）", "Warm stone dark (default)"],
    background: "#22201c",
    theme: { background: "#22201c", foreground: "#e6e1d6", cursor: "#9cc0aa", cursorAccent: "#22201c", selectionBackground: "#86ab9540", black: "#2f2c27", red: "#e08a7e", green: "#9cc0aa", yellow: "#dcb67a", blue: "#8fb0c8", magenta: "#c7a0b8", cyan: "#8cc4bd", white: "#d9d3c6", brightBlack: "#7c766a", brightRed: "#eba79c", brightGreen: "#b7d4c1", brightYellow: "#e8cb98", brightBlue: "#aac6da", brightMagenta: "#d8b8cc", brightCyan: "#a9d6cf", brightWhite: "#f6f2ea" },
  },
  stoneLight: {
    label: ["暖石浅色", "Warm stone light"],
    background: "#fbfaf7",
    theme: { background: "#fbfaf7", foreground: "#2b2a26", cursor: "#5b7f6a", cursorAccent: "#fbfaf7", selectionBackground: "#5b7f6a33", black: "#2b2a26", red: "#b5483b", green: "#4f7a5f", yellow: "#9a6a1f", blue: "#3f6a8a", magenta: "#8a5a7a", cyan: "#3f7f78", white: "#7c786e", brightBlack: "#5f5b52", brightRed: "#9c3a2e", brightGreen: "#3d6a4e", brightYellow: "#7d5617", brightBlue: "#305a7a", brightMagenta: "#734b66", brightCyan: "#2f6d66", brightWhite: "#a29c90" },
  },
  midnight: {
    label: ["午夜蓝", "Midnight"],
    background: "#0b1020",
    theme: { background: "#0b1020", foreground: "#d7dcf2", cursor: "#a5b4ff", cursorAccent: "#0b1020", selectionBackground: "#4f5bea55", black: "#1b2135", red: "#ff6b81", green: "#4ade80", yellow: "#fbbf24", blue: "#7c9cff", magenta: "#c084fc", cyan: "#22d3ee", white: "#d7dcf2", brightBlack: "#5b6485", brightRed: "#ff8fa0", brightGreen: "#86efac", brightYellow: "#fcd34d", brightBlue: "#a5b4ff", brightMagenta: "#d8b4fe", brightCyan: "#67e8f9", brightWhite: "#ffffff" },
  },
  light: {
    label: ["浅色", "Light"],
    background: "#fbfbfd",
    theme: { background: "#fbfbfd", foreground: "#1f2328", cursor: "#3b5bdb", cursorAccent: "#ffffff", selectionBackground: "#3b5bdb33", black: "#24292f", red: "#cf222e", green: "#116329", yellow: "#9a6700", blue: "#0550ae", magenta: "#8250df", cyan: "#1b7c83", white: "#6e7781", brightBlack: "#57606a", brightRed: "#a40e26", brightGreen: "#1a7f37", brightYellow: "#633c01", brightBlue: "#218bff", brightMagenta: "#a475f9", brightCyan: "#3192aa", brightWhite: "#8c959f" },
  },
  solarized: {
    label: ["Solarized 暗色", "Solarized dark"],
    background: "#002b36",
    theme: { background: "#002b36", foreground: "#93a1a1", cursor: "#93a1a1", cursorAccent: "#002b36", selectionBackground: "#073642", black: "#073642", red: "#dc322f", green: "#859900", yellow: "#b58900", blue: "#268bd2", magenta: "#d33682", cyan: "#2aa198", white: "#eee8d5", brightBlack: "#586e75", brightRed: "#cb4b16", brightGreen: "#586e75", brightYellow: "#657b83", brightBlue: "#839496", brightMagenta: "#6c71c4", brightCyan: "#93a1a1", brightWhite: "#fdf6e3" },
  },
  matrix: {
    label: ["经典黑绿", "Classic green"],
    background: "#000000",
    theme: { background: "#000000", foreground: "#33ff66", cursor: "#33ff66", cursorAccent: "#000000", selectionBackground: "#33ff6640" },
  },
};

/** How search matches are marked in the terminal (amber, the current one orange). */
export const terminalSearchDecorations = { decorations: { matchOverviewRuler: "#fbbf24", activeMatchColorOverviewRuler: "#f97316", matchBackground: "#fbbf2455", activeMatchBackground: "#f9731688" } };

export type CursorStyle = "block" | "bar" | "underline";

export interface TerminalPrefs {
  fontSize: number;
  theme: string;
  copyOnSelect: boolean;
  autoReconnect: boolean;
  cursorStyle: CursorStyle;
  cursorBlink: boolean;
  scrollback: number;
  lineHeight: number;
  font: string;
  /** Web shells attach to a tmux session per tab, so a dropped connection comes back to it. */
  persistent: boolean;
  /** Ask before Enter sends a high-risk command (rm -rf /, mkfs, reboot…). */
  confirmRisky: boolean;
}

export const terminalFonts: Record<string, { label: [string, string]; family: string }> = {
  default: { label: ["JetBrains Mono / Cascadia（默认）", "JetBrains Mono / Cascadia (default)"], family: "\"JetBrains Mono\", \"Cascadia Mono\", \"Cascadia Code\", Consolas, \"Sarasa Mono SC\", ui-monospace, SFMono-Regular, Menlo, monospace" },
  cascadia: { label: ["Cascadia Mono", "Cascadia Mono"], family: "\"Cascadia Mono\", \"Cascadia Code\", Consolas, ui-monospace, monospace" },
  consolas: { label: ["Consolas", "Consolas"], family: "Consolas, \"Courier New\", ui-monospace, monospace" },
  sarasa: { label: ["更纱黑体 Mono（中文等宽）", "Sarasa Mono (CJK monospace)"], family: "\"Sarasa Mono SC\", \"Sarasa Term SC\", \"Noto Sans Mono CJK SC\", ui-monospace, monospace" },
  system: { label: ["系统等宽字体", "System monospace"], family: "ui-monospace, SFMono-Regular, Menlo, Monaco, monospace" },
};

export const terminalPrefsKey = "server-panel-terminal-prefs-v1";
export const terminalPrefsEvent = "server-panel:terminal-prefs";

export const defaultTerminalPrefs: TerminalPrefs = { fontSize: 13, theme: "stone", copyOnSelect: false, autoReconnect: true, cursorStyle: "block", cursorBlink: true, scrollback: 10000, lineHeight: 1.2, font: "default", persistent: false, confirmRisky: true };

export function loadTerminalPrefs(): TerminalPrefs {
  const defaults = defaultTerminalPrefs;
  try {
    const stored = JSON.parse(window.localStorage.getItem(terminalPrefsKey) || "{}") as Partial<TerminalPrefs>;
    const fontSize = typeof stored.fontSize === "number" ? Math.min(28, Math.max(9, stored.fontSize)) : defaults.fontSize;
    // "midnight" was the old default rather than a choice; move it to the panel palette.
    const theme = stored.theme && stored.theme !== "midnight" && terminalThemes[stored.theme] ? stored.theme : defaults.theme;
    const cursorStyle = stored.cursorStyle && ["block", "bar", "underline"].includes(stored.cursorStyle) ? stored.cursorStyle : defaults.cursorStyle;
    const scrollback = typeof stored.scrollback === "number" ? Math.min(100000, Math.max(1000, Math.round(stored.scrollback))) : defaults.scrollback;
    const lineHeight = typeof stored.lineHeight === "number" ? Math.min(1.8, Math.max(1, stored.lineHeight)) : defaults.lineHeight;
    const font = stored.font && terminalFonts[stored.font] ? stored.font : defaults.font;
    const persistent = typeof stored.persistent === "boolean" ? stored.persistent : defaults.persistent;
    const confirmRisky = typeof stored.confirmRisky === "boolean" ? stored.confirmRisky : defaults.confirmRisky;
    return { ...defaults, ...stored, fontSize, theme, cursorStyle, scrollback, lineHeight, font, persistent, confirmRisky };
  } catch {
    return { ...defaults };
  }
}

export function saveTerminalPrefs(prefs: TerminalPrefs) {
  try {
    window.localStorage.setItem(terminalPrefsKey, JSON.stringify(prefs));
  } catch {
    /* preferences are optional */
  }
  window.dispatchEvent(new CustomEvent(terminalPrefsEvent, { detail: prefs }));
}
