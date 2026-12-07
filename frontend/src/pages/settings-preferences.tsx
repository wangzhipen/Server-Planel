import { LoadingState } from "@/components/ui/states";
import { uiLocale } from "@/lib/formatters";
import { useEffect, useState } from "react";
import { Bell, CheckCircle2, ExternalLink, Loader2, LogIn, MonitorCog, Palette, RotateCcw, Save, SquareTerminal, Timer } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { errorMessage, responseError } from "@/errors";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { BackdropGallery } from "@/pages/settings-backdrops";
import { defaultPreferences, inQuietHours, panelPalette, setPanelPalette, usePreferences, type AccentName, type AIAnswerStyle, type PaletteName, type Preferences } from "@/lib/preferences";
import { accents, aiAnswerStyles, palettes } from "@/lib/preferences-catalog";
import { useTheme } from "@/themes/theme-provider";
import { defaultTerminalPrefs, loadTerminalPrefs, saveTerminalPrefs, terminalFonts, terminalThemes, type TerminalPrefs } from "@/lib/terminal-prefs";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Slider } from "@/components/ui/slider";
import { Textarea } from "@/components/ui/textarea";
import { Field } from "@/components/ui/field";
import { pathShown, usePanelModules } from "@/lib/panel-modules";
import "@/i18n/pages/usability-fixes";
import "@/i18n/pages/settings-preferences";

const field = "h-10 w-full rounded-md border bg-background px-3 text-sm";

function Toggle({ checked, onChange, label, hint, disabled }: { checked: boolean; onChange: (value: boolean) => void; label: string; hint?: string; disabled?: boolean }) {
  return (
    <label className={`flex items-start gap-3 rounded-lg border p-3 text-sm ${disabled ? "opacity-60" : "cursor-pointer hover:bg-muted/40"}`}>
      <Checkbox className="mt-0.5 h-4 w-4 accent-[hsl(var(--primary))]" checked={checked} disabled={disabled} onChange={(event) => onChange(event.target.checked)} />
      <span className="space-y-0.5"><span className="block font-medium">{label}</span>{hint && <span className="block text-xs text-muted-foreground">{hint}</span>}</span>
    </label>
  );
}

function Segmented<T extends string>({ value, options, onChange, label }: { value: T; options: Array<[T, string]>; onChange: (value: T) => void; label: string }) {
  return (
    <div className="space-y-1 text-sm">
      <span className="text-muted-foreground">{label}</span>
      <div role="radiogroup" aria-label={label} className="flex gap-1 rounded-lg bg-muted p-1">
        {options.map(([key, text]) => (
          <PlainButton key={key} type="button" role="radio" aria-checked={value === key} onClick={() => onChange(key)} className={`h-8 flex-1 rounded-md px-2 text-xs font-medium ${value === key ? "bg-background text-foreground shadow-sm" : "text-muted-foreground hover:text-foreground"}`}>{text}</PlainButton>
        ))}
      </div>
    </div>
  );
}

const browserOnly = (tx: (zh: string, en: string) => string) => tx("仅对当前浏览器（或桌面客户端）生效，点「保存」后应用。", "This browser (or desktop client) only; applies when saved.");

/** The end of a settings card: says whether there is anything unsaved and saves it. */
export function SaveBar({ dirty, busy = false, onSave, onReset, label }: { dirty: boolean; busy?: boolean; onSave: () => void; onReset?: () => void; label?: string }) {
  const { t } = useI18n();
  return (
    <div className="flex flex-wrap items-center justify-end gap-2 border-t pt-4">
      <span role="status" className={`mr-auto text-xs ${dirty ? "font-medium text-warning" : "text-muted-foreground"}`}>{dirty ? t("settingsPreferences.unsavedChanges") : t("settingsPreferences.allChangesSaved")}</span>
      {onReset && <Button type="button" variant="outline" size="sm" disabled={!dirty || busy} onClick={onReset}><RotateCcw className="h-4 w-4" />{t("settingsPreferences.discard")}</Button>}
      <Button type="button" size="sm" disabled={!dirty || busy} onClick={onSave}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}{label || t("settingsPreferences.save")}</Button>
    </div>
  );
}

/**
 * Edits to the browser's preferences, held until saved. Only the keys a card
 * changed are written, so saving one card never undoes another card's edits.
 */
function usePreferenceDraft() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [prefs, update] = usePreferences();
  const [changes, setChanges] = useState<Partial<Preferences>>({});
  const draft = { ...prefs, ...changes } as Preferences;
  const pending = (Object.keys(changes) as Array<keyof Preferences>).filter((key) => changes[key] !== prefs[key]);
  const set = (patch: Partial<Preferences>) => setChanges((current) => ({ ...current, ...patch }));
  const save = () => {
    update(Object.fromEntries(pending.map((key) => [key, changes[key]])) as Partial<Preferences>);
    setChanges({});
    toast(t("settingsPreferences.saved"));
  };
  return { draft, set, dirty: pending.length > 0, save, reset: () => setChanges({}) };
}

/** Settings → General: what opens after sign-in and how times are shown. */
export function GeneralPreferences() {
  const { t, tx } = useI18n();
  const { draft: prefs, set: update, dirty, save, reset } = usePreferenceDraft();
  const { modules } = usePanelModules();
  const pages = ([
    ["", t("settingsPreferences.hostsDefault")], ["/", t("settingsPreferences.dashboard")], ["/monitor", t("settingsPreferences.monitoring")], ["/websites", t("settingsPreferences.websites")],
    ["/docker", "Docker"], ["/k8s", "Kubernetes"], ["/software", t("settingsPreferences.software")], ["/security", t("settingsPreferences.security")], ["/tasks", t("settingsPreferences.tasks")], ["/ai", t("settingsPreferences.aiAssistant")],
  // Optional modules that are turned off are not offered (unless already chosen).
  ] as Array<[string, string]>).filter(([value]) => value === prefs.landing || pathShown(value || "/", modules));
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><MonitorCog className="h-4 w-4" />{t("settingsPreferences.interface")}</CardTitle>
        <CardDescription>{browserOnly(tx)}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-4 md:grid-cols-2">
        <Field label={t("settingsPreferences.afterSignInOpen")}><Select className={`${field}`} value={prefs.landing} onChange={(event) => update({ landing: event.target.value })}>{pages.map(([value, label]) => <option key={value} value={value}>{label}</option>)}</Select></Field>
        <div className="space-y-1 text-sm">
          <span className="text-muted-foreground">{t("settingsPreferences.timeFormatPreview")}</span>
          <p className="flex h-10 items-center rounded-md border bg-muted/30 px-3 font-mono text-sm">{formatTimestamp(new Date().toISOString())}</p>
        </div>
        <Toggle checked={prefs.hour12} onChange={(value) => update({ hour12: value })} label={t("settingsPreferences.n12HourClock")} hint={t("settingsPreferences.off24HourClock")} />
        <Toggle checked={prefs.showSeconds} onChange={(value) => update({ showSeconds: value })} label={t("settingsPreferences.showSeconds")} hint={t("settingsPreferences.inLogsTasksAudit")} />
        <div className="md:col-span-2"><SaveBar dirty={dirty} onSave={save} onReset={reset} /></div>
      </CardContent>
    </Card>
  );
}

/** Settings → Appearance: the panel theme (colours, surfaces and corners). */
export function ThemePicker({ isAdmin }: { isAdmin: boolean }) {
  const { t, language } = useI18n();
  const { toast } = useToast();
  const { theme } = useTheme();
  const { draft: prefs, set: update, dirty, save, reset } = usePreferenceDraft();
  const [busy, setBusy] = useState(false);
  const [panelDefault, setPanelDefault] = useState<PaletteName>(() => panelPalette());
  const en = language === "en-US";
  const label = (name: PaletteName) => (en ? palettes[name].label[1] : palettes[name].label[0]);
  const makeDefault = async (name: PaletteName) => {
    setBusy(true);
    try {
      const current = await v8Api.call<{ success?: boolean; login?: Record<string, unknown> }>("GET", "/api/v8/settings/login-page");
      if (!current.success) throw responseError(current, t);
      const saved = await v8Api.call<{ success?: boolean }>("PUT", "/api/v8/settings/login-page", { login: { ...(current.login || {}), theme: name === "stone" ? "" : name } });
      if (!saved.success) throw responseError(saved, t);
      setPanelPalette(name);
      setPanelDefault(name);
      toast(t("settingsPreferences.setAsThePanel"), t("settingsPreferences.everyoneWithoutATheme", { name: label(name) }));
    } catch (error) {
      toast(t("settingsPreferences.saveFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  const active = prefs.palette || panelDefault;
  const customised = Boolean(prefs.palette || prefs.backdrop || prefs.photo || prefs.photoDark) || prefs.accent !== "auto" || panelDefault !== "stone";
  const [open, setOpen] = useState(customised);
  const backToDefault = () => update({ palette: "", accent: "auto", backdrop: "", photo: "", photoDark: "" });
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Palette className="h-4 w-4" />{t("settingsPreferences.personalisationExperimental")}</CardTitle>
        <CardDescription>{t("settingsPreferences.theDefaultLookIs")} {isAdmin ? t("settingsPreferences.administratorsCanMakeOne") : ""}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" aria-expanded={open} onClick={() => setOpen((value) => !value)}>{open ? t("settingsPreferences.hide") : t("settingsPreferences.showExperimentalOptions")}</Button>
          {customised && <Button variant="ghost" size="sm" onClick={backToDefault}><RotateCcw className="h-4 w-4" />{t("settingsPreferences.backToTheDefault")}</Button>}
        </div>
        {open && <>
        <div role="radiogroup" aria-label={t("settingsPreferences.panelTheme")} className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          {(Object.keys(palettes) as PaletteName[]).map((name) => {
            const [page, card, accent, ink] = theme === "dark" ? palettes[name].dark : palettes[name].light;
            const selected = active === name;
            return (
              <div key={name} className={`overflow-hidden rounded-xl border transition-shadow ${selected ? "border-primary ring-2 ring-primary/30" : "hover:shadow-elev2"}`}>
                <PlainButton type="button" role="radio" aria-checked={selected} onClick={() => update({ palette: name })} className="block w-full text-left">
                  <span className="flex h-24 gap-2 p-2.5" style={{ background: page }} aria-hidden>
                    <span className="flex w-8 flex-col items-center gap-1.5 rounded-md py-2" style={{ background: card }}>
                      <span className="h-3 w-3 rounded" style={{ background: accent }} />
                      <span className="h-1.5 w-4 rounded-full opacity-40" style={{ background: ink }} />
                      <span className="h-1.5 w-4 rounded-full opacity-25" style={{ background: ink }} />
                    </span>
                    <span className="flex flex-1 flex-col gap-1.5 rounded-md p-2" style={{ background: card, borderRadius: name === "graphite" ? 4 : name === "sakura" ? 12 : 8 }}>
                      <span className="h-2 w-2/3 rounded-full opacity-70" style={{ background: ink }} />
                      <span className="h-1.5 w-full rounded-full opacity-20" style={{ background: ink }} />
                      <span className="h-1.5 w-4/5 rounded-full opacity-20" style={{ background: ink }} />
                      <span className="mt-auto h-4 w-12 rounded" style={{ background: accent }} />
                    </span>
                  </span>
                  <span className="block border-t px-3 py-2">
                    <span className="flex items-center gap-1.5 text-sm font-medium">{label(name)}{selected && <CheckCircle2 className="h-3.5 w-3.5 text-primary" />}{panelDefault === name && <span className="ml-auto rounded bg-muted px-1.5 py-0.5 text-micro font-normal text-muted-foreground">{t("settingsPreferences.panelDefault")}</span>}</span>
                    <span className="mt-0.5 block text-xs leading-relaxed text-muted-foreground">{en ? palettes[name].description[1] : palettes[name].description[0]}</span>
                  </span>
                </PlainButton>
                {isAdmin && panelDefault !== name && <div className="border-t px-3 py-1.5"><PlainButton type="button" disabled={busy} onClick={() => void makeDefault(name)} className="text-xs font-medium text-primary hover:underline disabled:opacity-50">{t("settingsPreferences.makePanelDefault")}</PlainButton></div>}
              </div>
            );
          })}
        </div>
        <Toggle checked={!prefs.palette} onChange={(value) => update({ palette: value ? "" : active })} label={t("settingsPreferences.followThePanelDefault")} hint={t("settingsPreferences.panelDefaultOffThis", { name: label(panelDefault) })} />
        <div className="space-y-2 text-sm">
          <span className="text-muted-foreground">{t("settingsPreferences.accentColour")}</span>
          <div role="radiogroup" aria-label={t("settingsPreferences.accentColour")} className="flex flex-wrap gap-2">
            <PlainButton type="button" role="radio" aria-checked={prefs.accent === "auto"} onClick={() => update({ accent: "auto" })} className={`flex items-center gap-2 rounded-full border px-3 py-1.5 text-xs font-medium ${prefs.accent === "auto" ? "border-primary ring-2 ring-primary/30" : "hover:bg-muted"}`}>
              <span className="h-4 w-4 rounded-full bg-primary" />{t("settingsPreferences.fromTheTheme")}
            </PlainButton>
            {(Object.keys(accents) as AccentName[]).map((key) => (
              <PlainButton key={key} type="button" role="radio" aria-checked={prefs.accent === key} onClick={() => update({ accent: key })} className={`flex items-center gap-2 rounded-full border px-3 py-1.5 text-xs font-medium ${prefs.accent === key ? "border-primary ring-2 ring-primary/30" : "hover:bg-muted"}`}>
                <span className="h-4 w-4 rounded-full" style={{ background: accents[key].swatch }} />{en ? accents[key].label[1] : accents[key].label[0]}
              </PlainButton>
            ))}
          </div>
        </div>
        <BackdropGallery prefs={prefs} update={update} />
        </>}
        <SaveBar dirty={dirty} onSave={save} onReset={reset} />
      </CardContent>
    </Card>
  );
}


/** Settings → Appearance: text size, density, AI answers and motion. */
export function AppearancePreferences() {
  const { t, tx, language } = useI18n();
  const { draft: prefs, set: update, dirty, save, reset } = usePreferenceDraft();
  const en = language === "en-US";
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><MonitorCog className="h-4 w-4" />{t("settingsPreferences.display")}</CardTitle>
        <CardDescription>{t("settingsPreferences.textSizeDensityAi")} {browserOnly(tx)}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        <div className="grid gap-4 md:grid-cols-2">
          <Segmented label={t("settingsPreferences.textSize")} value={prefs.fontScale} onChange={(value) => update({ fontScale: value })} options={[["sm", t("settingsPreferences.small")], ["md", t("settingsPreferences.standard")], ["lg", t("settingsPreferences.large")]]} />
          <Segmented label={t("settingsPreferences.density")} value={prefs.density} onChange={(value) => update({ density: value })} options={[["compact", t("settingsPreferences.compact")], ["comfortable", t("settingsPreferences.comfortable")], ["spacious", t("settingsPreferences.spacious")]]} />
        </div>
        <div className="space-y-2 text-sm">
          <span className="text-muted-foreground">{t("settingsPreferences.aiAnswerStyle")}</span>
          <div role="radiogroup" aria-label={t("settingsPreferences.aiAnswerStyle")} className="grid gap-2 sm:grid-cols-2 xl:grid-cols-4">
            {(Object.keys(aiAnswerStyles) as AIAnswerStyle[]).map((key) => (
              <PlainButton key={key} type="button" role="radio" aria-checked={prefs.aiAnswer === key} onClick={() => update({ aiAnswer: key })} className={`rounded-xl border p-2.5 text-left transition-shadow ${prefs.aiAnswer === key ? "border-primary ring-2 ring-primary/30" : "hover:shadow-elev2"}`}>
                <span data-style={key} className="ai-answer block text-xs leading-5">{t("settingsPreferences.nginxIsRunningNo")}</span>
                <span className="mt-2 flex items-center gap-1.5 font-medium">{en ? aiAnswerStyles[key].label[1] : aiAnswerStyles[key].label[0]}{prefs.aiAnswer === key && <CheckCircle2 className="h-3.5 w-3.5 text-primary" />}</span>
                <span className="block text-xs text-muted-foreground">{en ? aiAnswerStyles[key].description[1] : aiAnswerStyles[key].description[0]}</span>
              </PlainButton>
            ))}
          </div>
        </div>
        <Toggle checked={prefs.reduceMotion} onChange={(value) => update({ reduceMotion: value })} label={t("settingsPreferences.reduceMotion")} hint={t("settingsPreferences.turnsOffTransitionsAnd")} />
        <div className="flex justify-end"><Button variant="ghost" size="sm" onClick={() => update({ aiAnswer: defaultPreferences.aiAnswer, fontScale: defaultPreferences.fontScale, density: defaultPreferences.density, reduceMotion: false })}><RotateCcw className="h-4 w-4" />{t("settingsPreferences.fillInDefaults")}</Button></div>
        <SaveBar dirty={dirty} onSave={save} onReset={reset} />
      </CardContent>
    </Card>
  );
}

/** Settings → Terminal: the same preferences as the terminal's own panel, and more. */
export function TerminalPreferences() {
  const { t, tx, language } = useI18n();
  const { toast } = useToast();
  const [saved, setSaved] = useState<TerminalPrefs>(() => loadTerminalPrefs());
  const [prefs, setPrefs] = useState<TerminalPrefs>(saved);
  const update = (patch: Partial<TerminalPrefs>) => setPrefs((current) => ({ ...current, ...patch }));
  const dirty = JSON.stringify(prefs) !== JSON.stringify(saved);
  const save = () => { saveTerminalPrefs(prefs); setSaved(prefs); toast(t("settingsPreferences.savedOpenTerminalsUpdate")); };
  const theme = terminalThemes[prefs.theme] || terminalThemes.stone;
  const palette = theme.theme;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><SquareTerminal className="h-4 w-4" />{t("settingsPreferences.terminal")}</CardTitle>
        <CardDescription>{t("settingsPreferences.fontColoursCursorAnd")} {browserOnly(tx)}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        <div className="rounded-lg border p-4 font-mono text-body-sm" style={{ background: theme.background, color: palette.foreground, fontFamily: terminalFonts[prefs.font]?.family, fontSize: prefs.fontSize, lineHeight: prefs.lineHeight }} aria-label={t("settingsPreferences.preview")}>
          <div><span style={{ color: palette.green }}>root@web01</span>:<span style={{ color: palette.blue }}>~</span># systemctl status nginx</div>
          <div><span style={{ color: palette.green }}>●</span> nginx.service - A high performance web server</div>
          <div>   Active: <span style={{ color: palette.green }}>active (running)</span> <span style={{ color: palette.yellow }}>since 08:00</span></div>
          <div><span style={{ color: palette.red }}>error</span> {t("settingsPreferences.cjkAlignment")} ABC123 <span style={{ background: palette.cursor, color: palette.cursorAccent }}>{prefs.cursorStyle === "block" ? " " : ""}</span>{prefs.cursorStyle !== "block" && <span style={{ borderLeft: prefs.cursorStyle === "bar" ? `2px solid ${palette.cursor}` : undefined, borderBottom: prefs.cursorStyle === "underline" ? `2px solid ${palette.cursor}` : undefined }}>&nbsp;</span>}</div>
        </div>
        <div className="grid gap-4 md:grid-cols-3">
          <Field label={t("settingsPreferences.theme")}><Select className={`${field}`} value={prefs.theme} onChange={(event) => update({ theme: event.target.value })}>{Object.entries(terminalThemes).map(([key, value]) => <option key={key} value={key}>{language === "en-US" ? value.label[1] : value.label[0]}</option>)}</Select></Field>
          <Field label={t("settingsPreferences.font")}><Select className={`${field}`} value={prefs.font} onChange={(event) => update({ font: event.target.value })}>{Object.entries(terminalFonts).map(([key, value]) => <option key={key} value={key}>{language === "en-US" ? value.label[1] : value.label[0]}</option>)}</Select></Field>
          <Segmented label={t("settingsPreferences.cursor")} value={prefs.cursorStyle} onChange={(value) => update({ cursorStyle: value })} options={[["block", t("settingsPreferences.block")], ["bar", t("settingsPreferences.bar")], ["underline", t("settingsPreferences.underline")]]} />
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("settingsPreferences.fontSizePx", { n: prefs.fontSize })}</span><Slider min={9} max={28} value={prefs.fontSize} onChange={(event) => update({ fontSize: Number(event.target.value) })} className="h-10 w-full" /></label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("settingsPreferences.lineHeight", { n: prefs.lineHeight.toFixed(1) })}</span><Slider min={1} max={1.8} step={0.1} value={prefs.lineHeight} onChange={(event) => update({ lineHeight: Number(event.target.value) })} className="h-10 w-full" /></label>
          <Field label={t("settingsPreferences.scrollbackLines")}><Select className={`${field}`} value={prefs.scrollback} onChange={(event) => update({ scrollback: Number(event.target.value) })}>{[1000, 5000, 10000, 30000, 50000, 100000].map((value) => <option key={value} value={value}>{value.toLocaleString(uiLocale())}</option>)}</Select></Field>
        </div>
        <div className="grid gap-3 md:grid-cols-3">
          <Toggle checked={prefs.cursorBlink} onChange={(value) => update({ cursorBlink: value })} label={t("settingsPreferences.blinkingCursor")} />
          <Toggle checked={prefs.copyOnSelect} onChange={(value) => update({ copyOnSelect: value })} label={t("settingsPreferences.copyOnSelect")} />
          <Toggle checked={prefs.autoReconnect} onChange={(value) => update({ autoReconnect: value })} label={t("settingsPreferences.autoReconnect")} />
        </div>
        <div className="flex justify-end"><Button variant="ghost" size="sm" onClick={() => update({ ...defaultTerminalPrefs })}><RotateCcw className="h-4 w-4" />{t("settingsPreferences.fillInDefaults2")}</Button></div>
        <SaveBar dirty={dirty} onSave={save} onReset={() => setPrefs(saved)} />
      </CardContent>
    </Card>
  );
}

/** Settings → Notifications: desktop alerts in this browser. */
export function NotificationPreferences() {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const { draft: prefs, set: update, dirty, save, reset } = usePreferenceDraft();
  const supported = typeof Notification !== "undefined";
  const [permission, setPermission] = useState<NotificationPermission | "unsupported">(supported ? Notification.permission : "unsupported");
  const enable = async (value: boolean) => {
    if (value && supported && Notification.permission === "default") {
      const result = await Notification.requestPermission();
      setPermission(result);
      if (result !== "granted") toast(t("settingsPreferences.notificationsWereNotAllowed"), t("settingsPreferences.allowNotificationsInThe"));
    }
    update({ desktopAlerts: value });
  };
  const test = () => {
    if (!supported || Notification.permission !== "granted") {
      toast(t("settingsPreferences.cannotSendATest"), t("settingsPreferences.theBrowserHasNot"));
      return;
    }
    new Notification(t("settingsPreferences.alertTestNotification"), { body: t("settingsPreferences.thisIsHowNew") });
  };
  const permissionText = { granted: t("settingsPreferences.allowed"), denied: t("settingsPreferences.blockedByTheBrowser"), default: t("settingsPreferences.notAskedYet"), unsupported: t("settingsPreferences.notSupportedHere") }[permission];
  return (
    <div className="space-y-4 rounded-lg border p-4">
      <div>
        <h3 className="flex items-center gap-2 font-medium"><Bell className="h-4 w-4" />{t("settingsPreferences.desktopAlerts")}</h3>
        <p className="mt-1 text-sm text-muted-foreground">{t("usabilityFixes.desktopAlertHint")} {browserOnly(tx)}</p>
        <p className="mt-1 text-xs text-muted-foreground">{t("settingsPreferences.browserPermission")}{permissionText}{!window.isSecureContext && supported && <> · {t("settingsPreferences.someBrowsersAllowNotifications")}</>}</p>
      </div>
      <div className="grid gap-3 md:grid-cols-2">
        <Toggle checked={prefs.desktopAlerts} disabled={!supported} onChange={(value) => void enable(value)} label={t("settingsPreferences.notifyOnNewAlerts")} />
        <Toggle checked={prefs.alertSound} onChange={(value) => update({ alertSound: value })} label={t("settingsPreferences.playASound")} />
        <Toggle checked={prefs.quietHours} onChange={(value) => update({ quietHours: value })} label={t("settingsPreferences.quietHours")} hint={inQuietHours(prefs) ? t("settingsPreferences.quietHoursAreOn") : t("settingsPreferences.noPopUpsOr")} />
        <div className="flex items-center gap-2 rounded-lg border p-3 text-sm">
          <Input type="time" aria-label={t("settingsPreferences.from")} className="w-auto h-9 rounded-md border bg-background px-2" value={prefs.quietStart} disabled={!prefs.quietHours} onChange={(event) => event.target.value && update({ quietStart: event.target.value })} />
          <span className="text-muted-foreground">—</span>
          <Input type="time" aria-label={t("settingsPreferences.to")} className="w-auto h-9 rounded-md border bg-background px-2" value={prefs.quietEnd} disabled={!prefs.quietHours} onChange={(event) => event.target.value && update({ quietEnd: event.target.value })} />
        </div>
        <Toggle checked={prefs.quietLetCritical} disabled={!prefs.quietHours} onChange={(value) => update({ quietLetCritical: value })} label={t("settingsPreferences.criticalAlertsStillCome")} hint={t("settingsPreferences.duringQuietHoursCritical")} />
      </div>
      <Button variant="outline" size="sm" onClick={test}><Bell className="h-4 w-4" />{t("settingsPreferences.sendATestNotification")}</Button>
      <SaveBar dirty={dirty} onSave={save} onReset={reset} />
    </div>
  );
}

/** Settings → Security (everyone): sign this browser out when idle. */
export function SessionPreferences() {
  const { t, tx } = useI18n();
  const { draft: prefs, set: update, dirty, save, reset } = usePreferenceDraft();
  const choices: Array<[number, string]> = [[0, t("settingsPreferences.never")], [15, t("settingsPreferences.n15Minutes")], [30, t("settingsPreferences.n30Minutes")], [60, t("settingsPreferences.n1Hour")], [120, t("settingsPreferences.n2Hours")], [240, t("settingsPreferences.n4Hours")]];
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Timer className="h-4 w-4" />{t("settingsPreferences.signOutWhenIdle")}</CardTitle>
        <CardDescription>{t("settingsPreferences.recommendedOnSharedComputers")} {browserOnly(tx)}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-4 md:grid-cols-2">
        <Field label={t("settingsPreferences.signOutAfter")}><Select className={`${field}`} value={prefs.idleLogoutMinutes} onChange={(event) => update({ idleLogoutMinutes: Number(event.target.value) })}>{choices.map(([value, label]) => <option key={value} value={value}>{label}</option>)}</Select></Field>
        <div className="md:col-span-2"><SaveBar dirty={dirty} onSave={save} onReset={reset} /></div>
      </CardContent>
    </Card>
  );
}

type LoginPage = { title: string; subtitle: string; notice: string; noticeLevel: "info" | "warning"; contact: string; icp: string; qrLoginDisabled: boolean; rememberDisabled: boolean; hideClientIp: boolean; hideVersion: boolean };
const emptyLogin: LoginPage = { title: "", subtitle: "", notice: "", noticeLevel: "info", contact: "", icp: "", qrLoginDisabled: false, rememberDisabled: false, hideClientIp: false, hideVersion: false };

/** Settings → Security (administrators): what the sign-in page shows and offers. */
export function LoginPageSettings() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [value, setValue] = useState<LoginPage | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    const controller = new AbortController();
    v8Api.call<{ success?: boolean; login?: Partial<LoginPage> }>("GET", "/api/v8/settings/login-page", undefined, { signal: controller.signal })
      .then((response) => { if (!response.success) throw responseError(response, t); setValue({ ...emptyLogin, ...(response.login || {}) }); })
      .catch((err) => { if (!controller.signal.aborted) setError(errorMessage(err, t)); });
    return () => controller.abort();
  }, [t]);
  if (!value) return error ? <p role="alert" className="text-sm text-destructive">{error}</p> : <LoadingState className="py-6" />;
  const set = (patch: Partial<LoginPage>) => setValue((current) => (current ? { ...current, ...patch } : current));
  const save = async () => {
    setBusy(true);
    try {
      const response = await v8Api.call<{ success?: boolean; login?: LoginPage }>("PUT", "/api/v8/settings/login-page", { login: value });
      if (!response.success) throw responseError(response, t);
      setValue({ ...emptyLogin, ...(response.login || {}) });
      toast(t("settingsPreferences.signInPageSaved"));
    } catch (err) {
      toast(t("settingsPreferences.saveFailed"), errorMessage(err, t));
    } finally {
      setBusy(false);
    }
  };
  const text = (key: "title" | "subtitle" | "contact" | "icp", label: string, placeholder: string, max: number) => (
    <Field label={label}><Input className={`${field}`} maxLength={max} value={value[key]} placeholder={placeholder} onChange={(event) => set({ [key]: event.target.value })} /></Field>
  );
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><LogIn className="h-4 w-4" />{t("settingsPreferences.signInPage")}</CardTitle>
        <CardDescription>{t("settingsPreferences.titleNoticeContactAnd")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="grid gap-4 md:grid-cols-2">
          {text("title", t("settingsPreferences.title"), t("settingsPreferences.onePanelForAll"), 40)}
          {text("subtitle", t("settingsPreferences.subtitle"), t("settingsPreferences.emptyTheDefaultIntroduction"), 80)}
          {text("contact", t("settingsPreferences.administratorContact"), t("settingsPreferences.eGOnCall"), 120)}
          {text("icp", t("settingsPreferences.icpFilingNumber"), t("settingsPreferences.eGIcp00000000"), 60)}
        </div>
        <Field label={t("settingsPreferences.noticeMaintenanceWindowsRules")}><Textarea className="min-h-20 w-full rounded-md border bg-background p-3 text-sm" maxLength={500} value={value.notice} onChange={(event) => set({ notice: event.target.value })} /></Field>
        <Segmented label={t("settingsPreferences.noticeStyle")} value={value.noticeLevel} onChange={(level) => set({ noticeLevel: level })} options={[["info", t("settingsPreferences.info")], ["warning", t("settingsPreferences.warning")]]} />
        <div className="grid gap-3 md:grid-cols-2">
          <Toggle checked={!value.qrLoginDisabled} onChange={(on) => set({ qrLoginDisabled: !on })} label={t("settingsPreferences.allowQrSignIn")} hint={t("settingsPreferences.signInByScanning")} />
          <Toggle checked={!value.rememberDisabled} onChange={(on) => set({ rememberDisabled: !on })} label={t("settingsPreferences.allowKeepMeSigned")} hint={t("settingsPreferences.offClosingTheBrowser")} />
          <Toggle checked={!value.hideClientIp} onChange={(on) => set({ hideClientIp: !on })} label={t("settingsPreferences.showTheVisitorS")} hint={t("settingsPreferences.helpsWhenSettingThe")} />
          <Toggle checked={!value.hideVersion} onChange={(on) => set({ hideVersion: !on })} label={t("settingsPreferences.showThePanelVersion")} hint={t("settingsPreferences.hideItWhenThe")} />
        </div>
        <div className="flex flex-wrap justify-end gap-2">
          <a className="inline-flex h-9 items-center gap-2 rounded-md border px-3 text-sm hover:bg-muted" href="/login?preview=1" target="_blank" rel="noopener"><ExternalLink className="h-4 w-4" />{t("settingsPreferences.preview2")}</a>
          <Button onClick={() => void save()} disabled={busy}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{t("settingsPreferences.saveSignInPage")}</Button>
        </div>
      </CardContent>
    </Card>
  );
}

export type { Preferences };
