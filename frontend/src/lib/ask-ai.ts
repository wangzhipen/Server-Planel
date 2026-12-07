import { localize } from "@/i18n";
import "@/i18n/pages/ask-ai";
import { translate } from "@/i18n";

// "Ask AI" from anywhere: an alert, a failed task, a log line, the terminal
// or the file editor hands its context to the floating assistant, which
// opens a new conversation scoped to the host and sends the question.

export interface AskAIRequest {
  prompt: string;
  hostId?: string;
  /** Open this conversation instead of asking (a run in the task tray). */
  conversationId?: string;
  /** Put the prompt in the composer of the open conversation, unsent (plan CA5). */
  draft?: boolean;
  /** Pictures for the composer (a screenshot from the quick-ask window). */
  images?: string[];
  /** The project folder the new conversation works in (the code editor). */
  workspace?: { id: string; root: string };
}

const EVENT = "panel:ask-ai";
let pending: AskAIRequest | null = null;

export function askAI(request: AskAIRequest) {
  const prompt = request.prompt.trim();
  if (!prompt) return;
  pending = { prompt, hostId: request.hostId || undefined, ...(request.workspace?.id ? { workspace: request.workspace } : {}) };
  window.dispatchEvent(new CustomEvent(EVENT));
}

/** "Hand to Agent" (plan CA5): what the user selected in a terminal or the
 * file manager goes into the composer of the open conversation, quoted, for
 * them to ask about; nothing is sent until they do. */
export function handToAgent(source: string, text: string) {
  const value = text.trim();
  if (!value) return;
  pending = { prompt: `${source}:` + block(value, 8000) + "\n", draft: true };
  window.dispatchEvent(new CustomEvent(EVENT));
}

/** Puts a picture in the composer of the open conversation, unsent. */
export function attachToAgent(image: string) {
  if (!/^data:image\/(png|jpeg);base64,/.test(image)) return;
  pending = { prompt: "", draft: true, images: [image] };
  window.dispatchEvent(new CustomEvent(EVENT));
}

/** Opens the assistant with a sentence in its composer, unsent, for the
 * user to finish (the overview's "launch your first site"). */
export function draftForAI(prompt: string) {
  if (!prompt.trim()) return;
  pending = { prompt, draft: true };
  window.dispatchEvent(new CustomEvent(EVENT));
}

/** Opens the assistant on an existing conversation. */
export function openAIConversation(conversationId: string) {
  if (!conversationId) return;
  pending = { prompt: "", conversationId };
  window.dispatchEvent(new CustomEvent(EVENT));
}

/** The assistant takes the request once; a lazily mounted one finds it on mount. */
export function takeAskAI(): AskAIRequest | null {
  const value = pending;
  pending = null;
  return value;
}

export function onAskAI(listener: () => void) {
  window.addEventListener(EVENT, listener);
  return () => window.removeEventListener(EVENT, listener);
}

/** Keeps pasted context bounded so a long log does not swamp the prompt. */
export function clip(text: string, limit = 4000) {
  const value = text.trim();
  return value.length > limit ? `${value.slice(0, limit)}\n${translate("askAi.truncated")}` : value;
}

function block(text: string, limit?: number) {
  return "\n```\n" + clip(text, limit) + "\n```";
}

/** Whether an assistant takes an "ask AI" request now. The floating or
 * docked copy leaves it to the AI page while that page is open; a page in a
 * background tab of the client leaves it to what the user can see, and picks
 * it up itself once its tab comes forward. */
export function askTaker(docked: boolean, shown: boolean, route: string) {
  if (docked) return route !== "ai";
  return shown;
}
