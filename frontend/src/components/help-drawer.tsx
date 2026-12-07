import { Suspense, lazy, useEffect, useState } from "react";
import { CircleHelp } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { onOpenHelp } from "@/lib/help-open";
import type { HelpTopic } from "@/lib/help-topics";
import "@/i18n/pages/help-drawer";

// The drawer, the manual and its renderer load the first time help is opened.
const HelpDrawer = lazy(() => import("@/components/help-drawer-panel").then((module) => ({ default: module.HelpDrawer })));

/** The header's help button: the manual's section for the page being shown. */
export function HelpButton() {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [wanted, setWanted] = useState(false);
  // A section asked for by a link (a source in an answer); otherwise the page's own.
  const [topic, setTopic] = useState<HelpTopic>();
  useEffect(() => onOpenHelp((next) => { setTopic(next); setWanted(true); setOpen(true); }), []);
  // Loaded on open so the guide client stays out of the entry script.
  useEffect(() => { if (open) void import("@/lib/guide").then(({ markGuideStep }) => markGuideStep("help")).catch(() => undefined); }, [open]);
  return (
    <>
      <Button variant="ghost" size="icon" className="hidden sm:inline-flex" aria-label={t("helpDrawer.help")} title={t("helpDrawer.help")} aria-pressed={open} onClick={() => { if (open) { setOpen(false); return; } setTopic(undefined); setWanted(true); setOpen(true); }}>
        <CircleHelp className="h-4 w-4" />
      </Button>
      {wanted && <Suspense fallback={null}><HelpDrawer open={open} onOpenChange={setOpen} topic={topic} /></Suspense>}
    </>
  );
}
