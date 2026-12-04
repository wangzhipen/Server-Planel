// Reading what the website operations report: sites, existing nginx sites and
// certificates.
import type { SiteAccess } from "@/pages/website-access";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { text } from "@/pages/operations/shared";

export type WebsiteSslStatus = {
  state: "normal" | "expiring" | "expired" | "missing" | "unknown";
  issuer?: string;
  domains?: string[];
  issuedAt?: string;
  expiresAt?: string;
  daysRemaining?: number;
};

export function parseWebsiteSslStatus(
  output: string,
  now = new Date(),
): WebsiteSslStatus {
  const lines = output.split(/\r?\n/).map((line) => line.trim());
  const findValue = (keys: string[]) => {
    const line = lines.find((item) =>
      keys.some((key) => new RegExp(`^${key}\\s*[:=]`, "i").test(item)),
    );
    return line?.replace(/^[^:=]+\s*[:=]\s*/, "").trim() || undefined;
  };
  const expiresAt = findValue(["notAfter", "expires", "expiresAt", "expiry"]);
  const issuedAt = findValue(["notBefore", "issued", "issuedAt"]);
  const issuer = findValue(["issuer"]);
  const subject = findValue(["subject", "domains", "domain"]);
  const expiry = expiresAt ? new Date(expiresAt) : undefined;
  const hasCertificate = Boolean(
    issuer ||
    issuedAt ||
    expiresAt ||
    subject ||
    /certificate|ssl|tls/i.test(output),
  );
  if (!output.trim() || !hasCertificate || /unavailable/i.test(output))
    return { state: "unknown" };
  if (/not configured|missing/i.test(output)) return { state: "missing" };
  if (!expiry || Number.isNaN(expiry.getTime()))
    return {
      state: "normal",
      issuer,
      domains: subject?.split(/[,\s]+/).filter(Boolean),
      issuedAt,
      expiresAt,
    };
  const daysRemaining = Math.ceil(
    (expiry.getTime() - now.getTime()) / 86_400_000,
  );
  return {
    state:
      daysRemaining < 0
        ? "expired"
        : daysRemaining <= 30
          ? "expiring"
          : "normal",
    issuer,
    domains: subject?.split(/[,\s]+/).filter(Boolean),
    issuedAt,
    expiresAt,
    daysRemaining,
  };
}

export function WebsiteSslCard({ output }: { output: string }) {
  const { t } = useI18n();
  const status = parseWebsiteSslStatus(output);
  const stateLabel = {
    normal: t("core.sslNormal"),
    expiring: t("core.sslExpiring"),
    expired: t("core.sslExpired"),
    missing: t("core.sslMissing"),
    unknown: t("core.sslUnknown"),
  }[status.state];
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("core.sslStatus")}</CardTitle>
        <CardDescription>{t("core.sslReadOnlyBoundary")}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-2 text-sm md:grid-cols-2">
        <p>
          <strong>{t("core.status")}:</strong> {stateLabel}
        </p>
        <p>
          <strong>{t("core.sslDaysRemaining")}:</strong>{" "}
          {status.daysRemaining ?? "—"}
        </p>
        <p>
          <strong>{t("core.sslIssuer")}:</strong> {status.issuer || "—"}
        </p>
        <p>
          <strong>{t("core.sslDomains")}:</strong>{" "}
          {status.domains?.join(", ") || "—"}
        </p>
        <p>
          <strong>{t("core.sslIssuedAt")}:</strong>{" "}
          {formatTimestamp(status.issuedAt)}
        </p>
        <p>
          <strong>{t("core.sslExpiresAt")}:</strong>{" "}
          {formatTimestamp(status.expiresAt)}
        </p>
      </CardContent>
    </Card>
  );
}

export type ManagedSite = {
  domain: string;
  enabled: boolean;
  port: number;
  root: string;
  proxy: string;
  file: string;
  /** "<cluster id> <namespace>/<ingress>" when the K8s module published it. */
  k8s?: string;
  /** "php" for a PHP-FPM site. */
  kind?: string;
} & SiteAccess;

/** Parses the website "list" operation: tab-separated "site" rows plus one
 * "nginx" row (installed|missing, systemd state), plus "iis" on Windows and
 * "apache" (unit, state, name-based vhosts) when Apache runs on Linux. */
export function parseWebsiteList(output: string): { sites: ManagedSite[]; nginx?: { installed: boolean; state: string; foreign?: string }; iis: boolean; apache?: { unit: string; vhosts: number } } {
  const sites: ManagedSite[] = [];
  let nginx: { installed: boolean; state: string; foreign?: string } | undefined;
  let iis = false;
  let apache: { unit: string; vhosts: number } | undefined;
  for (const line of output.replace(/\r/g, "").split("\n")) {
    const fields = line.split("\t");
    if (fields[0] === "site" && fields.length >= 7) {
      const domain = fields[1].trim().split(/\s+/)[0] || fields[6].replace(/^server-panel-|\.conf(\.disabled)?$/g, "");
      sites.push({
        domain, enabled: fields[2] === "1", port: Number(fields[3]) || 80, root: fields[4].trim(), proxy: fields[5].trim(), file: fields[6].trim(), k8s: (fields[7] || "").trim() || undefined,
        kind: (fields[8] || "").trim() || undefined, authUser: (fields[9] || "").trim() || undefined,
        allow: (fields[10] || "").split(",").map((value) => value.trim()).filter(Boolean), rateLimit: Number(fields[11]) || undefined,
      });
    } else if (fields[0] === "nginx" && fields.length >= 3) {
      // "foreign": an nginx another tool (e.g. BaoTa) runs and manages.
      nginx = fields[1] === "foreign" ? { installed: false, state: fields[2].trim(), foreign: (fields[3] || "").trim() || "nginx" } : { installed: fields[1] === "installed", state: fields[2].trim() };
    } else if (fields[0] === "iis") {
      iis = true; // Windows: IIS runs and usually holds port 80
    } else if (fields[0] === "apache" && fields.length >= 2) {
      // Linux: Apache serves sites and holds ports 80/443.
      apache = { unit: fields[1].trim() || "apache", vhosts: Number(fields[3]) || 0 };
    }
  }
  sites.sort((a, b) => a.domain.localeCompare(b.domain));
  return { sites, nginx, iis, apache };
}

/** A server block the panel did not create, read from `nginx -T`. */
export type ExistingSite = { names: string[]; listen: string[]; root: string; proxy: string; file: string };

/** Reads the server blocks out of the "T<TAB>"-tagged `nginx -T` lines of
 * the website list, skipping the panel's own server-panel-* files. */
export function parseExistingSites(output: string): ExistingSite[] {
  const sites: ExistingSite[] = [];
  let file = "";
  let depth = 0;
  let current: (ExistingSite & { depth: number }) | null = null;
  for (const raw of output.replace(/\r/g, "").split("\n")) {
    if (!raw.startsWith("T\t")) continue;
    const line = raw.slice(2);
    const marker = /^# configuration file (.+):$/.exec(line.trim());
    if (marker) { file = marker[1]; depth = 0; current = null; continue; }
    const text = line.replace(/#.*$/, "").trim();
    if (!text) continue;
    if (!current && /^server\s*\{/.test(text) && !/\/(server-panel|sp-staging)-[^/]*$/.test(file)) {
      current = { names: [], listen: [], root: "", proxy: "", file, depth };
    }
    if (current && depth === current.depth + 1) {
      const directive = /^(listen|server_name|root)\s+([^;]+);/.exec(text);
      if (directive?.[1] === "listen") current.listen.push(directive[2].trim().split(/\s+/)[0]);
      if (directive?.[1] === "server_name") current.names.push(...directive[2].trim().split(/\s+/).filter((name) => name !== "_" && name !== '""'));
      if (directive?.[1] === "root" && !current.root) current.root = directive[2].trim();
    }
    if (current && !current.proxy) {
      const proxy = /proxy_pass\s+([^;]+);/.exec(text);
      if (proxy) current.proxy = proxy[1].trim();
    }
    if (current && !current.root && depth > current.depth + 1) {
      const root = /^root\s+([^;]+);/.exec(text);
      if (root) current.root = root[1].trim();
    }
    for (const char of text) {
      if (char === "{") depth += 1;
      if (char === "}") {
        depth -= 1;
        if (current && depth === current.depth) {
          const { depth: _depth, ...site } = current;
          if (!site.listen.length) site.listen.push("80");
          sites.push(site);
          current = null;
        }
      }
    }
  }
  return sites;
}

export function websiteFailure(message: string, tx: (zh: string, en: string) => string) {
  const value = message.toLowerCase();
  if (value.includes("nginx is not installed")) return tx("这台主机没有安装 Nginx，请先到软件清单安装。", "Nginx is not installed; install it from Software first.");
  if (value.includes("nginx: [emerg]") || value.includes("test failed")) return tx("Nginx 配置校验失败，已自动回滚：", "Nginx rejected the config and it was rolled back: ") + message.split("\n").find((line) => line.includes("[emerg]"))?.trim();
  if (value.includes("symlink")) return tx("根目录包含符号链接或非法路径。", "The root contains a symlink or an unexpected path.");
  return message.split("\n").filter(Boolean).slice(-3).join(" ");
}
