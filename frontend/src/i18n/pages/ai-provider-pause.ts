// A run waiting for its model service (AG1).
import { definePageMessages } from "@/i18n";

const zh = {
  waiting: "模型服务暂时不可用，任务已暂停，{time} 后自动重试（第 {n} 次等待）。已完成的步骤都保留着。",
  asking: "正在重新请求模型…",
  retryNow: "立即重试",
};

const en = {
  waiting: "The model service is unavailable for now. The task is paused and retries in {time} (wait {n}). Finished steps are kept.",
  asking: "Asking the model again…",
  retryNow: "Retry now",
};

definePageMessages("aiProviderPause", zh, en);
