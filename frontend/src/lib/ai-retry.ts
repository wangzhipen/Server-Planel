export type AIChatTurnMessage = {
  role: "user" | "assistant" | "system" | "tool";
  content: string;
  pending?: boolean;
  status?: string;
};

export type AIChatRequestMessage = { role: "user" | "assistant"; content: string };

const mutatingRequestMarkers = [
  "install", "uninstall", "delete", "remove", "restore", "deploy", "start ", "stop ", "restart", "execute", "run ", "write", "modify", "update", "enable", "disable", "create", "configure",
  "安装", "卸载", "删除", "移除", "恢复", "部署", "启动", "停止", "重启", "执行", "运行", "写入", "修改", "更新", "开启", "关闭", "创建", "配置",
];

export function buildAIChatMessages(
  messages: AIChatTurnMessage[],
  prompt: string,
  retry = false,
): AIChatRequestMessage[] {
  const history: AIChatRequestMessage[] = messages
    .filter((message) => message.role === "user" || message.role === "assistant")
    .map(({ role, content }) => ({ role: role as "user" | "assistant", content }));
  if (!retry) return [...history, { role: "user", content: prompt }];

  let failedUserIndex = -1;
  for (let index = history.length - 1; index >= 0; index -= 1) {
    if (history[index].role === "user" && history[index].content === prompt) {
      failedUserIndex = index;
      break;
    }
  }
  const priorHistory = failedUserIndex >= 0 ? history.slice(0, failedUserIndex) : history;
  return [...priorHistory, { role: "user", content: prompt }];
}

export function retryFailedAIChatTurn<T extends AIChatTurnMessage>(
  messages: T[],
  prompt: string,
): Array<T | AIChatTurnMessage> {
  let failedUserIndex = -1;
  for (let index = messages.length - 1; index >= 0; index -= 1) {
    if (messages[index].role === "user" && messages[index].content === prompt) {
      failedUserIndex = index;
      break;
    }
  }
  const assistant: AIChatTurnMessage = {
    role: "assistant",
    content: "",
    pending: true,
    status: "accepted",
  };
  if (failedUserIndex < 0)
    return [...messages, { role: "user", content: prompt }, assistant];
  return [...messages.slice(0, failedUserIndex + 1), assistant];
}

export function canRetryAIChat(prompt: string, toolActivityObserved: boolean) {
  if (toolActivityObserved) return false;
  const normalized = prompt.toLowerCase();
  return !mutatingRequestMarkers.some((marker) => normalized.includes(marker));
}
