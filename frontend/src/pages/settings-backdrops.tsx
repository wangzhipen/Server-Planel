import { useEffect, useRef, useState, type CSSProperties } from "react";
import { CheckCircle2, ImagePlus, Loader2, Moon, Sun, Trash2 } from "lucide-react";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { photosFor, photoURL, setPhotos, type BackdropKind, type BackdropName, type Preferences, type ThemeSet } from "@/lib/preferences";
import { backdropKinds, backdropPhotos, backdrops } from "@/lib/preferences-catalog";
import { useTheme } from "@/themes/theme-provider";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/settings-backdrops";

type Patch = (patch: Partial<Preferences>) => void;
type Uploaded = { id: string; url: string };

/** A miniature window over a backdrop: rail, header and two cards. A theme
 * set shows its photograph for the current mode. */
function BackdropSample({ name, photo, tall }: { name: BackdropName | ""; photo?: string; tall?: boolean }) {
  const glass = name && backdrops[name].kind === "glass";
  const style = photo ? ({ "--bd-photo": `url("${photoURL(photo, true)}")` } as CSSProperties) : undefined;
  return (
    <span className={`flex gap-1.5 p-2 ${tall ? "h-32" : "h-24"} ${name ? "bd-swatch" : "bg-background"}`} data-backdrop={name || undefined} data-backdrop-kind={name ? backdrops[name].kind : undefined} style={style} aria-hidden>
      <span className="w-6 rounded-md bg-[hsl(var(--rail)/0.75)]" />
      <span className="flex flex-1 flex-col gap-1.5">
        <span className="h-2 w-1/2 rounded-full bg-foreground/50" />
        <span className={`flex-1 rounded-md border border-border/60 p-1.5 ${glass ? "bg-card/60" : "bg-card/90"}`}>
          <span className="block h-1.5 w-3/4 rounded-full bg-foreground/25" />
          <span className="mt-1 block h-1.5 w-1/2 rounded-full bg-foreground/15" />
        </span>
        <span className="flex h-5 gap-1.5"><span className={`flex-1 rounded-md ${glass ? "bg-card/60" : "bg-card/90"}`} /><span className="w-8 rounded-md bg-primary/80" /></span>
      </span>
    </span>
  );
}

const setOrder: ThemeSet[] = ["shanshui", "ins", "nature"];

/** The photographs behind a theme set, for light and dark separately: the
 * set's own, any from the library, or one the person uploads. */
function PhotoPicker({ prefs, update }: { prefs: Preferences; update: Patch }) {
  const { t, language } = useI18n();
  const { theme } = useTheme();
  const { toast } = useToast();
  const en = language === "en-US";
  const [mode, setMode] = useState<"light" | "dark">(theme === "dark" ? "dark" : "light");
  const [uploaded, setUploaded] = useState<Uploaded[]>([]);
  const [busy, setBusy] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const key = mode === "dark" ? "photoDark" : "photo";
  const current = prefs[key];
  const set = prefs.backdrop as ThemeSet;
  const own = setPhotos[set][mode === "dark" ? 1 : 0];
  const shown = photosFor(prefs)?.[mode === "dark" ? 1 : 0] || own;

  useEffect(() => {
    let live = true;
    fetch("/backdrop-photos/", { credentials: "same-origin", cache: "no-store" })
      .then((response) => (response.ok ? response.json() : null))
      .then((data: { photos?: Uploaded[] } | null) => { if (live && data?.photos) setUploaded(data.photos); })
      .catch(() => undefined);
    return () => { live = false; };
  }, []);

  const upload = async (file: File) => {
    if (file.size > 6 << 20) {
      toast(t("settingsBackdrops.photoTooLarge"), t("settingsBackdrops.pickAPhotoOf"));
      return;
    }
    setBusy(true);
    try {
      const response = await fetch("/backdrop-photos/", { method: "POST", credentials: "same-origin", body: file, headers: { "Content-Type": file.type || "application/octet-stream" } });
      const data = (await response.json().catch(() => ({}))) as { photo?: Uploaded; message?: string; error?: string };
      if (!response.ok || !data.photo) throw new Error(data.message || data.error || t("settingsBackdrops.uploadFailed"));
      setUploaded((list) => [data.photo as Uploaded, ...list.filter((item) => item.id !== data.photo?.id)]);
      update({ [key]: `custom-${data.photo.id}` });
    } catch (error) {
      toast(t("settingsBackdrops.uploadFailed"), error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
      if (input.current) input.current.value = "";
    }
  };

  const remove = async (id: string) => {
    const response = await fetch(`/backdrop-photos/${id}`, { method: "DELETE", credentials: "same-origin" }).catch(() => null);
    if (!response?.ok) {
      toast(t("settingsBackdrops.couldNotRemove"), t("settingsBackdrops.tryAgainInA"));
      return;
    }
    setUploaded((list) => list.filter((item) => item.id !== id));
    const patch: Partial<Preferences> = {};
    if (prefs.photo === `custom-${id}`) patch.photo = "";
    if (prefs.photoDark === `custom-${id}`) patch.photoDark = "";
    if (Object.keys(patch).length) update(patch);
  };

  const tile = (value: string, url: string, label: string, extra?: React.ReactNode) => {
    const selected = current === value || (!current && value === "");
    return (
      <div key={value || "own"} className="group relative">
        <PlainButton type="button" role="radio" aria-checked={selected} title={label} onClick={() => update({ [key]: value })} className={`block w-full overflow-hidden rounded-lg border text-left transition-shadow ${selected ? "border-primary ring-2 ring-primary/40" : "hover:shadow-elev2"}`}>
          <img src={url} alt="" loading="lazy" className="aspect-[16/10] w-full object-cover" />
          <span className="flex items-center gap-1 truncate px-2 py-1 text-xs">{label}{selected && <CheckCircle2 className="h-3 w-3 shrink-0 text-primary" />}</span>
        </PlainButton>
        {extra}
      </div>
    );
  };

  const groupLabel = (name: ThemeSet) => (en ? backdrops[name].label[1] : backdrops[name].label[0]);
  return (
    <div className="space-y-3 rounded-xl border bg-muted/30 p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <p className="text-sm font-medium">{t("settingsBackdrops.backgroundPhoto")}</p>
          <p className="text-xs text-muted-foreground">{t("settingsBackdrops.oneForLightMode")}</p>
        </div>
        <div role="radiogroup" aria-label={t("settingsBackdrops.chooseFor")} className="flex gap-1 rounded-lg bg-muted p-1 text-xs">
          {(["light", "dark"] as const).map((value) => (
            <PlainButton key={value} type="button" role="radio" aria-checked={mode === value} onClick={() => setMode(value)} className={`flex items-center gap-1 rounded-md px-2.5 py-1 font-medium ${mode === value ? "bg-card shadow-elev1" : "text-muted-foreground"}`}>
              {value === "light" ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}{value === "light" ? t("settingsBackdrops.lightMode") : t("settingsBackdrops.darkMode")}
            </PlainButton>
          ))}
        </div>
      </div>
      <div className="flex items-center gap-3 text-xs text-muted-foreground">
        <img src={photoURL(shown, true)} alt="" className="h-12 w-20 rounded-md object-cover" />
        <span>{t("settingsBackdrops.currentPhoto", { mode: mode === "dark" ? t("settingsBackdrops.dark") : t("settingsBackdrops.light") })}<b className="text-foreground">{shown in backdropPhotos ? (en ? backdropPhotos[shown].label[1] : backdropPhotos[shown].label[0]) : t("settingsBackdrops.myUpload")}</b>{!current && t("settingsBackdrops.theSetSOwn")}</span>
      </div>
      <div role="radiogroup" aria-label={t("settingsBackdrops.backgroundPhoto")} className="space-y-3">
        <div>
          <div className="mb-1.5 flex items-center justify-between">
            <p className="text-xs font-medium">{t("settingsBackdrops.myUploads")}</p>
            <Input ref={input} type="file" accept=".jpg,.jpeg,.png,.webp,.avif" className="hidden" onChange={(event) => { const file = event.target.files?.[0]; if (file) void upload(file); }} />
            <PlainButton type="button" disabled={busy} onClick={() => input.current?.click()} className="flex items-center gap-1 text-xs font-medium text-primary hover:underline disabled:opacity-50">
              {busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <ImagePlus className="h-3.5 w-3.5" />}{t("settingsBackdrops.uploadAPhoto")}
            </PlainButton>
          </div>
          {uploaded.length ? (
            <div className="grid grid-cols-3 gap-2 sm:grid-cols-4 xl:grid-cols-6">
              {uploaded.map((item) => tile(`custom-${item.id}`, item.url, t("settingsBackdrops.myPhoto"), (
                <PlainButton type="button" aria-label={t("settingsBackdrops.removeThisPhoto")} onClick={() => void remove(item.id)} className="absolute right-1 top-1 hidden rounded-md bg-background/90 p-1 text-destructive shadow group-hover:block focus:block"><Trash2 className="h-3.5 w-3.5" /></PlainButton>
              )))}
            </div>
          ) : (
            <p className="text-xs text-muted-foreground">{t("settingsBackdrops.jpegPngWebpOr")}</p>
          )}
        </div>
        <div className="grid grid-cols-3 gap-2 sm:grid-cols-4 xl:grid-cols-6">{tile("", photoURL(own, true), t("settingsBackdrops.setSOwn"))}</div>
        {setOrder.map((name) => (["light", "dark"] as const).map((tone) => {
          const ids = Object.keys(backdropPhotos).filter((id) => backdropPhotos[id].set === name && backdropPhotos[id].tone === tone);
          return (
            <div key={name + tone}>
              <p className="mb-1.5 text-xs font-medium">{groupLabel(name)} · {tone === "light" ? t("settingsBackdrops.bright") : t("settingsBackdrops.dark2")}</p>
              <div className="grid grid-cols-3 gap-2 sm:grid-cols-4 xl:grid-cols-6">
                {ids.map((id) => tile(id, photoURL(id, true), en ? backdropPhotos[id].label[1] : backdropPhotos[id].label[0]))}
              </div>
            </div>
          );
        }))}
        <p className="text-micro text-muted-foreground">{t("settingsBackdrops.photosFromUnsplashUsed")}</p>
      </div>
    </div>
  );
}

/** Theme sets first (a whole look with a photograph), then the backdrops
 * that sit behind the chosen palette. */
export function BackdropGallery({ prefs, update }: { prefs: Preferences; update: Patch }) {
  const { t, language } = useI18n();
  const { theme } = useTheme();
  const en = language === "en-US";
  const value = prefs.backdrop;
  const pick = (name: BackdropName | "", text: string, description?: string) => {
    const set = name && backdrops[name].kind === "style" ? (name as ThemeSet) : null;
    const photos = set ? photosFor({ backdrop: set, photo: value === set ? prefs.photo : "", photoDark: value === set ? prefs.photoDark : "" }) : null;
    return (
      <PlainButton key={name || "none"} type="button" role="radio" aria-checked={value === name} onClick={() => update({ backdrop: name })} className={`overflow-hidden rounded-xl border text-left transition-shadow ${value === name ? "border-primary ring-2 ring-primary/30" : "hover:shadow-elev2"}`}>
        <BackdropSample name={name} photo={photos ? photos[theme === "dark" ? 1 : 0] : undefined} tall={!!set} />
        <span className="block border-t px-3 py-1.5">
          <span className="flex items-center gap-1.5 text-sm font-medium">{text}{value === name && <CheckCircle2 className="h-3.5 w-3.5 text-primary" />}</span>
          {description && <span className="mt-0.5 block text-xs leading-relaxed text-muted-foreground">{description}</span>}
        </span>
      </PlainButton>
    );
  };
  const kinds = Object.keys(backdropKinds) as BackdropKind[];
  const label = (name: BackdropName) => (en ? backdrops[name].label[1] : backdrops[name].label[0]);
  const describe = (name: BackdropName) => backdrops[name].description?.[en ? 1 : 0];
  return (
    <div className="space-y-3 border-t pt-4">
      <div>
        <p className="text-sm font-medium">{t("settingsBackdrops.themeSetsAndBackdrops")}</p>
        <p className="text-xs text-muted-foreground">{t("settingsBackdrops.aThemeSetIs")}</p>
      </div>
      <div role="radiogroup" aria-label={t("settingsBackdrops.themeSetsAndBackdrops")} className="space-y-3">
        {kinds.map((kind) => (
          <div key={kind}>
            <p className="mb-1.5 text-xs text-muted-foreground"><span className="font-medium text-foreground">{en ? backdropKinds[kind].label[1] : backdropKinds[kind].label[0]}</span> · {en ? backdropKinds[kind].description[1] : backdropKinds[kind].description[0]}</p>
            <div className={`grid gap-3 sm:grid-cols-2 ${kind === "style" ? "xl:grid-cols-3" : "xl:grid-cols-4"}`}>
              {(Object.keys(backdrops) as BackdropName[]).filter((name) => backdrops[name].kind === kind).map((name) => pick(name, label(name), describe(name)))}
            </div>
            {kind === "style" && value && backdrops[value].kind === "style" && <div className="mt-3"><PhotoPicker prefs={prefs} update={update} /></div>}
          </div>
        ))}
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">{pick("", t("settingsBackdrops.plainNoBackdrop"))}</div>
      </div>
    </div>
  );
}
