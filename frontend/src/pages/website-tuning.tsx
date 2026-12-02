// The "Performance" tab of the site settings: PHP version, compression,
// browser caching, hotlink protection, upload and speed limits, error pages
// (internal/sitessl/tuning.go).
import { useI18n } from "@/i18n";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { Field } from "@/components/ui/field";
import "@/i18n/pages/site-tuning";

export type Hotlink = { allowed: string[]; empty: boolean; extensions: string[] };
export type Tuning = { gzip: boolean; cacheDays: number; hotlink?: Hotlink; uploadMB: number; rateKB: number; errorPages?: Record<string, string> };
export type PHPSocket = { path: string; version?: string };
export type TuningState = { tuning: Tuning; hotlinkOn: boolean; allowed: string; types: string; php: string };

const defaultTypes = "jpg jpeg png gif webp svg mp4 mp3";
const words = (text: string) => text.split(/[\s,，;；]+/).map((value) => value.trim()).filter(Boolean);
const field = "h-9 rounded-lg border bg-background px-3 text-sm";

export function tuningFromSettings(tuning?: Tuning, php?: string): TuningState {
  const value = tuning || { gzip: false, cacheDays: 0, uploadMB: 0, rateKB: 0 };
  return { tuning: { ...value, errorPages: { ...(value.errorPages || {}) } }, hotlinkOn: Boolean(value.hotlink), allowed: (value.hotlink?.allowed || []).join("\n"), types: (value.hotlink?.extensions || []).join(" ") || defaultTypes, php: php || "" };
}

export function tuningPayload(state: TuningState) {
  const { tuning } = state;
  return {
    tuning: { ...tuning, hotlink: state.hotlinkOn ? { allowed: words(state.allowed), empty: tuning.hotlink?.empty ?? true, extensions: words(state.types) } : undefined },
    php: state.php || undefined,
  };
}

export const tuningCount = (state: TuningState) => [state.tuning.gzip, state.tuning.cacheDays > 0, state.hotlinkOn, state.tuning.uploadMB > 0, state.tuning.rateKB > 0, Boolean(state.tuning.errorPages?.["404"]?.trim()), Boolean(state.tuning.errorPages?.["50x"]?.trim())].filter(Boolean).length;

export function TuningTab({ value, onChange, sockets, phpSite }: { value: TuningState; onChange: (next: TuningState) => void; sockets: PHPSocket[]; phpSite: boolean }) {
  const { t } = useI18n();
  const set = (patch: Partial<Tuning>) => onChange({ ...value, tuning: { ...value.tuning, ...patch } });
  const number = (text: string) => Math.max(0, Math.floor(Number(text) || 0));
  const known = sockets.some((socket) => socket.path === value.php);
  return <div className="space-y-4">
    {phpSite && <div className="space-y-1"><p className="font-medium">{t("siteTuning.php")}</p>
      {sockets.length ? <Select className={`${field} w-auto`} value={value.php} onChange={(event) => onChange({ ...value, php: event.target.value })}>
        {!known && value.php && <option value={value.php}>{t("siteTuning.phpUnknown")} · {value.php}</option>}
        {sockets.map((socket) => <option key={socket.path} value={socket.path}>{socket.version ? `PHP ${socket.version}` : socket.path} · {socket.path}</option>)}
      </Select> : <p className="text-xs text-destructive">{t("siteTuning.phpNone")}</p>}
      <p className="text-xs text-muted-foreground">{t("siteTuning.phpHint")}</p>
    </div>}
    <label className="flex items-start gap-2"><Checkbox className="mt-0.5" checked={value.tuning.gzip} onChange={(event) => set({ gzip: event.target.checked })} /><span><span className="font-medium">{t("siteTuning.gzip")}</span><span className="block text-xs text-muted-foreground">{t("siteTuning.gzipHint")}</span></span></label>
    <div className="flex items-start gap-2">
      <Checkbox className="mt-0.5" checked={value.tuning.cacheDays > 0} onChange={(event) => set({ cacheDays: event.target.checked ? 7 : 0 })} />
      <span className="flex-1"><span className="flex items-center gap-2 font-medium">{t("siteTuning.cache")}{value.tuning.cacheDays > 0 && <><Input type="number" min={1} max={365} className={`${field} w-20`} value={value.tuning.cacheDays} onChange={(event) => set({ cacheDays: Math.min(365, number(event.target.value)) })} /><span className="font-normal text-muted-foreground">{t("siteTuning.cacheDays")}</span></>}</span><span className="block text-xs text-muted-foreground">{t("siteTuning.cacheHint")}</span></span>
    </div>
    <div className="space-y-2">
      <label className="flex items-start gap-2"><Checkbox className="mt-0.5" checked={value.hotlinkOn} onChange={(event) => onChange({ ...value, hotlinkOn: event.target.checked })} /><span><span className="font-medium">{t("siteTuning.hotlink")}</span><span className="block text-xs text-muted-foreground">{t("siteTuning.hotlinkHint")}</span></span></label>
      {value.hotlinkOn && <div className="ml-6 grid gap-2 sm:grid-cols-2">
        <Field label={t("siteTuning.hotlinkAllowed")}><Textarea rows={3} spellCheck={false} className="w-full rounded-lg border bg-background p-2 font-mono text-sm" value={value.allowed} onChange={(event) => onChange({ ...value, allowed: event.target.value })} placeholder="*.example.com" /></Field>
        <div className="space-y-2">
          <Field label={t("siteTuning.hotlinkTypes")}><Input className={`${field} w-full font-mono`} value={value.types} onChange={(event) => onChange({ ...value, types: event.target.value })} /></Field>
          <label className="flex items-center gap-2 text-xs"><Checkbox checked={value.tuning.hotlink?.empty ?? true} onChange={(event) => set({ hotlink: { allowed: [], extensions: [], ...value.tuning.hotlink, empty: event.target.checked } })} />{t("siteTuning.hotlinkEmpty")}</label>
        </div>
      </div>}
    </div>
    <div className="grid gap-3 sm:grid-cols-2">
      <div className="space-y-1"><p className="font-medium">{t("siteTuning.upload")} (MB)</p><Input type="number" min={0} max={10240} className={`${field} w-32`} value={value.tuning.uploadMB} onChange={(event) => set({ uploadMB: Math.min(10240, number(event.target.value)) })} /><p className="text-xs text-muted-foreground">{t("siteTuning.uploadHint")}</p></div>
      <div className="space-y-1"><p className="font-medium">{t("siteTuning.rate")}</p><Input type="number" min={0} className={`${field} w-32`} value={value.tuning.rateKB} onChange={(event) => set({ rateKB: number(event.target.value) })} /><p className="text-xs text-muted-foreground">{t("siteTuning.rateHint")}</p></div>
    </div>
    <div className="space-y-2">
      <p className="font-medium">{t("siteTuning.errors")}</p>
      <p className="text-xs text-muted-foreground">{t("siteTuning.errorsHint")}</p>
      <div className="grid gap-2 sm:grid-cols-2">
        {(["404", "50x"] as const).map((code) => <Field key={code} label={t(`siteTuning.error${code}`)}><Textarea rows={3} maxLength={2000} className="w-full rounded-lg border bg-background p-2 text-sm" value={value.tuning.errorPages?.[code] || ""} placeholder={t("siteTuning.off")} onChange={(event) => set({ errorPages: { ...value.tuning.errorPages, [code]: event.target.value } })} /></Field>)}
      </div>
    </div>
  </div>;
}
