import path from "node:path";
import { defineConfig, loadEnv } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), "");
  const backendUrl = env.VITE_BACKEND_URL || "http://127.0.0.1:8080";
  const assetBase = process.env.VITE_ASSET_BASE || env.VITE_ASSET_BASE || "/";

  return {
    base: assetBase,
    plugins: [react()],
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
