import { describe, expect, it } from "vitest";
import { supportedReasoningEffort, type ReasoningCapability } from "./reasoning-effort-picker";
const report: ReasoningCapability = { providerId: "p", model: "m", known: true, validated: true, supported: ["low", "high"], rejected: ["xhigh"], unknown: ["medium"] };
describe("reasoning effort selection", () => {
 it("only sends verified supported levels", () => {
  expect(supportedReasoningEffort("low", report)).toBe("low");
  expect(supportedReasoningEffort("high", report)).toBe("high");
  for (const level of ["medium", "xhigh", "bogus", ""]) expect(supportedReasoningEffort(level, report)).toBe("");
 });
 it("does not trust unknown or ignored parameters", () => {
  expect(supportedReasoningEffort("low", undefined)).toBe("");
  expect(supportedReasoningEffort("low", { ...report, validated: false })).toBe("");
  expect(supportedReasoningEffort("low", { ...report, known: false })).toBe("");
 });
});
