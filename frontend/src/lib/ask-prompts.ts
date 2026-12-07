import { localize } from "@/i18n";
import { clip } from "@/lib/ask-ai";
import "@/i18n/pages/ask-prompts";
import { translate } from "@/i18n";

// The questions the "Ask AI" buttons put to the assistant. Only pages that
// have such a button use them, so they stay out of the first load.

function block(text: string, limit?: number) {
  return "\n```\n" + clip(text, limit) + "\n```";
}

export const askPrompts = {
  task: (name: string, detail: string) =>
    translate("askPrompts.thisTaskFailedFind", { name }) + block(detail, 6000),
  alert: (summary: string) =>
    translate("askPrompts.investigateThisAlertFind") + block(summary, 2000),
  log: (source: string, text: string) =>
    translate("askPrompts.analyseThisLogErrors", { source }) + block(text),
  terminal: (text: string) =>
    translate("askPrompts.thisIsRecentTerminal") + block(text),
  runbook: (name: string, steps: string) =>
    translate("askPrompts.runTheRunbookOn", { name }) + "\n\n" + clip(steps, 8000),
  postmortem: (title: string, timeline: string) =>
    translate("askPrompts.writeAPostmortemFor", { title }) + block(timeline, 8000),
  logClusters: (host: string, text: string) =>
    translate("askPrompts.theseAreTheRecent", { host }) + block(text, 8000),
  clipboard: (text: string) =>
    translate("askPrompts.analyseThisTextFrom") + block(text, 8000),
  file: (path: string, text: string) =>
    translate("askPrompts.reviewTheFileExplain", { path }) + block(text, 8000),
};

