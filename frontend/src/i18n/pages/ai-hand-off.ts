// Copy for handing a selection to the Agent without asking yet (plan CA5).
import { definePageMessages } from "@/i18n";

const zh = {
  action: "交给 Agent",
  title: "放进 Agent 的输入框，补一句问题再发送",
  terminal: "终端",
  terminalOn: "{host} 的终端",
  files: "文件管理器",
  filesOn: "{host} 的文件管理器",
  dropHere: "松开，交给 Agent",
  foreign: "这些文件属于另一个面板，不能交给这个面板的 Agent",
};

const en = {
  action: "Hand to Agent",
  title: "Put it in the Agent's composer; add your question and send",
  terminal: "the terminal",
  terminalOn: "the terminal on {host}",
  files: "the file manager",
  filesOn: "the file manager on {host}",
  dropHere: "Drop to hand it to the Agent",
  foreign: "These files belong to another panel and can't be handed to this panel's Agent",
};

definePageMessages("aiHandOff", zh, en);
