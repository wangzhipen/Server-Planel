import { useV8Query } from "@/hooks/use-v8-query";
import { useWorkbenchVisible } from "@/layouts/workbench-context";
import { uiLocale } from "@/lib/formatters";
import { useCallback, useEffect, useRef, useState } from "react";
import { AlertTriangle, CheckCircle2, Copy, FileUp, Globe, Loader2, Lock, LockOpen, RefreshCw, ShieldCheck } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n, listSep } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { CopyCertDialog, DnsAccountsDialog, kindLabel, useDnsAccounts } from "@/pages/website-ssl-extras";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";

export type SiteCert = {
  id: string;
  hostId: string;
  domain: string;
  names: string[];
  source?: "letsencrypt" | "upload" | "copy";
  state: "issuing" | "active" | "failed";
  step?: string;
  issuer?: string;
  notBefore?: string;
  notAfter?: string;
  forceHttps: boolean;
  hsts: boolean;
  autoRenew: boolean;
  lastError?: string;
  lastAttempt?: string;
  renewedAt?: string;
  warnings?: string[];
  dnsAccount?: string;
  wildcard?: boolean;
  copyOf?: string;
  copiedTo?: string[];
};

type SiteState = { state: "enabled" | "disabled" | "missing"; nginxVersion?: string; nginxMissing?: boolean; names: string[]; port: number; https: boolean; certNotAfter?: string; certIssuer?: string };

type Options = { forceHttps: boolean; hsts: boolean; autoRenew: boolean };

// The server reports the step by its Chinese name.
const STEPS: [string, string][] = [["准备", "Prepare"], ["生成密钥", "Key"], ["验证域名", "Validate"], ["安装证书", "Install"]];
const DNS_STEPS: [string, string][] = [["准备", "Prepare"], ["生成密钥", "Key"], ["验证域名", "Validate"], ["等待 DNS 记录生效", "DNS record"], ["安装证书", "Install"]];

export function daysLeft(value?: string) {
  if (!value) return undefined;
  const at = new Date(value).getTime();
  return Number.isNaN(at) ? undefined : Math.floor((at - Date.now()) / 86_400_000);
}

function dateText(value?: string) {
  if (!value) return "—";
  const at = new Date(value);
  return Number.isNaN(at.getTime()) ? "—" : at.toLocaleDateString(uiLocale());
}

/** Certificates of one host, refreshed on demand and while any is issuing. */
// One empty list for "nothing yet", so callers that sync the list in an
// effect do not see a new array on every render (and loop).
const noCerts: SiteCert[] = [];

export function useSiteCerts(hostId?: string) {
  const visible = useWorkbenchVisible();
  const query = useV8Query(`site-certs:${hostId || "none"}`, async (signal) => {
    if (!hostId) return [] as SiteCert[];
    const response = await v8Api.call<{ success: boolean; certs: SiteCert[] }>("GET", `/api/v8/site-ssl/certs?hostId=${encodeURIComponent(hostId)}`, undefined, { signal });
    if (!response.success) throw new Error("certificate list request failed");
    return response.certs || [];
  }, [hostId], { enabled: Boolean(hostId), passSignal: true, retry: 0 });
  const certs = query.data ?? noCerts;
  const issuing = certs.some((cert) => cert.state === "issuing");
  useEffect(() => {
    if (!issuing || !visible) return;
    const timer = window.setInterval(query.reload, 3000);
    return () => window.clearInterval(timer);
  }, [issuing, visible, query.reload]);
  return { certs, reload: query.reload, error: query.error };
}

/** Compact HTTPS state for the website list. */
export function SiteCertBadge({ cert }: { cert?: SiteCert }) {
  const { tx } = useI18n();
  if (!cert) return null;
  if (cert.state === "issuing") return <Badge variant="outline"><Loader2 className="h-3 w-3 animate-spin" />{tx("证书签发中", "Issuing")}</Badge>;
  if (!cert.notAfter) return <Badge variant="danger">{tx("证书申请失败", "Certificate failed")}</Badge>;
  const days = daysLeft(cert.notAfter) ?? 0;
  if (days < 0) return <Badge variant="danger"><Lock className="h-3 w-3" />{tx("证书已过期", "Expired")}</Badge>;
  const warn = days <= 14 || Boolean(cert.lastError);
  return <Badge variant={warn ? "warning" : "success"} title={cert.lastError || undefined}><Lock className="h-3 w-3" />HTTPS · {tx("{n} 天", "{n}d", { n: days })}</Badge>;
}

function Toggle({ checked, onChange, label, hint, disabled }: { checked: boolean; onChange: (value: boolean) => void; label: string; hint: string; disabled?: boolean }) {
  return (
    <label className={cn("flex items-start gap-3 rounded-lg border p-3 text-sm", disabled ? "opacity-60" : "cursor-pointer hover:bg-muted/40")}>
      <Checkbox className="mt-0.5" checked={checked} disabled={disabled} onChange={(event) => onChange(event.target.checked)} />
      <span><span className="font-medium">{label}</span><span className="mt-0.5 block text-xs text-muted-foreground">{hint}</span></span>
    </label>
  );
}

async function readFileText(file: File | undefined) {
  if (!file) return "";
  if (file.size > 64 * 1024) throw new Error("file too large");
  return file.text();
}

export function SiteSslDialog({ hostId, domain, open, onOpenChange, onChanged }: { hostId: string; domain: string; open: boolean; onOpenChange: (open: boolean) => void; onChanged?: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [site, setSite] = useState<SiteState | null>(null);
  const [cert, setCert] = useState<SiteCert | null>(null);
  const [loadError, setLoadError] = useState("");
  const [options, setOptions] = useState<Options>({ forceHttps: true, hsts: false, autoRenew: true });
  const [mode, setMode] = useState<"acme" | "upload">("acme");
  const [upload, setUpload] = useState({ cert: "", key: "" });
  const [busy, setBusy] = useState("");
  // "" validates over HTTP on port 80; otherwise the DNS account to use.
  const [validation, setValidation] = useState("");
  const [wildcard, setWildcard] = useState(false);
  const [dnsOpen, setDnsOpen] = useState(false);
  const [copyOpen, setCopyOpen] = useState(false);
  const accounts = useDnsAccounts(open);
  const loaded = useRef(false);

  const inspect = useCallback(async () => {
    setLoadError("");
    try {
      const response = await v8Api.call<{ success: boolean; site: SiteState; cert?: SiteCert }>("POST", "/api/v8/site-ssl/inspect", { hostId, domain });
      setSite(response.site);
      setCert(response.cert || null);
      if (response.cert && !loaded.current) {
        setOptions({ forceHttps: response.cert.forceHttps, hsts: response.cert.hsts, autoRenew: response.cert.autoRenew });
        if (response.cert.source === "upload") setMode("upload");
        setValidation(response.cert.dnsAccount || "");
        setWildcard(Boolean(response.cert.wildcard));
      }
      loaded.current = true;
    } catch (error) {
      setLoadError(errorMessage(error, t));
    }
  }, [hostId, domain, t]);

  useEffect(() => {
    if (!open) return;
    loaded.current = false;
    setSite(null);
    setCert(null);
    setUpload({ cert: "", key: "" });
    void inspect();
  }, [open, inspect]);

  const issuing = cert?.state === "issuing";
  useEffect(() => {
    if (!open || !issuing) return;
    let cancelled = false;
    const controller = new AbortController();
    const timer = window.setInterval(async () => {
      try {
        const response = await v8Api.call<{ success: boolean; certs: SiteCert[] }>("GET", `/api/v8/site-ssl/certs?hostId=${encodeURIComponent(hostId)}`, undefined, { signal: controller.signal });
        if (cancelled) return;
        const next = (response.certs || []).find((item) => item.domain === domain);
        if (!next) return;
        setCert(next);
        if (next.state !== "issuing") {
          if (next.state === "active" && !next.lastError) toast(tx("证书已签发并启用 HTTPS", "Certificate issued, HTTPS on"), domain);
          else toast(tx("证书申请失败", "Certificate request failed"), next.lastError || "");
          void inspect();
          onChanged?.();
        }
      } catch {
        // keep polling
      }
    }, 2500);
    return () => {
      cancelled = true;
      controller.abort();
      window.clearInterval(timer);
    };
  }, [open, issuing, hostId, domain, inspect, onChanged, toast, tx]);

  async function act(name: string, run: () => Promise<unknown>, done?: string) {
    setBusy(name);
    try {
      await run();
      if (done) toast(done, domain);
      await inspect();
      onChanged?.();
    } catch (error) {
      toast(tx("操作失败", "Action failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  const request = () => act("request", async () => {
    const response = await v8Api.call<{ cert: SiteCert }>("POST", "/api/v8/site-ssl/request", { hostId, domain, ...options, dnsAccount: validation, wildcard: Boolean(validation) && wildcard });
    setCert(response.cert);
  });
  const renew = () => cert && act("request", async () => {
    const response = await v8Api.call<{ cert: SiteCert }>("POST", "/api/v8/site-ssl/renew", { id: cert.id });
    setCert(response.cert);
  });
  const sendUpload = () => act("upload", () => v8Api.call("POST", "/api/v8/site-ssl/upload", { hostId, domain, cert: upload.cert, key: upload.key, forceHttps: options.forceHttps, hsts: options.hsts }).then(() => setUpload({ cert: "", key: "" })), tx("证书已上传并启用 HTTPS", "Certificate installed, HTTPS on"));
  const saveOptions = (next: Options) => {
    setOptions(next);
    if (cert?.notAfter && !issuing) void act("options", () => v8Api.call("POST", "/api/v8/site-ssl/options", { id: cert.id, ...next }), tx("设置已生效", "Settings applied"));
  };
  const remove = async () => {
    if (!cert) return;
    if (!await confirm(tx("关闭后网站只能通过 http:// 访问，强制跳转也会取消。证书文件保留在主机上。继续吗？", "The site will only be reachable over http:// and the redirect is removed. Certificate files stay on the host. Continue?"), { title: tx("关闭 HTTPS", "Turn off HTTPS"), confirmLabel: tx("关闭", "Turn off"), destructive: true })) return;
    await act("remove", () => v8Api.call("POST", "/api/v8/site-ssl/remove", { id: cert.id }), tx("已关闭 HTTPS", "HTTPS turned off"));
    setCert(null);
  };

  const days = daysLeft(cert?.notAfter);
  const blocked = !site ? "" : site.nginxMissing ? tx("这台主机没有安装 Nginx。", "Nginx is not installed on this host.") : site.state !== "enabled" ? tx("网站未启用，请先在列表中启用网站。", "The site is disabled; enable it first.") : site.port === 443 ? tx("网站当前直接监听 443 端口，请先把监听端口改回 80。", "The site listens on 443 directly; change its port back to 80 first.") : "";
  const acmeBlocked = blocked || (site && site.port !== 80 && !validation ? tx("Let's Encrypt 需要通过 80 端口验证域名，网站当前监听 {port}。请把端口改为 80，或改用上传证书。", "Let's Encrypt validates over port 80; this site listens on {port}. Change it to 80 or upload a certificate.", { port: site.port }) : "");
  const steps = cert?.dnsAccount ? DNS_STEPS : STEPS;
  const stepIndex = cert?.step ? steps.findIndex(([zh]) => zh === cert.step) : -1;
  // A renewal keeps its validation; changing it means a new request.
  const validationChanged = Boolean(cert?.source === "letsencrypt" && ((cert.dnsAccount || "") !== validation || Boolean(cert.wildcard) !== (Boolean(validation) && wildcard)));

  return (
    <Dialog open={open} onOpenChange={(value) => !busy && onOpenChange(value)}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><ShieldCheck className="h-5 w-5" />{tx("HTTPS 证书", "HTTPS certificate")} · {domain}</DialogTitle>
          <DialogDescription>{tx("免费申请 Let's Encrypt 证书并自动续期，或上传已有证书。私钥在服务器上生成，不经过面板。", "Get a free Let's Encrypt certificate with automatic renewal, or upload your own. The private key is generated on the server and never passes through the panel.")}</DialogDescription>
        </DialogHeader>
        {loadError ? <p className="rounded-lg border border-destructive/40 bg-destructive/5 p-3 text-sm text-destructive">{loadError}</p> : !site ? <div className="flex items-center gap-2 py-8 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{tx("正在读取网站和证书状态…", "Reading the site and certificate…")}</div> : (
          <div className="space-y-4">
            {issuing ? (
              <div className="rounded-xl border bg-muted/30 p-4">
                <p className="flex items-center gap-2 text-sm font-medium"><Loader2 className="h-4 w-4 animate-spin" />{tx("正在申请证书，通常需要 20–60 秒", "Requesting the certificate, usually 20–60 seconds")}</p>
                <ol className={cn("mt-3 grid grid-cols-2 gap-2 text-xs", steps.length > 4 ? "sm:grid-cols-5" : "sm:grid-cols-4")}>
                  {steps.map(([step, stepEn], index) => <li key={step} className={cn("rounded-md border px-2 py-1.5 text-center", index < stepIndex ? "border-success/40 bg-success/10 text-success" : index === stepIndex ? "border-primary bg-primary/10 font-medium" : "text-muted-foreground")}>{tx(step, stepEn)}</li>)}
                </ol>
              </div>
            ) : cert?.notAfter ? (
              <div className={cn("rounded-xl border p-4", (days ?? 0) < 0 ? "border-destructive/40 bg-destructive/5" : (days ?? 0) <= 14 ? "border-warning/40 bg-warning/10" : "border-success/40 bg-success/5")}>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <p className="flex items-center gap-2 font-medium"><CheckCircle2 className="h-4 w-4 text-success" />{site.https ? tx("HTTPS 已启用", "HTTPS is on") : tx("证书已记录，但主机上的 HTTPS 配置不存在", "Certificate recorded, but the host has no HTTPS config")}</p>
                  <Badge variant="secondary">{cert.source === "upload" ? tx("手动上传", "Uploaded") : cert.source === "copy" ? tx("复制的证书", "Copied") : cert.wildcard ? tx("Let's Encrypt 通配符", "Let's Encrypt wildcard") : "Let's Encrypt"}</Badge>
                </div>
                <dl className="mt-3 grid gap-x-6 gap-y-1.5 text-sm sm:grid-cols-2">
                  <div className="flex gap-2"><dt className="text-muted-foreground">{tx("到期", "Expires")}</dt><dd className="num">{dateText(cert.notAfter)}（{(days ?? 0) < 0 ? tx("已过期", "expired") : tx("剩余 {n} 天", "{n} days left", { n: days ?? 0 })}）</dd></div>
                  <div className="flex gap-2"><dt className="text-muted-foreground">{tx("颁发者", "Issuer")}</dt><dd>{cert.issuer || "—"}</dd></div>
                  <div className="flex gap-2 sm:col-span-2"><dt className="shrink-0 text-muted-foreground">{tx("域名", "Names")}</dt><dd className="break-all font-mono text-xs leading-5">{cert.names.join(", ")}</dd></div>
                  {cert.source === "copy" && <div className="flex gap-2 sm:col-span-2"><dt className="text-muted-foreground">{tx("来源", "Source")}</dt><dd>{tx("复制自 {id}，源证书续期后自动同步", "Copy of {id}; updated when the source renews", { id: cert.copyOf || "" })}</dd></div>}
                  {(cert.copiedTo?.length ?? 0) > 0 && <div className="flex gap-2 sm:col-span-2"><dt className="text-muted-foreground">{tx("副本", "Copies")}</dt><dd className="break-all font-mono text-xs leading-5">{cert.copiedTo?.join(", ")}</dd></div>}
                  {cert.source === "letsencrypt" && <div className="flex gap-2 sm:col-span-2"><dt className="text-muted-foreground">{tx("续期", "Renewal")}</dt><dd>{cert.autoRenew ? tx("到期前 30 天自动续期，失败会通知", "Renews 30 days before expiry; failures are notified") : tx("未开启自动续期", "Automatic renewal is off")}</dd></div>}
                </dl>
              </div>
            ) : (
              <div className="flex items-center gap-2 rounded-xl border border-dashed p-4 text-sm text-muted-foreground"><LockOpen className="h-4 w-4" />{tx("这个网站还没有启用 HTTPS。", "HTTPS is not enabled for this site yet.")}</div>
            )}
            {!issuing && cert?.lastError && <p className="flex gap-2 rounded-lg border border-destructive/40 bg-destructive/5 p-3 text-sm text-destructive"><AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />{cert.lastError}</p>}
            {!issuing && (cert?.warnings || []).map((warning) => <p key={warning} className="flex gap-2 rounded-lg border border-warning/40 bg-warning/10 p-3 text-sm"><AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />{warning}</p>)}
            {blocked && <p className="rounded-lg border border-warning/40 bg-warning/10 p-3 text-sm">{blocked}</p>}

            <div className="grid gap-2 sm:grid-cols-3">
              <Toggle checked={options.forceHttps} onChange={(value) => saveOptions({ ...options, forceHttps: value })} disabled={Boolean(busy) || issuing} label={tx("强制 HTTPS", "Force HTTPS")} hint={tx("http:// 访问自动跳转到 https://", "Redirect http:// to https://")} />
              <Toggle checked={options.hsts} onChange={(value) => saveOptions({ ...options, hsts: value })} disabled={Boolean(busy) || issuing} label="HSTS" hint={tx("浏览器一年内只走 HTTPS；确认证书稳定后再开", "Browsers use HTTPS only for a year; enable once stable")} />
              <Toggle checked={options.autoRenew && mode === "acme"} onChange={(value) => saveOptions({ ...options, autoRenew: value })} disabled={Boolean(busy) || issuing || mode === "upload" || cert?.source === "upload"} label={tx("自动续期", "Auto renew")} hint={tx("仅 Let's Encrypt 证书", "Let's Encrypt only")} />
            </div>

            <div className="grid grid-cols-2 gap-2">
              {(["acme", "upload"] as const).map((item) => (
                <PlainButton key={item} type="button" onClick={() => setMode(item)} disabled={issuing} className={cn("rounded-xl border p-3 text-left text-sm transition-colors", mode === item ? "border-primary bg-primary/5" : "hover:bg-muted/50")}>
                  <p className="font-medium">{item === "acme" ? tx("Let's Encrypt 免费证书", "Free Let's Encrypt") : tx("上传已有证书", "Upload a certificate")}</p>
                  <p className="mt-0.5 text-xs text-muted-foreground">{item === "acme" ? tx("90 天有效，自动续期", "90 days, renewed automatically") : tx("商业证书或其他来源，PEM 格式", "Commercial or other source, PEM format")}</p>
                </PlainButton>
              ))}
            </div>

            {mode === "acme" ? (
              <div className="space-y-3 rounded-xl border p-4 text-sm">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-xs text-muted-foreground">{tx("验证方式", "Validation")}</span>
                  <Select className="w-auto h-8 rounded-md border bg-background px-2 text-xs" value={validation} onChange={(event) => setValidation(event.target.value)} disabled={Boolean(busy) || issuing} aria-label={tx("验证方式", "Validation")}>
                    <option value="">{tx("HTTP（网站 80 端口）", "HTTP (site on port 80)")}</option>
                    {(accounts.data ?? []).map((account) => <option key={account.id} value={account.id}>{tx("DNS：", "DNS: ")}{account.name}（{kindLabel(account.kind)}）</option>)}
                  </Select>
                  {validation && <label className="flex items-center gap-1.5 text-xs"><Checkbox checked={wildcard} onChange={(event) => setWildcard(event.target.checked)} disabled={Boolean(busy) || issuing} />{tx("同时申请通配符 *.{d}", "Also cover *.{d}", { d: domain.replace(/^www\./, "") })}</label>}
                  <Button size="sm" variant="ghost" className="h-8 px-2 text-xs" onClick={() => setDnsOpen(true)}><Globe className="h-3.5 w-3.5" />{tx("管理 DNS 账号", "DNS accounts")}</Button>
                </div>
                <ul className="list-disc space-y-1 pl-5 text-xs text-muted-foreground">
                  {validation ? <>
                    <li>{tx("通过 DNS 服务商 API 添加 _acme-challenge TXT 记录完成验证，签发后自动删除；网站不需要开放 80 端口。", "Validation adds an _acme-challenge TXT record through the provider's API and removes it afterwards; the site does not need port 80.")}</li>
                    <li>{tx("域名需托管在所选账号下。等待记录生效通常需要 10 秒到 2 分钟。", "The domain must be hosted in the chosen account. The record usually takes 10 seconds to 2 minutes to appear.")}</li>
                  </> : <>
                    <li>{tx("域名 {names} 需要已解析到这台服务器的公网 IP。", "{names} must resolve to this server's public IP.", { names: (site.names.length ? site.names : [domain]).join(listSep()) })}</li>
                    <li>{tx("云服务器安全组和防火墙需要放行 80 和 443 端口。", "The cloud security group and firewall must allow ports 80 and 443.")}</li>
                    <li>{tx("申请前会先自检域名能否访问到这台服务器，不通过不会提交给 Let's Encrypt，避免触发频率限制。", "Reachability is checked first, so a failing domain never reaches Let's Encrypt's rate limits.")}</li>
                  </>}
                  <li>{tx("申请即表示同意 Let's Encrypt 订户协议。", "Requesting means you accept the Let's Encrypt Subscriber Agreement.")}</li>
                </ul>
                {acmeBlocked && <p className="text-xs text-destructive">{acmeBlocked}</p>}
                <div className="flex justify-end">
                  {cert?.source === "letsencrypt" && cert.notAfter && !validationChanged ? (
                    <Button onClick={() => void renew()} disabled={Boolean(busy) || issuing || Boolean(acmeBlocked)}>{busy === "request" ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{tx("立即续期", "Renew now")}</Button>
                  ) : (
                    <Button onClick={() => void request()} disabled={Boolean(busy) || issuing || Boolean(acmeBlocked)}>{busy === "request" || issuing ? <Loader2 className="h-4 w-4 animate-spin" /> : <Lock className="h-4 w-4" />}{cert?.notAfter ? tx("改用 Let's Encrypt", "Switch to Let's Encrypt") : tx("申请并启用 HTTPS", "Request and enable HTTPS")}</Button>
                  )}
                </div>
              </div>
            ) : (
              <div className="space-y-3 rounded-xl border p-4 text-sm">
                {([["cert", tx("证书（含中间证书链）", "Certificate (with chain)"), "-----BEGIN CERTIFICATE-----", ".pem,.crt,.cer"], ["key", tx("私钥", "Private key"), "-----BEGIN PRIVATE KEY-----", ".key,.pem"]] as const).map(([field, label, placeholder, accept]) => (
                  <label key={field} className="block space-y-1.5">
                    <span className="flex items-center justify-between text-muted-foreground">{label}
                      <span className="inline-flex cursor-pointer items-center gap-1 text-xs text-primary hover:underline"><FileUp className="h-3.5 w-3.5" />{tx("从文件读取", "From file")}<Input type="file" accept={accept} className="hidden" onChange={async (event) => { try { const text = await readFileText(event.target.files?.[0]); setUpload((current) => ({ ...current, [field]: text })); } catch { toast(tx("文件无法读取", "Cannot read the file"), tx("请选择 64KB 以内的 PEM 文件", "Choose a PEM file under 64KB")); } event.target.value = ""; }} /></span>
                    </span>
                    <Textarea value={upload[field]} onChange={(event) => setUpload({ ...upload, [field]: event.target.value })} placeholder={placeholder} spellCheck={false} autoComplete="off" className="h-28 w-full resize-y rounded-lg border bg-background p-2 font-mono text-xs" />
                  </label>
                ))}
                <p className="text-xs text-muted-foreground">{tx("上传前会校验证书与私钥是否匹配、是否包含本域名、是否过期；私钥只写入这台服务器，面板不保存。到期前 14 天会提醒你更换。", "The pair, the domain and the expiry are checked before installing; the key is written to this server only and not kept by the panel. You are reminded 14 days before expiry.")}</p>
                <div className="flex justify-end">
                  <Button onClick={() => void sendUpload()} disabled={Boolean(busy) || issuing || Boolean(blocked) || !upload.cert.includes("BEGIN CERTIFICATE") || !upload.key.includes("PRIVATE KEY")}>{busy === "upload" ? <Loader2 className="h-4 w-4 animate-spin" /> : <FileUp className="h-4 w-4" />}{tx("上传并启用", "Install")}</Button>
                </div>
              </div>
            )}

            {cert && !issuing && (
              <div className="flex items-center justify-between border-t pt-3">
                <div className="flex gap-1">
                  <Button variant="ghost" size="sm" onClick={() => void inspect()} disabled={Boolean(busy)}><RefreshCw className="h-4 w-4" />{tx("重新检测", "Re-check")}</Button>
                  {cert.notAfter && cert.source !== "copy" && <Button variant="ghost" size="sm" onClick={() => setCopyOpen(true)} disabled={Boolean(busy)}><Copy className="h-4 w-4" />{tx("部署到其他网站", "Deploy to other sites")}</Button>}
                </div>
                <Button variant="ghost" size="sm" className="text-destructive hover:text-destructive" onClick={() => void remove()} disabled={Boolean(busy)}>{busy === "remove" && <Loader2 className="h-4 w-4 animate-spin" />}{tx("关闭 HTTPS", "Turn off HTTPS")}</Button>
              </div>
            )}
          </div>
        )}
        {confirmDialog}
        <DnsAccountsDialog open={dnsOpen} onOpenChange={setDnsOpen} onChanged={() => accounts.reload()} />
        {copyOpen && cert && <CopyCertDialog cert={cert} open onOpenChange={setCopyOpen} onDone={() => void inspect()} />}
      </DialogContent>
    </Dialog>
  );
}
