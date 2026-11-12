// What the AI assistant is opened with.
import type { RouteKey } from "@/app/routes";

/* ---------- page ---------- */

export interface AIAssistantPageProps {
  mode?: "page" | "docked";
  initialContext?: RouteKey;
  initialSource?: string;
  onClose?: () => void;
}
