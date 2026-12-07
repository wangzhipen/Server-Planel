// The help drawer itself, loaded the first time help is opened.
import { Suspense, lazy, useEffect, useState } from "react";
import { BookOpen, Loader2, X } from "lucide-react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { Button } from "@/components/ui/button";
import { Drawer, DrawerContent } from "@/components/ui/drawer";
import { useI18n } from "@/i18n";
import { helpSection, helpTopicFor, type HelpTopic } from "@/lib/help-topics";
import "@/i18n/pages/help-drawer-panel";

// The markdown renderer comes with the first opened chapter, not the header.
const AIMessageContent = lazy(() => import("@/components/ai-message").then((module) => ({ default: module.AIMessageContent })));

// The manual chapters, loaded only when the help is opened.
const chapters = import.meta.glob("@docs/manual/*.md", { query: "?raw", import: "default" }) as Record<string, () => Promise<string>>;

export async function loadChapter(doc: string): Promise<string> {
  const entry = Object.entries(chapters).find(([path]) => path.endsWith(`/manual/${doc}.md`));
  if (!entry) throw new Error(`missing manual chapter ${doc}`);
  return entry[1]();
}

type Loaded = { topic: HelpTopic; title: string; body: string; whole: string } | { error: string } | null;

/** Help for the page being shown: the manual's section for it, in a drawer
 * (delivery plan 2.8). The manual is written in Chinese. */
export function HelpDrawer({ open, onOpenChange: setOpen, topic: asked }: { open: boolean; onOpenChange: (open: boolean) => void; topic?: HelpTopic }) {
  const { t } = useI18n();
  const [loaded, setLoaded] = useState<Loaded>(null);
  const [showWhole, setShowWhole] = useState(false);
  useEffect(() => {
    if (!open) return;
    const topic = asked || helpTopicFor(window.location.pathname);
    let live = true;
    setLoaded(null);
    setShowWhole(false);
    loadChapter(topic.doc)
      .then((markdown) => {
        if (!live) return;
        const section = helpSection(markdown, topic.anchor);
        setLoaded({ topic, title: section.title, body: section.body, whole: markdown.replace(/\s*\{#[a-z0-9-]+\}/g, "") });
      })
      .catch((error) => live && setLoaded({ error: error instanceof Error ? error.message : String(error) }));
    return () => { live = false; };
  }, [open, asked]);
  return (
    <>
      {/* Not modal: the page beside it stays usable while the manual is read,
          and nothing locks the wheel. It closes with Esc, its button or the
          help button again. */}
      <Drawer open={open} onOpenChange={setOpen} modal={false}>
        <DrawerContent className="z-[65] w-[min(36rem,calc(100%-1rem))] shadow-elev3" aria-describedby={undefined} onInteractOutside={(event) => event.preventDefault()}>
          <DialogPrimitive.Close className="absolute right-4 top-4 rounded-md p-1 text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary" aria-label={t("common.close")} title={t("common.close")}><X className="h-4 w-4" /></DialogPrimitive.Close>
          <DialogPrimitive.Title className="mb-3 flex items-center gap-2 pr-8 text-base font-semibold"><BookOpen className="h-4 w-4" />{loaded && "title" in loaded && loaded.title ? loaded.title : t("helpDrawerPanel.help")}</DialogPrimitive.Title>
          {loaded === null ? (
            <p className="flex items-center gap-2 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{t("helpDrawerPanel.opening")}</p>
          ) : "error" in loaded ? (
            <p className="text-sm text-destructive">{t("helpDrawerPanel.theHelpCouldNot", { error: loaded.error })}</p>
          ) : (
            <div className="space-y-4 text-sm">
              <Suspense fallback={<Loader2 className="h-4 w-4 animate-spin" />}><AIMessageContent content={showWhole || !loaded.body ? loaded.whole : loaded.body} bare /></Suspense>
              {!showWhole && loaded.body && <Button variant="outline" size="sm" onClick={() => setShowWhole(true)}>{t("helpDrawerPanel.showTheWholeChapter")}</Button>}
            </div>
          )}
        </DrawerContent>
      </Drawer>
    </>
  );
}
