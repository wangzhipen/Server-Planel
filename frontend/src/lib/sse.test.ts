import { describe, expect, it } from "vitest";
import { parseSSEText } from "./sse";

describe("SSE parser", () => {
  it("supports multiline data and named events", () => {
    expect(parseSSEText("event: delta\ndata: first\ndata: second\n\n")).toEqual([{ event: "delta", data: "first\nsecond" }]);
  });

  it("ignores heartbeat comments and empty events", () => {
    expect(parseSSEText(": heartbeat\n\nevent: ping\n\n")).toEqual([]);
  });

  it("preserves ids and retry values and recognizes done data", () => {
    expect(parseSSEText("id: 7\nretry: 1000\ndata: [DONE]\n\n")).toEqual([{ event: "message", data: "[DONE]", id: "7", retry: 1000 }]);
  });
});
