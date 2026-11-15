// The welcome tour: a few short cards on the first sign-in of a new
// account (and from the user menu at any time), each with a way to go and
// look. Closing it in any way counts the tour as seen.
import { useEffect, useRef, useState } from "react";
import { Bell, Bot, CircleHelp, Compass, Command, PanelLeft, Server, type LucideIcon } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useI18n } from "@/i18n";
import { appRelativePath } from "@/app/routes";
import { accountApi } from "@/api/account";
import { v8Api } from "@/api/v8";
import { guideApi, guideStepForPath, markGuideStep, notifyGuideChanged, onOpenGuideTour, openCommandPalette } from "@/lib/guide";
import { cn } from "@/lib/utils";
import "@/i18n/pages/guide";

type Slide = { key: string; icon: LucideIcon; action?: () => void };

export function WelcomeTour({ pathname, onNavigate }: { pathname: string; onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [index, setIndex] = useState(0);
  const [wanted, setWanted] = useState(false);
  const decided = useRef(false);
  const [hostCount, setHostCount] = useState<number | null>(null);
  const [admin, setAdmin] = useState(false);
  useEffect(() => {
    if (!open) return;
    let live = true;
    v8Api.listHosts().then((result) => { if (live) setHostCount(Array.isArray(result.hosts) ? result.hosts.length : 0); }).catch(() => undefined);
    accountApi.profile().then((result) => { if (live) setAdmin(result.profile.role === "admin"); }).catch(() => undefined);
    return () => { live = false; };
  }, [open]);

  // Pages the getting-started checklist counts (a host, the assistant…).
  useEffect(() => {
    const step = guideStepForPath(appRelativePath(pathname));
    if (step) markGuideStep(step);
  }, [pathname]);

  // A new account that has not seen the tour gets it once, but not over the
  // administrator's first-run wizard.
  useEffect(() => {
    let live = true;
    guideApi.get().then((state) => { if (live && state.newcomer && !state.tourDone) setWanted(true); }).catch(() => undefined);
    return () => { live = false; };
  }, []);
  useEffect(() => {
    if (!wanted || decided.current) return;
    if (appRelativePath(pathname).startsWith("/setup")) return;
    decided.current = true;
    setIndex(0);
    setOpen(true);
  }, [wanted, pathname]);
  useEffect(() => onOpenGuideTour(() => {
    setIndex(0);
    setOpen(true);
    guideApi.save({ dismissed: false }).then(notifyGuideChanged).catch(() => undefined);
  }), []);

  const close = () => {
    setOpen(false);
    guideApi.save({ tourDone: true, done: ["tour"] }).then(notifyGuideChanged).catch(() => undefined);
  };
  const go = (path: string) => { close(); onNavigate(path); };

  const slides: Slide[] = [
    { key: "welcome", icon: Compass },
    { key: "nav", icon: PanelLeft },
    { key: "hosts", icon: Server, action: hostCount === 0 && !admin ? undefined : () => go("/hosts") },
    { key: "search", icon: Command, action: () => { close(); window.setTimeout(openCommandPalette, 50); } },
    { key: "alerts", icon: Bell, action: () => go("/alerts") },
    { key: "ai", icon: Bot, action: () => go("/ai") },
    { key: "help", icon: CircleHelp },
  ];
  const slide = slides[Math.min(index, slides.length - 1)];
  const last = index >= slides.length - 1;
  const Icon = slide.icon;

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!next) close(); }}>
      <DialogContent className="max-w-md" aria-label={t("guide.tour.label")}>
        <DialogHeader>
          <div className="mb-2 grid h-11 w-11 place-items-center rounded-xl bg-primary/12 text-primary"><Icon className="h-5 w-5" /></div>
          <DialogTitle>{t(`guide.tour.${slide.key}.title`)}</DialogTitle>
          <DialogDescription className="leading-relaxed">{t(`guide.tour.${slide.key}.body`)}</DialogDescription>
        </DialogHeader>
        {slide.key === "hosts" && hostCount === 0 && !admin && <p className="rounded-md border border-warning/30 bg-warning/10 px-3 py-2 text-sm">{t("guide.tour.hosts.none")}</p>}
        {slide.action && <div><Button variant="outline" size="sm" onClick={slide.action}>{t(`guide.tour.${slide.key}.action`)}</Button></div>}
        <div className="flex items-center justify-center gap-1.5 pt-1" aria-label={t("guide.tour.progress", { n: index + 1, total: slides.length })}>
          {slides.map((item, position) => (
            <span key={item.key} aria-hidden className={cn("h-1.5 rounded-full transition-all", position === index ? "w-5 bg-primary" : "w-1.5 bg-muted-foreground/30")} />
          ))}
        </div>
        <DialogFooter className="items-center sm:justify-between">
          <Button variant="ghost" size="sm" onClick={close}>{t("guide.tour.skip")}</Button>
          <div className="flex gap-2">
            {index > 0 && <Button variant="outline" onClick={() => setIndex(index - 1)}>{t("guide.tour.back")}</Button>}
            {last ? <Button onClick={close}>{t("guide.tour.finish")}</Button> : <Button onClick={() => setIndex(index + 1)}>{t("guide.tour.next")}</Button>}
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
