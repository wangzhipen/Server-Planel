import { beforeAll, expect, it } from "vitest";
import { createTranslator, loadLanguage } from "@/i18n";
import "@/i18n/pages/ai-agents";
import { fanoutRows } from "./fanout-table";
import { agentResultRows } from "@/lib/ai-side-panel";
import { statusLabel } from "./transcript";

beforeAll(() => loadLanguage("en-US"));

it("distinguishes a sub-agent reply from verified work", () => {
  const zh = createTranslator();
  const en = createTranslator("en-US");
  expect(zh("aiAgents.statuses.done")).toBe("已返回");
  expect(en("aiAgents.statuses.done")).toBe("Returned");
  expect(zh("aiAgents.writes")).toBe("实现角色");
  expect(en("aiAgents.writes")).toBe("Implementation role");
  expect(statusLabel("agents_finished", (label) => label)).toBe("正在汇总子 Agent 的结果");
  expect(statusLabel("agents_finished", (_, label) => label)).toBe("Summarizing sub-agent results");
});

it("keeps the incomplete-receipt flags and complete project identity", () => {
  const worktree = { workspaceId: "ws_2", branch: "feature/agent" };
  const row = agentResultRows({ result: { agents: [{ id: "2", status: "failed", worktree, truncated: true, error: "测试未通过" }] } })[0];
  expect(row).toMatchObject({ truncated: true, status: "failed", worktree, error: "测试未通过" });
  const hosts = fanoutRows({ hosts: [{ hostId: "h1", status: "issues", truncated: true, omittedChanges: 2, proposedChanges: [{ tool: "fix" }] }, { hostId: "h2", status: "failed", omittedChanges: -1 }] });
  expect(hosts[0]).toMatchObject({ truncated: true, omittedChanges: 2 });
  expect(hosts[0].proposedChanges).toHaveLength(1);
  expect(hosts[1].omittedChanges).toBe(0);
});
