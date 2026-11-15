// The getting-started guide's progress (GET/PUT /api/v8/account/guide):
// the tour, the checklist steps a person has done, and whether they hid
// the checklist. Pages mark steps as they are used; each step is sent once.
import { v8Api } from "@/api/v8";
import { notifyGuideChanged } from "@/lib/guide-events";

export { notifyGuideChanged, onGuideChanged, onOpenGuideTour, openCommandPalette, openGuideTour } from "@/lib/guide-events";

export type GuideStep = "tour" | "email" | "mfa" | "host" | "palette" | "ai" | "alerts" | "help" | "setup" | "addHost" | "members";

export interface GuideState {
  newcomer: boolean;
  tourDone: boolean;
  dismissed: boolean;
  done: GuideStep[];
}

export const guideApi = {
  get: () => v8Api.call<GuideState & { success: boolean }>("GET", "/api/v8/account/guide"),
  save: (change: { tourDone?: boolean; dismissed?: boolean; done?: GuideStep[] }) =>
    v8Api.call<GuideState & { success: boolean }>("PUT", "/api/v8/account/guide", change),
};

const sent = new Set<GuideStep>();

/** Marks a step done (once per page load); listeners refresh. */
export function markGuideStep(step: GuideStep) {
  if (sent.has(step)) return;
  sent.add(step);
  guideApi.save({ done: [step] }).then(notifyGuideChanged).catch(() => sent.delete(step));
}

/** The step a page path counts for: a host workspace, the assistant, the
 * alert centre or member management. */
export function guideStepForPath(path: string): GuideStep | null {
  const clean = path.split(/[?#]/, 1)[0] || "/";
  if (/^\/hosts\/[^/]+(\/|$)/.test(clean)) return "host";
  if (clean === "/ai" || clean.startsWith("/ai/")) return "ai";
  if (clean === "/alerts" || clean.startsWith("/alerts/")) return "alerts";
  if (clean === "/users" || clean.startsWith("/users/")) return "members";
  return null;
}
