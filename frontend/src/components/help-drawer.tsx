import { Suspense, lazy, useState } from "react";
import { CircleHelp } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";

// The drawer, the manual and its renderer load the first time help is opened.
const HelpDrawer = lazy(() => import("@/components/help-drawer-panel").then((module) => ({ default: module.HelpDrawer })));

/** The header's help button: the manual's section for the page being shown. */
export function HelpButton() {
  const { tx } = useI18n();
  const [open, setOpen] = useState(false);
  const [wanted, setWanted] = useState(false);
  return (
    <>
      <Button variant="ghost" size="icon" className="hidden sm:inline-flex" aria-label={tx("帮助", "Help")} title={tx("帮助", "Help")} onClick={() => { setWanted(true); setOpen(true); }}>
        <CircleHelp className="h-4 w-4" />
      </Button>
      {wanted && <Suspense fallback={null}><HelpDrawer open={open} onOpenChange={setOpen} /></Suspense>}
    </>
  );
}
