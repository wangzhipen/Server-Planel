// Local fixture only: the component gallery outside the panel, for reviewing
// the interface without a backend (npx vite, then /tests/browser/ui-gallery.html).
import { createRoot } from "react-dom/client";
import { DevComponentsPage } from "@/pages/dev-components";
import { ThemeProvider } from "@/themes/theme-provider";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/i18n";
import "@/styles/index.css";

createRoot(document.getElementById("root")!).render(<I18nProvider><ThemeProvider><ToastProvider><main className="mx-auto max-w-6xl p-6"><DevComponentsPage /></main></ToastProvider></ThemeProvider></I18nProvider>);
