import { LoadingState } from "@/components/ui/states";
import { useEffect, useState, type ReactNode } from "react";
import { ArchiveRestore, ArrowLeft, ArrowRight, Bell, CheckCircle2, Circle, KeyRound, Loader2, LockKeyhole, PlugZap, RefreshCw, Server } from "lucide-react";
import { accountApi, type AccountProfile, type PasswordRules } from "@/api/account";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n, type Translator } from "@/i18n";
import { cn } from "@/lib/utils";
import { onboardingApi } from "./setup-reminder";
import { MFACard, PasswordChangeCard } from "./account-settings";
import type { Protection } from "./backup-protection";
import { ChannelsSection, PanelBackupCard, PanelHTTPSCard, channelApi, httpsApi, panelBackupApi, type Channel, type PanelBackupState, type PanelHTTPS } from "./system-settings";

/** The first-run wizard (delivery plan 2.1): password and two-factor sign-in,
 * the panel address and certificate, the first host, a notification channel
 * with a test message, and the panel's own backup. Each step shows whether it
 * is done and, when it is not, why and what to do next. It opens by itself on
 * a new panel and can be started again from Settings › System. */

type Loaded<T> = { value?: T; error?: string };

interface Facts {
  profile: Loaded<{ profile: AccountProfile; policy?: PasswordRules }>;
  https: Loaded<PanelHTTPS>;
  hosts: Loaded<{ status?: string }[]>;
  channels: Loaded<Channel[]>;
  backup: Loaded<PanelBackupState>;
  offsite: Loaded<Protection[]>;
}

export interface StepStatus { done: boolean; summary: string }

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

async function settle<T>(promise: Promise<T>, t: Translator): Promise<Loaded<T>> {
  try {
    return { value: await promise };
  } catch (error) {
    return { error: errorMessage(error, t) };
  }
}

async function loadFacts(t: Translator): Promise<Facts> {
  const [profile, https, hosts, channels, backup, offsite] = await Promise.all([
    settle(accountApi.profile().then((r) => ({ profile: r.profile, policy: r.policy })), t),
    settle(httpsApi.get().then((r) => r.https), t),
    settle(v8Api.call<{ hosts?: { status?: string }[] }>("GET", "/api/v8/hosts").then((r) => r.hosts ?? []), t),
    settle(channelApi.list().then((r) => r.channels ?? []), t),
    settle(panelBackupApi.list(), t),
    settle(v8Api.call<{ protection?: Protection[] }>("GET", "/api/v8/backups/protection").then((r) => r.protection ?? []), t),
  ]);
  return { profile, https, hosts, channels, backup, offsite };
}

const unreadable = (tx: Tx, error: string) => tx("读取状态失败：{error}。点「刷新状态」重试。", "Could not read the status: {error}. Use Refresh to try again.", { error });

/* The step checks are plain functions so they can be tested without a page. */

export function accountStatus(tx: Tx, fact: Facts["profile"]): StepStatus {
  if (fact.error || !fact.value) return { done: false, summary: unreadable(tx, fact.error || "—") };
  const { profile } = fact.value;
  if (profile.mustChangePassword) return { done: false, summary: tx("还在使用初始密码：先设置一个只有你知道的新密码。", "You still use the initial password: set a new one only you know.") };
  if (!profile.mfaEnabled) return { done: false, summary: tx("还没有开启两步验证：用手机验证器扫码后输入 6 位验证码即可开启。", "Two-factor sign-in is off: scan the code with an authenticator app and enter the 6-digit code.") };
  return { done: true, summary: tx("已修改密码并开启两步验证。", "Password changed and two-factor sign-in on.") };
}

export function httpsStatus(tx: Tx, fact: Facts["https"], pageSecure: boolean): StepStatus {
  if (fact.error || !fact.value) return { done: false, summary: unreadable(tx, fact.error || "—") };
  const https = fact.value;
  if (!pageSecure) return { done: false, summary: tx("你现在通过明文 HTTP 打开面板：请改用 {url}，核对证书指纹后继续。", "You opened the panel over plain HTTP: switch to {url} and continue after checking the certificate fingerprint.", { url: https.url }) };
  if (!https.settings.redirectBrowsers) return { done: false, summary: tx("还没有把浏览器从 HTTP 跳转到 HTTPS：在下方勾选「浏览器跳转到 HTTPS」。", "Browsers are not yet sent from HTTP to HTTPS: tick the redirect option below.") };
  return { done: true, summary: https.certificate.selfSigned
    ? tx("已使用 HTTPS（自签名证书，指纹 {fp}…）。有域名后可以换成受信任的证书。", "On HTTPS (self-signed certificate, fingerprint {fp}…). With a domain you can switch to a trusted certificate.", { fp: https.certificate.fingerprint.slice(0, 11) })
    : tx("已使用受信任的 HTTPS 证书。", "On HTTPS with a trusted certificate.") };
}

export function hostStatus(tx: Tx, fact: Facts["hosts"]): StepStatus {
  if (fact.error || !fact.value) return { done: false, summary: unreadable(tx, fact.error || "—") };
  const total = fact.value.length;
  const online = fact.value.filter((host) => host.status === "online").length;
  if (total === 0) return { done: false, summary: tx("还没有主机：添加一台，在服务器上执行面板给出的一条安装命令。", "No hosts yet: add one and run the single install command the panel gives you on the server.") };
  if (online === 0) return { done: false, summary: tx("已添加 {n} 台主机，但还没有一台在线：确认安装命令执行成功，且服务器能访问面板地址（可在 Agent 接入指南里排查）。", "{n} host(s) added but none online yet: check the install command succeeded and the server can reach the panel address (see the Agent setup guide).", { n: total }) };
  return { done: true, summary: tx("已接入 {total} 台主机，{online} 台在线。", "{total} host(s) connected, {online} online.", { total, online }) };
}

export function channelStatus(tx: Tx, fact: Facts["channels"]): StepStatus {
  if (fact.error || !fact.value) return { done: false, summary: unreadable(tx, fact.error || "—") };
  const enabled = fact.value.filter((item) => item.enabled);
  if (enabled.some((item) => item.lastStatus === "success")) return { done: true, summary: tx("通知渠道已配置，测试消息发送成功。", "A channel is set up and its test message arrived.") };
  const failed = enabled.find((item) => item.lastStatus && item.lastStatus !== "success");
  if (failed) return { done: false, summary: tx("「{name}」最近一次发送失败：{error}。修改后保存，再点「测试」。", "{name} failed on its last send: {error}. Fix it, save, then use Test.", { name: failed.name || "—", error: failed.lastError || tx("未知原因", "unknown reason") }) };
  if (enabled.length > 0) return { done: false, summary: tx("渠道已保存，但还没有发送过测试消息：点渠道旁的「测试」，确认能收到。", "A channel is saved but no test was sent yet: use Test beside it and check it arrives.") };
  return { done: false, summary: tx("还没有通知渠道：添加钉钉、企业微信、飞书、邮件等任意一种，保存后发一条测试消息。", "No channel yet: add DingTalk, WeCom, Feishu, email or another, save, then send a test message.") };
}

export function backupStatus(tx: Tx, backup: Facts["backup"], offsite: Facts["offsite"]): StepStatus {
  if (backup.error || !backup.value) return { done: false, summary: unreadable(tx, backup.error || "—") };
  const state = backup.value;
  if (!state.scheduled) return { done: false, summary: tx("本机还没有安装每日备份服务，下次升级面板时会自动安装。", "The daily backup service is not installed yet; the next panel upgrade installs it.") };
  if (state.last && !state.last.ok) return { done: false, summary: tx("最近一次面板备份失败：{message}。", "The last panel backup failed: {message}.", { message: state.last.message || "—" }) };
  const remote = (offsite.value ?? []).some((item) => item.enabled && item.source?.kind === "panel");
  if (!remote) return { done: false, summary: offsite.error
    ? unreadable(tx, offsite.error)
    : tx("每日备份只保存在本机：再配置一份异地备份，防止整台服务器损坏后无法恢复。", "Daily backups stay on this server only: add an off-site copy so the panel survives losing the whole machine.") };
  return { done: true, summary: state.last ? tx("每日本机备份正常，并已配置异地备份。", "Daily local backups work and an off-site copy is set up.") : tx("已配置每日备份和异地备份，第一次备份会在今晚进行。", "Daily and off-site backups are set up; the first one runs tonight.") };
}

export function SetupWizardPage({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [facts, setFacts] = useState<Facts | null>(null);
  const [loading, setLoading] = useState(false);
  const [step, setStep] = useState(0);
  const [leaving, setLeaving] = useState("");
  const reload = () => {
    setLoading(true);
    void loadFacts(t).then(setFacts).finally(() => setLoading(false));
  };
  useEffect(reload, []);
  const pageSecure = typeof window !== "undefined" && window.location.protocol === "https:";

  const statuses: StepStatus[] = facts ? [
    accountStatus(tx, facts.profile),
    httpsStatus(tx, facts.https, pageSecure),
    hostStatus(tx, facts.hosts),
    channelStatus(tx, facts.channels),
    backupStatus(tx, facts.backup, facts.offsite),
  ] : [];
  const steps: { title: string; icon: ReactNode; body: () => ReactNode }[] = [
    {
      title: tx("账号安全", "Account security"),
      icon: <KeyRound className="h-4 w-4" />,
      body: () => facts?.profile.value ? (
        <div className="space-y-4">
          <PasswordChangeCard policy={facts.profile.value.policy} onChanged={reload} />
          <MFACard profile={facts.profile.value.profile} onChanged={reload} />
        </div>
      ) : null,
    },
    {
      title: tx("面板地址与证书", "Panel address and certificate"),
      icon: <LockKeyhole className="h-4 w-4" />,
      body: () => (
        <div className="space-y-3">
          <p className="text-sm text-muted-foreground">{tx("面板自带 HTTPS。使用自签名证书时，浏览器第一次打开会提示“不安全”：核对下方指纹与地址栏证书一致后继续即可。勾选「浏览器跳转到 HTTPS」后，以 HTTP 打开的页面会自动转到 HTTPS；Agent 不受影响。", "The panel serves HTTPS itself. With a self-signed certificate the browser warns the first time: continue after checking the fingerprint below matches the one in the address bar. With the redirect on, pages opened over HTTP move to HTTPS; Agents are not affected.")}</p>
          <PanelHTTPSCard />
        </div>
      ),
    },
    {
      title: tx("接入第一台主机", "Connect the first host"),
      icon: <Server className="h-4 w-4" />,
      body: () => (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2"><PlugZap className="h-4 w-4" />{tx("用 Agent 接入服务器", "Connect a server with the Agent")}</CardTitle>
            <CardDescription>{tx("添加主机后，面板会给出一条安装命令，在服务器上以 root 执行即可。服务器只需要能访问面板地址，不用开放入站端口。装好后回到这里点「刷新状态」。", "After you add a host the panel gives you one install command to run as root on the server. The server only needs to reach the panel; no inbound ports. Come back and use Refresh when it is done.")}</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-wrap gap-2">
            <Button onClick={() => onNavigate("/hosts?add=agent")}><PlugZap className="h-4 w-4" />{tx("添加 Agent 主机", "Add an Agent host")}</Button>
            <Button variant="outline" onClick={() => onNavigate("/agent-guide")}>{tx("Agent 接入指南", "Agent setup guide")}</Button>
          </CardContent>
        </Card>
      ),
    },
    {
      title: tx("通知渠道", "Notification channel"),
      icon: <Bell className="h-4 w-4" />,
      body: () => (
        <div className="space-y-3">
          <p className="text-sm text-muted-foreground">{tx("告警、任务失败和安全事件会推送到这里。添加渠道并保存后，务必点「测试」：收到测试消息才算配置成功，否则下面会显示失败原因。", "Alerts, failed tasks and security events are pushed here. After adding and saving a channel, always use Test: it only counts once the test message arrives; otherwise the reason is shown below.")}</p>
          <ChannelsSection />
        </div>
      ),
    },
    {
      title: tx("面板自身备份", "Panel backup"),
      icon: <ArchiveRestore className="h-4 w-4" />,
      body: () => (
        <div className="space-y-4">
          <PanelBackupCard />
          <Card>
            <CardHeader>
              <CardTitle>{tx("异地备份", "Off-site copy")}</CardTitle>
              <CardDescription>{tx("本机备份防不了整台服务器损坏。把面板数据再保存一份到另一台服务器（SFTP）或对象存储（S3），换新服务器时用它恢复。", "Local backups do not survive losing the server. Keep another copy of the panel data on another server (SFTP) or object storage (S3) to rebuild on a new machine.")}</CardDescription>
            </CardHeader>
            <CardContent>
              <Button variant="outline" onClick={() => onNavigate("/backups?source=panel")}>{tx("配置面板数据的异地备份", "Set up an off-site panel backup")}</Button>
            </CardContent>
          </Card>
        </div>
      ),
    },
  ];
  const doneCount = statuses.filter((item) => item.done).length;
  const last = step === steps.length - 1;

  async function leave(state: "skipped" | "done") {
    setLeaving(state);
    try {
      await onboardingApi.set(state);
      onNavigate("/");
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setLeaving("");
    }
  }

  return (
    <div className="mx-auto max-w-5xl space-y-4">
      <div className="flex flex-wrap items-start gap-3">
        <div className="min-w-[16rem] flex-1">
          <h1 className="text-xl font-semibold">{tx("首次设置", "First-time setup")}</h1>
          <p className="mt-1 text-sm text-muted-foreground">{tx("五步完成面板的基本设置。每一步都可以跳过，之后可以在「设置 › 系统」里重新打开这个向导。", "Five steps to set up the panel. Any step can be skipped; reopen this wizard later from Settings › System.")}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {facts && <Badge variant={doneCount === steps.length ? "success" : "secondary"}>{tx("已完成 {done}/{total}", "{done} of {total} done", { done: doneCount, total: steps.length })}</Badge>}
          <Button variant="outline" size="sm" disabled={loading} onClick={reload}>{loading ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{tx("刷新状态", "Refresh")}</Button>
          <Button variant="ghost" size="sm" disabled={leaving !== ""} onClick={() => void leave("skipped")}>{leaving === "skipped" && <Loader2 className="h-4 w-4 animate-spin" />}{tx("稍后再说", "Later")}</Button>
        </div>
      </div>

      <div className="grid gap-4 md:grid-cols-[16rem_minmax(0,1fr)]">
        <nav aria-label={tx("设置步骤", "Setup steps")}>
          <ol className="space-y-1">
            {steps.map((item, index) => {
              const status = statuses[index];
              return (
                <li key={item.title}>
                  <Button
                    variant="ghost"
                    className={cn("h-auto w-full justify-start gap-3 whitespace-normal px-3 py-2 text-left", index === step && "bg-muted")}
                    aria-current={index === step ? "step" : undefined}
                    onClick={() => setStep(index)}
                  >
                    {status?.done ? <CheckCircle2 className="h-4 w-4 shrink-0 text-success" aria-label={tx("已完成", "Done")} /> : <Circle className="h-4 w-4 shrink-0 text-muted-foreground" aria-label={tx("未完成", "Not done")} />}
                    <span className="min-w-0">
                      <span className="block text-sm font-medium">{index + 1}. {item.title}</span>
                    </span>
                  </Button>
                </li>
              );
            })}
          </ol>
        </nav>

        <section className="min-w-0 space-y-4">
          <div className="flex items-center gap-2">
            {steps[step].icon}
            <h2 className="font-medium">{step + 1}. {steps[step].title}</h2>
          </div>
          {!facts ? <LoadingState className="py-6" /> : (
            <p role="status" className={cn("rounded-lg border p-3 text-sm", statuses[step].done ? "border-success/30 bg-success/10" : "border-warning/30 bg-warning/10")}>
              {statuses[step].summary}
            </p>
          )}
          {facts && steps[step].body()}
          <div className="flex flex-wrap items-center gap-2 border-t pt-4">
            <Button variant="outline" disabled={step === 0} onClick={() => { setStep(step - 1); reload(); }}><ArrowLeft className="h-4 w-4" />{tx("上一步", "Back")}</Button>
            <span className="flex-1" />
            {!last && <Button variant={statuses[step]?.done ? "default" : "outline"} onClick={() => { setStep(step + 1); reload(); }}>{statuses[step]?.done ? tx("下一步", "Next") : tx("跳过此步", "Skip this step")}<ArrowRight className="h-4 w-4" /></Button>}
            {last && <Button disabled={leaving !== ""} onClick={() => void leave("done")}>{leaving === "done" && <Loader2 className="h-4 w-4 animate-spin" />}{tx("完成设置", "Finish")}</Button>}
          </div>
        </section>
      </div>
    </div>
  );
}
