// Backup center wording added while polishing the data protection area: the
// forecast before there is anything to forecast from, and removing offsite
// storage that holds no copies.
import { definePageMessages } from "@/i18n";

const zh = {
  forecastNoPolicy: "还没有备份策略",
  offsiteRemoveEmpty: "移除异地存储「{name}」？面板还没有往它上传过副本，移除后不再向它复制。",
  forecastNoData: "可用 {free} · 还没有成功的定时备份，第一次备份完成后才能估算大小",
};

const en = {
  forecastNoPolicy: "No backup policy yet",
  offsiteRemoveEmpty: "Remove offsite storage \"{name}\"? The panel hasn't uploaded anything there, and nothing more will be copied to it.",
  forecastNoData: "{free} free · no scheduled backup has finished yet, so sizes are estimated after the first one",
};

definePageMessages("backupPolish", zh, en);
