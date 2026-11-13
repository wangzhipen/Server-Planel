// Copy for "insert into this terminal" on the assistant's code blocks (plan CA5).
import { definePageMessages } from "@/i18n";

const zh = {
  insert: "插入到终端",
  insertTitle: "放到 {label} 的提示符处，不会按回车执行",
  inserted: "已插入到 {label}，确认后按回车执行",
  multiline: "这个终端不支持一次粘贴多行，请复制后逐行粘贴",
  offline: "终端尚未连接",
};

const en = {
  insert: "Insert into terminal",
  insertTitle: "Put it at the prompt of {label} without pressing Enter",
  inserted: "Inserted into {label}; press Enter when you have checked it",
  multiline: "This terminal does not take several lines as one paste; copy it and paste line by line",
  offline: "The terminal is not connected",
};

definePageMessages("aiTerminalInsert", zh, en);
