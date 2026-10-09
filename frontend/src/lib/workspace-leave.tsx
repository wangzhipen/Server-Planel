import { createContext, useContext } from "react";
export const WorkspaceRouteContext = createContext("");
export function useWorkspaceRoute() { return useContext(WorkspaceRouteContext); }
export type LeaveDetail = { path: string; proceed: () => void };
// The active editor may defer the action until a deliberate discard/save.
export function requestWorkspaceLeave(path: string, proceed: () => void) {
  const event = new CustomEvent<LeaveDetail>("server-panel:before-leave", { cancelable: true, detail: { path, proceed } });
  window.dispatchEvent(event);
  if (!event.defaultPrevented) proceed();
  return event.defaultPrevented;
}
