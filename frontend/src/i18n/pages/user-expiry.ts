// Copy for temporary accounts on the user management page.
import { definePageMessages } from "@/i18n";

const zh = {
  title: "临时账号",
  hint: "到期后自动停用并退出所有会话，可以随时延长或改回长期账号。管理员不能设为临时账号。",
  label: "到期时间",
  save: "设为临时账号",
  extend: "保存到期时间",
  clear: "改为长期账号",
  saved: "到期时间已保存",
  cleared: "已改为长期账号",
  until: "{t} 到期",
  expired: "已到期",
  pick: "请选择一个将来的时间",
  quick1: "1 天",
  quick7: "7 天",
  quick30: "30 天",
};

const en: typeof zh = {
  title: "Temporary account",
  hint: "When it expires the account is disabled and every session ends. You can extend it or make it permanent at any time. Administrators can't be temporary.",
  label: "Expires at",
  save: "Make temporary",
  extend: "Save expiry",
  clear: "Make permanent",
  saved: "Expiry saved",
  cleared: "The account is permanent",
  until: "Expires {t}",
  expired: "Expired",
  pick: "Choose a time in the future",
  quick1: "1 day",
  quick7: "7 days",
  quick30: "30 days",
};

definePageMessages("userExpiry", zh, en);
