import { expect, it } from "vitest";
import { followRun } from "./ai-run";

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
