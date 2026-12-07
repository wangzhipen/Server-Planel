// Copy for pages/hosts/hosts-dialogs.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "hostsDialogs",
  {
    notSureWhatTo: "不知道怎么操作或安装失败？",
    openTheAgentSetup: "在新标签页打开 Agent 接入指南",
    reEnableHost: "重新启用主机",
    disableHost: "停用主机",
    onlyPanelManagementAnd: "只改变面板管理与访问。停用拒绝新连接，按5秒周期复核并关闭已撤销的会话，新输入前再次校验权限；不关机、不停止远程 Agent。启用不会证明在线。未保存文件请先保存。",
    checkTheCurrentState: "，请核对当前状态后重试。",
    cancel: "取消",
    saving: "正在保存…",
    retry: "重试",
    confirm: "确认",
  },
  {
    notSureWhatTo: "Not sure what to do, or the install failed?",
    openTheAgentSetup: "Open the Agent setup guide in a new tab",
    reEnableHost: "Re-enable host",
    disableHost: "Disable host",
    onlyPanelManagementAnd: "Only panel management and access change. Disabling refuses new connections, re-checks every 5 seconds and closes revoked sessions, and re-validates before new input; it does not shut down the server or stop the Agent. Enabling does not prove the host is online. Save unsaved files first.",
    checkTheCurrentState: "; check the current state and retry.",
    cancel: "Cancel",
    saving: "Saving…",
    retry: "Retry",
    confirm: "Confirm",
  },
);
