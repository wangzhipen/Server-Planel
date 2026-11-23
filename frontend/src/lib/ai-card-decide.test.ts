import { describe, expect, it } from "vitest";
import { AI_CARD_DECIDE_EVENT, decideInChat, matchesDecision, type CardDecision } from "@/lib/ai-card-decide";
import { isQuietRead } from "@/pages/ai/tool-cards";

// The tests run without a DOM: events need only an EventTarget.
if (typeof window === "undefined") (globalThis as { window?: EventTarget }).window = new EventTarget();

describe("a notification's decision on a chat card", () => {
  it("is taken by the open conversation that shows the card", () => {
    const listener = (event: Event) => {
      const detail = (event as CustomEvent<CardDecision>).detail;
      if (detail.conversationId === "c1") detail.handled = true;
    };
    window.addEventListener(AI_CARD_DECIDE_EVENT, listener);
    try {
      expect(decideInChat({ conversationId: "c1", tool: "run_command", summary: "x", approve: true })).toBe(true);
      expect(decideInChat({ conversationId: "c2", tool: "run_command", summary: "x", approve: true })).toBe(false);
    } finally {
      window.removeEventListener(AI_CARD_DECIDE_EVENT, listener);
    }
    expect(decideInChat({ conversationId: "c1", tool: "run_command", summary: "x", approve: false })).toBe(false);
  });

  it("matches the card by its tool and summary", () => {
    const card = { tool: "run_command", summary: "在工作区运行：python app.py\n原因：验证" };
    expect(matchesDecision(card, "run_command", { tool: "run_command", summary: "在工作区运行：python app.py\n原因：验证 " })).toBe(true);
    expect(matchesDecision(card, "run_command", { tool: "code_write", summary: card.summary })).toBe(false);
    expect(matchesDecision({ tool: "run_command" }, "run_command", { tool: "run_command", summary: "" })).toBe(false);
  });

  it("keeps the plan card out of the folded reads", () => {
    expect(isQuietRead({ key: "1", role: "tool", content: "", tool: { toolName: "plan_present", status: "success", result: { status: "presented" } } } as never)).toBe(false);
    expect(isQuietRead({ key: "2", role: "tool", content: "", tool: { toolName: "code_read", status: "success", result: {} } } as never)).toBe(true);
  });
});
