// What the AI assistant is opened with.
import type { RouteKey } from "@/app/routes";

/* ---------- page ---------- */

export interface AIAssistantPageProps {
  mode?: "page" | "docked";
  initialContext?: RouteKey;
  initialSource?: string;
  onClose?: () => void;
  /** Told the open conversation (empty for a new one), e.g. to move it to its own window. */
  onConversation?: (conversationId: string) => void;
}
