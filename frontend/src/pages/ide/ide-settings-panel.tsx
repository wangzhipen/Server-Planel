// The project's configuration in the code editor: run configurations (with
// the ones the project's own files suggest), environment variables for runs
// and new terminals, how the editor shows text, and the project's own
// configuration files to open.
import { useEffect, useState } from "react";
import { FileCog, Plus, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { ideBase, type EditorPrefs, type IDEEnv, type IDERun, type IDESettings } from "@/lib/ide";
import { terminalFonts } from "@/lib/terminal-prefs";

export function IDESettingsPanel({ workspaceId, settings, suggested, onSaved, prefs, onPrefs, configFiles, onOpen }: { workspaceId: string; settings: IDESettings; suggested: IDERun[]; onSaved: (settings: IDESettings) => void; prefs: EditorPrefs; onPrefs: (prefs: EditorPrefs) => void; configFiles: string[] | null; onOpen: (path: string) => void }) {
  const { t, language } = useI18n();
  const { toast } = useToast();
  const [runs, setRuns] = useState<IDERun[]>(settings.runs);
  const [env, setEnv] = useState<IDEEnv[]>(settings.env);
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    setRuns(settings.runs);
    setEnv(settings.env);
  }, [settings]);
  const dirty = JSON.stringify({ runs, env }) !== JSON.stringify({ runs: settings.runs, env: settings.env });
  const extra = suggested.filter((item) => !runs.some((run) => run.command === item.command || run.name.toLowerCase() === item.name.toLowerCase()));

  async function save() {
    setSaving(true);
    try {
      const response = await v8Api.call<{ settings?: IDESettings }>("PUT", `${ideBase(workspaceId)}/settings`, { runs, env });
      onSaved(response.settings || { runs, env });
      toast(t("ide.settingsSaved"));
    } catch (error) {
      toast(t("ide.settingsFailed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  const setRun = (index: number, change: Partial<IDERun>) => setRuns((list) => list.map((run, at) => (at === index ? { ...run, ...change } : run)));
  const setVar = (index: number, change: Partial<IDEEnv>) => setEnv((list) => list.map((item, at) => (at === index ? { ...item, ...change } : item)));

  return (
    <div className="min-h-0 flex-1 space-y-5 overflow-y-auto px-3 pb-4 text-xs" data-testid="ide-settings">
      <section className="space-y-2">
        <h3 className="text-xs font-semibold">{t("ide.runs")}</h3>
        <p className="text-muted-foreground">{t("ide.runsHint")}</p>
        {runs.map((run, index) => (
          <div key={index} className="space-y-1 rounded-md border p-2">
            <div className="flex gap-1">
              <Input value={run.name} onChange={(event) => setRun(index, { name: event.target.value })} placeholder={t("ide.runName")} aria-label={t("ide.runName")} className="h-7 text-xs" />
              <PlainButton type="button" className="shrink-0 rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-destructive md:min-h-0 md:min-w-0" aria-label={t("ide.remove")} onClick={() => setRuns((list) => list.filter((_, at) => at !== index))}><Trash2 className="h-3.5 w-3.5" /></PlainButton>
            </div>
            <Input value={run.command} onChange={(event) => setRun(index, { command: event.target.value })} placeholder={t("ide.runCommand")} aria-label={t("ide.runCommand")} spellCheck={false} className="h-7 font-mono text-xs" />
            <Input value={run.cwd || ""} onChange={(event) => setRun(index, { cwd: event.target.value })} placeholder={t("ide.runCwd")} aria-label={t("ide.runCwd")} spellCheck={false} className="h-7 font-mono text-xs" />
          </div>
        ))}
        <Button size="sm" variant="outline" className="h-7" onClick={() => setRuns((list) => [...list, { name: "", command: "" }])}><Plus className="h-3.5 w-3.5" />{t("ide.addRun")}</Button>
        {extra.length > 0 && (
          <div className="space-y-1 pt-1">
            <p className="text-muted-foreground">{t("ide.suggested")}</p>
            <ul className="space-y-0.5">
              {extra.map((item) => (
                <li key={item.name} className="flex items-center gap-2 rounded px-1 hover:bg-muted/60">
                  <span className="min-w-0 flex-1 truncate font-mono" title={item.command}>{item.command}</span>
                  <PlainButton type="button" className="shrink-0 rounded px-1.5 py-0.5 text-primary hover:bg-primary/10 md:min-h-0" onClick={() => setRuns((list) => [...list, item])}>{t("ide.suggestedAdd")}</PlainButton>
                </li>
              ))}
            </ul>
          </div>
        )}
      </section>
      <section className="space-y-2">
        <h3 className="text-xs font-semibold">{t("ide.env")}</h3>
        <p className="text-muted-foreground">{t("ide.envHint")}</p>
        {env.map((item, index) => (
          <div key={index} className="flex gap-1">
            <Input value={item.name} onChange={(event) => setVar(index, { name: event.target.value })} placeholder={t("ide.envName")} aria-label={t("ide.envName")} spellCheck={false} className="h-7 w-2/5 font-mono text-xs" />
            <Input value={item.value} onChange={(event) => setVar(index, { value: event.target.value })} placeholder={t("ide.envValue")} aria-label={t("ide.envValue")} spellCheck={false} className="h-7 flex-1 font-mono text-xs" />
            <PlainButton type="button" className="shrink-0 rounded p-1.5 text-muted-foreground hover:bg-muted hover:text-destructive md:min-h-0 md:min-w-0" aria-label={t("ide.remove")} onClick={() => setEnv((list) => list.filter((_, at) => at !== index))}><Trash2 className="h-3.5 w-3.5" /></PlainButton>
          </div>
        ))}
        <Button size="sm" variant="outline" className="h-7" onClick={() => setEnv((list) => [...list, { name: "", value: "" }])}><Plus className="h-3.5 w-3.5" />{t("ide.addEnv")}</Button>
      </section>
      <div className="flex items-center gap-2">
        <Button size="sm" disabled={!dirty} loading={saving} onClick={() => void save()}>{t("ide.saveSettings")}</Button>
        {dirty && <span className="text-warning">{t("ide.settingsDirty")}</span>}
      </div>
      <section className="space-y-2 border-t pt-4">
        <h3 className="text-xs font-semibold">{t("ide.editor")}</h3>
        <label className="flex items-center justify-between gap-2">
          {t("ide.fontSize")}
          <Select value={String(prefs.fontSize)} onChange={(event) => onPrefs({ ...prefs, fontSize: Number(event.target.value) })} className="h-7 w-24 text-xs">
            {[11, 12, 13, 14, 15, 16, 18, 20].map((size) => <option key={size} value={size}>{size}px</option>)}
          </Select>
        </label>
        <label className="flex items-center justify-between gap-2">
          {t("ide.font")}
          <Select value={prefs.font} onChange={(event) => onPrefs({ ...prefs, font: event.target.value })} className="h-7 w-44 text-xs">
            {Object.entries(terminalFonts).map(([key, font]) => <option key={key} value={key}>{language === "en-US" ? font.label[1] : font.label[0]}</option>)}
          </Select>
        </label>
        <p className="text-xs text-muted-foreground">{t("ide.fontHint")}</p>
        <label className="flex items-center justify-between gap-2">
          {t("ide.tabSize")}
          <Select value={String(prefs.tabSize)} onChange={(event) => onPrefs({ ...prefs, tabSize: Number(event.target.value) })} className="h-7 w-24 text-xs">
            {[2, 4, 8].map((size) => <option key={size} value={size}>{t("ide.spaces", { n: size })}</option>)}
          </Select>
        </label>
        <div className="flex items-center justify-between gap-2">
          <span>{t("ide.wrap")}</span>
          <Switch size="sm" checked={prefs.wrap} onCheckedChange={(wrap) => onPrefs({ ...prefs, wrap })} aria-label={t("ide.wrap")} />
        </div>
        <div className="flex items-center justify-between gap-2">
          <span title={t("ide.formatOnSaveHint")}>{t("ide.formatOnSave")}<span className="block text-micro text-muted-foreground">{t("ide.formatOnSaveHint")}</span></span>
          <Switch size="sm" checked={prefs.formatOnSave} onCheckedChange={(formatOnSave) => onPrefs({ ...prefs, formatOnSave })} aria-label={t("ide.formatOnSave")} />
        </div>
        <div className="flex items-center justify-between gap-2">
          <span>{t("ide.aiInline")}<span className="block text-micro text-muted-foreground">{t("ide.aiInlineHint")}</span></span>
          <Switch size="sm" checked={prefs.aiInline} onCheckedChange={(aiInline) => onPrefs({ ...prefs, aiInline })} aria-label={t("ide.aiInline")} />
        </div>
        <label className="flex items-center justify-between gap-2">
          <span>{t("ideMore.autoSave")}<span className="block text-micro text-muted-foreground">{t("ideMore.autoSaveHint")}</span></span>
          <Select value={prefs.autoSave} onChange={(event) => onPrefs({ ...prefs, autoSave: event.target.value as EditorPrefs["autoSave"] })} className="h-7 w-32 shrink-0 text-xs" aria-label={t("ideMore.autoSave")}>
            <option value="off">{t("ideMore.autoSaveOff")}</option>
            <option value="delay">{t("ideMore.autoSaveDelay")}</option>
            <option value="focus">{t("ideMore.autoSaveFocus")}</option>
          </Select>
        </label>
        <div className="flex items-center justify-between gap-2">
          <span>{t("ideMore.trimTrailing")}</span>
          <Switch size="sm" checked={prefs.trimTrailing} onCheckedChange={(trimTrailing) => onPrefs({ ...prefs, trimTrailing })} aria-label={t("ideMore.trimTrailing")} />
        </div>
        <div className="flex items-center justify-between gap-2">
          <span>{t("ideMore.finalNewline")}</span>
          <Switch size="sm" checked={prefs.finalNewline} onCheckedChange={(finalNewline) => onPrefs({ ...prefs, finalNewline })} aria-label={t("ideMore.finalNewline")} />
        </div>
        <p className="pt-1 text-micro font-medium">{t("ide.shortcuts")}</p>
        <p className="text-micro leading-relaxed text-muted-foreground">{t("ide.shortcutsList")} · {t("ideMore.shortcutsMore")}</p>
      </section>
      <section className="space-y-1 border-t pt-4">
        <h3 className="text-xs font-semibold">{t("ide.projectFiles")}</h3>
        {configFiles === null ? (
          <p className="text-muted-foreground">{t("ide.loading")}</p>
        ) : configFiles.length === 0 ? (
          <p className="text-muted-foreground">{t("ide.projectFilesNone")}</p>
        ) : (
          <ul>
            {configFiles.map((path) => (
              <li key={path}>
                <PlainButton type="button" className="flex w-full items-center gap-1.5 rounded px-1 py-0.5 text-left hover:bg-muted md:min-h-0" onClick={() => onOpen(path)}>
                  <FileCog className="h-3.5 w-3.5 shrink-0 text-muted-foreground" /><span className="truncate font-mono">{path}</span>
                </PlainButton>
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  );
}
