// Copy for the side-by-side model comparison.
import { definePageMessages } from "@/i18n";

const zh = {
  title: "模型对比",
  hint: "同一个问题同时发给两个模型，并排看回答、耗时和 token。不调用工具、看不到面板数据，适合比较表达、知识和速度；消耗计入用量和月度预算。",
  question: "问题",
  questionPlaceholder: "例如：nginx 反向代理 WebSocket 需要哪些配置？",
  side: "模型 {n}",
  run: "开始对比",
  running: "两个模型都在回答…",
  failed: "对比失败",
  elapsed: "{seconds} 秒",
  tokens: "{tokens} token",
  error: "出错：{message}",
  empty: "（没有回答）",
};

const en: typeof zh = {
  title: "Model comparison",
  hint: "Sends one question to two models at once and shows their answers, time and tokens side by side. No tools run and the models see no panel data, so it compares wording, knowledge and speed; the tokens count in usage and the monthly budget.",
  question: "Question",
  questionPlaceholder: "For example: what does an nginx reverse proxy need for WebSocket?",
  side: "Model {n}",
  run: "Compare",
  running: "Both models are answering…",
  failed: "Comparison failed",
  elapsed: "{seconds} s",
  tokens: "{tokens} tokens",
  error: "Error: {message}",
  empty: "(no answer)",
};

definePageMessages("aiCompare", zh, en);
