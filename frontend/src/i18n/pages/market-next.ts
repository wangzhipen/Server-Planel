// Copy of the "next steps" shown after a software market install.
import { definePageMessages } from "@/i18n";

const zh = {
  title: "下一步",
  open: "打开 {url}",
  port: "在防火墙放行 {port} 端口",
  portHint: "只在本机或内网用就不要放行",
  portConfirm: "在主机防火墙中放行 {port}/tcp？公网可以直接访问这个端口，请确认它有密码或只开给需要的人。",
  portDone: "端口已放行",
  portFailed: "放行失败",
  secret: "查看凭据（{path}）",
  config: "修改配置（{path}）",
  logs: "查看日志（{path}）",
  service: "管理服务 {name}",
  connect: "复制连接方式",
  copied: "已复制",
  database: "在「数据库」页添加连接，管理库和用户",
  website: "在「网站」里新建站点",
  php: "新建网站时选这个 PHP 版本",
  runtime: "在「服务」页把项目托管成系统服务",
  docker: "在「Docker」页管理容器",
  matrix: "兼容矩阵",
  unreachable: "{count} 个下载源无法访问：{hosts}",
  showAll: "全部显示",
};

const en: typeof zh = {
  title: "Next steps",
  open: "Open {url}",
  port: "Open port {port} in the firewall",
  portHint: "Skip it if only this host or the LAN uses it",
  portConfirm: "Allow {port}/tcp in the host firewall? Anyone on the internet can reach the port; make sure it has a password or is open only to who needs it.",
  portDone: "Port opened",
  portFailed: "Could not open the port",
  secret: "See the credentials ({path})",
  config: "Change the configuration ({path})",
  logs: "See the logs ({path})",
  service: "Manage the service {name}",
  connect: "Copy the connection",
  copied: "Copied",
  database: "Add a connection on the Databases page to manage databases and users",
  website: "Create a site under Websites",
  php: "Choose this PHP version when creating a site",
  runtime: "Run your project as a service on the Services page",
  docker: "Manage the containers on the Docker page",
  matrix: "Compatibility matrix",
  unreachable: "{count} unreachable sources: {hosts}",
  showAll: "Show all",
};

definePageMessages("marketNext", zh, en);
