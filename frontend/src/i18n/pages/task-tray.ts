// Copy for components/task-tray.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "taskTray",
  {
    taskFailed: "任务失败：{name}",
    taskCancelled: "任务已取消：{name}",
    taskDone: "任务完成：{name}",
    couldNotCancel: "取消失败",
    itMayHaveFinished: "任务可能已经结束，请到任务中心查看",
    backgroundTasks: "后台任务",
    taskCenter: "任务中心",
    collapse: "收起",
    cancelTask: "取消任务",
    dismiss: "移除",
    clearFinished: "清除已结束的任务",
    running: "{n} 个任务进行中",
    failed: "{n} 个任务失败",
    done: "{n} 个任务已完成",
  },
  {
    taskFailed: "Task failed: {name}",
    taskCancelled: "Task cancelled: {name}",
    taskDone: "Task done: {name}",
    couldNotCancel: "Could not cancel",
    itMayHaveFinished: "It may have finished already; see the task center",
    backgroundTasks: "Background tasks",
    taskCenter: "Task center",
    collapse: "Collapse",
    cancelTask: "Cancel task",
    dismiss: "Dismiss",
    clearFinished: "Clear finished",
    running: "{n} running",
    failed: "{n} failed",
    done: "{n} done",
  },
);
