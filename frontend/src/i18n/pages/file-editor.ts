// Copy of the file editor's preview and encoding notes.
import { definePageMessages } from "@/i18n";

const zh = {
  largeNote: "文件有 {size}，超过在线编辑上限（256 KiB），这里只读显示{part}。要修改请下载，或用本机编辑。",
  head: "开头 256 KiB",
  tail: "末尾 256 KiB",
  showHead: "看开头",
  showTail: "看末尾",
  download: "下载",
  encodingNote: "这个文件是 {encoding} 编码，按 {encoding} 只读显示。",
  convert: "转为 UTF-8 编辑",
  convertConfirm: "把 {name} 转成 UTF-8 编辑？保存时整个文件按 UTF-8 写回，依赖 {encoding} 的程序可能读不对。",
  converted: "已转为 UTF-8，保存后文件按 UTF-8 写回",
  binary: "该文件包含二进制数据，请下载后查看",
  encodingLabel: "编码：{encoding}",
  changedSinceOpen: "{name}（打开后远端文件已改变）",
  readOnly: "只读显示，不能保存",
};

const en: typeof zh = {
  largeNote: "The file is {size}, over the online editing limit (256 KiB); showing the {part}, read-only. Download it or edit it on this computer to change it.",
  head: "first 256 KiB",
  tail: "last 256 KiB",
  showHead: "Show the start",
  showTail: "Show the end",
  download: "Download",
  encodingNote: "This file is in {encoding}; it is shown read-only as {encoding}.",
  convert: "Convert to UTF-8 and edit",
  convertConfirm: "Edit {name} as UTF-8? Saving writes the whole file back as UTF-8, and programs that expect {encoding} may misread it.",
  converted: "Converted to UTF-8; saving writes the file as UTF-8",
  binary: "This file contains binary data; download it to view",
  encodingLabel: "Encoding: {encoding}",
  changedSinceOpen: "{name} (the remote file changed after it was opened)",
  readOnly: "Shown read-only; it cannot be saved",
};

definePageMessages("fileEditor", zh, en);
