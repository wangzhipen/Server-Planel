// What a terminal session offers the page: copy, paste, send, search and
// reading its output back.
import { useEffect, useId, useImperativeHandle, type ForwardedRef, type MutableRefObject } from "react";
import type { Terminal as XTerm } from "@xterm/xterm";
import { copyText } from "@/lib/clipboard";
import { terminalSearchDecorations } from "@/lib/terminal-prefs";
import { insertableCommand, registerTerminalTarget, type InsertOutcome } from "@/lib/terminal-target";
import { readClipboard } from "@/pages/terminal/terminal-shared";
import type { SessionHandle } from "@/pages/terminal/terminal-session";

/** The screen's lines as plain text, the last `last` of them (all with 0), trailing blank lines dropped. */
export function bufferLines(terminal: XTerm, last: number) {
  const buffer = terminal.buffer.active;
  const lines: string[] = [];
  for (let index = last ? Math.max(0, buffer.length - last) : 0; index < buffer.length; index += 1) lines.push(buffer.getLine(index)?.translateToString(true) ?? "");
  while (lines.length && !lines[lines.length - 1].trim()) lines.pop();
  return lines;
}

type SearchAddon = { findNext: (term: string, options?: object) => boolean; findPrevious: (term: string, options?: object) => boolean; clearDecorations: () => void };

export interface SessionHandleContext {
  terminalRef: MutableRefObject<XTerm | null>;
  searchRef: MutableRefObject<SearchAddon | null>;
  inputReadyRef: MutableRefObject<boolean>;
  guardedSendRef: MutableRefObject<(data: string) => void>;
  retryRef: MutableRefObject<number>;
  sendFrame: (frame: Record<string, unknown>) => void;
  connect: () => void;
  disconnect: (byUser?: boolean) => void;
  hostId: string;
  hostName: string;
  onNeedPaste: () => void;
  toast: (message: string) => void;
  tx: (zh: string, en: string) => string;
  /** The user is working in this terminal now: it is the one commands go to. */
  live: boolean;
}

/** Puts a command at the prompt without running it (plan CA5). */
export function insertCommand(terminal: Pick<XTerm, "paste" | "focus" | "modes"> | null, ready: boolean, text: string): InsertOutcome {
  const value = insertableCommand(text);
  if (!terminal || !ready || !value.trim()) return "offline";
  // Without bracketed paste a newline would run the line before it.
  if (value.includes("\n") &&!terminal.modes.bracketedPasteMode) return "multiline";
  terminal.paste(value);
  terminal.focus();
  return "inserted";
}

export function useSessionHandle(ref: ForwardedRef<SessionHandle>, { terminalRef, searchRef, inputReadyRef, guardedSendRef, retryRef, sendFrame, connect, disconnect, hostId, hostName, onNeedPaste, toast, tx, live }: SessionHandleContext) {
  const targetId = useId();
  useEffect(() => {
    if (!live) return undefined;
    return registerTerminalTarget({ id: targetId, label: hostName || hostId, insert: (text) => insertCommand(terminalRef.current, inputReadyRef.current, text) });
  }, [live, targetId, hostName, hostId, terminalRef, inputReadyRef]);
  useImperativeHandle(ref, () => ({
    copySelection() {
      const selection = terminalRef.current?.getSelection() || "";
      if (!selection) {
        toast(tx("请先用鼠标选择要复制的文本", "Select some text first"));
        return;
      }
      void copyText(selection).then(() => toast(tx("已复制", "Copied")), () => toast(tx("复制失败", "Copy failed")));
    },
    paste(text) {
      if (text === undefined) {
        void readClipboard().then((value) => (value ? this.paste(value) : onNeedPaste()));
        return;
      }
      if (inputReadyRef.current) {
        terminalRef.current?.paste(text);
        terminalRef.current?.focus();
      }
    },
    clear() {
      terminalRef.current?.clear();
    },
    interrupt() {
      sendFrame({ type: "input", data: "\u0003" });
    },
    send(text) {
      if (!inputReadyRef.current) {
        toast(tx("终端尚未连接", "The terminal is not connected"));
        return;
      }
      guardedSendRef.current(text);
      terminalRef.current?.focus();
    },
    input(data) {
      if (inputReadyRef.current) sendFrame({ type: "input", data });
    },
    connected() {
      return inputReadyRef.current;
    },
    reconnect() {
      retryRef.current = 0;
      connect();
    },
    disconnect() {
      disconnect(true);
    },
    download() {
      const terminal = terminalRef.current;
      if (!terminal) return;
      const lines = bufferLines(terminal, 0);
      const url = URL.createObjectURL(new Blob([lines.join("\n") + "\n"], { type: "text/plain;charset=utf-8" }));
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download = `terminal-${hostName || hostId}-${new Date().toISOString().replace(/[:.]/g, "-")}.log`;
      anchor.click();
      URL.revokeObjectURL(url);
    },
    snapshot() {
      const terminal = terminalRef.current;
      if (!terminal) return "";
      const selection = terminal.getSelection();
      if (selection.trim()) return selection;
      const lines = bufferLines(terminal, 400);
      return lines.slice(-80).join("\n");
    },
    scrollback() {
      const terminal = terminalRef.current;
      if (!terminal) return "";
      const lines = bufferLines(terminal, 300);
      return lines.join("\n");
    },
    findNext(term) {
      return searchRef.current?.findNext(term, terminalSearchDecorations) ?? false;
    },
    findPrevious(term) {
      return searchRef.current?.findPrevious(term, terminalSearchDecorations) ?? false;
    },
    clearSearch() {
      searchRef.current?.clearDecorations();
    },
    focus() {
      terminalRef.current?.focus();
    },
  }), [connect, disconnect, hostId, hostName, onNeedPaste, sendFrame, toast, tx]);
}
