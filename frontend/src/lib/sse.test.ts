import { describe, expect, it } from "vitest";
import { SSEDecoder, parseSSEText, readSSEStream } from "./sse";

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

  it("cancels and releases a stream when an event callback fails", async () => {
    let cancelled = false;
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(new TextEncoder().encode("data: {\"type\":\"error\"}\n\n"));
      },
      cancel() {
        cancelled = true;
      },
    });
    await expect(readSSEStream(new Response(body), () => { throw new Error("provider failed"); }))
      .rejects.toThrow("provider failed");
    expect(cancelled).toBe(true);
  });
});

it("preserves one event across every CRLF split point",()=>{
 const wire="id: 1\r\ndata: first\r\ndata: second\r\n\r\n";
 for(let split=0;split<=wire.length;split++) {const decoder=new SSEDecoder();expect([...decoder.feed(wire.slice(0,split)),...decoder.feed(wire.slice(split)),...decoder.finish()]).toEqual([{event:"message",id:"1",data:"first\nsecond"}]);}
});
