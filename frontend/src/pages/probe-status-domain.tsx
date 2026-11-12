// A status page's own domain: the field, a check before saving and how to
// put it behind HTTPS.
import "@/i18n/pages/status-domain";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { useI18n } from "@/i18n";

/** The domain as the server stores it, or null when it can't be one. */
export function cleanStatusDomain(value: string): string | null {
  const domain = value.trim().toLowerCase().replace(/\.$/, "");
  if (!domain) return "";
  const labels = domain.split(".");
  if (domain.length > 253 || labels.length < 2 || /^[\d.]+$/.test(domain)) return null;
  return labels.every((label) => /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(label)) ? domain : null;
}

export function nginxSnippet(domain: string, panel: string) {
  return [
    "server {",
    "    listen 443 ssl;",
    `    server_name ${domain};`,
    "    # ssl_certificate / ssl_certificate_key ...",
    "    location / {",
    `        proxy_pass ${panel};`,
    "        proxy_set_header Host $host;",
    "        proxy_ssl_verify off;",
    "    }",
    "}",
  ].join("\n");
}

export function StatusDomainField({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  const { t } = useI18n();
  const domain = cleanStatusDomain(value);
  return (
    <div className="space-y-2">
      <Field label={t("statusDomain.label")} hint={t("statusDomain.hint")} error={domain === null ? t("statusDomain.invalid") : undefined}>
        <Input value={value} maxLength={253} placeholder={t("statusDomain.placeholder")} onChange={(event) => onChange(event.target.value)} />
      </Field>
      {domain && (
        <details className="rounded-lg border px-3 py-2 text-xs">
          <summary className="cursor-pointer text-muted-foreground">{t("statusDomain.howTo")}</summary>
          <p className="mt-2 text-muted-foreground">{t("statusDomain.howToText")}</p>
          <pre className="mt-2 overflow-x-auto rounded bg-muted p-2 font-mono">{nginxSnippet(domain, window.location.origin)}</pre>
        </details>
      )}
    </div>
  );
}
