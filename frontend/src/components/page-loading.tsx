import { useEffect, useState } from "react";
import { Loader2 } from "lucide-react";
import { useI18n } from "@/i18n";

/**
 * What a page shows while its code loads. Nothing at first: most pages arrive
 * well within a third of a second, and a loading line that appears for a
 * moment and is replaced reads as the page flashing. Only a slow load fades
 * the line in.
 */
export function PageLoading({ delayMs = 300 }: { delayMs?: number }) {
  const { t } = useI18n();
  const [shown, setShown] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setShown(true), delayMs);
    return () => window.clearTimeout(timer);
  }, [delayMs]);
  if (!shown) return null;
  return (
    <div role="status" className="flex min-h-32 animate-[fade-in_240ms_ease-out] items-center justify-center gap-2 text-sm text-muted-foreground">
      <Loader2 className="h-4 w-4 animate-spin" />
      {t("core.loading")}
    </div>
  );
}
