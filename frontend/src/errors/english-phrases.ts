// English error phrases the server and Agents store as data (task errors,
// notification details, probe results, parallel-check results). In the
// Chinese interface they read in Chinese; longer phrases come first so a
// phrase inside a longer one is not replaced on its own.
const phrases: Array<[string, string]> = [
  ["the registry could not be reached; configure a registry mirror or a proxy for the Docker daemon. Detail: ", "无法连接镜像仓库，请为 Docker 配置镜像加速或代理。详情："],
  ["AI provider request was sent but its outcome is unknown", "AI 服务请求已发出，但不知道是否成功"],
  ["a scan of this kind is already running on the host", "这台主机上已有同类扫描在运行"],
  ["AI reasoning effort is not verified for this provider and model", "这个模型的推理强度尚未验证"],
  ["AI provider retry budget exhausted", "AI 服务多次出错，已停止重试"],
  ["AI provider authentication failed", "AI 服务鉴权失败，请检查 API Key"],
  ["AI request is already in progress", "AI 请求正在进行中"],
  ["AI provider request timed out", "AI 服务请求超时"],
  ["AI provider model unavailable", "AI 模型不可用"],
  ["AI provider quota exceeded", "AI 服务额度已用完"],
  ["AI provider is unavailable", "AI 服务不可用"],
  ["AI service unavailable", "AI 服务不可用"],
  ["host agent is offline", "主机 Agent 离线"],
  ["agent is offline", "Agent 离线"],
  ["image pull failed: ", "镜像拉取失败："],
  ["image pull failed", "镜像拉取失败"],
];

const escape = (value: string) => value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
const pattern = new RegExp(phrases.map(([english]) => escape(english)).join("|"), "gi");
const lookup = new Map(phrases.map(([english, chinese]) => [english.toLowerCase(), chinese]));

/** The text with every known English error phrase in Chinese. */
export function chineseErrorPhrases(text: string) {
  return text.replace(pattern, (match) => lookup.get(match.toLowerCase()) ?? match);
}
