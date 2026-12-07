// Copy for pages/security-exceptions.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "securityExceptions",
  {
    endTheExceptionFor: "提前结束对「{t}」的例外？下次检测时如果问题仍在，会重新上报。",
    endException: "结束例外",
    end: "结束",
    ended: "已结束",
    failed: "操作失败",
    timeLimitedExceptions: "限期例外",
    findingsAcceptedForNow: "暂时接受的安全问题（例如等待厂商补丁）。期限内不再上报，到期后自动重新检测。在事件详情里选择「N 天内不再上报」即可添加。",
    noExceptionsInEffect: "没有生效中的例外。",
    acceptedByOn: "{by} 于 {t} 接受",
    seenMoreTimes: "期间又发现 {n} 次",
    daysLeft: "剩 {d} 天",
    endNow: "提前结束",
  },
  {
    endTheExceptionFor: "End the exception for “{t}” now? If the finding is still there, the next check reports it again.",
    endException: "End exception",
    end: "End",
    ended: "Ended",
    failed: "Failed",
    timeLimitedExceptions: "Time-limited exceptions",
    findingsAcceptedForNow: "Findings accepted for now (for example while waiting for a vendor patch). They are not reported until the date, then checked again. Add one from an event with “Quiet for N days”.",
    noExceptionsInEffect: "No exceptions in effect.",
    acceptedByOn: "accepted by {by} on {t}",
    seenMoreTimes: "seen {n} more times",
    daysLeft: "{d} days left",
    endNow: "End now",
  },
);
