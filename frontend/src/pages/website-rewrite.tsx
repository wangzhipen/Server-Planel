// The site settings' rewrite tab: a framework rewrite template, custom
// rewrite lines and path redirects (internal/sitessl/rewrite.go).
import "@/i18n/pages/site-rewrite";
import { Plus, Trash2 } from "lucide-react";
import { useI18n } from "@/i18n";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { AIFillButton } from "@/components/ai-entry/lazy";

export type RewriteTemplate = "none" | "wordpress" | "laravel" | "thinkphp" | "typecho" | "spa";
export type PathRule = { from: string; to: string; code: number; prefix: boolean };
export type RewriteState = { template: RewriteTemplate; custom: string; paths: PathRule[] };

const templates: RewriteTemplate[] = ["none", "wordpress", "laravel", "thinkphp", "typecho", "spa"];
// The rule each template applies to missing files, as rewrite.go writes it.
const rules: Record<Exclude<RewriteTemplate, "none">, string> = {
  wordpress: "rewrite ^ /index.php last;",
  laravel: "rewrite ^ /index.php last;",
  thinkphp: "rewrite ^(.*)$ /index.php?s=$1 last;",
  typecho: "rewrite ^(.*)$ /index.php$1 last;",
  spa: "rewrite ^ /index.html last;",
};

/** The state read from saved settings. */
export function rewriteFromSettings(rewrite?: { template: string; custom?: string }, paths?: PathRule[]): RewriteState {
  const template = rewrite && rewrite.template in rules ? (rewrite.template as RewriteTemplate) : "none";
  return { template, custom: rewrite?.custom || "", paths: paths || [] };
}

/** The request fields for saving: null rewrite and no paths remove the files. */
export function rewritePayload(state: RewriteState) {
  const custom = state.custom.trim();
  const rewrite = state.template === "none" ? (custom ? { template: "custom", custom } : null) : { template: state.template, custom };
  const paths = state.paths.filter((rule) => rule.from.trim() || rule.to.trim()).map((rule) => ({ ...rule, from: rule.from.trim(), to: rule.to.trim() }));
  return { rewrite, paths };
}

/** How many rules the tab holds, for its count badge. */
export function rewriteCount(state: RewriteState) {
  return (state.template === "none" ? 0 : 1) + (state.custom.trim() ? 1 : 0) + state.paths.filter((rule) => rule.from.trim()).length;
}

export function RewriteTab({ value, onChange, proxy }: { value: RewriteState; onChange: (next: RewriteState) => void; proxy: boolean }) {
  const { t } = useI18n();
  const setRule = (index: number, change: Partial<PathRule>) => onChange({ ...value, paths: value.paths.map((rule, i) => (i === index ? { ...rule, ...change } : rule)) });
  return (
    <div className="space-y-5 text-sm">
      {proxy ? (
        <Alert>{t("siteRewrite.proxyNote")}</Alert>
      ) : (
        <Field label={t("siteRewrite.template")} hint={value.template === "none" ? t("siteRewrite.templateHint") : t(`siteRewrite.templates.${value.template}.hint`)}>
          <Select value={value.template} onChange={(event) => onChange({ ...value, template: event.target.value as RewriteTemplate })}>
            {templates.map((name) => <option key={name} value={name}>{t(`siteRewrite.templates.${name}.label`)}</option>)}
          </Select>
        </Field>
      )}
      {!proxy && value.template !== "none" ? (
        <pre className="overflow-x-auto rounded-lg border bg-muted/40 p-3 text-xs leading-5">{`if (!-e $request_filename) {\n    ${rules[value.template]}\n}`}</pre>
      ) : null}
      <div className="-mb-2 flex justify-end"><AIFillButton kind="nginx" field={t("siteRewrite.custom")} hint="rewrite / location directives for this website, at most 1500 characters" value={value.custom} onFill={(custom) => onChange({ ...value, custom: custom.slice(0, 1500) })} /></div>
      <Field label={t("siteRewrite.custom")} hint={t("siteRewrite.customHint")}>
        <Textarea value={value.custom} onChange={(event) => onChange({ ...value, custom: event.target.value })} rows={4} maxLength={1500} className="font-mono text-xs" placeholder={"rewrite ^/old-blog/(.*)$ /blog/$1 last;"} spellCheck={false} />
      </Field>
      <div className="space-y-2">
        <div>
          <p className="font-medium">{t("siteRewrite.paths")}</p>
          <p className="text-xs text-muted-foreground">{t("siteRewrite.pathsHint")}</p>
        </div>
        {value.paths.length === 0 ? <p className="text-xs text-muted-foreground">{t("siteRewrite.empty")}</p> : null}
        {value.paths.map((rule, index) => (
          <div key={index} className="grid gap-2 rounded-lg border p-2 sm:grid-cols-[1fr_1fr_auto_auto] sm:items-center">
            <Input value={rule.from} onChange={(event) => setRule(index, { from: event.target.value })} placeholder="/old" aria-label={t("siteRewrite.from")} className="font-mono" />
            <Input value={rule.to} onChange={(event) => setRule(index, { to: event.target.value })} placeholder="/new  https://…" aria-label={t("siteRewrite.to")} className="font-mono" />
            <Select value={String(rule.code)} onChange={(event) => setRule(index, { code: Number(event.target.value) })} aria-label="HTTP">
              <option value="301">{t("siteRewrite.permanent")}</option>
              <option value="302">{t("siteRewrite.temporary")}</option>
            </Select>
            <div className="flex items-center justify-between gap-2">
              <label className="flex items-center gap-1 text-xs" title={t("siteRewrite.prefixHint")}>
                <Checkbox checked={rule.prefix} onChange={(event) => setRule(index, { prefix: event.target.checked })} />
                {t("siteRewrite.prefix")}
              </label>
              <Button type="button" size="sm" variant="ghost" aria-label={t("siteRewrite.remove")} onClick={() => onChange({ ...value, paths: value.paths.filter((_, i) => i !== index) })}><Trash2 className="h-4 w-4" /></Button>
            </div>
          </div>
        ))}
        <Button type="button" size="sm" variant="outline" disabled={value.paths.length >= 30} onClick={() => onChange({ ...value, paths: [...value.paths, { from: "", to: "", code: 301, prefix: false }] })}><Plus className="h-4 w-4" />{t("siteRewrite.add")}</Button>
      </div>
    </div>
  );
}
