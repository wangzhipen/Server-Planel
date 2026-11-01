import path from "node:path";
import { defineConfig, mergeConfig, type UserConfig } from "vite";
import panelConfig from "./vite.config";

// The panel's routes live below /app in the client too, so nothing that links or
// redirects inside the panel needs to know where it is running.
process.env.VITE_APP_BASE_PATH = "/app/";

// The Windows client's interface. It shares the panel's pages and libraries but
// is a separate build with its own entry and shell: the workbench layout is
// swapped for the client's, and the result is embedded in the program
// (desktop/ui/app.zip), served from its local gateway below /ui/.
export default defineConfig(async (env) => {
  const base = await (panelConfig as (env: Parameters<Exclude<typeof panelConfig, UserConfig | Promise<UserConfig>>>[0]) => UserConfig | Promise<UserConfig>)(env);
  return mergeConfig(base, {
    base: "/ui/",
    build: {
      outDir: "dist-desktop",
      emptyOutDir: true,
      rollupOptions: { input: path.resolve(__dirname, "desktop.html") },
    },
    resolve: {
      alias: [{ find: /^@\/layouts\/main-layout$/, replacement: path.resolve(__dirname, "src/desktop/shell-layout.tsx") }],
    },
  });
});
