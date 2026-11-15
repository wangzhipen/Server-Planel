// Deleting a host together with what points at it (pages/hosts/host-delete-dialog).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "hostDependents",
  {
    title: "删除主机 {name}？",
    loading: "正在查找关联的配置…",
    none: "没有关联的定时备份、端口映射、AI 定时任务或 Git 部署。",
    found: "这些配置指向这台主机，删除主机后它们无法再工作：",
    together: "勾选的会和主机一起删除，取消勾选的保留。",
    kindBackup: "定时备份",
    kindMapping: "端口映射",
    kindAiTask: "AI 定时任务",
    kindGitDeploy: "Git 部署",
    removed: "主机已删除，同时删除了 {n} 项关联配置",
    notRemoved: "主机已删除，但这些关联配置没有删掉，请手动删除：{names}",
  },
  {
    title: "Delete host {name}?",
    loading: "Looking for linked settings…",
    none: "No scheduled backups, port mappings, AI scheduled tasks or Git deploy apps point at it.",
    found: "These point at this host and stop working once it is deleted:",
    together: "Ticked items are deleted with the host; unticked ones are kept.",
    kindBackup: "Scheduled backup",
    kindMapping: "Port mapping",
    kindAiTask: "AI scheduled task",
    kindGitDeploy: "Git deploy",
    removed: "Host deleted, along with {n} linked settings",
    notRemoved: "The host is deleted but these linked settings are not; delete them by hand: {names}",
  },
);
