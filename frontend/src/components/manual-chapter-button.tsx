// A button that opens one whole manual chapter in a drawer, such as the
// software compatibility matrix generated from the market catalog.
import { Suspense, lazy, useEffect, useState } from "react";
import { BookOpen, Loader2 } from "lucide-react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { Button } from "@/components/ui/button";
import { Drawer, DrawerContent } from "@/components/ui/drawer";
import { loadChapter } from "@/components/help-drawer-panel";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";

const AIMessageContent = lazy(() => import("@/components/ai-message").then((module) => ({ default: module.AIMessageContent })));

export function ManualChapterButton({ doc, label }: { doc: string; label: string }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [text, setText] = useState<string>();
  const [error, setError] = useState("");
  useEffect(() => {
    if (!open || text) return;
    let live = true;
    loadChapter(doc).then((markdown) => live && setText(markdown.replace(/<!--[\s\S]*?-->\s*/g, "").replace(/\s*\{#[a-z0-9-]+\}/g, ""))).catch((failure) => live && setError(errorMessage(failure, t)));
    return () => { live = false; };
  }, [open, doc, text, t]);
  return (
    <>
      <Button variant="outline" size="sm" onClick={() => setOpen(true)}><BookOpen className="mr-1 h-4 w-4" />{label}</Button>
      <Drawer open={open} onOpenChange={setOpen}>
        <DrawerContent className="w-[min(64rem,calc(100%-1rem))]" aria-describedby={undefined}>
          <DialogPrimitive.Title className="mb-3 flex items-center gap-2 text-base font-semibold"><BookOpen className="h-4 w-4" />{label}</DialogPrimitive.Title>
          {error ? <p className="text-sm text-destructive">{error}</p> : !text ? <Loader2 className="h-4 w-4 animate-spin" /> : <div className="overflow-x-auto text-sm"><Suspense fallback={<Loader2 className="h-4 w-4 animate-spin" />}><AIMessageContent content={text} bare /></Suspense></div>}
        </DrawerContent>
      </Drawer>
    </>
  );
}
