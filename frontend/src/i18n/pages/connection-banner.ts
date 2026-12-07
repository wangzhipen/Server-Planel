// Copy for components/connection-banner.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "connectionBanner",
  {
    thisComputerIsOffline: "这台电脑断网了。",
    thePanelCannotBe: "面板暂时连不上。",
    whatYouSeeIs: "页面显示的是 {time} 之前的数据，正在自动重试（第 {n} 次）。",
    retryNow: "立即重试",
    reconnectedToThePanel: "已重新连上面板",
  },
  {
    thisComputerIsOffline: "This computer is offline.",
    thePanelCannotBe: "The panel cannot be reached right now.",
    whatYouSeeIs: "What you see is from before {time}; retrying on its own (attempt {n}).",
    retryNow: "Retry now",
    reconnectedToThePanel: "Reconnected to the panel",
  },
);
