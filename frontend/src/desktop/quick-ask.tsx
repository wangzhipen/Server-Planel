// The quick-ask window (plan CA6): the AI hotkey brings it up above the other
// windows from anywhere, with the assistant, a screenshot button and a
// clipboard button. One question can be asked and answered here; "continue in
// the main window" opens the same conversation in the main window's Agent
// panel. Esc puts it away.
import "@/i18n/pages/quick-ask";
import { Suspense, useCallback, useEffect, useRef, useState } from "react";
import { ClipboardPaste, Crop, PanelRightOpen, Sparkles, X } from "lucide-react";
import { useI18n } from "@/i18n";
import { desktopPost } from "@/lib/desktop";
import { lazyPage } from "@/lib/stale-bundle";
import { attachToAgent, handToAgent } from "@/lib/ask-ai";
import { PlainButton } from "@/components/ui/plain-button";
import { useToast } from "@/components/ui/toast";
import { dragHandlers } from "@/desktop/window-controls";
import { useNativeEvent, useNativeState } from "@/desktop/native";
import { runNativeTool, useClientToolHost } from "@/desktop/shell/client-tool-host";
import type { DesktopActions } from "@/lib/desktop";

const AIAssistantPage = lazyPage(() => import("@/pages/ai-assistant-page").then((module) => ({ default: module.AIAssistantPage })));

/** A token for a screenshot the user asked for here, in the form the program takes. */
export function localToken() {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return `ct_${Array.from(bytes, (byte) => byte.toString(16).padStart(2, "0")).join("")}`;
}

/** The quick window opens pages in the main window, not in itself. */
const adopt = (path: string) => desktopPost({ t: "adopt", path });
const quickActions = { openTab: adopt, splitWith: adopt, navigate: adopt, openSet: () => undefined } as unknown as DesktopActions;

export function QuickAsk() {
  const { t } = useI18n();
  const { toast } = useToast();
  const conversation = useRef("");
  const onConversation = useCallback((id: string) => { conversation.current = id; }, []);
  const [snipping, setSnipping] = useState(false);
  // The Agent's own client tools work here too; pages open in the main window.
  useClientToolHost(quickActions, useNativeState(), true);
  useEffect(() => { desktopPost({ t: "title", title: t("quickAsk.title") }); }, [t]);
  useNativeEvent("requestClose", () => desktopPost({ t: "closeOK" }));
  // Brought up again: the question box gets the keyboard.
  const focusComposer = () => window.setTimeout(() => document.querySelector<HTMLTextAreaElement>("textarea[data-ai-composer]")?.focus(), 60);
  useNativeEvent("quickAsk", focusComposer);
  useEffect(() => {
    focusComposer();
    const escape = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !document.querySelector("[role='dialog'], [role='menu']")) desktopPost({ t: "close" });
    };
    window.addEventListener("keydown", escape);
    return () => window.removeEventListener("keydown", escape);
  }, []);
  async function screenshot() {
    setSnipping(true);
    try {
      const outcome = await runNativeTool("local_screenshot", localToken(), { reason: t("quickAsk.screenshotTitle") });
      if (outcome.ok && outcome.image) attachToAgent(outcome.image);
      else if (outcome.error !== "refused") toast(t("quickAsk.snipFailed"));
    } finally {
      setSnipping(false);
      focusComposer();
    }
  }
  async function clipboard() {
    let text = "";
    try {
      text = (await navigator.clipboard.readText()).trim();
    } catch {
      // Reading was refused; said like an empty clipboard.
    }
    if (text) handToAgent(t("quickAsk.source"), text);
    else toast(t("quickAsk.clipboardEmpty"));
  }
  function continueInMain() {
    desktopPost({ t: "quickContinue", id: conversation.current });
  }
  return (
    <div className="flex h-screen flex-col bg-background text-foreground">
      <header className="flex h-9 shrink-0 select-none items-center gap-1 border-b pl-2.5 pr-1" {...dragHandlers()}>
        <Sparkles className="pointer-events-none h-3.5 w-3.5 text-primary" />
        <span className="pointer-events-none mr-auto text-xs font-semibold">{t("quickAsk.title")}</span>
        <PlainButton type="button" className="flex items-center gap-1 rounded px-1.5 py-1 text-xs hover:bg-muted" title={t("quickAsk.screenshotTitle")} disabled={snipping} onClick={() => void screenshot()}><Crop className="h-3.5 w-3.5" />{t("quickAsk.screenshot")}</PlainButton>
        <PlainButton type="button" className="flex items-center gap-1 rounded px-1.5 py-1 text-xs hover:bg-muted" title={t("quickAsk.clipboardTitle")} onClick={() => void clipboard()}><ClipboardPaste className="h-3.5 w-3.5" />{t("quickAsk.clipboard")}</PlainButton>
        <PlainButton type="button" className="rounded p-1 hover:bg-muted" title={t("quickAsk.continueTitle")} aria-label={t("quickAsk.continue")} onClick={continueInMain}><PanelRightOpen className="h-3.5 w-3.5" /></PlainButton>
        <PlainButton type="button" className="rounded p-1 hover:bg-destructive hover:text-destructive-foreground" title={t("quickAsk.close")} aria-label={t("quickAsk.close")} onClick={() => desktopPost({ t: "close" })}><X className="h-3.5 w-3.5" /></PlainButton>
      </header>
      <div className="min-h-0 flex-1">
        <Suspense fallback={null}>
          <AIAssistantPage mode="docked" initialContext="ai" initialSource="" onConversation={onConversation} />
        </Suspense>
      </div>
    </div>
  );
}
