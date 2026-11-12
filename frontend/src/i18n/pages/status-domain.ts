// Copy for a status page's own domain.
import { definePageMessages } from "@/i18n";

const zh = {
  label: "自定义域名（可选）",
  placeholder: "status.example.com",
  hint: "把这个域名解析到面板所在的服务器，打开这个域名就是状态页；这个域名下不会出现面板的其他页面。",
  howTo: "怎么接入 HTTPS",
  howToText: "推荐在面板前面放一个反向代理并申请证书：在「网站」里为这个域名建反向代理站点，目标填面板地址，并保留原始 Host。用自己的 Nginx 时可以参照：",
  invalid: "请填完整的域名，例如 status.example.com",
  domainLink: "域名地址",
};

const en: typeof zh = {
  label: "Custom domain (optional)",
  placeholder: "status.example.com",
  hint: "Point this domain at the panel's server and it opens the status page; nothing else of the panel is reachable on it.",
  howTo: "Serving it over HTTPS",
  howToText: "Put a reverse proxy with a certificate in front of the panel: under Websites create a reverse-proxy site for the domain pointing at the panel's address and keeping the original Host. With your own Nginx, something like:",
  invalid: "Enter a full domain such as status.example.com",
  domainLink: "Domain address",
};

definePageMessages("statusDomain", zh, en);
