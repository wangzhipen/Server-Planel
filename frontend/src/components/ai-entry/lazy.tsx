// Shared components render the assistant's entry points through these, so
// the entries' code and copy load only when one is first shown.
import { lazy, Suspense, type ComponentProps } from "react";

const load = () => import("@/components/ai-entry/entries");
const Drawer = lazy(() => load().then((module) => ({ default: module.DrawerAIPanel })));
const ErrorAsk = lazy(() => load().then((module) => ({ default: module.ErrorAskAI })));
const Batch = lazy(() => load().then((module) => ({ default: module.BatchAIButton })));
const Fill = lazy(() => load().then((module) => ({ default: module.AIFillButton })));

type Entries = typeof import("@/components/ai-entry/entries");

export function LazyDrawerAIPanel(props: ComponentProps<Entries["DrawerAIPanel"]>) {
  return <Suspense fallback={null}><Drawer {...props} /></Suspense>;
}

export function LazyErrorAskAI(props: ComponentProps<Entries["ErrorAskAI"]>) {
  return <Suspense fallback={null}><ErrorAsk {...props} /></Suspense>;
}

export function LazyBatchAIButton(props: ComponentProps<Entries["BatchAIButton"]>) {
  return <Suspense fallback={null}><Batch {...props} /></Suspense>;
}

/** "AI fill" next to a form field (cron, Nginx, SQL, firewall, Compose, alert thresholds). */
export function AIFillButton(props: ComponentProps<Entries["AIFillButton"]>) {
  return <Suspense fallback={null}><Fill {...props} /></Suspense>;
}

export type { AIFillKind } from "@/components/ai-entry/entries";
