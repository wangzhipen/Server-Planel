// Once per upgrade, the panel's own new features with a way straight to each
// one; Settings → About opens the last week's list again. Loaded lazily.
import { useEffect, useMemo, useState } from "react";
import { ArrowRight, Sparkles } from "lucide-react";
import { useV8Query } from "@/hooks/use-v8-query";
import { getRuntimeManifest } from "@/api/runtime";
import { useI18n } from "@/i18n";
import "@/i18n/pages/whats-new";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { releaseOf, useChangelog } from "@/lib/changelog";
import { ALL_MODULES, pathShown } from "@/lib/panel-modules";
import { WHATS_NEW_OPEN_EVENT, readSeenRelease, whatsNewItems, writeSeenRelease } from "@/lib/whats-new";

const SHOWN = 12;

export function WhatsNew({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t, language } = useI18n();
  const runtime = useV8Query("runtime-contract", (signal) => getRuntimeManifest(signal), [], { cacheTtlMs: 10_000, staleWhileRevalidate: false, retry: 0, timeoutMs: 3_000 });
  const current = releaseOf(runtime.data?.version);
  const [seen, setSeen] = useState(() => readSeenRelease());
  const [recent, setRecent] = useState(false);
  const wanted = current > 0 && (recent || seen < current);
  const changelog = useChangelog(wanted);
  // News of a page only the Windows client has (the code editor) stays out of a browser's list.
  const items = useMemo(() => whatsNewItems(changelog.data ?? [], current, recent ? 0 : seen).filter((item) => !item.path || pathShown(item.path, ALL_MODULES)), [changelog.data, current, recent, seen]);
  const [open, setOpen] = useState(false);

  useEffect(() => {
    const show = () => { setRecent(true); setOpen(true); };
    window.addEventListener(WHATS_NEW_OPEN_EVENT, show);
    return () => window.removeEventListener(WHATS_NEW_OPEN_EVENT, show);
  }, []);

  useEffect(() => {
    if (recent || !current || seen >= current || !changelog.data) return;
    // A release with nothing for the panel (client or Agent only) is seen quietly.
    if (items.length === 0) { writeSeenRelease(current); setSeen(current); return; }
    setOpen(true);
  }, [changelog.data, current, items.length, recent, seen]);

  const close = () => {
    setOpen(false);
    if (current) { writeSeenRelease(current); setSeen(current); }
    setRecent(false);
  };
  const go = (path: string) => { close(); onNavigate(path); };
  const text = (item: { zh: string; en: string }) => (language === "en-US" ? item.en : item.zh);

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!next) close(); }}>
      <DialogContent className="max-w-lg" data-testid="whats-new">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Sparkles className="h-5 w-5 text-primary" />{recent ? t("whatsNew.titleRecent") : t("whatsNew.title", { release: current })}</DialogTitle>
          <DialogDescription>{t("whatsNew.description")}</DialogDescription>
        </DialogHeader>
        <DialogBody>
          {items.length === 0 ? <p className="py-6 text-center text-sm text-muted-foreground">{t("whatsNew.empty")}</p> : (
            <ul className="divide-y">
              {items.slice(0, SHOWN).map((item, index) => (
                <li key={`${item.release}-${index}`} className="flex items-start gap-3 py-2.5">
                  <p className="min-w-0 flex-1 text-sm leading-relaxed">{text(item)}</p>
                  {item.path && <Button size="sm" variant="outline" className="shrink-0" onClick={() => go(item.path!)}>{t("whatsNew.open")}<ArrowRight className="h-3.5 w-3.5" /></Button>}
                </li>
              ))}
            </ul>
          )}
          {items.length > SHOWN && <p className="pt-2 text-xs text-muted-foreground">{t("whatsNew.more", { count: items.length - SHOWN })}</p>}
        </DialogBody>
        <DialogFooter><Button onClick={close}>{t("whatsNew.done")}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
