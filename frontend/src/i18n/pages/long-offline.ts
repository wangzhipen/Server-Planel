// The hosts page note about hosts that have been offline for over a day
// (pages/hosts/long-offline.tsx).
import { definePageMessages } from "@/i18n";

const zh = {
  title: "{n} 台主机已离线超过一天",
  body: "长期离线的主机会一直出现在告警和巡检里。机器还要用就去排查；暂时不用可以先停用，随时能重新启用。",
  since: "离线 {d} 天",
  open: "排查",
  disable: "停用",
  later: "7 天后再提醒",
};

const en: typeof zh = {
  title: "{n} hosts have been offline for over a day",
  body: "Hosts that stay offline keep appearing in alerts and checks. Look into one you still use; disable one you don't for now, and re-enable it any time.",
  since: "offline {d} days",
  open: "Look into it",
  disable: "Disable",
  later: "Remind me in 7 days",
};

definePageMessages("longOffline", zh, en);
