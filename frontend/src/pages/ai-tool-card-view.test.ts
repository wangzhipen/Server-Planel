import { describe, expect, it } from "vitest";
import { toolCardView } from "@/pages/ai/tool-card-view";
import type { ToolCall } from "@/pages/ai/transcript";

const id = "0b5f3c2e-8f6a-4c1d-9a7e-1f2d3c4b5a69";
const diff = "edit /etc/nginx/nginx.conf\n- worker_processes 1;\n+ worker_processes 4;";

describe("one tool card for every tool", () => {
  it("before approval: the change, its risk and whether it can be undone, nothing else", () => {
    const view = toolCardView({ toolName: "config_edit", status: "confirmation_required", result: { summary: diff, hostId: "h1", risk: "L2", undo: { available: true } } });
    expect(view).toMatchObject({ pending: true, firstLine: "edit /etc/nginx/nginx.conf", hostId: "h1", destructive: false, result: "", undoPreview: { available: true } });
    expect(view.changes).toBeUndefined();
    expect(view.check).toBeUndefined();
    const l3 = toolCardView({ toolName: "file_manage", status: "confirmation_required", result: { summary: "delete /srv/a", risk: "l3", undo: { available: false, reason: "删除无法撤销" } } });
    expect(l3).toMatchObject({ destructive: true, undoPreview: { available: false, reason: "删除无法撤销" } });
  });

  it("after it ran: the reviewed change stays, with the result, the check and the undo facts", () => {
    const tool: ToolCall = { toolName: "config_edit", status: "confirmation_required", resolution: "confirmed", result: { hostId: "h1", summary: diff, status: "success", result: { output: "nginx: configuration file test is successful" }, change: { changeId: id, verified: true, verification: "nginx -t ok", undo: { available: true, summary: "restore backup" } } } };
    const view = toolCardView(tool);
    expect(view).toMatchObject({ pending: false, failed: false, changes: diff, check: { ok: true, detail: "nginx -t ok" }, changeId: id });
    expect(view.result).toContain("configuration file test is successful");
    expect(view.notUndoable).toBeUndefined();
  });

  it("a failed check and a change that cannot be undone are both said", () => {
    const view = toolCardView({ toolName: "host_exec", status: "confirmation_required", resolution: "confirmed", result: { summary: "systemctl reload nginx", command: "systemctl reload nginx", exitCode: 1, status: "success", change: { changeId: id, verified: false, verification: "exit 1", undo: { available: false, reason: "任意命令无法自动撤销" } } } });
    expect(view).toMatchObject({ command: "systemctl reload nginx", exitCode: 1, check: { ok: false, detail: "exit 1" }, notUndoable: "任意命令无法自动撤销" });
    // A one-line summary is the subtitle, not a separate part.
    expect(view.changes).toBeUndefined();
  });

  it("a failure shows its error and no check; an undone change offers nothing more", () => {
    const failed = toolCardView({ toolName: "host_service_action", status: "confirmation_required", resolution: "failed", result: { summary: "start nginx", error: "unit not found", detail: "Unit nginx.service not found." } });
    expect(failed).toMatchObject({ failed: true, result: "Unit nginx.service not found." });
    expect(failed.check).toBeUndefined();
    const undone = toolCardView({ toolName: "host_exec", status: "success", undone: true, result: { change: { verified: true, undo: { available: false, reason: "x" } } } });
    expect(undone.notUndoable).toBeUndefined();
  });

  it("an automatic change reads the same as an approved one", () => {
    const view = toolCardView({ toolName: "host_service_action", status: "success", result: { autoApproved: true, summary: "restart nginx", changeId: id, verified: true, verification: "active", undo: { available: false, reason: "重启无法撤销" } } });
    expect(view).toMatchObject({ autoApproved: true, check: { ok: true, detail: "active" }, notUndoable: "重启无法撤销", changeId: id });
  });
  it("a change shows plan, preview, run and read-back; a plain read shows none", () => {
    expect(toolCardView({ toolName: "config_edit", status: "confirmation_required", result: { summary: diff } }).steps).toEqual({ plan: "done", preview: "current", run: "waiting", readBack: "waiting" });
    expect(toolCardView({ toolName: "config_edit", status: "confirmation_required", resolution: "running", result: { summary: diff } }).steps).toMatchObject({ preview: "done", run: "current", readBack: "waiting" });
    expect(toolCardView({ toolName: "config_edit", status: "confirmation_required", resolution: "confirmed", result: { status: "success", change: { changeId: id, verified: true } } }).steps).toEqual({ plan: "done", preview: "done", run: "done", readBack: "done" });
    expect(toolCardView({ toolName: "host_exec", status: "confirmation_required", resolution: "confirmed", result: { status: "success", change: { changeId: id, verified: false } } }).steps?.readBack).toBe("failed");
    expect(toolCardView({ toolName: "host_exec", status: "success", result: { autoApproved: true, change: { changeId: id } } }).steps).toEqual({ plan: "done", preview: "skipped", run: "done", readBack: "skipped" });
    expect(toolCardView({ toolName: "host_exec", status: "confirmation_required", resolution: "rejected", result: { summary: "rm" } }).steps).toMatchObject({ run: "skipped", readBack: "skipped" });
    expect(toolCardView({ toolName: "host_service_action", status: "confirmation_required", resolution: "failed", result: { error: "x" } }).steps).toMatchObject({ run: "failed", readBack: "skipped" });
    expect(toolCardView({ toolName: "host_list", status: "success", result: { items: [] } }).steps).toBeUndefined();
  });
});
