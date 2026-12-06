// Copy for "insert into this terminal" on the assistant's code blocks (plan CA5).
import { definePageMessages } from "@/i18n";

const zh = {
  insert: "插入到终端",
  insertTitle: "放到 {label} 的提示符处，不会按回车执行",
  inserted: "已插入到 {label}，确认后按回车执行",
  multiline: "这个终端不支持一次粘贴多行，请复制后逐行粘贴",
  offline: "终端尚未连接",
  editorInsert: "插入到编辑器",
  editorInsertTitle: "放到代码编辑器里 {label} 的光标处，保存前不会写入文件",
  editorInserted: "已插入到 {label}，检查后按 Ctrl+S 保存",
  editorGone: "代码编辑器里没有打开的文件",
};

const en = {
  insert: "Insert into terminal",
  insertTitle: "Put it at the prompt of {label} without pressing Enter",
  inserted: "Inserted into {label}; press Enter when you have checked it",
  multiline: "This terminal does not take several lines as one paste; copy it and paste line by line",
  offline: "The terminal is not connected",
  editorInsert: "Insert into editor",
  editorInsertTitle: "Put it at the cursor in {label} in the code editor; the file is not written until you save",
  editorInserted: "Inserted into {label}; check it and press Ctrl+S to save",
  editorGone: "No file is open in the code editor",
};

definePageMessages("aiTerminalInsert", zh, en);
