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
      toast(tx("网站设置已生效", "Site settings applied"), tx("Nginx 配置校验通过并已重载", "Nginx config checked and reloaded"));
      onSaved?.();
      onOpenChange(false);
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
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
      toast(tx("检测失败", "Check failed"), errorMessage(error, t));
    } finally {
      setChecking(false);
    }
  }
  return (
    <Dialog open={open} onOpenChange={(value) => !saving && onOpenChange(value)}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{tx("网站设置", "Site settings")} · {domain}</DialogTitle>
          <DialogDescription>{tx("保存前会用 nginx -t 校验，失败自动恢复原配置。编辑网站本身不会影响这些设置。", "Checked with nginx -t before reloading and restored on failure. Editing the site itself keeps these settings.")}</DialogDescription>
        </DialogHeader>
        {loadError ? <p className="rounded-lg border border-destructive/40 bg-destructive/5 p-3 text-sm text-destructive">{loadError}</p> : !loaded ? <div className="flex items-center gap-2 py-8 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{tx("正在读取…", "Loading…")}</div> : (
          <div className="space-y-4 text-sm">
            <div className="inline-flex rounded-lg border p-0.5">
              {tabs.map(([key, [zh, en], count]) => <PlainButton key={key} type="button" onClick={() => setTab(key)} className={cn("rounded-md px-3 py-1", tab === key ? "bg-primary/15 font-medium" : "text-muted-foreground hover:text-foreground")}>{tx(zh, en)}{count ? <span className="ml-1 text-xs text-muted-foreground">{count}</span> : null}</PlainButton>)}
            </div>

            {tab === "aliases" && (
              <div className="space-y-2">
                <p className="text-muted-foreground">{tx("让其他域名也打开这个网站，例如 www.{d}。每行一个；域名需要解析到这台服务器。", "Serve this site on other names too, e.g. www.{d}. One per line; they must resolve to this server.", { d: domain })}</p>
                <Textarea value={aliases} onChange={(event) => setAliases(event.target.value)} rows={5} spellCheck={false} placeholder={`www.${domain}`} className="w-full rounded-lg border bg-background p-2 font-mono text-sm" />
                <p className="text-xs text-muted-foreground">{tx("已启用 HTTPS 时，添加别名后到「HTTPS」里点「立即续期」，新证书会包含这些别名。", "With HTTPS on, use \"Renew now\" in HTTPS afterwards so the certificate covers the aliases.")}</p>
              </div>
            )}

            {tab === "redirect" && (
              <div className="space-y-3">
                <label className="flex items-center gap-2"><Checkbox checked={redirectOn} onChange={(event) => setRedirectOn(event.target.checked)} />{tx("把这个网站的所有访问跳转到另一个地址", "Redirect every request of this site to another address")}</label>
                <div className={cn("space-y-3", !redirectOn && "pointer-events-none opacity-50")}>
                  <Field label={tx("目标地址", "Target")}><Input value={redirect.target} onChange={(event) => setRedirect({ ...redirect, target: event.target.value.trim() })} placeholder="https://www.example.com" className={`${cn(inputClass, "font-mono")}`} /></Field>
                  <div className="flex flex-wrap gap-4">
                    <label className="flex items-center gap-2"><Radio checked={redirect.code === 301} onChange={() => setRedirect({ ...redirect, code: 301 })} />{tx("301 永久（换域名用）", "301 permanent (moved)")}</label>
                    <label className="flex items-center gap-2"><Radio checked={redirect.code === 302} onChange={() => setRedirect({ ...redirect, code: 302 })} />{tx("302 临时（维护页等）", "302 temporary")}</label>
                    <label className="flex items-center gap-2"><Checkbox checked={redirect.keepPath} onChange={(event) => setRedirect({ ...redirect, keepPath: event.target.checked })} />{tx("保留路径和参数", "Keep path and query")}</label>
                  </div>
                  <p className="text-xs text-muted-foreground">{redirect.keepPath ? tx("例：{d}/a?b=1 → {t}/a?b=1", "e.g. {d}/a?b=1 → {t}/a?b=1", { d: domain, t: redirect.target.replace(/\/$/, "") || "https://…" }) : tx("所有页面都跳到目标地址首页。", "Every page goes to the target address itself.")}{tx(" 证书续期的验证请求不受影响。", " Certificate renewal checks are not redirected.")}</p>
                </div>
              </div>
            )}

            {tab === "rewrite" && <RewriteTab value={rewrite} onChange={setRewrite} proxy={proxy} />}

            {tab === "tuning" && <TuningTab value={tuning} onChange={setTuning} sockets={sockets} phpSite={Boolean(tuning.php)} />}

            {tab === "access" && (
              <div className="space-y-4">
                <div className="grid gap-3 sm:grid-cols-2">
                  <Field label={tx("只允许这些 IP 访问（留空 = 不限制）", "Only allow these IPs (empty = everyone)")}><Textarea value={allow} onChange={(event) => setAllow(event.target.value)} rows={4} spellCheck={false} placeholder={"203.0.113.10\n10.0.0.0/8"} className="w-full rounded-lg border bg-background p-2 font-mono text-xs" /></Field>
                  <Field label={tx("禁止这些 IP 访问", "Block these IPs")}><Textarea value={deny} onChange={(event) => setDeny(event.target.value)} rows={4} spellCheck={false} placeholder="198.51.100.7" className="w-full rounded-lg border bg-background p-2 font-mono text-xs" /></Field>
                </div>
                {allowCount > 0 && <p className="rounded-lg border border-warning/40 bg-warning/10 p-2 text-xs">{tx("开启白名单后，除名单内的 IP 外所有人都会看到 403；请确认包含你自己当前的出口 IP。", "With an allow list, everyone else gets 403; make sure your own public IP is on it.")}</p>}
                <div className="space-y-2">
                  <div className="flex items-center justify-between"><p className="font-medium">{tx("访问密码", "Password protection")}</p><Button size="sm" variant="outline" onClick={() => setAuth([...auth, { user: "", password: "", stored: false }])}><Plus className="h-4 w-4" />{tx("添加账号", "Add account")}</Button></div>
                  {auth.length === 0 ? <p className="text-xs text-muted-foreground">{tx("未开启。添加账号后，打开网站会先弹出浏览器的用户名密码框。", "Off. With accounts, browsers ask for a user name and password first.")}</p> : auth.map((row, index) => (
                    <div key={index} className="flex items-center gap-2">
                      <Input value={row.user} disabled={row.stored} onChange={(event) => setAuth(auth.map((item, i) => (i === index ? { ...item, user: event.target.value } : item)))} placeholder={tx("用户名", "User")} className={`w-auto ${cn(inputClass, "w-40 disabled:opacity-60")}`} />
                      <Input type="password" autoComplete="new-password" value={row.password} onChange={(event) => setAuth(auth.map((item, i) => (i === index ? { ...item, password: event.target.value } : item)))} placeholder={row.stored ? tx("留空则不修改密码", "Leave empty to keep") : tx("密码（至少 6 位）", "Password (6+ chars)")} className={`w-auto ${inputClass}`} />
                      <Button size="sm" variant="ghost" aria-label={tx("删除账号", "Remove account")} onClick={() => setAuth(auth.filter((_, i) => i !== index))}><Trash2 className="h-4 w-4" /></Button>
                    </div>
                  ))}
                  <p className="text-xs text-muted-foreground">{tx("密码以加盐哈希保存在服务器上，面板不保存明文。", "Passwords are stored on the server as salted hashes; the panel keeps no plain text.")}</p>
                </div>
              </div>
            )}

            {tab === "waf" && (
              <div className="space-y-2">
                <p className="text-muted-foreground">{tx("在 nginx 层拦截常见攻击请求，命中时返回 403。正常网站一般不受影响；如果某个功能被误拦，关掉对应的一项即可。", "Common attack requests are stopped in nginx with 403. Ordinary sites are not affected; if a feature gets blocked, switch off that rule.")}</p>
                {WAF_RULES.map(([key, [zh, en], [hintZh, hintEn]]) => (
                  <label key={key} className="flex items-start gap-2 rounded-lg border p-2.5">
                    <Checkbox className="mt-0.5" checked={waf.includes(key)} onChange={(event) => setWaf(event.target.checked ? [...waf, key] : waf.filter((item) => item !== key))} />
                    <span><span className="font-medium">{tx(zh, en)}</span><span className="block text-xs text-muted-foreground">{tx(hintZh, hintEn)}</span></span>
                  </label>
                ))}
                <div className="flex gap-2"><Button size="sm" variant="outline" onClick={() => setWaf(WAF_RULES.map(([key]) => key))}>{tx("全部开启", "All on")}</Button><Button size="sm" variant="ghost" onClick={() => setWaf([])}>{tx("全部关闭", "All off")}</Button></div>
                <WafExtras hostId={hostId} domain={domain} mode={wafMode} onModeChange={setWafMode} cc={cc} onCCChange={setCC} />
              </div>
            )}

            {tab === "balance" && proxy && (
              <div className="space-y-3">
                <label className="flex items-center gap-2"><Checkbox checked={balanceOn} onChange={(event) => setBalanceOn(event.target.checked)} />{tx("把请求分到多个后端", "Spread requests over several backends")}</label>
                <div className={cn("space-y-3", !balanceOn && "pointer-events-none opacity-50")}>
                  <Field label={tx("分配方式", "Method")} className="flex items-center gap-2"><Select className={`${cn(inputClass, "w-auto")}`} value={upstream.method} onChange={(event) => setUpstream({ ...upstream, method: event.target.value })}>
                      <option value="">{tx("轮询（按权重）", "Round robin (by weight)")}</option>
                      <option value="least_conn">{tx("最少连接", "Fewest connections")}</option>
                      <option value="ip_hash">{tx("按来源 IP（同一访客固定到同一后端）", "By client IP (sticky)")}</option>
                    </Select></Field>
                  {upstream.servers.map((server, index) => {
                    const state = health?.find((item) => item.address === server.address.trim());
                    return <div key={index} className="flex flex-wrap items-center gap-2">
                      <Input value={server.address} onChange={(event) => setServer(index, { address: event.target.value })} placeholder="10.0.0.2:8080" className={`w-auto ${cn(inputClass, "w-48 font-mono")}`} aria-label={tx("后端地址", "Backend address")} />
                      <label className="flex items-center gap-1 text-xs text-muted-foreground">{tx("权重", "Weight")}<Input type="number" min={1} max={100} value={server.weight || 1} onChange={(event) => setServer(index, { weight: Number(event.target.value) })} className={`w-auto ${cn(inputClass, "w-16")}`} /></label>
                      <label className="flex items-center gap-1 text-xs"><Checkbox checked={Boolean(server.backup)} disabled={upstream.method === "ip_hash"} onChange={(event) => setServer(index, { backup: event.target.checked })} />{tx("备用", "Backup")}</label>
                      {state ? <span className={cn("text-xs", state.status >= 200 && state.status < 500 ? "text-success" : "text-destructive")}>{state.status ? `${state.status} · ${Math.round(state.seconds * 1000)} ms` : tx("无响应", "No answer")}</span> : null}
                      <Button size="sm" variant="ghost" aria-label={tx("删除后端", "Remove backend")} onClick={() => setUpstream({ ...upstream, servers: upstream.servers.filter((_, i) => i !== index) })}><Trash2 className="h-4 w-4" /></Button>
                    </div>;
                  })}
                  <div className="flex flex-wrap gap-2">
                    <Button size="sm" variant="outline" disabled={upstream.servers.length >= 16} onClick={() => setUpstream({ ...upstream, servers: [...upstream.servers, { address: "", weight: 1 }] })}><Plus className="h-4 w-4" />{tx("添加后端", "Add backend")}</Button>
                    <Button size="sm" variant="outline" disabled={checking} onClick={() => void check()} title={tx("从这台主机访问已保存的每个后端", "Ask each saved backend from this host")}>{checking ? <Loader2 className="h-4 w-4 animate-spin" /> : <Activity className="h-4 w-4" />}{tx("检测后端", "Check backends")}</Button>
                  </div>
                  <p className="text-xs text-muted-foreground">{tx("某个后端 30 秒内失败 3 次会暂停 30 秒，请求自动转到其他后端；备用后端只在其他后端都不可用时接收请求。关闭后恢复为原来的单个后端{o}。", "A backend that fails 3 times in 30 seconds rests for 30 seconds and requests go to the others; a backup only takes requests when every other backend is down. Switching off goes back to the single original backend{o}.", { o: upstream.original ? `（${upstream.original}）` : "" })}</p>
                  {health && health.length === 0 && <p className="text-xs text-muted-foreground">{tx("先保存后端，再检测。", "Save the backends first, then check them.")}</p>}
                  {balanceInvalid && <p className="text-xs text-destructive">{tx("后端地址需写成 主机:端口；至少一个不是备用；按来源 IP 分配时不能有备用后端。", "Backends are host:port; at least one is not a backup; client-IP balancing allows no backups.")}</p>}
                </div>
              </div>
            )}

            {tab === "history" && <div className="max-h-[50vh] overflow-y-auto pr-1"><ObjectHistory hostId={hostId} names={[domain]} /></div>}

            {tab !== "history" && <div className="flex justify-end gap-2 border-t pt-3">
              <Button variant="outline" onClick={() => onOpenChange(false)} disabled={saving}>{tx("取消", "Cancel")}</Button>
              <Button onClick={() => void save()} disabled={saving || (redirectOn && !/^https?:\/\/[^\s]+$/.test(redirect.target)) || auth.some((row) => row.user.trim() && !row.stored && row.password.length < 6) || balanceInvalid}>{saving && <Loader2 className="h-4 w-4 animate-spin" />}{tx("保存并生效", "Save and apply")}</Button>
            </div>}
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
