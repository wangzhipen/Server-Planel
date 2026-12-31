import { expect, it } from "vitest";
import type { ChatItem } from "@/pages/ai/transcript";
import { workflowRevision } from "./ai-workflow-bar";

function event(key: string, toolName: string, status: string): ChatItem {
  return { key, role: "tool", content: "", tool: { toolName, status } };
}

it("refreshes a workflow on completed steps without polling during unrelated turns", () => {
  const items = [event("1", "host_diagnose", "success")];
  expect(workflowRevision(items)).toBe("");
  items.push(event("2", "panel_workflow_manage", "success"));
  items.push(event("3", "host_service_action", "confirmation_required"));
  expect(workflowRevision(items)).toBe("2");
  items[2].tool!.resolution = "confirmed";
  expect(workflowRevision(items)).toBe("3");
  items.push(event("4", "panel_verify_action", "failed"));
  items.push(event("5", "list_hosts", "success"));
  expect(workflowRevision(items)).toBe("4");
});
