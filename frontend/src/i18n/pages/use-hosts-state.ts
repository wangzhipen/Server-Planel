// Copy for pages/hosts/use-hosts-state.ts, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "useHostsState",
  {
    theSavedStateDoes: "已保存状态不一致，请刷新核对",
    stateNotConfirmedRefresh: "状态未确认，请刷新后重试",
    hostEnabled: "主机已启用",
    hostDisabled: "主机已停用",
    theManagementStateIs: "管理状态已保存，不代表连接检测成功或远程服务器启停。",
    thisChecksTheSaved: "{status} · 检查的是已保存配置，测试不会保存编辑内容。",
    hostAddedButThe: "主机已添加，但系统配置备份没有保存",
  },
  {
    theSavedStateDoes: "The saved state does not match; refresh and check",
    stateNotConfirmedRefresh: "State not confirmed; refresh and retry",
    hostEnabled: "Host enabled",
    hostDisabled: "Host disabled",
    theManagementStateIs: "The management state is saved; it does not mean the connection check passed or the server was started or stopped.",
    thisChecksTheSaved: "{status} · this checks the saved settings; testing does not save your edits.",
    hostAddedButThe: "Host added, but the configuration backup was not saved",
  },
);
