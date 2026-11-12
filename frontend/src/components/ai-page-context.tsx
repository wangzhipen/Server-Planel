// The page the question comes from, as removable chips above the composer
// (plan I1).
import "@/i18n/pages/ai-page-context";
import { useEffect, useMemo, useRef, useState } from "react";
import { Eye, X } from "lucide-react";
import { PlainButton } from "@/components/ui/plain-button";
import { useI18n } from "@/i18n";
import { type PageChip, pageChips, pageContext, type PageContext, pageWithout, usePageContext } from "@/lib/page-context";

/** The chips and the context to send, minus what the user removed. A
 * removed chip comes back when the page changes. */
export function usePageChips(enabled: boolean, hostName: (id?: string) => string) {
  const page = usePageContext();
  const signature = JSON.stringify(page);
  const [removed, setRemoved] = useState<ReadonlySet<PageChip["key"]>>(() => new Set());
  const last = useRef(signature);
  useEffect(() => {
    if (last.current !== signature) {
      last.current = signature;
      setRemoved(new Set());
    }
  }, [signature]);
  const chips = useMemo(() => (enabled ? pageChips(page, hostName).filter((chip) => !removed.has(chip.key)) : []), [enabled, page, hostName, removed]);
  return {
    chips,
    remove: (key: PageChip["key"]) => setRemoved((current) => new Set([...current, key])),
    /** Read when the question is sent, so it is the page at that moment. */
    payload: (): PageContext | undefined => (enabled ? pageWithout(pageContext(), removed) : undefined),
  };
}

export function PageContextChips({ chips, onRemove }: { chips: PageChip[]; onRemove: (key: PageChip["key"]) => void }) {
  const { t } = useI18n();
  if (!chips.length) return null;
  return (
    <div className="flex flex-wrap items-center gap-1.5 px-3 pt-2.5" aria-label={t("aiPageContext.label")}>
      <Eye className="h-3.5 w-3.5 text-muted-foreground" aria-hidden />
      {chips.map((chip) => (
        <span key={chip.key} className="inline-flex max-w-[16rem] items-center gap-1 rounded-full bg-muted px-2 py-0.5 text-micro text-muted-foreground" title={chip.label}>
          <span className="truncate">{chip.label}</span>
          <PlainButton type="button" onClick={() => onRemove(chip.key)} className="rounded-full p-0.5 hover:bg-background hover:text-foreground" aria-label={t("aiPageContext.remove", { label: chip.label })}><X className="h-3 w-3" /></PlainButton>
        </span>
      ))}
    </div>
  );
}
