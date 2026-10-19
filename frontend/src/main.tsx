import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "@/app/app";
import { loadLanguage, storedLanguage } from "@/i18n";
import "@/styles/index.css";

// An English reader's dictionary is fetched before the first paint so the
// shell never flashes Chinese labels; a failed fetch falls back to Chinese.
void loadLanguage(storedLanguage()).catch(() => undefined).finally(() => {
  createRoot(document.getElementById("root")!).render(<StrictMode><App /></StrictMode>);
});
