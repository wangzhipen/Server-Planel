import { afterEach, expect, it, vi } from "vitest";
import { followRun, RunUnreachable } from "./ai-run";

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

async function replay(wire: string) {
  const seen: string[] = [];
  const result = await followRun({
    runId: "local", first: new Response(wire), signal: new AbortController().signal,
    onMessage: (m) => seen.push(m.data), unreachableMessage: "lost", sessionExpiredMessage: "expired",
  });
  return { result, seen };
}

it("does not duplicate content or usage after a repeated event", async () => {
  const row = "id: 1\ndata: usage\n\n";
  expect(await replay(row + row + "data: [DONE]\n\n")).toEqual({ result: "done", seen: ["usage", "[DONE]"] });
});

it("restores history without finishing client actions when the server loses the cursor", async () => {
  expect(await replay("event: reset\ndata: {}\n\nid: 9\ndata: card\n\ndata: [DONE]\n\n")).toEqual({ result: "gone", seen: [] });
});

it("resumes a cut JSON event from the last fully consumed frame without replaying actions", async () => {
  vi.stubGlobal("window", { setTimeout: (fn: () => void) => fn() });
  const attach = vi.fn(async () => new Response('id: 2\ndata: {"type":"card"}\n\ndata: [DONE]\n\n'));
  vi.stubGlobal("fetch", attach);
  const events: string[] = [];
  const result = await followRun({
    runId: "local", first: new Response('id: 1\ndata: {"type":"start"}\n\nid: 2\ndata: {"type":'), signal: new AbortController().signal,
    onMessage: m => { if (m.type !== "done") events.push(JSON.parse(m.data).type); },
    unreachableMessage: "lost", sessionExpiredMessage: "expired",
  });
  expect(result).toBe("done");
  expect(events).toEqual(["start", "card"]);
  expect(attach).toHaveBeenCalledWith("/api/v8/ai/runs/local/events?from=1", expect.anything());
});

it("does not extend the reconnect window when only duplicate frames arrive", async () => {
  let now = 1000;
  vi.spyOn(Date, "now").mockImplementation(() => now);
  vi.stubGlobal("window", { setTimeout: (fn: () => void) => { now += 100_000; fn(); } });
  const row = "id: 1\ndata: once\n\n";
  const attach = vi.fn(async () => now > 300_000 ? new Response(null, { status: 404 }) : new Response(row));
  vi.stubGlobal("fetch", attach);
  await expect(replay(row)).rejects.toThrow(RunUnreachable);
  expect(attach.mock.calls.length).toBeLessThanOrEqual(2);
});
