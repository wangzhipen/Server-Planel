// Copy added with the 2026-12-04 fixes: the AI header's menu on a phone, the
// translated reasoning (pages/ai/tool-cards.tsx) and the Apache notice on the
// website page.
import { definePageMessages } from "@/i18n";

const zh = {
  more: "更多操作",
  writeUp: "整理成处理记录",
  exportMarkdown: "导出为 Markdown",
  modelSettings: "模型配置",
  translating: "正在翻译成中文…",
  translateFailed: "翻译失败，显示原文：{error}",
  showTranslation: "显示中文",
  showOriginal: "显示原文",
  apacheHolds: "这台主机的网站由 Apache（{unit}）提供，它占用 80/443 端口{count}。本面板的网站模块基于 Nginx，这里只列出面板管理的 Nginx 网站，Apache 的站点不会显示，也不代表它们停了。不要直接安装 Nginx，否则会和 Apache 抢端口；请继续用 Apache 管理这些网站，或先把站点迁到 Nginx。",
  apacheVhosts: "，共 {n} 个虚拟主机",
};

const en: typeof zh = {
  more: "More actions",
  writeUp: "Write up as a process record",
  exportMarkdown: "Export as Markdown",
  modelSettings: "Model settings",
  translating: "Translating…",
  translateFailed: "Translation failed, showing the original: {error}",
  showTranslation: "Show translation",
  showOriginal: "Show original",
  apacheHolds: "Sites on this host are served by Apache ({unit}), which holds ports 80/443{count}. This panel's website module runs on nginx and lists only the nginx sites it manages, so the Apache sites are not shown here; that does not mean they are down. Don't install nginx alongside it, or the two will fight for the ports; keep managing these sites in Apache, or move them to nginx first.",
  apacheVhosts: ", {n} virtual hosts",
};

definePageMessages("aiPhone", zh, en);
