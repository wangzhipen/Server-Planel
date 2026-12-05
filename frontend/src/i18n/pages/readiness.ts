// 上线检查: the overview card that lists what a panel still needs before it
// is safe to rely on (pages/dashboard-readiness.tsx).
import { definePageMessages } from "@/i18n";

const zh = {
  title: "上线检查",
  description: "还差 {n} 项，面板才算可以放心交给生产环境。",
  later: "7 天后再提醒",
  go: "去处理",
  progress: "{done}/{total}",
  cert: "受信任的证书和域名",
  certBody: "现在是自签名证书：浏览器会报不安全，本机推送和客户端单点登录也用不了。",
  offsite: "异地备份",
  offsiteBody: "备份只在面板服务器上，服务器出事时会一起丢失。",
  channel: "通知渠道",
  channelBody: "还没有通知渠道，告警只能在面板里看到，不会发到手机或邮箱。",
  mfa: "两步验证",
  mfaBody: "你的账号还没开两步验证，密码泄露就能直接登录面板。",
  agents: "主机 Agent 升级",
  agentsBody: "{n} 台主机的 Agent 不是面板版本，看门狗自愈等新功能要升级后才生效。",
};

const en: typeof zh = {
  title: "Production readiness",
  description: "{n} items left before the panel is safe to rely on.",
  later: "Remind me in 7 days",
  go: "Fix",
  progress: "{done}/{total}",
  cert: "Trusted certificate and domain",
  certBody: "The panel uses a self-signed certificate: browsers warn, and push on this device and client sign-in don't work.",
  offsite: "Offsite backup",
  offsiteBody: "Backups exist only on the panel server and would be lost with it.",
  channel: "Notification channel",
  channelBody: "No notification channel yet, so alerts stay inside the panel and never reach your phone or mail.",
  mfa: "Two-step verification",
  mfaBody: "Your account has no two-step verification, so a leaked password is enough to sign in.",
  agents: "Agent upgrades",
  agentsBody: "{n} hosts run an older Agent; the watchdog and other new features start once they are upgraded.",
};

definePageMessages("readiness", zh, en);
