import { Suspense, lazy, useEffect, useState } from "react";
import { BookOpen, CircleHelp, Loader2 } from "lucide-react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { Button } from "@/components/ui/button";
import { Drawer, DrawerContent } from "@/components/ui/drawer";
import { useI18n } from "@/i18n";
import { helpSection, helpTopicFor, type HelpTopic } from "@/lib/help-topics";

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
export function HelpButton() {
  const { tx } = useI18n();
  const [open, setOpen] = useState(false);
  const [loaded, setLoaded] = useState<Loaded>(null);
  const [showWhole, setShowWhole] = useState(false);
  useEffect(() => {
    if (!open) return;
    const topic = helpTopicFor(window.location.pathname);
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
  }, [open]);
  return (
    <>
      <Button variant="ghost" size="icon" className="hidden sm:inline-flex" aria-label={tx("帮助", "Help")} title={tx("帮助", "Help")} onClick={() => setOpen(true)}>
        <CircleHelp className="h-4 w-4" />
      </Button>
      <Drawer open={open} onOpenChange={setOpen}>
        <DrawerContent className="w-[min(36rem,calc(100%-1rem))]" aria-describedby={undefined}>
          <DialogPrimitive.Title className="mb-3 flex items-center gap-2 text-base font-semibold"><BookOpen className="h-4 w-4" />{loaded && "title" in loaded && loaded.title ? loaded.title : tx("帮助", "Help")}</DialogPrimitive.Title>
          {loaded === null ? (
            <p className="flex items-center gap-2 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{tx("正在打开…", "Opening…")}</p>
          ) : "error" in loaded ? (
            <p className="text-sm text-destructive">{tx("帮助内容打不开：{error}", "The help could not be opened: {error}", { error: loaded.error })}</p>
          ) : (
            <div className="space-y-4 text-sm">
              <Suspense fallback={<Loader2 className="h-4 w-4 animate-spin" />}><AIMessageContent content={showWhole || !loaded.body ? loaded.whole : loaded.body} bare /></Suspense>
              {!showWhole && loaded.body && <Button variant="outline" size="sm" onClick={() => setShowWhole(true)}>{tx("查看整章", "Show the whole chapter")}</Button>}
            </div>
          )}
        </DrawerContent>
      </Drawer>
    </>
  );
}
