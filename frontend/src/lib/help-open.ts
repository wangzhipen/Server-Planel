// Opens the help drawer at a section of the manual from anywhere: a source
// the assistant cites as [手册：…](manual:<chapter>#<anchor>) (plan A9).
import type { HelpTopic } from "@/lib/help-topics";

const EVENT = "server-panel:open-help";

/** The chapter and section a "manual:" link names, or undefined for anything else. */
export function manualTopic(href: string): HelpTopic | undefined {
  const match = /^manual:([a-z0-9-]{1,40})#([a-z0-9-]{1,60})$/.exec(href);
  return match ? { doc: match[1], anchor: match[2] } : undefined;
}

export function openHelp(topic: HelpTopic) {
  window.dispatchEvent(new CustomEvent<HelpTopic>(EVENT, { detail: topic }));
}

export function onOpenHelp(listener: (topic: HelpTopic) => void) {
  const handler = (event: Event) => {
    const detail = (event as CustomEvent<HelpTopic>).detail;
    if (detail && typeof detail.doc === "string" && typeof detail.anchor === "string") listener(detail);
  };
  window.addEventListener(EVENT, handler);
  return () => window.removeEventListener(EVENT, handler);
}
