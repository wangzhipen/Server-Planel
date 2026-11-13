// Copy for the quick-ask window of the Windows client (plan CA6).
import { definePageMessages } from "@/i18n";

const zh = {
  title: "随手问",
  screenshot: "截图",
  screenshotTitle: "框选屏幕的一块区域，放进问题里",
  clipboard: "剪贴板",
  clipboardTitle: "把剪贴板里的文字放进问题里",
  clipboardEmpty: "剪贴板里没有文字",
  snipFailed: "没有截到图",
  continue: "在主窗口继续",
  continueTitle: "在主窗口的 Agent 面板里打开这个对话",
  close: "关闭（Esc）",
  source: "剪贴板",
};

const en = {
  title: "Quick ask",
  screenshot: "Screenshot",
  screenshotTitle: "Frame a region of the screen and add it to the question",
  clipboard: "Clipboard",
  clipboardTitle: "Add the clipboard's text to the question",
  clipboardEmpty: "There is no text on the clipboard",
  snipFailed: "No screenshot was taken",
  continue: "Continue in the main window",
  continueTitle: "Open this conversation in the main window's Agent panel",
  close: "Close (Esc)",
  source: "the clipboard",
};

definePageMessages("quickAsk", zh, en);
