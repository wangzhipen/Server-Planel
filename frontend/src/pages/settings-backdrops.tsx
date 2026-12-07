import { useEffect, useRef, useState, type CSSProperties } from "react";
import { CheckCircle2, ImagePlus, Loader2, Moon, Sun, Trash2 } from "lucide-react";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { photosFor, photoURL, setPhotos, type BackdropKind, type BackdropName, type Preferences, type ThemeSet } from "@/lib/preferences";
import { backdropKinds, backdropPhotos, backdrops } from "@/lib/preferences-catalog";
import { useTheme } from "@/themes/theme-provider";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";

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
  const { tx, language } = useI18n();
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
      toast(tx("照片太大", "Photo too large"), tx("请选择 6 MB 以内的照片。", "Pick a photo of 6 MB or less."));
      return;
    }
    setBusy(true);
    try {
      const response = await fetch("/backdrop-photos/", { method: "POST", credentials: "same-origin", body: file, headers: { "Content-Type": file.type || "application/octet-stream" } });
      const data = (await response.json().catch(() => ({}))) as { photo?: Uploaded; message?: string; error?: string };
      if (!response.ok || !data.photo) throw new Error(data.message || data.error || tx("上传失败", "Upload failed"));
      setUploaded((list) => [data.photo as Uploaded, ...list.filter((item) => item.id !== data.photo?.id)]);
      update({ [key]: `custom-${data.photo.id}` });
    } catch (error) {
      toast(tx("上传失败", "Upload failed"), error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
      if (input.current) input.current.value = "";
    }
  };

  const remove = async (id: string) => {
    const response = await fetch(`/backdrop-photos/${id}`, { method: "DELETE", credentials: "same-origin" }).catch(() => null);
    if (!response?.ok) {
      toast(tx("删除失败", "Could not remove"), tx("请稍后重试。", "Try again in a moment."));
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
          <p className="text-sm font-medium">{tx("背景照片", "Background photo")}</p>
          <p className="text-xs text-muted-foreground">{tx("浅色和深色模式各用一张，任何照片都能配任何套装；也可以上传自己的照片。", "One for light mode and one for dark; any photo goes with any set, or upload your own.")}</p>
        </div>
        <div role="radiogroup" aria-label={tx("为哪种模式选择", "Choose for")} className="flex gap-1 rounded-lg bg-muted p-1 text-xs">
          {(["light", "dark"] as const).map((value) => (
            <PlainButton key={value} type="button" role="radio" aria-checked={mode === value} onClick={() => setMode(value)} className={`flex items-center gap-1 rounded-md px-2.5 py-1 font-medium ${mode === value ? "bg-card shadow-elev1" : "text-muted-foreground"}`}>
              {value === "light" ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}{value === "light" ? tx("浅色模式", "Light mode") : tx("深色模式", "Dark mode")}
            </PlainButton>
          ))}
        </div>
      </div>
      <div className="flex items-center gap-3 text-xs text-muted-foreground">
        <img src={photoURL(shown, true)} alt="" className="h-12 w-20 rounded-md object-cover" />
        <span>{tx("当前{mode}背景：", "Current {mode} photo: ", { mode: mode === "dark" ? tx("深色", "dark") : tx("浅色", "light") })}<b className="text-foreground">{shown in backdropPhotos ? (en ? backdropPhotos[shown].label[1] : backdropPhotos[shown].label[0]) : tx("我上传的照片", "My upload")}</b>{!current && tx("（套装默认）", " (the set's own)")}</span>
      </div>
      <div role="radiogroup" aria-label={tx("背景照片", "Background photo")} className="space-y-3">
        <div>
          <div className="mb-1.5 flex items-center justify-between">
            <p className="text-xs font-medium">{tx("我上传的", "My uploads")}</p>
            <Input ref={input} type="file" accept=".jpg,.jpeg,.png,.webp,.avif" className="hidden" onChange={(event) => { const file = event.target.files?.[0]; if (file) void upload(file); }} />
            <PlainButton type="button" disabled={busy} onClick={() => input.current?.click()} className="flex items-center gap-1 text-xs font-medium text-primary hover:underline disabled:opacity-50">
              {busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <ImagePlus className="h-3.5 w-3.5" />}{tx("上传照片", "Upload a photo")}
            </PlainButton>
          </div>
          {uploaded.length ? (
            <div className="grid grid-cols-3 gap-2 sm:grid-cols-4 xl:grid-cols-6">
              {uploaded.map((item) => tile(`custom-${item.id}`, item.url, tx("我的照片", "My photo"), (
                <PlainButton type="button" aria-label={tx("删除这张照片", "Remove this photo")} onClick={() => void remove(item.id)} className="absolute right-1 top-1 hidden rounded-md bg-background/90 p-1 text-destructive shadow group-hover:block focus:block"><Trash2 className="h-3.5 w-3.5" /></PlainButton>
              )))}
            </div>
          ) : (
            <p className="text-xs text-muted-foreground">{tx("JPEG、PNG、WebP 或 AVIF，6 MB 以内，建议横图 1920 像素宽。照片存在面板上，登录页和客户端也会用它。", "JPEG, PNG, WebP or AVIF up to 6 MB; a landscape photo 1920 pixels wide works best. It is kept on the panel so the sign-in page and the client show it too.")}</p>
          )}
        </div>
        <div className="grid grid-cols-3 gap-2 sm:grid-cols-4 xl:grid-cols-6">{tile("", photoURL(own, true), tx("套装默认", "Set's own"))}</div>
        {setOrder.map((name) => (["light", "dark"] as const).map((tone) => {
          const ids = Object.keys(backdropPhotos).filter((id) => backdropPhotos[id].set === name && backdropPhotos[id].tone === tone);
          return (
            <div key={name + tone}>
              <p className="mb-1.5 text-xs font-medium">{groupLabel(name)} · {tone === "light" ? tx("明亮", "Bright") : tx("暗调", "Dark")}</p>
              <div className="grid grid-cols-3 gap-2 sm:grid-cols-4 xl:grid-cols-6">
                {ids.map((id) => tile(id, photoURL(id, true), en ? backdropPhotos[id].label[1] : backdropPhotos[id].label[0]))}
              </div>
            </div>
          );
        }))}
        <p className="text-micro text-muted-foreground">{tx("照片来自 Unsplash，按 Unsplash 许可免费使用。", "Photos from Unsplash, used under the Unsplash License.")}</p>
      </div>
    </div>
  );
}

/** Theme sets first (a whole look with a photograph), then the backdrops
 * that sit behind the chosen palette. */
export function BackdropGallery({ prefs, update }: { prefs: Preferences; update: Patch }) {
  const { tx, language } = useI18n();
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
        <p className="text-sm font-medium">{tx("主题套装与背景", "Theme sets and backdrops")}</p>
        <p className="text-xs text-muted-foreground">{tx("主题套装是整套换装：摄影背景、配色、标题字体和卡片样式一起变，选中后上面的配色不生效。其余背景铺在所选配色后面。全局生效：面板所有页面、登录页和客户端。只对这台浏览器（客户端）生效。", "A theme set is a whole look: a photograph, colours, heading font and card style change together, and the palette above steps aside. The other backdrops sit behind the chosen palette. They apply everywhere: every page, the sign-in page and the client. This browser (or client) only.")}</p>
      </div>
      <div role="radiogroup" aria-label={tx("主题套装与背景", "Theme sets and backdrops")} className="space-y-3">
        {kinds.map((kind) => (
          <div key={kind}>
            <p className="mb-1.5 text-xs text-muted-foreground"><span className="font-medium text-foreground">{en ? backdropKinds[kind].label[1] : backdropKinds[kind].label[0]}</span> · {en ? backdropKinds[kind].description[1] : backdropKinds[kind].description[0]}</p>
            <div className={`grid gap-3 sm:grid-cols-2 ${kind === "style" ? "xl:grid-cols-3" : "xl:grid-cols-4"}`}>
              {(Object.keys(backdrops) as BackdropName[]).filter((name) => backdrops[name].kind === kind).map((name) => pick(name, label(name), describe(name)))}
            </div>
            {kind === "style" && value && backdrops[value].kind === "style" && <div className="mt-3"><PhotoPicker prefs={prefs} update={update} /></div>}
          </div>
        ))}
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">{pick("", tx("纯色（不用背景）", "Plain (no backdrop)"))}</div>
      </div>
    </div>
  );
}
