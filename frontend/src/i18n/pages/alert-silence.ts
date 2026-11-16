// Alert center: the silence dialog's start time and host list, and the
// legend of the alerts-per-day chart.
import { definePageMessages } from "@/i18n";

const zh = {
  start: "开始",
  now: "立即开始",
  pickTime: "指定时间",
  startNow: "改为立即",
  hostsChosen: "已选 {n} 台",
  allHosts: "全部主机",
  noHosts: "还没有主机",
  critical: "严重",
  warning: "警告",
  other: "其他",
};

const en = {
  start: "Start",
  now: "Now",
  pickTime: "Pick a time",
  startNow: "Start now",
  hostsChosen: "{n} chosen",
  allHosts: "All hosts",
  noHosts: "No hosts yet",
  critical: "Critical",
  warning: "Warning",
  other: "Other",
};

definePageMessages("alertSilence", zh, en);
