// Copy for pages/terminal-snippets.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "terminalSnippets",
  {
    snippets: "快捷命令",
    clickInsertsShiftClick: "（点击插入，Shift+点击直接执行；{{名称}} 为参数）",
    cancel: "取消",
    insert: "插入",
    run: "执行",
    delete: "删除",
    scriptLibrary: "脚本库",
    loading: "读取中…",
    noScriptsForThis: "没有适用于这台主机标签的脚本",
    noScriptsYetSave: "还没有脚本，可在“多主机执行”里保存",
    name: "名称",
    commandMayUse: "命令，可含 {{参数}}",
    add: "添加",
    reset: "恢复默认",
  },
  {
    snippets: "Snippets",
    clickInsertsShiftClick: "(click inserts, Shift+click runs; {{name}} is a parameter)",
    cancel: "Cancel",
    insert: "Insert",
    run: "Run",
    delete: "Delete",
    scriptLibrary: "Script library",
    loading: "Loading…",
    noScriptsForThis: "No scripts for this host's tags",
    noScriptsYetSave: "No scripts yet; save some from Run on several hosts",
    name: "Name",
    commandMayUse: "Command, may use {{name}}",
    add: "Add",
    reset: "Reset",
  },
);
