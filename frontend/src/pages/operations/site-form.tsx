// The site form: a three-step wizard for a new site (kind, address, backup and
// review), one form for editing an existing site.
import type { ReactNode } from "react";
import { Loader2 } from "lucide-react";
import { Wizard } from "@/components/wizard";
import { WizardAssist } from "@/components/ai-entry/wizard-assist";
import { fillSite } from "@/lib/wizard-fill";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/inspection-fixes";
import { useI18n } from "@/i18n";
import type { ManagedSite } from "@/pages/operations/website-parsers";
import { BlueprintChoices, type BlueprintSummary } from "@/pages/operations/blueprint-launch";
import "@/i18n/pages/site-form";

const domainPattern = /^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*$/;

export type SiteMode = "static" | "php" | "proxy";
export type SiteDraft = { domain: string; mode: SiteMode; root: string; rootTouched: boolean; proxy: string; port: string; backup: boolean };
type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

/** base is where new sites go: /var/www/ on Linux, C:/www/ on Windows. */
export function draftFor(site?: ManagedSite, base = "/var/www/"): SiteDraft {
  if (!site) return { domain: "", mode: "static", root: base, rootTouched: false, proxy: "http://127.0.0.1:3000", port: "80", backup: true };
  return { domain: site.domain, mode: site.proxy ? "proxy" : site.kind === "php" ? "php" : "static", root: site.root || `${base}${site.domain}`, rootTouched: true, proxy: site.proxy || "http://127.0.0.1:3000", port: String(site.port || 80), backup: false };
}

/** taken: domains of existing sites; existsText says one is reused. */
export function draftError(draft: SiteDraft, tx: Tx, windows = false, taken: string[] = [], existsText = "") {
  if (!domainPattern.test(draft.domain.trim())) return tx("请输入有效域名，例如 example.com", "Enter a valid domain, e.g. example.com");
  if (taken.some((domain) => domain.toLowerCase() === draft.domain.trim().toLowerCase())) return existsText;
  const port = Number(draft.port);
  if (!Number.isInteger(port) || port < 1 || port > 65535) return tx("端口需在 1-65535 之间", "Port must be 1-65535");
  if (windows && draft.mode === "static" && !/^[A-Za-z]:\/[A-Za-z0-9._\-/]+$/.test(draft.root.trim())) return tx("根目录需为盘符路径，例如 C:/www/example.com，只能包含字母、数字和 . _ - /", "Root must be a drive path such as C:/www/example.com, of letters, digits and . _ - /");
  if (!windows && draft.mode !== "proxy" && !/^\/[A-Za-z0-9._\-/]+$/.test(draft.root.trim())) return tx("根目录需为绝对路径，只能包含字母、数字和 . _ - /", "Root must be an absolute path of letters, digits and . _ - /");
  if (draft.mode === "proxy" && !/^https?:\/\/[A-Za-z0-9._\-:/?=&]+$/.test(draft.proxy.trim())) return tx("代理地址需以 http:// 或 https:// 开头", "Proxy target must start with http:// or https://");
  return "";
}

export function modeLabel(mode: SiteMode, tx: Tx) {
  return mode === "static" ? tx("静态网站", "Static site") : mode === "php" ? tx("PHP 网站", "PHP site") : tx("反向代理", "Reverse proxy");
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[7rem_1fr] gap-3 border-b py-2 text-sm last:border-b-0">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-all">{children}</dd>
    </div>
  );
}

export function SiteForm({ draft, onChange, site, windowsHost, rootBase, saving, onCancel, onSave, onBlueprint, taken = [] }: {
  draft: SiteDraft;
  onChange: (draft: SiteDraft) => void;
  /** The site being edited; none for a new site. */
  site?: ManagedSite;
  windowsHost: boolean;
  rootBase: string;
  saving: boolean;
  onCancel: () => void;
  /** Throws when the site was not saved; the form keeps what was entered. */
  onSave: () => Promise<void>;
  /** "From a blueprint" (design B): a new site on Linux can start from a recipe. */
  onBlueprint?: (blueprint: BlueprintSummary) => void;
  /** Domains of the host's existing sites; a new site may not reuse one. */
  taken?: string[];
}) {
  const { tx, t } = useI18n();
  const update = (patch: Partial<SiteDraft>) => onChange({ ...draft, ...patch });
  const used = site ? [] : taken;
  const error = draftError(draft, tx, windowsHost, used, t("inspectionFixes.siteExists"));
  const modes = windowsHost ? (["static", "proxy"] as const) : (["static", "php", "proxy"] as const);

  const kind = (
    <div className={`grid gap-2 ${windowsHost ? "grid-cols-2" : "grid-cols-1 sm:grid-cols-3"}`} role="radiogroup" aria-label={t("siteForm.kindOfSite")}>
      {modes.map((mode) => (
        <PlainButton key={mode} role="radio" aria-checked={draft.mode === mode} onClick={() => update({ mode })} className={`rounded-xl border p-3 text-left text-sm transition-colors ${draft.mode === mode ? "border-primary bg-primary/5" : "hover:bg-muted/50"}`}>
          <p className="font-medium">{modeLabel(mode, tx)}</p>
          <p className="mt-0.5 text-xs text-muted-foreground">{mode === "static" ? t("siteForm.serveFilesFromA") : mode === "php" ? t("siteForm.runsThroughPhpFpm") : t("siteForm.forwardToALocal")}</p>
        </PlainButton>
      ))}
    </div>
  );
  const address = (
    <div className="space-y-3">
      <label className="block space-y-1.5 text-sm">
        <span className="text-muted-foreground">{t("siteForm.domain")}</span>
        <Input autoFocus={!site} disabled={Boolean(site)} value={draft.domain} onChange={(event) => { const domain = event.target.value.trim(); update({ domain, root: draft.rootTouched ? draft.root : `${rootBase}${domain}` }); }} placeholder="example.com" className="h-10" />
      </label>
      {draft.mode !== "proxy" ? (
        <label className="block space-y-1.5 text-sm">
          <span className="text-muted-foreground">{t("siteForm.siteRootCreatedIf")}</span>
          <Input value={draft.root} onChange={(event) => update({ root: event.target.value, rootTouched: true })} className="h-10 font-mono" />
        </label>
      ) : (
        <label className="block space-y-1.5 text-sm">
          <span className="text-muted-foreground">{t("siteForm.proxyTarget")}</span>
          <Input value={draft.proxy} onChange={(event) => update({ proxy: event.target.value })} placeholder="http://127.0.0.1:3000" className="h-10 font-mono" />
        </label>
      )}
      <label className="block space-y-1.5 text-sm">
        <span className="block text-muted-foreground">{t("siteForm.listenPort")}</span>
        <Input type="number" min={1} max={65535} value={draft.port} onChange={(event) => update({ port: event.target.value })} className="h-10 w-32" />
      </label>
    </div>
  );

  if (site) {
    return (
      <div className="space-y-3">
        {kind}
        {address}
        {error && <p className="text-xs text-destructive">{error}</p>}
        <div className="flex justify-end gap-2 pt-1">
          <Button variant="outline" onClick={onCancel} disabled={saving}>{t("common.cancel")}</Button>
          <Button onClick={() => void onSave().catch(() => undefined)} disabled={saving || Boolean(error)}>{saving && <Loader2 className="h-4 w-4 animate-spin" />}{t("siteForm.save")}</Button>
        </div>
      </div>
    );
  }
  return (
    <div className="space-y-3">
    <WizardAssist kind="site" hint={`Host OS: ${windowsHost ? "Windows (no PHP; roots like C:/www/<domain>)" : "Linux (roots like /var/www/<domain>)"}. Allowed kinds: ${modes.join(", ")}.`} onFill={(fields) => onChange(fillSite(draft, fields, modes, rootBase))} />
    <Wizard
      onCancel={onCancel}
      onFinish={onSave}
      finishLabel={t("siteForm.createTheSite")}
      steps={[
        { id: "kind", title: t("siteForm.kind"), description: t("siteForm.howTheSiteServes"), content: !windowsHost && onBlueprint ? <div className="space-y-3">{kind}<BlueprintChoices onPick={onBlueprint} /></div> : kind },
        { id: "address", title: t("siteForm.address"), description: t("siteForm.domainFolderOrProxy"), content: address, validate: () => draftError(draft, tx, windowsHost, used, t("inspectionFixes.siteExists")) || undefined },
        {
          // Checked again: going back to change the kind can make the address wrong.
          id: "review", title: t("siteForm.backupAndReview"), validate: () => draftError(draft, tx, windowsHost, used, t("inspectionFixes.siteExists")) || undefined, content: (
            <div className="space-y-3">
              <dl className="rounded-lg border px-3">
                <Row label={t("siteForm.domain")}>{draft.domain}</Row>
                <Row label={t("siteForm.kind")}>{modeLabel(draft.mode, tx)}</Row>
                <Row label={draft.mode === "proxy" ? t("siteForm.proxyTarget") : t("siteForm.root")}><code className="font-mono text-xs">{draft.mode === "proxy" ? draft.proxy : draft.root}</code></Row>
                <Row label={t("siteForm.port")}>{draft.port}</Row>
              </dl>
              {draft.mode !== "proxy" && (
                <label className="flex items-start gap-2 text-sm">
                  <Checkbox className="mt-0.5" checked={draft.backup} onChange={(event) => update({ backup: event.target.checked })} />
                  <span>{t("siteForm.backUpTheSite")}<span className="block text-xs text-muted-foreground">{t("siteForm.keptInTheBackup")}</span></span>
                </label>
              )}
              <p className="text-xs text-muted-foreground">{t("siteForm.theConfigIsChecked")}</p>
            </div>
          ),
        },
      ]}
    />
    </div>
  );
}
