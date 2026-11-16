// Trial changes (design O1): the "watch and revert" option on saves and
// the line that reports how a trial began.
import { definePageMessages } from "@/i18n";

const zh = {
  option: "观察 {minutes} 分钟，变差自动退回",
  hint: "改前先存一份；改后和改前的自己比：服务停了、拨测连续失败或 5xx 明显升高就自动放回原样。没有数据时不动，留给你决定。",
  needsApply: "需要同时让改动生效",
  minutes: "观察时长",
  started: "试用期已开始：{minutes} 分钟后自动判定。可在首页值班卡片里提前转正或立即退回。",
  reverted: "改动没有生效，已退回原文件。",
  busy: "这个对象正在试用期中",
  keep: "转正",
  revert: "退回",
  revertedNow: "已退回",
  keptNow: "已转正",
};

const en = {
  option: "Watch for {minutes} min and revert if it gets worse",
  hint: "A copy is kept first; afterwards it is compared with itself before the change. If the service stops, probes fail in a row or 5xx clearly rise, it is put back. With no data nothing happens and it is left for you.",
  needsApply: "The change must take effect now",
  minutes: "Watch for",
  started: "On trial: judged in {minutes} min. Keep or revert it early from the duty card on the overview.",
  reverted: "The change did not take effect, so the old file was put back.",
  busy: "This is on trial",
  keep: "Keep",
  revert: "Revert",
  revertedNow: "Reverted",
  keptNow: "Kept",
};

definePageMessages("trial", zh, en);
