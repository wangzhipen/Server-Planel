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
import { accents, aiAnswerStyles, backdropKinds, backdrops, defaultPreferences, inQuietHours, palettes, panelPalette, setPanelPalette, usePreferences, type AccentName, type AIAnswerStyle, type BackdropKind, type BackdropName, type PaletteName, type Preferences } from "@/lib/preferences";
import { useTheme } from "@/themes/theme-provider";
import { defaultTerminalPrefs, loadTerminalPrefs, saveTerminalPrefs, terminalFonts, terminalThemes, type TerminalPrefs } from "@/lib/terminal-prefs";

const field = "h-10 w-full rounded-md border bg-background px-3 text-sm";

function Toggle({ checked, onChange, label, hint, disabled }: { checked: boolean; onChange: (value: boolean) => void; label: string; hint?: string; disabled?: boolean }) {
  return (
    <label className={`flex items-start gap-3 rounded-lg border p-3 text-sm ${disabled ? "opacity-60" : "cursor-pointer hover:bg-muted/40"}`}>
      <input type="checkbox" className="mt-0.5 h-4 w-4 accent-[hsl(var(--primary))]" checked={checked} disabled={disabled} onChange={(event) => onChange(event.target.checked)} />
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
          <button key={key} type="button" role="radio" aria-checked={value === key} onClick={() => onChange(key)} className={`h-8 flex-1 rounded-md px-2 text-xs font-medium ${value === key ? "bg-background text-foreground shadow-sm" : "text-muted-foreground hover:text-foreground"}`}>{text}</button>
        ))}
      </div>
    </div>
  );
}

const browserOnly = (tx: (zh: string, en: string) => string) => tx("仅对当前浏览器（或桌面客户端）生效，点「保存」后应用。", "This browser (or desktop client) only; applies when saved.");

/** The end of a settings card: says whether there is anything unsaved and saves it. */
export function SaveBar({ dirty, busy = false, onSave, onReset, label }: { dirty: boolean; busy?: boolean; onSave: () => void; onReset?: () => void; label?: string }) {
  const { tx } = useI18n();
  return (
    <div className="flex flex-wrap items-center justify-end gap-2 border-t pt-4">
      <span role="status" className={`mr-auto text-xs ${dirty ? "font-medium text-warning" : "text-muted-foreground"}`}>{dirty ? tx("有未保存的更改", "Unsaved changes") : tx("所有更改已保存", "All changes saved")}</span>
      {onReset && <Button type="button" variant="outline" size="sm" disabled={!dirty || busy} onClick={onReset}><RotateCcw className="h-4 w-4" />{tx("撤销更改", "Discard")}</Button>}
      <Button type="button" size="sm" disabled={!dirty || busy} onClick={onSave}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}{label || tx("保存", "Save")}</Button>
    </div>
  );
}

/**
 * Edits to the browser's preferences, held until saved. Only the keys a card
 * changed are written, so saving one card never undoes another card's edits.
 */
function usePreferenceDraft() {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [prefs, update] = usePreferences();
  const [changes, setChanges] = useState<Partial<Preferences>>({});
  const draft = { ...prefs, ...changes } as Preferences;
  const pending = (Object.keys(changes) as Array<keyof Preferences>).filter((key) => changes[key] !== prefs[key]);
  const set = (patch: Partial<Preferences>) => setChanges((current) => ({ ...current, ...patch }));
  const save = () => {
    update(Object.fromEntries(pending.map((key) => [key, changes[key]])) as Partial<Preferences>);
    setChanges({});
    toast(tx("已保存", "Saved"));
  };
  return { draft, set, dirty: pending.length > 0, save, reset: () => setChanges({}) };
}

/** Settings → General: what opens after sign-in and how times are shown. */
export function GeneralPreferences() {
  const { tx } = useI18n();
  const { draft: prefs, set: update, dirty, save, reset } = usePreferenceDraft();
  const pages: Array<[string, string]> = [
    ["", tx("主机列表（默认）", "Hosts (default)")], ["/", tx("仪表盘", "Dashboard")], ["/monitor", tx("监控", "Monitoring")], ["/websites", tx("网站", "Websites")],
    ["/docker", "Docker"], ["/k8s", "Kubernetes"], ["/software", tx("应用与软件", "Software")], ["/security", tx("安全中心", "Security")], ["/tasks", tx("任务中心", "Tasks")], ["/ai", tx("AI 助手", "AI assistant")],
  ];
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><MonitorCog className="h-4 w-4" />{tx("界面偏好", "Interface")}</CardTitle>
        <CardDescription>{browserOnly(tx)}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-4 md:grid-cols-2">
        <label className="space-y-1 text-sm">
          <span className="text-muted-foreground">{tx("登录后打开", "After sign-in open")}</span>
          <select className={field} value={prefs.landing} onChange={(event) => update({ landing: event.target.value })}>{pages.map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select>
        </label>
        <div className="space-y-1 text-sm">
          <span className="text-muted-foreground">{tx("时间显示示例", "Time format preview")}</span>
          <p className="flex h-10 items-center rounded-md border bg-muted/30 px-3 font-mono text-sm">{formatTimestamp(new Date().toISOString())}</p>
        </div>
        <Toggle checked={prefs.hour12} onChange={(value) => update({ hour12: value })} label={tx("使用 12 小时制", "12-hour clock")} hint={tx("关闭时使用 24 小时制", "Off: 24-hour clock")} />
        <Toggle checked={prefs.showSeconds} onChange={(value) => update({ showSeconds: value })} label={tx("时间显示到秒", "Show seconds")} hint={tx("日志、任务、审计等列表中的时间", "In logs, tasks, audit and other lists")} />
        <div className="md:col-span-2"><SaveBar dirty={dirty} onSave={save} onReset={reset} /></div>
      </CardContent>
    </Card>
  );
}

/** Settings → Appearance: the panel theme (colours, surfaces and corners). */
export function ThemePicker({ isAdmin }: { isAdmin: boolean }) {
  const { t, tx, language } = useI18n();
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
      toast(tx("已设为面板默认主题", "Set as the panel default"), tx("没有自选主题的用户和登录页都会使用「{name}」。", "Everyone without a theme of their own, and the sign-in page, now use {name}.", { name: label(name) }));
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  const active = prefs.palette || panelDefault;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Palette className="h-4 w-4" />{tx("面板主题", "Panel theme")}</CardTitle>
        <CardDescription>{tx("整套配色、卡片与圆角风格，作用于所有页面和登录页，浅色与深色模式各有一套。", "A complete set of colours, surfaces and corners for every page and the sign-in page, in light and dark mode.")} {isAdmin ? tx("管理员可以把一套主题设为全员默认。", "Administrators can make one the default for everyone.") : ""}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div role="radiogroup" aria-label={tx("面板主题", "Panel theme")} className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          {(Object.keys(palettes) as PaletteName[]).map((name) => {
            const [page, card, accent, ink] = theme === "dark" ? palettes[name].dark : palettes[name].light;
            const selected = active === name;
            return (
              <div key={name} className={`overflow-hidden rounded-xl border transition-shadow ${selected ? "border-primary ring-2 ring-primary/30" : "hover:shadow-elev2"}`}>
                <button type="button" role="radio" aria-checked={selected} onClick={() => update({ palette: name })} className="block w-full text-left">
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
                    <span className="flex items-center gap-1.5 text-sm font-medium">{label(name)}{selected && <CheckCircle2 className="h-3.5 w-3.5 text-primary" />}{panelDefault === name && <span className="ml-auto rounded bg-muted px-1.5 py-0.5 text-[10px] font-normal text-muted-foreground">{tx("面板默认", "Panel default")}</span>}</span>
                    <span className="mt-0.5 block text-xs leading-relaxed text-muted-foreground">{en ? palettes[name].description[1] : palettes[name].description[0]}</span>
                  </span>
                </button>
                {isAdmin && panelDefault !== name && <div className="border-t px-3 py-1.5"><button type="button" disabled={busy} onClick={() => void makeDefault(name)} className="text-xs font-medium text-primary hover:underline disabled:opacity-50">{tx("设为面板默认", "Make panel default")}</button></div>}
              </div>
            );
          })}
        </div>
        <Toggle checked={!prefs.palette} onChange={(value) => update({ palette: value ? "" : active })} label={tx("跟随面板默认主题", "Follow the panel default")} hint={tx("当前面板默认：{name}。关闭后这台浏览器固定使用你选的主题。", "Panel default: {name}. Off: this browser keeps the theme you picked.", { name: label(panelDefault) })} />
        <BackdropGallery value={prefs.backdrop} onChange={(backdrop) => update({ backdrop })} />
        <SaveBar dirty={dirty} onSave={save} onReset={reset} />
      </CardContent>
    </Card>
  );
}

/** A miniature window over a backdrop: rail, header and two cards. */
function BackdropSample({ name }: { name: BackdropName | "" }) {
  return (
    <span className={`flex h-24 gap-1.5 p-2 ${name ? "bd-swatch" : "bg-background"}`} data-backdrop={name || undefined} aria-hidden>
      <span className="w-6 rounded-md bg-[hsl(var(--rail)/0.7)]" />
      <span className="flex flex-1 flex-col gap-1.5">
        <span className="h-2 w-1/2 rounded-full bg-foreground/50" />
        <span className={`flex-1 rounded-md border border-border/60 p-1.5 ${name && backdrops[name].kind === "glass" ? "bg-card/60" : "bg-card/90"}`}>
          <span className="block h-1.5 w-3/4 rounded-full bg-foreground/25" />
          <span className="mt-1 block h-1.5 w-1/2 rounded-full bg-foreground/15" />
        </span>
        <span className="flex h-5 gap-1.5"><span className={`flex-1 rounded-md ${name && backdrops[name].kind === "glass" ? "bg-card/60" : "bg-card/90"}`} /><span className="w-8 rounded-md bg-primary/80" /></span>
      </span>
    </span>
  );
}

/** The four kinds of backdrop theme, each shown over the current palette. */
function BackdropGallery({ value, onChange }: { value: BackdropName | ""; onChange: (value: BackdropName | "") => void }) {
  const { tx, language } = useI18n();
  const en = language === "en-US";
  const pick = (name: BackdropName | "", text: string) => (
    <button key={name || "none"} type="button" role="radio" aria-checked={value === name} onClick={() => onChange(name)} className={`overflow-hidden rounded-xl border text-left transition-shadow ${value === name ? "border-primary ring-2 ring-primary/30" : "hover:shadow-elev2"}`}>
      <BackdropSample name={name} />
      <span className="flex items-center gap-1.5 border-t px-3 py-1.5 text-sm font-medium">{text}{value === name && <CheckCircle2 className="h-3.5 w-3.5 text-primary" />}</span>
    </button>
  );
  return (
    <div className="space-y-3 border-t pt-4">
      <div>
        <p className="text-sm font-medium">{tx("背景主题", "Backdrop")}</p>
        <p className="text-xs text-muted-foreground">{tx("铺在面板和登录页后面的背景，颜色取自上面选的配色，浅色与深色都适用。只对这台浏览器（客户端）生效。", "A background behind the panel and the sign-in screens, coloured from the palette above, in light and dark. This browser (or client) only.")}</p>
      </div>
      <div role="radiogroup" aria-label={tx("背景主题", "Backdrop")} className="space-y-3">
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">{pick("", tx("纯色（不用背景）", "Plain (no backdrop)"))}</div>
        {(Object.keys(backdropKinds) as BackdropKind[]).map((kind) => (
          <div key={kind}>
            <p className="mb-1.5 text-xs text-muted-foreground"><span className="font-medium text-foreground">{en ? backdropKinds[kind].label[1] : backdropKinds[kind].label[0]}</span> · {en ? backdropKinds[kind].description[1] : backdropKinds[kind].description[0]}</p>
            <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
              {(Object.keys(backdrops) as BackdropName[]).filter((name) => backdrops[name].kind === kind).map((name) => pick(name, en ? backdrops[name].label[1] : backdrops[name].label[0]))}
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

/** Settings → Appearance: accent colour, text size, density, motion. */
export function AppearancePreferences() {
  const { tx, language } = useI18n();
  const { draft: prefs, set: update, dirty, save, reset } = usePreferenceDraft();
  const en = language === "en-US";
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Palette className="h-4 w-4" />{tx("个性化", "Personalisation")}</CardTitle>
        <CardDescription>{tx("强调色、文字大小和界面密度。", "Accent colour, text size and density.")} {browserOnly(tx)}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        <div className="space-y-2 text-sm">
          <span className="text-muted-foreground">{tx("强调色", "Accent colour")}</span>
          <div role="radiogroup" aria-label={tx("强调色", "Accent colour")} className="flex flex-wrap gap-2">
            <button type="button" role="radio" aria-checked={prefs.accent === "auto"} onClick={() => update({ accent: "auto" })} className={`flex items-center gap-2 rounded-full border px-3 py-1.5 text-xs font-medium ${prefs.accent === "auto" ? "border-primary ring-2 ring-primary/30" : "hover:bg-muted"}`}>
              <span className="h-4 w-4 rounded-full bg-primary" />{tx("跟随主题", "From the theme")}
            </button>
            {(Object.keys(accents) as AccentName[]).map((key) => (
              <button key={key} type="button" role="radio" aria-checked={prefs.accent === key} onClick={() => update({ accent: key })} className={`flex items-center gap-2 rounded-full border px-3 py-1.5 text-xs font-medium ${prefs.accent === key ? "border-primary ring-2 ring-primary/30" : "hover:bg-muted"}`}>
                <span className="h-4 w-4 rounded-full" style={{ background: accents[key].swatch }} />{en ? accents[key].label[1] : accents[key].label[0]}
              </button>
            ))}
          </div>
        </div>
        <div className="grid gap-4 md:grid-cols-2">
          <Segmented label={tx("文字大小", "Text size")} value={prefs.fontScale} onChange={(value) => update({ fontScale: value })} options={[["sm", tx("小", "Small")], ["md", tx("标准", "Standard")], ["lg", tx("大", "Large")]]} />
          <Segmented label={tx("界面密度", "Density")} value={prefs.density} onChange={(value) => update({ density: value })} options={[["comfortable", tx("舒适", "Comfortable")], ["compact", tx("紧凑", "Compact")]]} />
        </div>
        <div className="space-y-2 text-sm">
          <span className="text-muted-foreground">{tx("AI 回答样式", "AI answer style")}</span>
          <div role="radiogroup" aria-label={tx("AI 回答样式", "AI answer style")} className="grid gap-2 sm:grid-cols-2 xl:grid-cols-4">
            {(Object.keys(aiAnswerStyles) as AIAnswerStyle[]).map((key) => (
              <button key={key} type="button" role="radio" aria-checked={prefs.aiAnswer === key} onClick={() => update({ aiAnswer: key })} className={`rounded-xl border p-2.5 text-left transition-shadow ${prefs.aiAnswer === key ? "border-primary ring-2 ring-primary/30" : "hover:shadow-elev2"}`}>
                <span data-style={key} className="ai-answer block text-xs leading-5">{tx("Nginx 正常运行，最近 1 小时无错误。", "Nginx is running; no errors in the last hour.")}</span>
                <span className="mt-2 flex items-center gap-1.5 font-medium">{en ? aiAnswerStyles[key].label[1] : aiAnswerStyles[key].label[0]}{prefs.aiAnswer === key && <CheckCircle2 className="h-3.5 w-3.5 text-primary" />}</span>
                <span className="block text-xs text-muted-foreground">{en ? aiAnswerStyles[key].description[1] : aiAnswerStyles[key].description[0]}</span>
              </button>
            ))}
          </div>
        </div>
        <Toggle checked={prefs.reduceMotion} onChange={(value) => update({ reduceMotion: value })} label={tx("减少动画", "Reduce motion")} hint={tx("关闭过渡和动画效果（加载指示除外），适合远程桌面或低性能设备", "Turns off transitions and animations (except loading spinners); useful over remote desktop or on slow devices")} />
        <div className="flex justify-end"><Button variant="ghost" size="sm" onClick={() => update({ accent: defaultPreferences.accent, aiAnswer: defaultPreferences.aiAnswer, fontScale: defaultPreferences.fontScale, density: defaultPreferences.density, reduceMotion: false })}><RotateCcw className="h-4 w-4" />{tx("填入默认外观", "Fill in defaults")}</Button></div>
        <SaveBar dirty={dirty} onSave={save} onReset={reset} />
      </CardContent>
    </Card>
  );
}

/** Settings → Terminal: the same preferences as the terminal's own panel, and more. */
export function TerminalPreferences() {
  const { tx, language } = useI18n();
  const { toast } = useToast();
  const [saved, setSaved] = useState<TerminalPrefs>(() => loadTerminalPrefs());
  const [prefs, setPrefs] = useState<TerminalPrefs>(saved);
  const update = (patch: Partial<TerminalPrefs>) => setPrefs((current) => ({ ...current, ...patch }));
  const dirty = JSON.stringify(prefs) !== JSON.stringify(saved);
  const save = () => { saveTerminalPrefs(prefs); setSaved(prefs); toast(tx("已保存，已打开的终端会立即更新", "Saved; open terminals update at once")); };
  const theme = terminalThemes[prefs.theme] || terminalThemes.stone;
  const palette = theme.theme;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><SquareTerminal className="h-4 w-4" />{tx("终端", "Terminal")}</CardTitle>
        <CardDescription>{tx("Web 终端的字体、配色、光标和滚动缓冲。保存后已打开的终端会立即更新。", "Font, colours, cursor and scrollback of the web terminal. Open terminals update once saved.")} {browserOnly(tx)}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        <div className="rounded-lg border p-4 font-mono text-[13px]" style={{ background: theme.background, color: palette.foreground, fontFamily: terminalFonts[prefs.font]?.family, fontSize: prefs.fontSize, lineHeight: prefs.lineHeight }} aria-label={tx("预览", "Preview")}>
          <div><span style={{ color: palette.green }}>root@web01</span>:<span style={{ color: palette.blue }}>~</span># systemctl status nginx</div>
          <div><span style={{ color: palette.green }}>●</span> nginx.service - A high performance web server</div>
          <div>   Active: <span style={{ color: palette.green }}>active (running)</span> <span style={{ color: palette.yellow }}>since 08:00</span></div>
          <div><span style={{ color: palette.red }}>error</span> {tx("中文等宽对齐", "CJK alignment")} ABC123 <span style={{ background: palette.cursor, color: palette.cursorAccent }}>{prefs.cursorStyle === "block" ? " " : ""}</span>{prefs.cursorStyle !== "block" && <span style={{ borderLeft: prefs.cursorStyle === "bar" ? `2px solid ${palette.cursor}` : undefined, borderBottom: prefs.cursorStyle === "underline" ? `2px solid ${palette.cursor}` : undefined }}>&nbsp;</span>}</div>
        </div>
        <div className="grid gap-4 md:grid-cols-3">
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("配色主题", "Theme")}</span><select className={field} value={prefs.theme} onChange={(event) => update({ theme: event.target.value })}>{Object.entries(terminalThemes).map(([key, value]) => <option key={key} value={key}>{language === "en-US" ? value.label[1] : value.label[0]}</option>)}</select></label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("字体", "Font")}</span><select className={field} value={prefs.font} onChange={(event) => update({ font: event.target.value })}>{Object.entries(terminalFonts).map(([key, value]) => <option key={key} value={key}>{language === "en-US" ? value.label[1] : value.label[0]}</option>)}</select></label>
          <Segmented label={tx("光标样式", "Cursor")} value={prefs.cursorStyle} onChange={(value) => update({ cursorStyle: value })} options={[["block", tx("方块", "Block")], ["bar", tx("竖线", "Bar")], ["underline", tx("下划线", "Underline")]]} />
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("字号 {n}px", "Font size {n}px", { n: prefs.fontSize })}</span><input type="range" min={9} max={28} value={prefs.fontSize} onChange={(event) => update({ fontSize: Number(event.target.value) })} className="h-10 w-full" /></label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("行高 {n}", "Line height {n}", { n: prefs.lineHeight.toFixed(1) })}</span><input type="range" min={1} max={1.8} step={0.1} value={prefs.lineHeight} onChange={(event) => update({ lineHeight: Number(event.target.value) })} className="h-10 w-full" /></label>
          <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("回滚行数", "Scrollback lines")}</span><select className={field} value={prefs.scrollback} onChange={(event) => update({ scrollback: Number(event.target.value) })}>{[1000, 5000, 10000, 30000, 50000, 100000].map((value) => <option key={value} value={value}>{value.toLocaleString(uiLocale())}</option>)}</select></label>
        </div>
        <div className="grid gap-3 md:grid-cols-3">
          <Toggle checked={prefs.cursorBlink} onChange={(value) => update({ cursorBlink: value })} label={tx("光标闪烁", "Blinking cursor")} />
          <Toggle checked={prefs.copyOnSelect} onChange={(value) => update({ copyOnSelect: value })} label={tx("选中即复制", "Copy on select")} />
          <Toggle checked={prefs.autoReconnect} onChange={(value) => update({ autoReconnect: value })} label={tx("断线自动重连", "Auto-reconnect")} />
        </div>
        <div className="flex justify-end"><Button variant="ghost" size="sm" onClick={() => update({ ...defaultTerminalPrefs })}><RotateCcw className="h-4 w-4" />{tx("填入默认值", "Fill in defaults")}</Button></div>
        <SaveBar dirty={dirty} onSave={save} onReset={() => setPrefs(saved)} />
      </CardContent>
    </Card>
  );
}

/** Settings → Notifications: desktop alerts in this browser. */
export function NotificationPreferences() {
  const { tx } = useI18n();
  const { toast } = useToast();
  const { draft: prefs, set: update, dirty, save, reset } = usePreferenceDraft();
  const supported = typeof Notification !== "undefined";
  const [permission, setPermission] = useState<NotificationPermission | "unsupported">(supported ? Notification.permission : "unsupported");
  const enable = async (value: boolean) => {
    if (value && supported && Notification.permission === "default") {
      const result = await Notification.requestPermission();
      setPermission(result);
      if (result !== "granted") toast(tx("浏览器未允许通知", "Notifications were not allowed"), tx("可在浏览器地址栏左侧的网站设置中允许通知后再开启。", "Allow notifications in the browser's site settings, then turn this on again."));
    }
    update({ desktopAlerts: value });
  };
  const test = () => {
    if (!supported || Notification.permission !== "granted") {
      toast(tx("无法发送测试通知", "Cannot send a test"), tx("浏览器尚未允许本站发送通知。", "The browser has not allowed notifications for this site."));
      return;
    }
    new Notification(tx("告警：测试通知", "Alert: test notification"), { body: tx("这是一条测试通知，新告警触发时会这样提醒你。", "This is how new alerts will reach you.") });
  };
  const permissionText = { granted: tx("已允许", "Allowed"), denied: tx("已被浏览器阻止", "Blocked by the browser"), default: tx("尚未询问", "Not asked yet"), unsupported: tx("此浏览器不支持", "Not supported here") }[permission];
  return (
    <div className="space-y-4 rounded-lg border p-4">
      <div>
        <h3 className="flex items-center gap-2 font-medium"><Bell className="h-4 w-4" />{tx("桌面告警提醒", "Desktop alerts")}</h3>
        <p className="mt-1 text-sm text-muted-foreground">{tx("面板打开期间，有新告警触发时弹出系统通知（每分钟检查一次）。顶栏铃铛上的数字是正在触发的告警数。", "While the panel is open, a system notification pops up when a new alert fires (checked every minute). The number on the bell is how many alerts are firing.")} {browserOnly(tx)}</p>
        <p className="mt-1 text-xs text-muted-foreground">{tx("浏览器通知权限：", "Browser permission: ")}{permissionText}{!window.isSecureContext && supported && <> · {tx("通过 HTTP 访问时部分浏览器不允许通知，启用 HTTPS 后可正常使用。", "Some browsers allow notifications only over HTTPS.")}</>}</p>
      </div>
      <div className="grid gap-3 md:grid-cols-2">
        <Toggle checked={prefs.desktopAlerts} disabled={!supported} onChange={(value) => void enable(value)} label={tx("新告警时弹出通知", "Notify on new alerts")} />
        <Toggle checked={prefs.alertSound} onChange={(value) => update({ alertSound: value })} label={tx("同时播放提示音", "Play a sound")} />
        <Toggle checked={prefs.quietHours} onChange={(value) => update({ quietHours: value })} label={tx("免打扰时段", "Quiet hours")} hint={inQuietHours(prefs) ? tx("现在处于免打扰时段", "Quiet hours are on now") : tx("时段内不弹通知、不响铃", "No pop-ups or sound during these hours")} />
        <div className="flex items-center gap-2 rounded-lg border p-3 text-sm">
          <input type="time" aria-label={tx("开始", "From")} className="h-9 rounded-md border bg-background px-2" value={prefs.quietStart} disabled={!prefs.quietHours} onChange={(event) => event.target.value && update({ quietStart: event.target.value })} />
          <span className="text-muted-foreground">—</span>
          <input type="time" aria-label={tx("结束", "To")} className="h-9 rounded-md border bg-background px-2" value={prefs.quietEnd} disabled={!prefs.quietHours} onChange={(event) => event.target.value && update({ quietEnd: event.target.value })} />
        </div>
        <Toggle checked={prefs.quietLetCritical} disabled={!prefs.quietHours} onChange={(value) => update({ quietLetCritical: value })} label={tx("严重告警仍然提醒", "Critical alerts still come through")} hint={tx("免打扰时段内，严重级别的告警照常弹出", "During quiet hours, critical alerts pop up as usual")} />
      </div>
      <Button variant="outline" size="sm" onClick={test}><Bell className="h-4 w-4" />{tx("发送测试通知", "Send a test notification")}</Button>
      <SaveBar dirty={dirty} onSave={save} onReset={reset} />
    </div>
  );
}

/** Settings → Security (everyone): sign this browser out when idle. */
export function SessionPreferences() {
  const { tx } = useI18n();
  const { draft: prefs, set: update, dirty, save, reset } = usePreferenceDraft();
  const choices: Array<[number, string]> = [[0, tx("从不", "Never")], [15, tx("15 分钟", "15 minutes")], [30, tx("30 分钟", "30 minutes")], [60, tx("1 小时", "1 hour")], [120, tx("2 小时", "2 hours")], [240, tx("4 小时", "4 hours")]];
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Timer className="h-4 w-4" />{tx("空闲自动退出", "Sign out when idle")}</CardTitle>
        <CardDescription>{tx("在公共或共享电脑上建议开启：一段时间没有操作（所有面板标签页都算）就自动退出登录，退出前 1 分钟提醒。", "Recommended on shared computers: after a period without activity (in any panel tab) you are signed out, with a warning a minute before.")} {browserOnly(tx)}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-4 md:grid-cols-2">
        <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("无操作多久后退出", "Sign out after")}</span><select className={field} value={prefs.idleLogoutMinutes} onChange={(event) => update({ idleLogoutMinutes: Number(event.target.value) })}>{choices.map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select></label>
        <div className="md:col-span-2"><SaveBar dirty={dirty} onSave={save} onReset={reset} /></div>
      </CardContent>
    </Card>
  );
}

type LoginPage = { title: string; subtitle: string; notice: string; noticeLevel: "info" | "warning"; contact: string; icp: string; qrLoginDisabled: boolean; rememberDisabled: boolean; hideClientIp: boolean; hideVersion: boolean };
const emptyLogin: LoginPage = { title: "", subtitle: "", notice: "", noticeLevel: "info", contact: "", icp: "", qrLoginDisabled: false, rememberDisabled: false, hideClientIp: false, hideVersion: false };

/** Settings → Security (administrators): what the sign-in page shows and offers. */
export function LoginPageSettings() {
  const { t, tx } = useI18n();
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
  if (!value) return error ? <p role="alert" className="text-sm text-destructive">{error}</p> : <Loader2 className="mx-auto my-6 h-5 w-5 animate-spin" />;
  const set = (patch: Partial<LoginPage>) => setValue((current) => (current ? { ...current, ...patch } : current));
  const save = async () => {
    setBusy(true);
    try {
      const response = await v8Api.call<{ success?: boolean; login?: LoginPage }>("PUT", "/api/v8/settings/login-page", { login: value });
      if (!response.success) throw responseError(response, t);
      setValue({ ...emptyLogin, ...(response.login || {}) });
      toast(tx("登录页设置已保存", "Sign-in page saved"));
    } catch (err) {
      toast(tx("保存失败", "Save failed"), errorMessage(err, t));
    } finally {
      setBusy(false);
    }
  };
  const text = (key: "title" | "subtitle" | "contact" | "icp", label: string, placeholder: string, max: number) => (
    <label className="space-y-1 text-sm"><span className="text-muted-foreground">{label}</span><input className={field} maxLength={max} value={value[key]} placeholder={placeholder} onChange={(event) => set({ [key]: event.target.value })} /></label>
  );
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><LogIn className="h-4 w-4" />{tx("登录页", "Sign-in page")}</CardTitle>
        <CardDescription>{tx("登录页上显示的标题、公告、联系方式和备案号，以及提供哪些登录辅助功能。对所有访问者生效。", "Title, notice, contact and ICP number shown on the sign-in page, and which sign-in helpers it offers. Applies to every visitor.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="grid gap-4 md:grid-cols-2">
          {text("title", tx("标题", "Title"), tx("一个面板，管好你所有的服务器", "One panel for all your servers"), 40)}
          {text("subtitle", tx("副标题", "Subtitle"), tx("留空使用默认介绍", "Empty: the default introduction"), 80)}
          {text("contact", tx("管理员联系方式", "Administrator contact"), tx("如：运维值班 138-0000-0000 / ops@example.com", "e.g. on-call 138-0000-0000 / ops@example.com"), 120)}
          {text("icp", tx("ICP 备案号", "ICP filing number"), tx("如：京ICP备00000000号-1（显示在页脚并链接到工信部）", "e.g. 京ICP备00000000号-1 (footer, links to the MIIT site)"), 60)}
        </div>
        <label className="block space-y-1 text-sm">
          <span className="text-muted-foreground">{tx("公告（维护窗口、使用须知等，最多 500 字）", "Notice (maintenance windows, rules; up to 500 characters)")}</span>
          <textarea className="min-h-20 w-full rounded-md border bg-background p-3 text-sm" maxLength={500} value={value.notice} onChange={(event) => set({ notice: event.target.value })} />
        </label>
        <Segmented label={tx("公告样式", "Notice style")} value={value.noticeLevel} onChange={(level) => set({ noticeLevel: level })} options={[["info", tx("普通", "Info")], ["warning", tx("醒目（警告色）", "Warning")]]} />
        <div className="grid gap-3 md:grid-cols-2">
          <Toggle checked={!value.qrLoginDisabled} onChange={(on) => set({ qrLoginDisabled: !on })} label={tx("允许扫码登录", "Allow QR sign-in")} hint={tx("用已登录的手机扫码并核对数字后登录电脑；关闭后只能用账号密码", "Sign in by scanning with a phone that is signed in and matching a number")} />
          <Toggle checked={!value.rememberDisabled} onChange={(on) => set({ rememberDisabled: !on })} label={tx("允许「保持登录」", "Allow \"keep me signed in\"")} hint={tx("关闭后关闭浏览器即退出登录（仍受会话有效期限制）", "Off: closing the browser signs out (the session lifetime still applies)")} />
          <Toggle checked={!value.hideClientIp} onChange={(on) => set({ hideClientIp: !on })} label={tx("显示访问者 IP 地址", "Show the visitor's IP address")} hint={tx("便于配置登录地址白名单", "Helps when setting the address allowlist")} />
          <Toggle checked={!value.hideVersion} onChange={(on) => set({ hideVersion: !on })} label={tx("显示面板版本号", "Show the panel version")} hint={tx("对公网开放时可隐藏", "Hide it when the panel faces the internet")} />
        </div>
        <div className="flex flex-wrap justify-end gap-2">
          <a className="inline-flex h-9 items-center gap-2 rounded-md border px-3 text-sm hover:bg-muted" href="/login?preview=1" target="_blank" rel="noopener"><ExternalLink className="h-4 w-4" />{tx("预览登录页", "Preview")}</a>
          <Button onClick={() => void save()} disabled={busy}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{tx("保存登录页设置", "Save sign-in page")}</Button>
        </div>
      </CardContent>
    </Card>
  );
}

export type { Preferences };
