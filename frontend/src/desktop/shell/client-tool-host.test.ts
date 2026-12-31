import { afterEach, describe, expect, it, vi } from "vitest";
import { planOpen, runNativeTool, runOpen, safePagePath } from "@/desktop/shell/client-tool-host";
import { connectNative, type ForwardState } from "@/desktop/native";
import { ClientCallChain, clientOffer, clientToolHost, pendingClientCall, registerClientToolHost, runClientCall } from "@/lib/client-tools";

const token = "ct_0123456789abcdef0123456789abcdef";
const forward = (over: Partial<ForwardState> = {}): ForwardState => ({ id: "f1", hostId: "h1", hostName: "web01", name: "mysql", port: 3306, localPort: 13306, enabled: false, listening: false, active: 0, total: 0, error: "", ...over });

/** A client window: posts to the program are recorded. */
function clientWindow() {
  const posted: Array<Record<string, unknown>> = [];
  const target = new EventTarget() as EventTarget & Record<string, unknown>;
  target.__SP_DESKTOP__ = { version: "test", windowId: "main", platform: "windows" };
  target.chrome = { webview: { postMessage: (value: string) => posted.push(JSON.parse(value)) } };
  target.setTimeout = globalThis.setTimeout.bind(globalThis);
  target.clearTimeout = globalThis.clearTimeout.bind(globalThis);
  vi.stubGlobal("window", target);
  connectNative();
  posted.length = 0;
  return { posted, answer: (event: Record<string, unknown>) => (target.__spNative as (event: unknown) => void)(event) };
}

describe("client tools (CA2)", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("does not automatically reopen a page or repeat a native prompt when a follow-up gets a new token", () => {
    const chain = new ClientCallChain();
    const page = { token, tool: "local_open", args: { items: [{ hostId: "a", kind: "monitor" }] }, summary: "" };
    expect(chain.start(page)).toBe(true);
    expect(chain.start({ ...page, token: "new", args: { items: [{ kind: "monitor", hostId: "a" }] } })).toBe(false);
    expect(chain.start({ ...page, token: "next", args: { items: [{ kind: "monitor", hostId: "b" }] } })).toBe(true);
    const shot = { token: "shot", tool: "local_screenshot", args: { reason: "check" }, summary: "" };
    expect(chain.start(shot)).toBe(true);
    expect(chain.start({ ...shot, token: "again", args: { reason: "check again" } })).toBe(false);
    // An explicit new request or manual click starts its own chain.
    expect(new ClientCallChain().start(page)).toBe(true);
  });

  it("keeps refused tools out of the automatic continuation and preserves independent checks", () => {
    const chain = new ClientCallChain();
    const call = { token, tool: "local_net_check", args: { target: "web1" }, summary: "" };
    expect(chain.start(call)).toBe(true);
    chain.refuse(call.tool);
    expect(chain.start({ ...call, token: "next", args: { target: "web2" } })).toBe(false);
    expect(chain.start({ ...call, token: "other", tool: "local_clipboard_read" })).toBe(true);
    const stop = registerClientToolHost({ tools: ["local_net_check", "local_open"], run: async () => ({ ok: true }) });
    try {
      expect(clientOffer(chain)?.tools).toEqual(["local_open"]);
      expect(clientOffer()?.tools).toEqual(["local_net_check", "local_open"]);
    } finally {
      stop();
    }
  });

  it("are offered only while the client has registered its host", async () => {
    expect(clientOffer()).toBeUndefined();
    const stop = registerClientToolHost({ tools: ["local_net_check"], run: async () => ({ ok: true, content: "ok" }) });
    expect(clientOffer()).toEqual({ tools: ["local_net_check"] });
    stop();
    expect(clientToolHost()).toBeNull();
    // Without a host (a browser) the answer is "unavailable", never a run.
    expect(await runClientCall({ token, tool: "local_net_check", args: {}, summary: "" }, null)).toEqual({ token, ok: false, error: "unavailable" });
  });

  it("read a waiting card only with a well-formed token", () => {
    const card = { status: "client_pending", result: { clientToken: token, tool: "local_open", arguments: { items: [] }, summary: "open" } };
    expect(pendingClientCall(card)).toEqual({ token, tool: "local_open", args: { items: [] }, summary: "open" });
    expect(pendingClientCall({ ...card, resolution: "confirmed" })).toBeNull();
    expect(pendingClientCall({ ...card, result: { ...card.result, clientToken: "ct_x" } })).toBeNull();
    expect(pendingClientCall({ ...card, status: "confirmation_required" })).toBeNull();
  });

  it("answer a tool the host does not run, or a run that throws, without running it", async () => {
    const run = vi.fn(async () => { throw new Error("boom"); });
    const host = { tools: ["local_open"], run };
    expect(await runClientCall({ token, tool: "local_shell", args: {}, summary: "" }, host)).toEqual({ token, ok: false, error: "unavailable" });
    expect(run).not.toHaveBeenCalled();
    expect(await runClientCall({ token, tool: "local_open", args: {}, summary: "" }, host)).toEqual({ token, ok: false, error: "boom" });
  });

  it("wait for the program's answer to their own token and time out", async () => {
    const { posted, answer } = clientWindow();
    const pending = runNativeTool("local_net_check", token, { target: "web01" }, 1000);
    expect(posted).toEqual([{ t: "clientTool", id: token, tool: "local_net_check", args: { target: "web01" } }]);
    answer({ t: "clientToolResult", id: "ct_ffffffffffffffffffffffffffffffff", ok: true, content: "someone else's" });
    answer({ t: "clientToolResult", id: token, ok: false, error: "refused" });
    expect(await pending).toEqual({ ok: false, content: undefined, error: "refused", image: undefined });
    expect(await runNativeTool("local_clipboard_read", token, {}, 10)).toEqual({ ok: false, error: "timeout" });
  });
});

describe("setting up the workspace (CA3)", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("opens only panel paths", () => {
    expect(safePagePath("/hosts/h1/docker")).toBe("/hosts/h1/docker");
    for (const bad of ["https://evil.example", "//evil.example", "/files/../settings", "/logout", "/login?next=x", "javascript:alert(1)", "/a b", "/x\\y"]) expect(safePagePath(bad)).toBe("");
  });

  it("plans at most four items and names what it cannot do", () => {
    const plan = planOpen({ items: [
      { kind: "terminal", hostId: "h/1", place: "split" },
      { kind: "page", path: "/alerts", place: "window" },
      { kind: "page", path: "https://evil.example" },
      { kind: "forward", forward: "MySQL" },
      { kind: "shell", hostId: "h1" },
      { kind: "files", hostId: "h1" },
      { kind: "monitor", hostId: "h1" },
    ] }, [forward()]);
    expect(plan.steps).toEqual([
      { kind: "open", path: "/terminal?hostId=h%2F1", place: "split" },
      { kind: "open", path: "/alerts", place: "window" },
      { kind: "forward", forward: forward() },
      { kind: "open", path: "/files?hostId=h1", place: "tab" },
    ]);
    expect(plan.skipped.join("\n")).toMatch(/page: not a panel path[\s\S]*shell: unknown kind[\s\S]*monitor: more than 4/);
    expect(planOpen({ items: [{ kind: "forward", forward: "redis" }] }, [forward()]).skipped).toEqual(["forward: no saved forward named redis"]);
  });

  it("opens tabs, splits and windows, and asks the program to turn a forward on", () => {
    const { posted } = clientWindow();
    const actions = { openTab: vi.fn(), splitWith: vi.fn() };
    const outcome = runOpen(planOpen({ items: [{ kind: "files", hostId: "h1" }, { kind: "terminal", hostId: "h1", place: "split" }, { kind: "page", path: "/alerts", place: "window" }, { kind: "forward", forward: "f1" }] }, [forward()]), actions);
    expect(actions.openTab).toHaveBeenCalledWith("/files?hostId=h1");
    expect(actions.splitWith).toHaveBeenCalledWith("/terminal?hostId=h1");
    expect(posted).toEqual([{ t: "window", path: "/alerts" }, { t: "forwardToggle", id: "f1", on: true }]);
    expect(outcome.ok).toBe(true);
    expect(outcome.content).toContain("the user confirms it in the client");
    // Nothing it can do: the model hears why.
    expect(runOpen(planOpen({ items: [{ kind: "page", path: "/logout" }] }, []), actions)).toEqual({ ok: false, error: "skipped page: not a panel path (/logout)" });
  });
});
