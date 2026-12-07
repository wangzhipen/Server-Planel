// Copy for pages/hosts/host-detail.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "hostDetail",
  {
    theHostIsDisabled: "主机已停用：管理员可编辑元数据、重新启用；业务访问继续被拒绝。地址：{address} · 连接方式：{mode} · 未检测连接状态",
    assets: "资产",
    timeline: "时间线",
    impact: "影响面",
  },
  {
    theHostIsDisabled: "The host is disabled: admins can edit its details or re-enable it; access stays refused. Address: {address} · connection: {mode} · connection not checked",
    assets: "Assets",
    timeline: "Timeline",
    impact: "Impact",
  },
);
