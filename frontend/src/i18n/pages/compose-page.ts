// Copy for pages/compose-page.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "composePage",
  {
    unsavedChangesTheBaseline: "配置有未保存修改；保存完成后才更新基线",
    matchesTheSavedBaseline: "配置与当前保存基线一致",
    takingAProjectDown: "。下线保留项目文件及受控数据，不等于删除数据。",
    unsavedProjectConfiguration: "有未保存的项目配置",
    leavingOrReloadingDiscards: "离开或重新读取会丢弃当前修改。已接受的任务会继续执行，请从任务中心查询。",
    keepEditing: "继续编辑",
    discardChanges: "明确放弃修改",
  },
  {
    unsavedChangesTheBaseline: "Unsaved changes; the baseline updates after saving",
    matchesTheSavedBaseline: "Matches the saved baseline",
    takingAProjectDown: ". Taking a project down keeps its files and managed data; it does not delete data.",
    unsavedProjectConfiguration: "Unsaved project configuration",
    leavingOrReloadingDiscards: "Leaving or reloading discards your changes. Accepted tasks keep running; check them in the task center.",
    keepEditing: "Keep editing",
    discardChanges: "Discard changes",
  },
);
