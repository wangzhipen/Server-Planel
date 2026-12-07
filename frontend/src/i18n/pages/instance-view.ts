// Copy for pages/apps/instance-view.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "instanceView",
  {
    theAppAndIts: "应用和数据都已删除。",
    theAppIsUninstalled: "应用已卸载，数据还保留在主机上。",
    deleteTheKeptData: "删除保留的数据",
    refreshTheInstanceAnd: "。先刷新原实例和关联任务，核对是否已执行；不要重复提交结果不明的操作。",
    theContainersAreRemoved: "容器会被删除，占用的端口会释放。",
    theAppSData: "应用数据",
    deleteData: "删除数据",
  },
  {
    theAppAndIts: "The app and its data are gone.",
    theAppIsUninstalled: "The app is uninstalled. Its data is still on the host.",
    deleteTheKeptData: "Delete the kept data",
    refreshTheInstanceAnd: ". Refresh the instance and its tasks to see whether it ran; do not resubmit an operation with an unknown result.",
    theContainersAreRemoved: "The containers are removed and their ports are freed.",
    theAppSData: "The app's data",
    deleteData: "Delete data",
  },
);
