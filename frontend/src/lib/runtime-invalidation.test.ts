import {describe,it,expect} from "vitest";
import {metricsRefreshes,runtimeEventInvalidatesKey as invalidates} from "./runtime-invalidation";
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
 it("metrics samples leave the chart catalog and Prometheus state alone",()=>{
  for(const key of ["monitoring-panels","monitoring-status"]) expect(invalidates({type:"host.metrics_changed",hostId:"host-a"},key)).toBe(false);
 });
 it("every host shares one refresh of the fleet reads",()=>{
  const [fleet,own]=metricsRefreshes("host-a");
  expect(metricsRefreshes("host-b")[0].timer).toBe(fleet.timer);
  expect(fleet.matches("dashboard-monitoring-overview")).toBe(true);
  expect(fleet.matches("monitor:host-a")).toBe(false);
  expect(own.timer).toBe("host-a");
  expect(own.matches("monitor:host-a")).toBe(true);
  expect(own.matches("monitor:host-b")).toBe(false);
  expect(own.matches("dashboard-monitoring-overview")).toBe(false);
 });
});
