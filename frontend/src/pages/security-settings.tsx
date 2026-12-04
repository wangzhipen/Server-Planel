import { LoadingState } from "@/components/ui/states";
import { useEffect, useState } from "react";
import { CheckCircle2, Loader2, ShieldCheck } from "lucide-react";
import { securityApi, type SecurityPolicy } from "@/api/account";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { Checkbox } from "@/components/ui/checkbox";
import { Textarea } from "@/components/ui/textarea";
import "@/i18n/pages/security-settings";
import "@/i18n/pages/users-extra";
import { SSOSettingsSection } from "@/pages/sso-settings";
import { FeatureOffCard } from "@/components/feature-off-card";
import { usePanelModules } from "@/lib/panel-modules";

const field = "h-10 w-full rounded-md border bg-background px-3 text-sm";

function NumberField({ label, hint, value, min, max, onChange }: { label: string; hint: string; value: number; min: number; max: number; onChange: (value: number) => void }) {
  return (
    <label className="space-y-1 text-sm">
      <span className="text-muted-foreground">{label}</span>
      <Input className={`w-auto ${field}`} type="number" min={min} max={max} value={Number.isFinite(value) ? value : ""} onChange={(event) => onChange(Number(event.target.value))} />
      <span className="block text-xs text-muted-foreground">{hint}</span>
    </label>
  );
}

/** Settings → Security: sign-in and password policy enforced by the server. */
export function SecuritySection() {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const panelModules = usePanelModules();
  const [policy, setPolicy] = useState<SecurityPolicy | null>(null);
  const [networks, setNetworks] = useState("");
  const [clientAddress, setClientAddress] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    securityApi
      .get()
      .then((result) => {
        setPolicy(result.policy);
        setNetworks((result.policy.allowedNetworks || []).join("\n"));
        setClientAddress(result.clientAddress);
      })
      .catch((err) => setError(String((err as { message?: string })?.message || err)));
  }, []);
  if (!policy) return error ? <p className="text-sm text-destructive">{error}</p> : <LoadingState />;
  const set = <K extends keyof SecurityPolicy>(key: K, value: SecurityPolicy[K]) => setPolicy((current) => (current ? { ...current, [key]: value } : current));
  async function save() {
    if (!policy) return;
    setBusy(true);
    try {
      const allowedNetworks = networks.split(/[\s,，]+/).map((item) => item.trim()).filter(Boolean);
      const result = await securityApi.save({ ...policy, allowedNetworks });
      setPolicy(result.policy);
      setNetworks((result.policy.allowedNetworks || []).join("\n"));
      toast(tx("安全策略已保存，立即生效", "Security policy saved and in effect"));
    } catch (err) {
      toast(tx("保存失败", "Save failed"), String((err as { message?: string })?.message || err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="space-y-6">
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><ShieldCheck className="h-4 w-4" />{tx("密码策略", "Password policy")}</CardTitle>
          <CardDescription>{tx("对新建用户、重置密码和用户自行改密码生效；已有密码在到期前不受影响。", "Applies to new users, resets and self-service changes; existing passwords are unaffected until they expire.")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-2">
          <NumberField label={tx("最短长度", "Minimum length")} hint={tx("8–128 个字符", "8–128 characters")} value={policy.passwordMinLength} min={8} max={128} onChange={(v) => set("passwordMinLength", v)} />
          <NumberField label={tx("密码有效期（天）", "Password lifetime (days)")} hint={tx("0 表示永不过期；过期后登录会要求修改", "0 = never; after expiry sign-in requires a change")} value={policy.passwordExpiryDays} min={0} max={3650} onChange={(v) => set("passwordExpiryDays", v)} />
          <label className="flex items-center gap-2 text-sm md:col-span-2"><Checkbox checked={policy.passwordRequireMixed} onChange={(e) => set("passwordRequireMixed", e.target.checked)} />{tx("必须同时包含字母和数字", "Require both letters and digits")}</label>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{tx("登录保护", "Sign-in protection")}</CardTitle>
          <CardDescription>{tx("连续登录失败会临时锁定账号；管理员可在用户管理中手动解锁。", "Repeated failures lock the account temporarily; admins can unlock it under Users.")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-3">
          <NumberField label={tx("失败多少次后锁定", "Lock after failures")} hint={tx("0 表示不锁定", "0 = never lock")} value={policy.maxFailedLogins} min={0} max={100} onChange={(v) => set("maxFailedLogins", v)} />
          <NumberField label={tx("锁定时长（分钟）", "Lock duration (minutes)")} hint="1–1440" value={policy.lockoutMinutes} min={1} max={1440} onChange={(v) => set("lockoutMinutes", v)} />
          <NumberField label={tx("会话有效期（分钟）", "Session lifetime (minutes)")} hint={tx("多久没有操作后需要重新登录，5–43200", "How long without activity before signing in again, 5–43200")} value={policy.sessionTimeoutMinutes} min={5} max={43200} onChange={(v) => set("sessionTimeoutMinutes", v)} />
          <NumberField label={t("usersExtra.maxSessionsLabel")} hint={t("usersExtra.maxSessionsHint")} value={policy.maxSessionsPerUser || 0} min={0} max={100} onChange={(v) => set("maxSessionsPerUser", v)} />
          <label className="flex items-center gap-2 text-sm md:col-span-3"><Checkbox checked={policy.requireMfaForAdmins} onChange={(e) => set("requireMfaForAdmins", e.target.checked)} />{tx("管理员必须开启两步验证（未开启的管理员登录后会先被引导完成设置）", "Administrators must use two-factor authentication (those without it are guided through setup after sign-in)")}</label>
          <label className="flex items-center gap-2 text-sm md:col-span-3"><Checkbox checked={Boolean(policy.adminEmailResetDisabled)} onChange={(e) => set("adminEmailResetDisabled", e.target.checked)} />{t("securitySettings.adminEmailReset")}</label>
          <label className="flex items-center gap-2 text-sm md:col-span-3"><Checkbox checked={Boolean(policy.passkeySignInDisabled)} onChange={(e) => set("passkeySignInDisabled", e.target.checked)} />{t("securitySettings.passkeySignIn")}</label>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{tx("登录地址白名单", "Sign-in address allowlist")}</CardTitle>
          <CardDescription>
            {tx("每行一个 IP 或 CIDR（如 203.0.113.7、10.0.0.0/8）。留空表示不限制。本机 127.0.0.1 始终允许，以便在服务器上恢复访问。", "One IP or CIDR per line (e.g. 203.0.113.7, 10.0.0.0/8). Empty means no restriction. 127.0.0.1 is always allowed for recovery on the server.")}
            {clientAddress && <> {tx("你当前的地址是", "Your current address is")} <code className="rounded bg-muted px-1">{clientAddress}</code>{tx("，保存时必须包含它。", "; it must be included.")}</>}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <Textarea className="min-h-28 w-full rounded-md border bg-background p-3 font-mono text-sm" value={networks} onChange={(e) => setNetworks(e.target.value)} placeholder={"10.0.0.0/8\n203.0.113.7"} aria-label={tx("允许的地址", "Allowed addresses")} />
          <p className="mt-2 text-xs text-muted-foreground">{tx("白名单以外的地址打开登录页只会看到 404。把自己锁在外面时，在服务器上运行：", "Addresses outside the list get a 404 for the sign-in page. If you lock yourself out, run on the server:")} <code className="rounded bg-muted px-1">sudo /opt/server-panel/current/server-panel-admin allow-all-addresses</code></p>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{tx("安全入口", "Secure entrance")}</CardTitle>
          <CardDescription>{tx("设置后，必须先打开这个路径，登录页才会出现；直接打开登录页只会看到 404。已登录的浏览器不受影响。留空表示关闭。", "Once set, the sign-in page appears only after this path has been opened; opening the sign-in page directly gives a 404. Signed-in browsers are not affected. Leave empty to turn it off.")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-2">
          <Input className="font-mono" value={policy.entrancePath || ""} onChange={(e) => set("entrancePath", e.target.value.trim())} placeholder="/ops-7f3k2" aria-label={tx("安全入口路径", "Secure entrance path")} />
          <p className="text-xs text-muted-foreground">{tx("以 / 开头，6 到 64 个字母、数字、- 或 _。请记下完整地址：", "Starts with /, then 6 to 64 letters, digits, - or _. Keep the full address:")} <code className="rounded bg-muted px-1">{window.location.origin}{policy.entrancePath || "/…"}</code></p>
        </CardContent>
      </Card>
      <div className="flex justify-end"><Button onClick={() => void save()} disabled={busy}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{tx("保存安全策略", "Save security policy")}</Button></div>
      {panelModules.ready && (panelModules.modules.sso ? <SSOSettingsSection /> : <FeatureOffCard feature="sso" />)}
    </div>
  );
}
