// A notification's Approve or Decline for a card in the conversation open in
// this window goes through the chat, the same as clicking the card. Approved
// from the "waiting" list instead, the change ran but the transcript kept the
// card waiting and the assistant never carried on (found in acceptance, r422).

export const AI_CARD_DECIDE_EVENT = "server-panel:ai-card-decide";

export type CardDecision = { conversationId: string; tool: string; summary: string; approve: boolean; handled: boolean };

/** Offers the decision to the open conversation; true when it took it. */
export function decideInChat(decision: Omit<CardDecision, "handled">): boolean {
  const detail: CardDecision = { ...decision, handled: false };
  window.dispatchEvent(new CustomEvent(AI_CARD_DECIDE_EVENT, { detail }));
  return detail.handled;
}

/** Whether a card (its result and tool name) is the change a decision is about. */
export function matchesDecision(result: Record<string, unknown>, toolName: string, decision: Pick<CardDecision, "tool" | "summary">): boolean {
  const summary = String(result.summary || "").trim();
  return Boolean(summary) && String(result.tool || toolName) === decision.tool && summary === decision.summary.trim();
}
