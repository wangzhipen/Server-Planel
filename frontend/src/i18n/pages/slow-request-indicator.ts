// Copy for components/slow-request-indicator.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "slowRequestIndicator",
  {
    runningOnTheHost: "正在经由主机执行，已等待 {seconds} 秒",
    stillWaitingSSo: "请求较慢，已等待 {seconds} 秒",
    changesAlreadySentKeep: "（已提交的操作会在主机上继续）",
    cancel: "取消",
    thePanelIsBack: "面板已恢复连接",
    thePanelCannotBe: "面板连不上，{n} 个操作没有收到回应",
    theseChangesGotNo: "下面的操作没有收到面板的回应，可能没有执行，也可能已经执行。请到对应页面确认后再决定是否重做，面板不会自动重发。",
    theyAreNotQueued: "这些操作没有排队，面板恢复后不会自动重发，以免重复执行。恢复后这里会提示。",
    dismiss: "知道了",
  },
  {
    runningOnTheHost: "Running on the host, {seconds}s so far",
    stillWaitingSSo: "Still waiting, {seconds}s so far",
    changesAlreadySentKeep: " (changes already sent keep running)",
    cancel: "Cancel",
    thePanelIsBack: "The panel is back",
    thePanelCannotBe: "The panel cannot be reached: {n} change(s) got no answer",
    theseChangesGotNo: "These changes got no answer: they may or may not have run. Check on their pages before redoing them; nothing is resent on its own.",
    theyAreNotQueued: "They are not queued or resent on their own, so nothing runs twice. This notice says when the panel is back.",
    dismiss: "Dismiss",
  },
);
