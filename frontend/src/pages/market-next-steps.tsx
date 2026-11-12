// "Next steps" after a software market install: what to do with what was
// just installed, built from the install script's results (port, config,
// credentials, service, logs, URL) and what kind of software it is.
import "@/i18n/pages/market-next";
import { useState } from "react";
import { ArrowRight, Copy, ExternalLink, Shield } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";

export type NextStep =
  | { id: string; kind: "url"; url: string }
  | { id: string; kind: "port"; port: string }
  | { id: string; kind: "link"; key: string; href: string; vars?: Record<string, string> }
  | { id: string; kind: "copy"; value: string };

const databases = new Set(["mysql", "mariadb", "postgresql", "mongodb", "redis"]);
const webServers = new Set(["nginx", "openresty", "tengine", "caddy", "haproxy"]);
const runtimes = new Set(["jdk", "nodejs", "python", "go", "bun", "deno", "dotnet", "ruby", "rust"]);

function parentDir(value: string) {
  const clean = value.replace(/\/+$/, "");
  const index = clean.lastIndexOf("/");
  return index > 0 ? clean.slice(0, index) : "/";
}

/** Next steps for an installed app from its install results. */
export function nextSteps(app: string, results: Array<{ key: string; value: string }>, hostId: string): NextStep[] {
  const get = (key: string) => results.find((item) => item.key === key)?.value?.trim() || "";
  const host = `/app/hosts/${encodeURIComponent(hostId)}`;
  const files = (path: string, dir: boolean) => `${host}/files?path=${encodeURIComponent(dir ? path : parentDir(path))}`;
  const steps: NextStep[] = [];
  const url = get("url");
  if (/^https?:\/\//.test(url)) steps.push({ id: "url", kind: "url", url });
  const port = get("port").split(/[ ,，]/)[0];
  if (/^\d{1,5}$/.test(port) && Number(port) > 0 && Number(port) < 65536) steps.push({ id: "port", kind: "port", port });
  const secret = get("secret");
  if (secret.startsWith("/")) steps.push({ id: "secret", kind: "link", key: "secret", href: files(secret, false), vars: { path: secret } });
  const config = get("config");
  if (config.startsWith("/")) steps.push({ id: "config", kind: "link", key: "config", href: files(config, false), vars: { path: config } });
  const service = get("service").split(/[ ,]/)[0];
  if (service) steps.push({ id: "service", kind: "link", key: "service", href: `${host}/services?q=${encodeURIComponent(service)}`, vars: { name: service } });
  const logs = get("logs");
  if (logs.startsWith("/")) steps.push({ id: "logs", kind: "link", key: "logs", href: files(logs, !/\.[a-z]+$/i.test(logs)), vars: { path: logs } });
  const connect = get("connect");
  if (connect) steps.push({ id: "connect", kind: "copy", value: connect });
  if (databases.has(app)) steps.push({ id: "database", kind: "link", key: "database", href: `${host}/database` });
  if (webServers.has(app)) steps.push({ id: "website", kind: "link", key: "website", href: `${host}/websites` });
  if (app === "php") steps.push({ id: "php", kind: "link", key: "php", href: `${host}/websites` });
  if (runtimes.has(app)) steps.push({ id: "runtime", kind: "link", key: "runtime", href: `${host}/services` });
  if (get("compose")) steps.push({ id: "docker", kind: "link", key: "docker", href: `${host}/docker` });
  return steps;
}

export function NextSteps({ app, results, hostId }: { app: string; results: Array<{ key: string; value: string }>; hostId: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [opening, setOpening] = useState(false);
  const steps = hostId ? nextSteps(app, results, hostId) : [];
  if (!steps.length) return null;
  const openPort = async (port: string) => {
    if (!(await confirm(t("marketNext.portConfirm", { port }), { title: t("marketNext.port", { port }), confirmLabel: t("marketNext.port", { port }) }))) return;
    setOpening(true);
    try {
      await v8Api.runHostOperation(hostId, "firewall", { area: "firewall", action: "open", name: `${port}:tcp`, confirm: true } as never);
      toast(t("marketNext.portDone"), `${port}/tcp`);
    } catch (failure) {
      toast(t("marketNext.portFailed"), errorMessage(failure, t));
    } finally {
      setOpening(false);
    }
  };
  const row = "flex w-full items-center gap-2 rounded-md border px-3 py-2 text-left text-sm hover:bg-muted";
  return (
    <div className="space-y-2">
      <p className="text-sm font-medium">{t("marketNext.title")}</p>
      <ul className="grid gap-2 sm:grid-cols-2">
        {steps.map((step) => (
          <li key={step.id}>
            {step.kind === "url" && <a className={row} href={step.url} target="_blank" rel="noreferrer"><ExternalLink className="h-4 w-4 shrink-0 text-primary" /><span className="min-w-0 truncate">{t("marketNext.open", { url: step.url })}</span></a>}
            {step.kind === "link" && <a className={row} href={step.href}><ArrowRight className="h-4 w-4 shrink-0 text-primary" /><span className="min-w-0 truncate">{t(`marketNext.${step.key}`, step.vars)}</span></a>}
            {step.kind === "copy" && <Button variant="outline" className="w-full justify-start" onClick={() => void navigator.clipboard?.writeText(step.value).then(() => toast(t("marketNext.copied"), step.value))}><Copy className="mr-2 h-4 w-4 text-primary" />{t("marketNext.connect")}</Button>}
            {step.kind === "port" && (
              <Button variant="outline" className="h-auto w-full flex-col items-start py-2" disabled={opening} onClick={() => void openPort(step.port)}>
                <span className="flex items-center gap-2"><Shield className="h-4 w-4 text-primary" />{t("marketNext.port", { port: step.port })}</span>
                <span className="text-xs font-normal text-muted-foreground">{t("marketNext.portHint")}</span>
              </Button>
            )}
          </li>
        ))}
      </ul>
      {confirmDialog}
    </div>
  );
}
