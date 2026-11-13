// Copy for the Agent panel while the panel server cannot be reached (plan CA8).
import { definePageMessages } from "@/i18n";

const zh = {
  title: "面板暂时连不上",
  hint: "下面是这台电脑上保存的最近对话和运行记录，只能查看。面板恢复后会自动回到正常的 Agent。",
  check: "检查本机到面板的网络",
  checking: "正在检查…",
  checkHint: "在这台电脑上解析面板地址、测试端口，用来判断是面板挂了还是本机网络的问题。会先弹出确认。",
  refused: "已取消检查",
  failed: "检查没有完成：{error}",
  conversations: "最近的对话",
  runs: "最近的运行",
  none: "这台电脑上还没有保存的对话",
  back: "返回列表",
  you: "你",
  agent: "Agent",
  tool: "工具",
};

const en = {
  title: "The panel cannot be reached",
  hint: "These are the recent conversations and runs kept on this computer, to read only. The Agent comes back by itself when the panel does.",
  check: "Check the network from this computer to the panel",
  checking: "Checking…",
  checkHint: "Looks up the panel's address and tests its port from this computer, to tell whether the panel is down or the local network is the problem. Asks you first.",
  refused: "Check cancelled",
  failed: "The check did not finish: {error}",
  conversations: "Recent conversations",
  runs: "Recent runs",
  none: "No conversations are kept on this computer yet",
  back: "Back to the list",
  you: "You",
  agent: "Agent",
  tool: "Tool",
};

definePageMessages("agentOffline", zh, en);
