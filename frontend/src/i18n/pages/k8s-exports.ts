// A cluster's hourly namespace exports (log audit LA8).
import { definePageMessages } from "@/i18n";

const zh = {
  title: "每小时导出",
  intro: "面板创建的命名空间每小时导出一次对象（与命名空间备份相同，不含卷数据），用面板密钥加密存在面板里：保留最近 24 小时的每小时一份、7 天内每天一份。对象被误删时，可从删除卡片或这里取出恢复。",
  enabled: "开启每小时导出",
  check: "查看导出",
  loading: "正在读取…",
  none: "还没有导出：第一次导出在面板启动几分钟后进行。",
  objects: "{n} 个对象",
  more: "另有 {n} 份更早的导出",
  restore: "取出并恢复",
  kept: "已放进回收站，可以预览恢复",
  saved: "已保存",
};

const en: Record<keyof typeof zh, string> = {
  title: "Hourly exports",
  intro: "Namespaces the panel made are exported every hour (the objects a namespace backup keeps, without volume data), encrypted with the panel key and kept in the panel: hourly for 24 hours and daily for 7 days. When an object is deleted by mistake, take one out here or from the deletion card.",
  enabled: "Export every hour",
  check: "Show exports",
  loading: "Loading…",
  none: "No exports yet: the first runs a few minutes after the panel starts.",
  objects: "{n} objects",
  more: "{n} older exports",
  restore: "Take out and restore",
  kept: "Put in the recycle bin; preview the restore",
  saved: "Saved",
};

definePageMessages("k8sExports", zh, en);
