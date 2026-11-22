// Speaking up while the assistant works (DA7.5): the page's queue of
// messages sent into a running turn, and how a read one is kept.

/** How a read interjection is stored and streamed: a tool row. */
export const INTERJECTION_TOOL = "user_interjection";

export type QueuedInterjection = {
  key: string;
  /** Set once the panel took it; unset while sending. */
  id?: string;
  content: string;
  urgent: boolean;
  /** The run ended first: it goes out as the next turn. */
  late?: boolean;
};

/** The text of a read interjection's tool result. */
export function interjectionText(result: unknown): string {
  const data = result && typeof result === "object" ? (result as Record<string, unknown>) : {};
  return typeof data.text === "string" ? data.text : "";
}

/** The id of a read interjection's tool result. */
export function interjectionId(result: unknown): string {
  const data = result && typeof result === "object" ? (result as Record<string, unknown>) : {};
  return typeof data.id === "string" ? data.id : "";
}

/** What is left to send once the turn ended: nothing while one is still on
 * its way to the panel. */
export function leftoverText(queue: QueuedInterjection[]): string | null {
  if (!queue.length || queue.some((item) => !item.id && !item.late)) return null;
  return queue.map((item) => item.content).join("\n\n");
}
