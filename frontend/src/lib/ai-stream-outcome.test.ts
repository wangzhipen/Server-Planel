import { describe, expect, it } from "vitest";
import { appendAIStreamOutcome, settlePendingAIStream } from "./ai-stream-outcome";

describe("AI stream outcomes", () => {
  it("keeps partial text and appends the failure reason", () => {
    expect(appendAIStreamOutcome("partial answer", "connection interrupted"))
      .toBe("partial answer\n\nconnection interrupted");
  });

  it("keeps partial text when the user stops generation", () => {
    expect(appendAIStreamOutcome("partial answer", "stopped"))
      .toBe("partial answer\n\nstopped");
  });

  it("uses the outcome alone when no content arrived", () => {
    expect(appendAIStreamOutcome("", "request failed")).toBe("request failed");
  });

  it("settles the pending assistant bubble when page context changes", () => {
    const messages = [
      { role: "user", content: "inspect this host" },
      { role: "assistant", content: "partial", pending: true, status: "generating" },
    ];
    expect(settlePendingAIStream(messages, "context changed")).toEqual([
      messages[0],
      { role: "assistant", content: "partial\n\ncontext changed", pending: false, status: "interrupted" },
    ]);
  });

  it("leaves completed messages untouched when no stream is pending", () => {
    const messages = [{ role: "assistant", content: "done", pending: false }];
    expect(settlePendingAIStream(messages, "context changed")).toBe(messages);
  });
});
