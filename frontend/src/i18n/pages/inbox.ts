// 待处理: the tab strip shared by alerts, notifications and tasks (components/inbox-tabs.tsx).
import { definePageMessages } from "@/i18n";

const zh = {
  label: "待处理",
  alerts: "告警",
  notifications: "通知",
  tasks: "后台任务",
};

const en: typeof zh = {
  label: "Inbox",
  alerts: "Alerts",
  notifications: "Notifications",
  tasks: "Background tasks",
};

definePageMessages("inbox", zh, en);
