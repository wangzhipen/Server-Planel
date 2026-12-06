// The optional modules (lib/panel-modules.ts): their names, the notice at a
// turned-off module's address and the switches under Settings → Advanced.
import { definePageMessages } from "@/i18n";

const zh = {
  name: { k8s: "Kubernetes", vmlab: "虚拟机实验室", mcp: "AI 与扩展（MCP）", plugins: "插件中心", sso: "单点登录（OIDC / LDAP）", auditKeep: "审计保全" },
  about: {
    k8s: "集群、负载、存储与监控。",
    vmlab: "在这台电脑或服务器上开虚拟机，自动接入面板。",
    mcp: "AI 能力、MCP 连接器和外部 AI 的访问。",
    plugins: "插件的安装、运行和签名信任。",
    sso: "用公司的身份系统登录面板，在「设置 → 安全」里配置。",
    auditKeep: "审计日志的异地归档、每日封存和证据包。关闭只是不显示这一页，审计记录和封存照常进行。",
  },
  sectionOffTitle: "「{name}」已收进高级功能",
  sectionOffAdmin: "个人使用一般用不到。需要时一键打开，以后可在「设置 → 高级 → 模块」里关掉。",
  sectionOffMember: "需要时请管理员在「设置 → 高级 → 模块」中打开。",
  offTitle: "「{name}」模块已关闭",
  offAdmin: "关闭的模块不在导航、搜索和快捷操作里显示，数据和接口都还在。可以在这里打开，或到「设置 → 高级 → 模块」管理。",
  offMember: "关闭的模块不在导航里显示。需要时请管理员在「设置 → 高级 → 模块」中打开。",
  turnOn: "打开此模块",
  openSettings: "前往模块设置",
  settingsTitle: "模块",
  settingsDescription: "个人使用的面板用不到的大模块默认关闭。关闭只是不在导航、搜索、快捷操作和仪表盘里显示；数据、任务和接口都保留，随时可以再打开。对所有设备和客户端生效。",
  show: "显示「{name}」",
  saveFailed: "模块设置保存失败",
  desktopOnlyTitle: "代码编辑器在 Windows 桌面客户端里",
  desktopOnlyBody: "代码编辑器为桌面端打造：打开这台电脑或主机上的项目，在本机调试、用本机的语言服务。网页和手机上不提供。",
  installClient: "安装桌面客户端",
};

const en: typeof zh = {
  name: { k8s: "Kubernetes", vmlab: "VM lab", mcp: "AI & extensions (MCP)", plugins: "Plugins", sso: "Single sign-on (OIDC / LDAP)", auditKeep: "Audit keeping" },
  about: {
    k8s: "Clusters, workloads, storage and monitoring.",
    vmlab: "Virtual machines on this computer or a server, joined to the panel.",
    mcp: "AI capabilities, MCP connectors and access for outside AI tools.",
    plugins: "Installing and running plugins, and plugin signature trust.",
    sso: "Sign in to the panel with your company's identity system, set up under Settings → Security.",
    auditKeep: "Off-panel archive, daily seals and evidence packs for the audit log. Off only hides this view; audit records and seals are still made.",
  },
  sectionOffTitle: "{name} is under advanced features",
  sectionOffAdmin: "A personal panel rarely needs it. Turn it on here; you can turn it off again under Settings → Advanced → Modules.",
  sectionOffMember: "Ask an administrator to turn it on under Settings → Advanced → Modules.",
  offTitle: "The {name} module is turned off",
  offAdmin: "Modules that are off stay out of navigation, search and quick actions; their data and APIs are kept. Turn it on here, or manage modules under Settings → Advanced → Modules.",
  offMember: "Modules that are off are left out of navigation. Ask an administrator to turn it on under Settings → Advanced → Modules.",
  turnOn: "Turn on this module",
  openSettings: "Open module settings",
  settingsTitle: "Modules",
  settingsDescription: "Large modules a personal panel rarely needs are off by default. Off only leaves them out of navigation, search, quick actions and the dashboard; their data, tasks and APIs are kept, and you can turn them back on at any time. Applies on every device and in the client.",
  show: "Show {name}",
  saveFailed: "Could not save the module settings",
  desktopOnlyTitle: "The code editor is in the Windows desktop client",
  desktopOnlyBody: "The code editor is built for the desktop: open projects on this computer or a host, debug on this computer and use its language servers. It isn't offered in the browser or on a phone.",
  installClient: "Install the desktop client",
};

definePageMessages("panelModules", zh, en);
