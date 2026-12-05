// Security center wording added while polishing the security area.
import { definePageMessages } from "@/i18n";

const zh = {
  recordsOnly: "{n} 条已发生的记录，没有需要修复的问题",
  osUnknown: "未知",
  unscored: "还没有主机完成检测",
  noneChecked: "{n} 台主机都还没有完成检测，所以还没有评分；在「主机安全」里运行一次检测。",
};

const en = {
  recordsOnly: "{n} past events to look over, nothing to fix",
  osUnknown: "Unknown",
  unscored: "No host has been checked yet",
  noneChecked: "None of the {n} hosts has been checked yet, so there is no score; run a check under Hosts.",
};

definePageMessages("securityPolish", zh, en);
