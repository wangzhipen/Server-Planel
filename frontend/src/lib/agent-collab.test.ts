import { afterEach, describe, expect, it, vi } from "vitest";
import { insertableCommand, isShellBlock, registerTerminalTarget, terminalTarget } from "@/lib/terminal-target";
import { insertCommand } from "@/pages/terminal/session-handle";
import { fileProposals, proposalDiff, proposalFromCard, proposalsFor, publishFileProposals } from "@/lib/ai-file-proposals";
import { handedFiles } from "@/pages/file-manager/hand-off";
import { droppedForAgent } from "@/desktop/shell/agent-dock";
import { handToAgent, takeAskAI } from "@/lib/ask-ai";
import { DRAG_ORIGIN, REMOTE_DRAG, fromThisPanel } from "@/lib/local-files";

const fakeTerminal = (bracketed: boolean) => ({ paste: vi.fn(), focus: vi.fn(), modes: { bracketedPasteMode: bracketed } as never });

describe("insert into this terminal (CA5)", () => {
  it("offers shell blocks only, and never their Enter", () => {
    expect(isShellBlock("bash", "systemctl restart nginx")).toBe(true);
    expect(isShellBlock("", "df -h")).toBe(true);
    expect(isShellBlock("python", "print(1)")).toBe(false);
    expect(isShellBlock("sh", "x\n".repeat(40))).toBe(false);
    expect(insertableCommand("systemctl restart nginx\n\n")).toBe("systemctl restart nginx");
    expect(insertableCommand("$ df -h\n$ free -m\n")).toBe("df -h\nfree -m");
  });

  it("puts one line at the prompt, several only as one bracketed paste, nothing when offline", () => {
    const plain = fakeTerminal(false);
    expect(insertCommand(plain, true, "uptime\n")).toBe("inserted");
    expect(plain.paste).toHaveBeenCalledWith("uptime");
    expect(insertCommand(plain, true, "cd /etc\nls")).toBe("multiline");
    expect(plain.paste).toHaveBeenCalledTimes(1);
    const bracketed = fakeTerminal(true);
    expect(insertCommand(bracketed, true, "cd /etc\nls\n")).toBe("inserted");
    expect(bracketed.paste).toHaveBeenCalledWith("cd /etc\nls");
    expect(insertCommand(bracketed, false, "ls")).toBe("offline");
    expect(insertCommand(null, true, "ls")).toBe("offline");
  });

  it("goes to the terminal worked in last, and to none once it closes", () => {
    const first = registerTerminalTarget({ id: "a", label: "web01", insert: () => "inserted" });
    const second = registerTerminalTarget({ id: "b", label: "db01", insert: () => "inserted" });
    expect(terminalTarget()?.label).toBe("db01");
    second();
    expect(terminalTarget()?.label).toBe("web01");
    first();
    expect(terminalTarget()).toBeNull();
  });
});

describe("handing over to the Agent (CA5)", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("puts the selection in the composer, unsent", () => {
    vi.stubGlobal("window", new EventTarget());
    const heard = vi.fn();
    window.addEventListener("panel:ask-ai", heard);
    handToAgent("终端", "  error: disk full  ");
    expect(heard).toHaveBeenCalledTimes(1);
    const request = takeAskAI();
    expect(request?.draft).toBe(true);
    expect(request?.prompt).toContain("error: disk full");
    handToAgent("终端", "   ");
    expect(takeAskAI()).toBeNull();
  });

  it("lists files with folders marked and at most fifty", () => {
    expect(handedFiles([{ path: "/etc/nginx", directory: true }, { path: "/etc/hosts", size: 2048 }, { name: "no path" }])).toBe("/etc/nginx/\n/etc/hosts  (2 KB)");
    const many = Array.from({ length: 52 }, (_, index) => ({ path: `/tmp/${index}` }));
    expect(handedFiles(many).split("\n")).toHaveLength(51);
  });

  it("takes file manager drags and text dropped on the panel, not local files", () => {
    const data = (types: string[], values: Record<string, string>) => ({ types, getData: (type: string) => values[type] || "" });
    const here = "https://127.0.0.1:52001";
    const files = JSON.stringify([{ path: "/var/log/syslog", name: "syslog" }]);
    expect(droppedForAgent(data([REMOTE_DRAG, DRAG_ORIGIN], { [REMOTE_DRAG]: files, [DRAG_ORIGIN]: here }), here)).toEqual({ kind: "files", text: "/var/log/syslog" });
    expect(droppedForAgent(data([REMOTE_DRAG, DRAG_ORIGIN], { [REMOTE_DRAG]: "not json", [DRAG_ORIGIN]: here }), here)).toBeNull();
    expect(droppedForAgent(data(["text/plain"], { "text/plain": " 502 Bad Gateway " }), here)).toEqual({ kind: "text", text: "502 Bad Gateway" });
    expect(droppedForAgent(data(["Files", "text/plain"], { "text/plain": "x" }), here)).toBeNull();
  });

  it("refuses files dragged from another panel's window (CA9)", () => {
    const data = (values: Record<string, string>) => ({ types: Object.keys(values), getData: (type: string) => values[type] || "" });
    const files = JSON.stringify([{ path: "/etc/shadow", name: "shadow" }]);
    const here = "https://127.0.0.1:52001";
    expect(droppedForAgent(data({ [REMOTE_DRAG]: files, [DRAG_ORIGIN]: "https://127.0.0.1:52002" }), here)).toEqual({ kind: "foreign", text: "" });
    expect(droppedForAgent(data({ [REMOTE_DRAG]: files }), here)).toEqual({ kind: "foreign", text: "" });
    expect(fromThisPanel(data({ [DRAG_ORIGIN]: here }), here)).toBe(true);
    expect(fromThisPanel(data({ [DRAG_ORIGIN]: "https://127.0.0.1:52002" }), here)).toBe(false);
  });
});

describe("proposed file changes in the file manager (CA5)", () => {
  const card = (summary: string, extra: Record<string, unknown> = {}) => ({ toolName: "config_edit", status: "confirmation_required", result: { confirmationToken: "tok1", tool: "config_edit", hostId: "h1", summary, ...extra } });
  const summary = "修改文件：/etc/nginx/nginx.conf\n步骤：备份原文件 → 写入\n\n@@ -1 +1 @@\n- worker_processes 1;\n+ worker_processes auto;";

  it("are read from waiting config_edit cards only", () => {
    expect(proposalFromCard(card(summary), "c1")).toEqual({ token: "tok1", conversationId: "c1", hostId: "h1", path: "/etc/nginx/nginx.conf", created: false, summary });
    expect(proposalFromCard(card("新建文件：/etc/app.env"), "c1")?.created).toBe(true);
    expect(proposalFromCard({ ...card(summary), resolution: "confirmed" }, "c1")).toBeNull();
    expect(proposalFromCard(card(summary, { tool: "host_exec" }), "c1")).toBeNull();
    expect(proposalFromCard(card("执行命令：rm -rf /"), "c1")).toBeNull();
    expect(proposalDiff(summary)).toBe("@@ -1 +1 @@\n- worker_processes 1;\n+ worker_processes auto;");
  });

  it("show for their host's folder or open file, and go when the card does", () => {
    const proposal = proposalFromCard(card(summary), "c1")!;
    publishFileProposals("chat", [proposal]);
    expect(proposalsFor(fileProposals(), "h1", "/etc/nginx/")).toHaveLength(1);
    expect(proposalsFor(fileProposals(), "h1", "/etc")).toHaveLength(0);
    expect(proposalsFor(fileProposals(), "h2", "/etc/nginx")).toHaveLength(0);
    expect(proposalsFor(fileProposals(), "h1", "", "/etc/nginx/nginx.conf")).toHaveLength(1);
    publishFileProposals("chat", []);
    expect(fileProposals()).toEqual([]);
  });
});
