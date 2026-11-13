// "Hand to Agent" in the file manager (plan CA5): the chosen files and folders,
// named with their host, go into the Agent's composer for the user's question.
// Only paths and sizes travel; the Agent reads a file with its own host tools
// when it needs to, under the host's AI access.
import "@/i18n/pages/ai-hand-off";
import { SquareArrowRight } from "lucide-react";
import type { Translator } from "@/i18n";
import { handToAgent } from "@/lib/ask-ai";
import { formatBytes } from "@/lib/formatters";
import type { ContextMenuItem } from "@/lib/context-menu";

type Entry = { path?: string; name?: string; directory?: boolean; size?: number };

export const HAND_OFF_LIMIT = 50;

/** The lines handed over: one per path, folders marked, at most fifty. */
export function handedFiles(entries: readonly Entry[]) {
  const lines = entries.filter((entry) => entry.path).slice(0, HAND_OFF_LIMIT).map((entry) => `${entry.path}${entry.directory ? "/" : ""}${!entry.directory && typeof entry.size === "number" ? `  (${formatBytes(entry.size)})` : ""}`);
  if (entries.length > HAND_OFF_LIMIT) lines.push(`… +${entries.length - HAND_OFF_LIMIT}`);
  return lines.join("\n");
}

export function handFilesToAgent(entries: readonly Entry[], hostName: string, translate: Translator): ContextMenuItem | null {
  const text = handedFiles(entries);
  if (!text) return null;
  return {
    label: translate("aiHandOff.action"),
    icon: <SquareArrowRight className="h-4 w-4" />,
    onSelect: () => handToAgent(hostName ? translate("aiHandOff.filesOn", { host: hostName }) : translate("aiHandOff.files"), text),
  };
}
