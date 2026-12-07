// Copy for pages/hosts/host-form-dialog.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "hostFormDialog",
  {
    editHost: "编辑主机",
    addHost: "添加主机",
    agentRunOneInstall: "Agent 模式：添加后在主机上运行一条安装命令即可接入；SSH 直连：需要一个登录凭据。",
    readTheAgentSetup: "查看 Agent 接入指南",
    enablePanelManagementAnd: "启用面板管理与访问",
    disablingRefusesNewAccess: "停用拒绝新业务访问，按5秒周期复核并关闭已撤销的会话，新输入前再次校验权限；不关机、不停止远程 Agent，也不改变网络。",
    backUpTheSystem: "每天备份系统配置 /etc（推荐）",
    sevenCopiesKeptAn: "保留 7 份。Agent 主机上线后自动开启；Windows 主机没有 /etc，不会创建。",
    checkTheCreatedRecord: "核对已创建记录",
  },
  {
    editHost: "Edit host",
    addHost: "Add host",
    agentRunOneInstall: "Agent: run one install command on the host after adding it. Direct SSH: needs a login credential.",
    readTheAgentSetup: "Read the Agent setup guide",
    enablePanelManagementAnd: "Enable panel management and access",
    disablingRefusesNewAccess: "Disabling refuses new access, re-checks every 5 seconds and closes revoked sessions, and re-validates before new input. It does not shut down the server, stop the Agent or change networking.",
    backUpTheSystem: "Back up the system configuration (/etc) daily (recommended)",
    sevenCopiesKeptAn: "Seven copies kept. An Agent host starts once it is online; Windows hosts have no /etc and get none.",
    checkTheCreatedRecord: "Check the created record",
  },
);
