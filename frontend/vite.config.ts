import path from "node:path";
import { defineConfig, loadEnv } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), "");
  const backendUrl = env.VITE_BACKEND_URL || "http://127.0.0.1:8080";
  // Production output is embedded below /static/react by the Panel. Keep
  // the same base for the single release build so staging never copies a
  // bundle whose asset URLs only work at the frontend workspace root.
  const assetBase = process.env.VITE_ASSET_BASE || env.VITE_ASSET_BASE || (mode === "production" ? "/static/react/" : "/");

  return {
    base: assetBase,
    plugins: [react()],
    build: {
      // The panel copies the release bundle into a long-lived embedded
      // directory. Stable names prevent each build from creating another
      // unreachable hash asset; the reference gate still reports existing
      // legacy candidates for an explicit, audited cleanup.
      rollupOptions: {
        output: {
          entryFileNames: "assets/index.js",
          chunkFileNames: "assets/chunks/[name].js",
          assetFileNames: (assetInfo) =>
            assetInfo.name?.endsWith(".css")
              ? "assets/index.css"
              : "assets/[name][extname]",
        },
      },
    },
    resolve: {
      alias: {
        "@": path.resolve(__dirname, "src"),
      },
    },
    server: {
      port: 5173,
      proxy: {
        "/api": backendUrl,
        "/ws": {
          target: backendUrl,
          ws: true,
        },
      },
    },
  };
});
