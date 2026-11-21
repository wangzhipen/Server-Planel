import { lazy, StrictMode, Suspense, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "@/app/app";
import { I18nProvider, loadLanguage, storedLanguage } from "@/i18n";
import "@/styles/index.css";
import "@/styles/backdrops.css";
import "@/desktop/desktop.css";
import { adoptLook, applyPreferences } from "@/lib/preferences";
import { installSlowRequestTracking } from "@/lib/slow-requests";
import { installTruncateHints } from "@/lib/truncate-hints";
import { ThemeProvider } from "@/themes/theme-provider";
import { ConnectView } from "@/desktop/connect-view";
import { LoginView } from "@/desktop/login-view";
import { connectNative, reportTheme } from "@/desktop/native";
import { NotificationCard } from "@/desktop/notification-card";
import { MiniMonitor } from "@/desktop/mini-monitor";
import { AppStoreProvider } from "@/stores/app-store";
import { ToastProvider } from "@/components/ui/toast";

const QuickAsk = lazy(() => import("@/desktop/quick-ask").then((module) => ({ default: module.QuickAsk })));

adoptLook(window.__SP_DESKTOP__?.look);
applyPreferences();
installSlowRequestTracking();
installTruncateHints();

// The default menu only helps where there is text to copy or a field to paste in.
document.addEventListener("contextmenu", (event) => {
  const target = event.target as HTMLElement | null;
  if (target?.closest("input, textarea, [contenteditable='true'], .xterm")) return;
  if (window.getSelection()?.toString()) return;
  event.preventDefault();
});

function renderRoot(content: ReactNode) {
  createRoot(document.getElementById("root")!).render(<StrictMode>{content}</StrictMode>);
}

function start() {
  const boot = window.__SP_DESKTOP__;
  const standalone = (view: ReactNode) => <I18nProvider><ThemeProvider>{view}</ThemeProvider></I18nProvider>;
  // The notification card belongs to no panel and paints what it is sent.
  if (window.location.pathname === "/app/__card") {
    document.documentElement.dataset.card = "";
    renderRoot(<NotificationCard />);
    connectNative();
    return;
  }
  if (!boot?.panel) {
    renderRoot(standalone(<ConnectView />));
  } else if (window.location.pathname === "/login") {
    renderRoot(standalone(<LoginView panel={boot.panel} />));
  } else if (!boot.session) {
    window.location.replace(`/login?next=${encodeURIComponent(window.location.pathname + window.location.search)}`);
    return;
  } else if (window.location.pathname === "/app/__mini") {
    document.documentElement.dataset.mini = "";
    renderRoot(standalone(<MiniMonitor />));
  } else if (window.location.pathname === "/app/__ask") {
    document.documentElement.dataset.quick = "";
    renderRoot(standalone(<AppStoreProvider><ToastProvider><Suspense fallback={null}><QuickAsk /></Suspense></ToastProvider></AppStoreProvider>));
  } else {
    renderRoot(<App />);
  }
  connectNative();
  reportTheme();
}

// An English reader's dictionary is fetched before the first paint so the
// shell never flashes Chinese labels; a failed fetch falls back to Chinese.
void loadLanguage(storedLanguage()).catch(() => undefined).finally(start);
