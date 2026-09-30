import {describe,it,expect} from "vitest";
import {runtimeEventInvalidatesKey as invalidates} from "./runtime-invalidation";
describe("bounded resource invalidation",()=>{
 it("task stages do not create host-wide request storms",()=>{
  const e={type:"task.progress",resource:"docker",hostId:"host-a"};
  expect(invalidates(e,"task-detail:t1")).toBe(true);
  for(const key of ["workspace:host-a","compose-snapshot:host-a","host-capabilities:host-a","software-installed:host-a","monitor:host-a"]) expect(invalidates(e,key)).toBe(false);
 });
 it("settled tasks refresh the affected inventory and preserve host isolation",()=>{
  const e={type:"task.completed",resource:"docker",hostId:"host-a"};
  expect(invalidates(e,"compose-snapshot:host-a")).toBe(true);
  expect(invalidates(e,"compose-snapshot:host-b")).toBe(false);
  expect(invalidates(e,"software-installed:host-a")).toBe(false);
 });
 it("software completion refreshes same-host capabilities without progress refresh",()=>{
  for(const key of ["ai-host-capabilities:host-a","compose-capabilities:host-a","module-readiness:host-a"]) {
   expect(invalidates({type:"task.completed",resource:"software",hostId:"host-a"},key)).toBe(true);
   expect(invalidates({type:"task.progress",resource:"software",hostId:"host-a"},key)).toBe(false);
   expect(invalidates({type:"task.completed",resource:"software",hostId:"host-b"},key)).toBe(false);
  }
 });
 it("AI and metrics events cannot refresh unrelated host modules",()=>{
  expect(invalidates({type:"ai.tool",hostId:"host-a"},"files:host-a")).toBe(false);
  expect(invalidates({type:"host.metrics_changed",hostId:"host-a"},"monitor:host-a")).toBe(true);
  expect(invalidates({type:"host.metrics_changed",hostId:"host-a"},"capabilities:host-a")).toBe(false);
 });
});
