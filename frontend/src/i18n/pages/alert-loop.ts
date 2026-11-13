// The four steps of an alert in its drawer (plan I7).
import { definePageMessages } from "@/i18n";

const zh = {
  steps: { analyse: "分析", fix: "建议处置", verify: "验证", review: "复盘" },
  noFix: "没有对应的处置预案。可以在上面让 AI 分析后，在对话里确认它给出的修改。",
  verify: {
    none: "还没有处置。处置后这里显示它是否解决了问题。",
    running: "处置正在执行。",
    verifying: "处置已完成，正在等告警恢复来确认效果。",
    verified: "已验证：处置后告警已恢复。",
    unresolved: "没有解决：处置后告警没有恢复。",
    failed: "处置没有完成，步骤已回滚。",
    dryrun: "演练：没有执行任何修改。",
    skipped: "没有自动处置。",
    resolvedAlone: "告警已恢复（{time}），期间没有通过面板处置。",
    stillFiring: "告警仍在发生。",
  },
  review: {
    write: "生成复盘并存入知识库",
    rewrite: "重新生成",
    writing: "正在写复盘，通常要 1–2 分钟…",
    saved: "复盘已保存到报告和知识库",
    none: "还没有复盘。告警恢复后，一键让 AI 根据告警、时间线和处置记录写一份复盘，存入报告和知识库，下次遇到同类告警会先检索到它。",
    adminOnly: "只有管理员可以生成复盘。",
    written: "{time} 写的复盘",
    open: "在报告中打开",
    failed: "复盘没有写成",
  },
};

const en = {
  steps: { analyse: "Analyse", fix: "Suggested fix", verify: "Verify", review: "Postmortem" },
  noFix: "No runbook fits. Ask the AI to analyse it above, then confirm the change it proposes in the chat.",
  verify: {
    none: "Nothing has been done yet. After a fix this shows whether it worked.",
    running: "The fix is running.",
    verifying: "The fix finished; waiting for the alert to clear to confirm it worked.",
    verified: "Verified: the alert cleared after the fix.",
    unresolved: "Not solved: the alert did not clear after the fix.",
    failed: "The fix did not finish; its steps were rolled back.",
    dryrun: "Dry run: nothing was changed.",
    skipped: "Not fixed automatically.",
    resolvedAlone: "The alert cleared ({time}) without a fix from the panel.",
    stillFiring: "The alert is still firing.",
  },
  review: {
    write: "Write postmortem and save to knowledge",
    rewrite: "Write again",
    writing: "Writing the postmortem; this usually takes 1–2 minutes…",
    saved: "Postmortem saved to reports and the knowledge base",
    none: "No postmortem yet. Once the alert clears, have the AI write one from the alert, its timeline and the fix; it goes to reports and the knowledge base, where the next similar alert finds it.",
    adminOnly: "Only administrators can write postmortems.",
    written: "Postmortem written {time}",
    open: "Open in reports",
    failed: "The postmortem was not written",
  },
};

definePageMessages("alertLoop", zh, en);
