import { ObjectHistory } from "@/components/object-history";
import { useEffect, useState } from "react";
import { Activity, Loader2, Plus, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { Radio } from "@/components/ui/radio-group";
import { Field } from "@/components/ui/field";
import { RewriteTab, rewriteCount, rewriteFromSettings, rewritePayload, type PathRule, type RewriteState } from "@/pages/website-rewrite";
import { WafExtras, ccPayload, type CCLimit, type WafMode } from "@/pages/website-waf";
import { TuningTab, tuningCount, tuningFromSettings, tuningPayload, type PHPSocket, type Tuning, type TuningState } from "@/pages/website-tuning";
import "@/i18n/pages/website-settings";

type Redirect = { target: string; code: number; keepPath: boolean };
type UpstreamServer = { address: string; weight?: number; backup?: boolean };
type Upstream = { method: string; servers: UpstreamServer[]; original?: string };
type Health = { address: string; status: number; seconds: number; error?: string };
type Settings = { aliases: string[]; redirect?: Redirect; allow: string[]; deny: string[]; authUsers: string[]; waf?: string[]; wafMode?: string; cc?: CCLimit; upstream?: Upstream; proxy?: boolean; rewrite?: { template: string; custom?: string }; paths?: PathRule[]; tuning?: Tuning; php?: string; phpSockets?: PHPSocket[] };

const WAF_RULES: Array<[string, [string, string], [string, string]]> = [
  ["sqli", ["SQL 注入", "SQL injection"], ["拦截查询参数里的 union select、sleep()、' or '1'='1 等", "Blocks union select, sleep(), ' or '1'='1 and the like in query strings"]],
  ["xss", ["跨站脚本（XSS）", "Cross-site scripting"], ["拦截参数里的 <script>、javascript:、onerror= 等", "Blocks <script>, javascript: and onerror= in query strings"]],
  ["traversal", ["目录穿越与敏感文件", "Path traversal and private files"], ["拦截 ../、/etc/passwd，禁止访问 .git、.env、备份和 .sql 文件", "Blocks ../ and /etc/passwd; denies .git, .env, backups and .sql files"]],
  ["scanners", ["扫描器", "Scanners"], ["拦截 sqlmap、nikto、masscan、wpscan 等工具的请求", "Blocks sqlmap, nikto, masscan, wpscan and similar tools"]],
  ["methods", ["只允许常用请求方法", "Common methods only"], ["GET、HEAD、POST、PUT、PATCH、DELETE、OPTIONS 以外返回 405", "Anything but GET, HEAD, POST, PUT, PATCH, DELETE and OPTIONS gets 405"]],
];
type AuthRow = { user: string; password: string; stored: boolean };

const inputClass = "h-9 w-full rounded-lg border bg-background px-3 text-sm";

function lines(text: string) {
  return text.split(/[\s,，;；]+/).map((value) => value.trim()).filter(Boolean);
}

/** Domain aliases, a site-wide redirect and access rules for one site. */
export type SiteSettingsTab = "aliases" | "redirect" | "rewrite" | "tuning" | "access" | "waf" | "balance" | "history";

export function SiteSettingsDialog({ hostId, domain, open, onOpenChange, onSaved, initialTab = "aliases" }: { hostId: string; domain: string; open: boolean; onOpenChange: (open: boolean) => void; onSaved?: () => void; initialTab?: SiteSettingsTab }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [tab, setTab] = useState<SiteSettingsTab>(initialTab);
  const [tuning, setTuning] = useState<TuningState>(() => tuningFromSettings());
  const [sockets, setSockets] = useState<PHPSocket[]>([]);
  const [rewrite, setRewrite] = useState<RewriteState>(() => rewriteFromSettings());
  const [waf, setWaf] = useState<string[]>([]);
  const [wafMode, setWafMode] = useState<WafMode>("block");
  const [cc, setCC] = useState<CCLimit>({ rate: 0, burst: 40 });
  const [proxy, setProxy] = useState(false);
  const [balanceOn, setBalanceOn] = useState(false);
  const [upstream, setUpstream] = useState<Upstream>({ method: "", servers: [] });
  const [health, setHealth] = useState<Health[] | null>(null);
  const [checking, setChecking] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [loadError, setLoadError] = useState("");
  const [saving, setSaving] = useState(false);
  const [aliases, setAliases] = useState("");
  const [redirectOn, setRedirectOn] = useState(false);
  const [redirect, setRedirect] = useState<Redirect>({ target: "https://", code: 301, keepPath: true });
  const [allow, setAllow] = useState("");
  const [deny, setDeny] = useState("");
  const [auth, setAuth] = useState<AuthRow[]>([]);

  useEffect(() => {
    if (!open) return;
    setLoaded(false);
    setLoadError("");
    v8Api.call<{ settings: Settings }>("POST", "/api/v8/site-ssl/settings", { hostId, domain }).then(({ settings }) => {
      setAliases((settings.aliases || []).join("\n"));
      setRedirectOn(Boolean(settings.redirect));
      setRedirect(settings.redirect || { target: "https://", code: 301, keepPath: true });
      setAllow((settings.allow || []).join("\n"));
      setDeny((settings.deny || []).join("\n"));
      setAuth((settings.authUsers || []).map((user) => ({ user, password: "", stored: true })));
      setWaf(settings.waf || []);
      setWafMode(settings.wafMode === "observe" ? "observe" : "block");
      setCC(settings.cc ? { rate: settings.cc.rate, burst: settings.cc.burst } : { rate: 0, burst: 40 });
      setProxy(Boolean(settings.proxy));
      setRewrite(rewriteFromSettings(settings.rewrite, settings.paths));
      setTuning(tuningFromSettings(settings.tuning, settings.php));
      setSockets(settings.phpSockets || []);
      setBalanceOn(Boolean(settings.upstream));
      setUpstream(settings.upstream || { method: "", servers: [{ address: "", weight: 1 }, { address: "", weight: 1 }] });
      setHealth(null);
      setLoaded(true);
    }).catch((error) => setLoadError(errorMessage(error, t)));
  }, [open, hostId, domain, t]);

  async function save() {
    setSaving(true);
    try {
      await v8Api.call("POST", "/api/v8/site-ssl/settings/save", {
        hostId,
        domain,
        aliases: lines(aliases),
        redirect: redirectOn ? redirect : null,
        allow: lines(allow),
        deny: lines(deny),
        auth: auth.filter((row) => row.user.trim()).map((row) => ({ user: row.user.trim(), password: row.password })),
        waf,
        wafMode: wafMode === "observe" ? "observe" : "",
        cc: ccPayload(cc),
        upstream: balanceOn ? { method: upstream.method, servers: upstream.servers.filter((server) => server.address.trim()) } : null,
        ...rewritePayload(rewrite),
        ...tuningPayload(tuning),
      });
      toast(t("websiteSettings.siteSettingsApplied"), t("websiteSettings.nginxConfigCheckedAnd"));
      onSaved?.();
      onOpenChange(false);
    } catch (error) {
      toast(t("websiteSettings.saveFailed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }

  const allowCount = lines(allow).length;
  const tabs: [typeof tab, [string, string], number][] = [
    ["aliases", ["域名别名", "Aliases"], lines(aliases).length],
    ["redirect", ["重定向", "Redirect"], redirectOn ? 1 : 0],
    ["rewrite", ["伪静态", "Rewrite"], rewriteCount(rewrite)],
    ["tuning", ["性能与限制", "Performance"], tuningCount(tuning)],
    ["access", ["访问控制", "Access"], allowCount + lines(deny).length + auth.length],
    ["waf", ["防护", "Protection"], waf.length + (cc.rate > 0 ? 1 : 0)],
    ...(proxy ? [["balance", ["负载均衡", "Load balancing"], balanceOn ? upstream.servers.filter((server) => server.address.trim()).length : 0] as [typeof tab, [string, string], number]] : []),
    ["history", ["变更记录", "History"], 0],
  ];
  const setServer = (index: number, change: Partial<UpstreamServer>) => setUpstream((current) => ({ ...current, servers: current.servers.map((server, i) => (i === index ? { ...server, ...change } : server)) }));
  const backends = upstream.servers.filter((server) => server.address.trim());
  const balanceInvalid = balanceOn && (!backends.some((server) => !server.backup) || backends.some((server) => !/^[A-Za-z0-9.-]+:\d{1,5}$/.test(server.address.trim().replace(/^https?:\/\//, "").replace(/\/$/, ""))) || (upstream.method === "ip_hash" && backends.some((server) => server.backup)));
  async function check() {
    setChecking(true);
    try {
      const result = await v8Api.call<{ items: Health[] }>("POST", "/api/v8/site-ssl/upstream/check", { hostId, domain });
      setHealth(result.items || []);
    } catch (error) {
      toast(t("websiteSettings.checkFailed"), errorMessage(error, t));
    } finally {
      setChecking(false);
    }
  }
  return (
    <Dialog open={open} onOpenChange={(value) => !saving && onOpenChange(value)}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("websiteSettings.siteSettings")} · {domain}</DialogTitle>
          <DialogDescription>{t("websiteSettings.checkedWithNginxT")}</DialogDescription>
        </DialogHeader>
        {loadError ? <p className="rounded-lg border border-destructive/40 bg-destructive/5 p-3 text-sm text-destructive">{loadError}</p> : !loaded ? <div className="flex items-center gap-2 py-8 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{t("websiteSettings.loading")}</div> : (
          <div className="space-y-4 text-sm">
            <div className="inline-flex rounded-lg border p-0.5">
              {tabs.map(([key, [zh, en], count]) => <PlainButton key={key} type="button" onClick={() => setTab(key)} className={cn("rounded-md px-3 py-1", tab === key ? "bg-primary/15 font-medium" : "text-muted-foreground hover:text-foreground")}>{tx(zh, en)}{count ? <span className="ml-1 text-xs text-muted-foreground">{count}</span> : null}</PlainButton>)}
            </div>

            {tab === "aliases" && (
              <div className="space-y-2">
                <p className="text-muted-foreground">{t("websiteSettings.serveThisSiteOn", { d: domain })}</p>
                <Textarea value={aliases} onChange={(event) => setAliases(event.target.value)} rows={5} spellCheck={false} placeholder={`www.${domain}`} className="w-full rounded-lg border bg-background p-2 font-mono text-sm" />
                <p className="text-xs text-muted-foreground">{t("websiteSettings.withHttpsOnUse")}</p>
              </div>
            )}

            {tab === "redirect" && (
              <div className="space-y-3">
                <label className="flex items-center gap-2"><Checkbox checked={redirectOn} onChange={(event) => setRedirectOn(event.target.checked)} />{t("websiteSettings.redirectEveryRequestOf")}</label>
                <div className={cn("space-y-3", !redirectOn && "pointer-events-none opacity-50")}>
                  <Field label={t("websiteSettings.target")}><Input value={redirect.target} onChange={(event) => setRedirect({ ...redirect, target: event.target.value.trim() })} placeholder="https://www.example.com" className={`${cn(inputClass, "font-mono")}`} /></Field>
                  <div className="flex flex-wrap gap-4">
                    <label className="flex items-center gap-2"><Radio checked={redirect.code === 301} onChange={() => setRedirect({ ...redirect, code: 301 })} />{t("websiteSettings.n301PermanentMoved")}</label>
                    <label className="flex items-center gap-2"><Radio checked={redirect.code === 302} onChange={() => setRedirect({ ...redirect, code: 302 })} />{t("websiteSettings.n302Temporary")}</label>
                    <label className="flex items-center gap-2"><Checkbox checked={redirect.keepPath} onChange={(event) => setRedirect({ ...redirect, keepPath: event.target.checked })} />{t("websiteSettings.keepPathAndQuery")}</label>
                  </div>
                  <p className="text-xs text-muted-foreground">{redirect.keepPath ? t("websiteSettings.eGAB", { d: domain, t: redirect.target.replace(/\/$/, "") || "https://…" }) : t("websiteSettings.everyPageGoesTo")}{t("websiteSettings.certificateRenewalChecksAre")}</p>
                </div>
              </div>
            )}

            {tab === "rewrite" && <RewriteTab value={rewrite} onChange={setRewrite} proxy={proxy} />}

            {tab === "tuning" && <TuningTab value={tuning} onChange={setTuning} sockets={sockets} phpSite={Boolean(tuning.php)} />}

            {tab === "access" && (
              <div className="space-y-4">
                <div className="grid gap-3 sm:grid-cols-2">
                  <Field label={t("websiteSettings.onlyAllowTheseIps")}><Textarea value={allow} onChange={(event) => setAllow(event.target.value)} rows={4} spellCheck={false} placeholder={"203.0.113.10\n10.0.0.0/8"} className="w-full rounded-lg border bg-background p-2 font-mono text-xs" /></Field>
                  <Field label={t("websiteSettings.blockTheseIps")}><Textarea value={deny} onChange={(event) => setDeny(event.target.value)} rows={4} spellCheck={false} placeholder="198.51.100.7" className="w-full rounded-lg border bg-background p-2 font-mono text-xs" /></Field>
                </div>
                {allowCount > 0 && <p className="rounded-lg border border-warning/40 bg-warning/10 p-2 text-xs">{t("websiteSettings.withAnAllowList")}</p>}
                <div className="space-y-2">
                  <div className="flex items-center justify-between"><p className="font-medium">{t("websiteSettings.passwordProtection")}</p><Button size="sm" variant="outline" onClick={() => setAuth([...auth, { user: "", password: "", stored: false }])}><Plus className="h-4 w-4" />{t("websiteSettings.addAccount")}</Button></div>
                  {auth.length === 0 ? <p className="text-xs text-muted-foreground">{t("websiteSettings.offWithAccountsBrowsers")}</p> : auth.map((row, index) => (
                    <div key={index} className="flex items-center gap-2">
                      <Input value={row.user} disabled={row.stored} onChange={(event) => setAuth(auth.map((item, i) => (i === index ? { ...item, user: event.target.value } : item)))} placeholder={t("websiteSettings.user")} className={`w-auto ${cn(inputClass, "w-40 disabled:opacity-60")}`} />
                      <Input type="password" autoComplete="new-password" value={row.password} onChange={(event) => setAuth(auth.map((item, i) => (i === index ? { ...item, password: event.target.value } : item)))} placeholder={row.stored ? t("websiteSettings.leaveEmptyToKeep") : t("websiteSettings.password6Chars")} className={`w-auto ${inputClass}`} />
                      <Button size="sm" variant="ghost" aria-label={t("websiteSettings.removeAccount")} onClick={() => setAuth(auth.filter((_, i) => i !== index))}><Trash2 className="h-4 w-4" /></Button>
                    </div>
                  ))}
                  <p className="text-xs text-muted-foreground">{t("websiteSettings.passwordsAreStoredOn")}</p>
                </div>
              </div>
            )}

            {tab === "waf" && (
              <div className="space-y-2">
                <p className="text-muted-foreground">{t("websiteSettings.commonAttackRequestsAre")}</p>
                {WAF_RULES.map(([key, [zh, en], [hintZh, hintEn]]) => (
                  <label key={key} className="flex items-start gap-2 rounded-lg border p-2.5">
                    <Checkbox className="mt-0.5" checked={waf.includes(key)} onChange={(event) => setWaf(event.target.checked ? [...waf, key] : waf.filter((item) => item !== key))} />
                    <span><span className="font-medium">{tx(zh, en)}</span><span className="block text-xs text-muted-foreground">{tx(hintZh, hintEn)}</span></span>
                  </label>
                ))}
                <div className="flex gap-2"><Button size="sm" variant="outline" onClick={() => setWaf(WAF_RULES.map(([key]) => key))}>{t("websiteSettings.allOn")}</Button><Button size="sm" variant="ghost" onClick={() => setWaf([])}>{t("websiteSettings.allOff")}</Button></div>
                <WafExtras hostId={hostId} domain={domain} mode={wafMode} onModeChange={setWafMode} cc={cc} onCCChange={setCC} />
              </div>
            )}

            {tab === "balance" && proxy && (
              <div className="space-y-3">
                <label className="flex items-center gap-2"><Checkbox checked={balanceOn} onChange={(event) => setBalanceOn(event.target.checked)} />{t("websiteSettings.spreadRequestsOverSeveral")}</label>
                <div className={cn("space-y-3", !balanceOn && "pointer-events-none opacity-50")}>
                  <Field label={t("websiteSettings.method")} className="flex items-center gap-2"><Select className={`${cn(inputClass, "w-auto")}`} value={upstream.method} onChange={(event) => setUpstream({ ...upstream, method: event.target.value })}>
                      <option value="">{t("websiteSettings.roundRobinByWeight")}</option>
                      <option value="least_conn">{t("websiteSettings.fewestConnections")}</option>
                      <option value="ip_hash">{t("websiteSettings.byClientIpSticky")}</option>
                    </Select></Field>
                  {upstream.servers.map((server, index) => {
                    const state = health?.find((item) => item.address === server.address.trim());
                    return <div key={index} className="flex flex-wrap items-center gap-2">
                      <Input value={server.address} onChange={(event) => setServer(index, { address: event.target.value })} placeholder="10.0.0.2:8080" className={`w-auto ${cn(inputClass, "w-48 font-mono")}`} aria-label={t("websiteSettings.backendAddress")} />
                      <label className="flex items-center gap-1 text-xs text-muted-foreground">{t("websiteSettings.weight")}<Input type="number" min={1} max={100} value={server.weight || 1} onChange={(event) => setServer(index, { weight: Number(event.target.value) })} className={`w-auto ${cn(inputClass, "w-16")}`} /></label>
                      <label className="flex items-center gap-1 text-xs"><Checkbox checked={Boolean(server.backup)} disabled={upstream.method === "ip_hash"} onChange={(event) => setServer(index, { backup: event.target.checked })} />{t("websiteSettings.backup")}</label>
                      {state ? <span className={cn("text-xs", state.status >= 200 && state.status < 500 ? "text-success" : "text-destructive")}>{state.status ? `${state.status} · ${Math.round(state.seconds * 1000)} ms` : t("websiteSettings.noAnswer")}</span> : null}
                      <Button size="sm" variant="ghost" aria-label={t("websiteSettings.removeBackend")} onClick={() => setUpstream({ ...upstream, servers: upstream.servers.filter((_, i) => i !== index) })}><Trash2 className="h-4 w-4" /></Button>
                    </div>;
                  })}
                  <div className="flex flex-wrap gap-2">
                    <Button size="sm" variant="outline" disabled={upstream.servers.length >= 16} onClick={() => setUpstream({ ...upstream, servers: [...upstream.servers, { address: "", weight: 1 }] })}><Plus className="h-4 w-4" />{t("websiteSettings.addBackend")}</Button>
                    <Button size="sm" variant="outline" disabled={checking} onClick={() => void check()} title={t("websiteSettings.askEachSavedBackend")}>{checking ? <Loader2 className="h-4 w-4 animate-spin" /> : <Activity className="h-4 w-4" />}{t("websiteSettings.checkBackends")}</Button>
                  </div>
                  <p className="text-xs text-muted-foreground">{t("websiteSettings.aBackendThatFails", { o: upstream.original ? `（${upstream.original}）` : "" })}</p>
                  {health && health.length === 0 && <p className="text-xs text-muted-foreground">{t("websiteSettings.saveTheBackendsFirst")}</p>}
                  {balanceInvalid && <p className="text-xs text-destructive">{t("websiteSettings.backendsAreHostPort")}</p>}
                </div>
              </div>
            )}

            {tab === "history" && <div className="max-h-[50vh] overflow-y-auto pr-1"><ObjectHistory hostId={hostId} names={[domain]} /></div>}

            {tab !== "history" && <div className="flex justify-end gap-2 border-t pt-3">
              <Button variant="outline" onClick={() => onOpenChange(false)} disabled={saving}>{t("websiteSettings.cancel")}</Button>
              <Button onClick={() => void save()} disabled={saving || (redirectOn && !/^https?:\/\/[^\s]+$/.test(redirect.target)) || auth.some((row) => row.user.trim() && !row.stored && row.password.length < 6) || balanceInvalid}>{saving && <Loader2 className="h-4 w-4 animate-spin" />}{t("websiteSettings.saveAndApply")}</Button>
            </div>}
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
