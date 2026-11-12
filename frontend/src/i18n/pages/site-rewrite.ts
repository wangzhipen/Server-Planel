// Copy of the site settings' rewrite tab (internal/sitessl/rewrite.go).
import { definePageMessages } from "@/i18n";

const zh = {
  tab: "伪静态",
  template: "伪静态模板",
  templateHint: "请求的文件不存在时交给程序的入口处理；已有的文件、目录和证书验证路径不受影响。",
  templates: {
    none: { label: "不使用", hint: "按文件路径直接访问。" },
    wordpress: { label: "WordPress", hint: "固定链接（文章名、日期等）交给 index.php。" },
    laravel: { label: "Laravel", hint: "交给 index.php；网站根目录要指向项目的 public 目录。" },
    thinkphp: { label: "ThinkPHP", hint: "路径作为 s 参数交给 index.php（兼容模式 URL）。" },
    typecho: { label: "Typecho", hint: "路径接在 index.php 后面（PATH_INFO 方式）。" },
    spa: { label: "前端单页应用", hint: "Vue、React 的 history 路由：找不到的路径都返回 index.html。" },
  },
  proxyNote: "反向代理网站的路径由后端程序处理，不需要伪静态模板；下面的自定义规则和重定向仍然可用。",
  custom: "自定义规则",
  customHint: "nginx 的 rewrite、return、set、if 和 break，每行一条，最多 1500 个字符。保存前会用 nginx -t 校验，失败自动回滚。",
  paths: "路径重定向",
  pathsHint: "把旧地址跳到新地址，例如改版后保留搜索引擎收录。查询参数会带过去。",
  from: "来源路径",
  to: "目标",
  prefix: "包含子路径",
  prefixHint: "勾选后 /old/a 跳到 目标/a",
  permanent: "301 永久",
  temporary: "302 临时",
  add: "添加规则",
  remove: "删除",
  empty: "没有路径重定向。",
};

const en: typeof zh = {
  tab: "Rewrite",
  template: "Rewrite template",
  templateHint: "Requests for files that do not exist go to the app's front controller; existing files, folders and the certificate validation path are untouched.",
  templates: {
    none: { label: "None", hint: "Paths map straight to files." },
    wordpress: { label: "WordPress", hint: "Pretty permalinks (post name, date and so on) go to index.php." },
    laravel: { label: "Laravel", hint: "Goes to index.php; the site root must be the project's public folder." },
    thinkphp: { label: "ThinkPHP", hint: "The path goes to index.php as the s parameter (compatible URLs)." },
    typecho: { label: "Typecho", hint: "The path is appended to index.php (PATH_INFO)." },
    spa: { label: "Single-page app", hint: "Vue or React history routing: unknown paths return index.html." },
  },
  proxyNote: "A reverse-proxy site's backend handles its paths, so it needs no rewrite template; custom rules and redirects below still apply.",
  custom: "Custom rules",
  customHint: "nginx rewrite, return, set, if and break, one per line, up to 1500 characters. Checked with nginx -t before saving and rolled back on failure.",
  paths: "Path redirects",
  pathsHint: "Send old addresses to new ones, for example to keep search rankings after a redesign. Query strings are carried over.",
  from: "Source path",
  to: "Target",
  prefix: "Include subpaths",
  prefixHint: "When ticked, /old/a goes to target/a",
  permanent: "301 permanent",
  temporary: "302 temporary",
  add: "Add rule",
  remove: "Remove",
  empty: "No path redirects.",
};

definePageMessages("siteRewrite", zh, en);
