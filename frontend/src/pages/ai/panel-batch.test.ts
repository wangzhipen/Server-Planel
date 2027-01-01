import { describe, expect, it } from "vitest";
import { skippedBatch, batchPreview, isPanelApproval, panelSteps } from "./tool-card-view";
import { undoTargets, type ToolCall } from "./transcript";

describe("panel batch cards", () => {
  it("preserves the completed prefix on failure and never counts unknown steps", () => {
    const card: ToolCall = { toolName: "panel_api_batch", status: "failed", result: { result: { steps: [
      { status: "success", operation: "hostgroups.create", hostId: "a" },
      { status: "success", verified: false, operation: "hostgroups.update", error: "not verified" },
      { status: "skipped", operation: "hostgroups.delete" }, {},
    ] } } };
    expect(isPanelApproval(card)).toBe(true);
    expect(panelSteps(card).map((r) => r.status)).toEqual(["success", "failed", "skipped", "unknown"]);
    expect(panelSteps(card)[1].error).toBe("not verified");
    expect(panelSteps(card)[0].host).toBe("a");
    expect(undoTargets(card)).toEqual([]);
  });
  it("does not infer batch success from a confirmation preview or unrelated output", () => {
    const t: ToolCall = { toolName: "panel_api_call", status: "confirmation_required", result: { summary: "approved?" } };
    expect(panelSteps(t)).toEqual([]);
    expect(isPanelApproval(t)).toBe(true);
    expect(isPanelApproval({ ...t, toolName: "plan_submit" })).toBe(true);
    expect(panelSteps({ ...t, toolName: "other", result: { steps: [{ status: "success" }] } })).toEqual([]);
  });
});

it("accepts structured preview only for pending batches and handles old cards", () => {
  const step = { operation: "hostgroups.create", risk: "L2", detail: "POST /api/v8/host-groups" };
  const tool: ToolCall = { toolName: "panel_api_batch", status: "confirmation_required", result: { preview: [step, { ...step, risk: "L3" }] } };
  expect(batchPreview(tool).map((item) => item.risk)).toEqual(["L2", "L3"]);
  expect(batchPreview({ ...tool, result: { summary: "old version" } })).toEqual([]);
  expect(batchPreview({ ...tool, result: { preview: [step, {}] } })).toEqual([]);
  expect(batchPreview({ ...tool, resolution: "confirmed" })).toEqual([]);
  expect(panelSteps({ ...tool, status: "failed", result: { steps: [{ status: "failed", verified: false, pending: true }] } })[0]).toMatchObject({ status: "unknown", pending: true });
  expect(panelSteps({ ...tool, status: "failed", result: { steps: [{ status: "failed", verified: false }] } })[0]).toMatchObject({ status: "failed", pending: false });
  expect(panelSteps({ ...tool, status: "failed", result: { steps: [{ status: "failed", result: { status: 202 } }] } })[0].status).toBe("unknown");
});

it("protects a dedicated operation when the approval is administrator-only", () => {
  expect(isPanelApproval({ toolName: "cron_save", status: "confirmation_required", result: { adminApproval: true } })).toBe(true);
  expect(isPanelApproval({ toolName: "code_edit", status: "confirmation_required", result: {} })).toBe(false);
});

it("offers only matching skipped operations and suppresses retries while pending", () => {
  const failed = { status: "failed", pending: false };
  const args = { operation: "hostgroups.create" };
  const remaining = { steps: [{ tool: "panel_api_call", arguments: args }], hostId: "a" };
  const tool = { toolName: "panel_api_batch", status: "failed", result: { steps: [failed, { status: "skipped", operation: args.operation }], remaining } };
  expect(skippedBatch(tool)?.hostId).toBe("a");
  failed.pending = true;
  expect(skippedBatch(tool)).toBeUndefined();
  failed.pending = false;
  args.operation = "hostgroups.delete";
  expect(skippedBatch(tool)).toBeUndefined();
});
