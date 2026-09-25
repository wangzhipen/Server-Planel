import { describe, expect, it } from "vitest";
import {
  buildAIChatMessages,
  canRetryAIChat,
  retryFailedAIChatTurn,
} from "./ai-retry";
import type { AIChatTurnMessage } from "./ai-retry";

describe("AI failed-turn retry", () => {
  it("resends one failed question without the partial assistant response", () => {
    const messages: AIChatTurnMessage[] = [
      { role: "user", content: "older question" },
      { role: "assistant", content: "older answer" },
      { role: "user", content: "current question" },
      { role: "assistant", content: "partial answer\n\nconnection interrupted", status: "failed" },
    ];

    expect(buildAIChatMessages(messages, "current question", true)).toEqual([
      { role: "user", content: "older question" },
      { role: "assistant", content: "older answer" },
      { role: "user", content: "current question" },
    ]);
    expect(retryFailedAIChatTurn(messages, "current question")).toEqual([
      messages[0],
      messages[1],
      messages[2],
      { role: "assistant", content: "", pending: true, status: "accepted" },
    ]);
  });

  it("does not offer replay when a request could repeat an operation", () => {
    expect(canRetryAIChat("explain CPU usage", false)).toBe(true);
    expect(canRetryAIChat("restart nginx", false)).toBe(false);
    expect(canRetryAIChat("安装 Docker", false)).toBe(false);
    expect(canRetryAIChat("explain this tool result", true)).toBe(false);
  });
});
