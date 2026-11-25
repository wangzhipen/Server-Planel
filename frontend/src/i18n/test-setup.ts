// Vitest setup (vite.config.ts test.setupFiles): the dictionaries load on
// demand in the app (main.tsx awaits loadLanguage before the first paint), so
// tests that translate synchronously get the default language loaded first.
import { loadLanguage } from "@/i18n";

await loadLanguage("zh-CN");
