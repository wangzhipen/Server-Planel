// Copy for pages/docker/shared.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "dockerShared",
  {
    startContainer: "启动容器 {name}。",
    stopContainerWhatIt: "停止容器 {name}，它提供的服务会中断，直到再次启动。",
    restartContainerWhatIt: "重启容器 {name}，它提供的服务会短暂中断。",
    deleteContainerDataNot: "删除容器 {name}。没有挂载到目录或数据卷的数据会一起丢失，不可恢复。",
    scope: "范围",
  },
  {
    startContainer: "Start container {name}.",
    stopContainerWhatIt: "Stop container {name}. What it serves is down until it starts again.",
    restartContainerWhatIt: "Restart container {name}. What it serves is briefly down.",
    deleteContainerDataNot: "Delete container {name}. Data not on a mount or volume is lost for good.",
    scope: "Scope",
  },
);
