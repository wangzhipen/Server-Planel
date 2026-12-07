// Copy for pages/host-workspace/host-workspace-page.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "hostWorkspacePage",
  {
    memory: "内存 {value}",
    hostModules: "主机模块",
    thisSshAccountHas: "当前 SSH 账号没有 root 或免密 sudo 权限",
    readOnlyViewsWork: "查看类功能正常；服务启停、软件安装、端口所属进程、Docker 与网站等需要管理员权限的操作会失败。任选其一即可：为该账号配置免密 sudo、改用 root 凭据，或安装 Agent（推荐，响应更快）。",
    editHost: "编辑主机",
  },
  {
    memory: "Memory {value}",
    hostModules: "Host modules",
    thisSshAccountHas: "This SSH account has neither root nor passwordless sudo",
    readOnlyViewsWork: "Read-only views work; service control, software installs, port owners, Docker and websites need administrator rights and will fail. Pick one: allow passwordless sudo for this account, use a root credential, or install the Agent (recommended, faster).",
    editHost: "Edit host",
  },
);
