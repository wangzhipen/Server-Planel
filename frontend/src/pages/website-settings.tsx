import { useEffect, useState } from "react";
import { Loader2, Plus, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";

type Redirect = { target: string; code: number; keepPath: boolean };
type Settings = { aliases: string[]; redirect?: Redirect; allow: string[]; deny: string[]; authUsers: string[] };
type AuthRow = { user: string; password: string; stored: boolean };

const inputClass = "h-9 w-full rounded-lg border bg-background px-3 text-sm";

function lines(text: string) {
  return text.split(/[\s,，;；]+/).map((value) => value.trim()).filter(Boolean);
}

/** Domain aliases, a site-wide redirect and access rules for one site. */
export function SiteSettingsDialog({ hostId, domain, open, onOpenChange, onSaved }: { hostId: string; domain: string; open: boolean; onOpenChange: (open: boolean) => void; onSaved?: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [tab, setTab] = useState<"aliases" | "redirect" | "access">("aliases");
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
    ["access", ["访问控制", "Access"], allowCount + lines(deny).length + auth.length],
  ];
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
              {tabs.map(([key, [zh, en], count]) => <button key={key} type="button" onClick={() => setTab(key)} className={cn("rounded-md px-3 py-1", tab === key ? "bg-primary/15 font-medium" : "text-muted-foreground hover:text-foreground")}>{tx(zh, en)}{count ? <span className="ml-1 text-xs text-muted-foreground">{count}</span> : null}</button>)}
            </div>

            {tab === "aliases" && (
              <div className="space-y-2">
                <p className="text-muted-foreground">{tx("让其他域名也打开这个网站，例如 www.{d}。每行一个；域名需要解析到这台服务器。", "Serve this site on other names too, e.g. www.{d}. One per line; they must resolve to this server.", { d: domain })}</p>
                <textarea value={aliases} onChange={(event) => setAliases(event.target.value)} rows={5} spellCheck={false} placeholder={`www.${domain}`} className="w-full rounded-lg border bg-background p-2 font-mono text-sm" />
                <p className="text-xs text-muted-foreground">{tx("已启用 HTTPS 时，添加别名后到「HTTPS」里点「立即续期」，新证书会包含这些别名。", "With HTTPS on, use \"Renew now\" in HTTPS afterwards so the certificate covers the aliases.")}</p>
              </div>
            )}

            {tab === "redirect" && (
              <div className="space-y-3">
                <label className="flex items-center gap-2"><input type="checkbox" checked={redirectOn} onChange={(event) => setRedirectOn(event.target.checked)} />{tx("把这个网站的所有访问跳转到另一个地址", "Redirect every request of this site to another address")}</label>
                <div className={cn("space-y-3", !redirectOn && "pointer-events-none opacity-50")}>
                  <label className="block space-y-1"><span className="text-xs text-muted-foreground">{tx("目标地址", "Target")}</span><input value={redirect.target} onChange={(event) => setRedirect({ ...redirect, target: event.target.value.trim() })} placeholder="https://www.example.com" className={cn(inputClass, "font-mono")} /></label>
                  <div className="flex flex-wrap gap-4">
                    <label className="flex items-center gap-2"><input type="radio" checked={redirect.code === 301} onChange={() => setRedirect({ ...redirect, code: 301 })} />{tx("301 永久（换域名用）", "301 permanent (moved)")}</label>
                    <label className="flex items-center gap-2"><input type="radio" checked={redirect.code === 302} onChange={() => setRedirect({ ...redirect, code: 302 })} />{tx("302 临时（维护页等）", "302 temporary")}</label>
                    <label className="flex items-center gap-2"><input type="checkbox" checked={redirect.keepPath} onChange={(event) => setRedirect({ ...redirect, keepPath: event.target.checked })} />{tx("保留路径和参数", "Keep path and query")}</label>
                  </div>
                  <p className="text-xs text-muted-foreground">{redirect.keepPath ? tx("例：{d}/a?b=1 → {t}/a?b=1", "e.g. {d}/a?b=1 → {t}/a?b=1", { d: domain, t: redirect.target.replace(/\/$/, "") || "https://…" }) : tx("所有页面都跳到目标地址首页。", "Every page goes to the target address itself.")}{tx(" 证书续期的验证请求不受影响。", " Certificate renewal checks are not redirected.")}</p>
                </div>
              </div>
            )}

            {tab === "access" && (
              <div className="space-y-4">
                <div className="grid gap-3 sm:grid-cols-2">
                  <label className="space-y-1"><span className="text-xs text-muted-foreground">{tx("只允许这些 IP 访问（留空 = 不限制）", "Only allow these IPs (empty = everyone)")}</span><textarea value={allow} onChange={(event) => setAllow(event.target.value)} rows={4} spellCheck={false} placeholder={"203.0.113.10\n10.0.0.0/8"} className="w-full rounded-lg border bg-background p-2 font-mono text-xs" /></label>
                  <label className="space-y-1"><span className="text-xs text-muted-foreground">{tx("禁止这些 IP 访问", "Block these IPs")}</span><textarea value={deny} onChange={(event) => setDeny(event.target.value)} rows={4} spellCheck={false} placeholder="198.51.100.7" className="w-full rounded-lg border bg-background p-2 font-mono text-xs" /></label>
                </div>
                {allowCount > 0 && <p className="rounded-lg border border-warning/40 bg-warning/10 p-2 text-xs">{tx("开启白名单后，除名单内的 IP 外所有人都会看到 403；请确认包含你自己当前的出口 IP。", "With an allow list, everyone else gets 403; make sure your own public IP is on it.")}</p>}
                <div className="space-y-2">
                  <div className="flex items-center justify-between"><p className="font-medium">{tx("访问密码", "Password protection")}</p><Button size="sm" variant="outline" onClick={() => setAuth([...auth, { user: "", password: "", stored: false }])}><Plus className="h-4 w-4" />{tx("添加账号", "Add account")}</Button></div>
                  {auth.length === 0 ? <p className="text-xs text-muted-foreground">{tx("未开启。添加账号后，打开网站会先弹出浏览器的用户名密码框。", "Off. With accounts, browsers ask for a user name and password first.")}</p> : auth.map((row, index) => (
                    <div key={index} className="flex items-center gap-2">
                      <input value={row.user} disabled={row.stored} onChange={(event) => setAuth(auth.map((item, i) => (i === index ? { ...item, user: event.target.value } : item)))} placeholder={tx("用户名", "User")} className={cn(inputClass, "w-40 disabled:opacity-60")} />
                      <input type="password" autoComplete="new-password" value={row.password} onChange={(event) => setAuth(auth.map((item, i) => (i === index ? { ...item, password: event.target.value } : item)))} placeholder={row.stored ? tx("留空则不修改密码", "Leave empty to keep") : tx("密码（至少 6 位）", "Password (6+ chars)")} className={inputClass} />
                      <Button size="sm" variant="ghost" aria-label={tx("删除账号", "Remove account")} onClick={() => setAuth(auth.filter((_, i) => i !== index))}><Trash2 className="h-4 w-4" /></Button>
                    </div>
                  ))}
                  <p className="text-xs text-muted-foreground">{tx("密码以加盐哈希保存在服务器上，面板不保存明文。", "Passwords are stored on the server as salted hashes; the panel keeps no plain text.")}</p>
                </div>
              </div>
            )}

            <div className="flex justify-end gap-2 border-t pt-3">
              <Button variant="outline" onClick={() => onOpenChange(false)} disabled={saving}>{tx("取消", "Cancel")}</Button>
              <Button onClick={() => void save()} disabled={saving || (redirectOn && !/^https?:\/\/[^\s]+$/.test(redirect.target)) || auth.some((row) => row.user.trim() && !row.stored && row.password.length < 6)}>{saving && <Loader2 className="h-4 w-4 animate-spin" />}{tx("保存并生效", "Save and apply")}</Button>
            </div>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
