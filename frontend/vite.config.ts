import path from "node:path";
import fs from "node:fs/promises";
import { defineConfig, loadEnv } from "vite";
import react from "@vitejs/plugin-react";

const novncBrowserPath = /[\\/]@novnc[\\/]novnc[\\/]core[\\/]util[\\/]browser\.js$/;
const stripNoVncTopLevelAwait = (source: string) =>
  source.replace(
    "supportsWebCodecsH264Decode = await _checkWebCodecsH264DecodeSupport();",
    // WebCodecs H.264 is an optional acceleration path. Development falls
    // back to the portable decoder when esbuild's dependency scan cannot
    // parse top-level await; production keeps the native feature detection.
    "supportsWebCodecsH264Decode = false;",
  );

function noVncDevCompat() {
  return {
    name: "novnc-dev-top-level-await",
    apply: "serve" as const,
    async transform(source: string, id: string) {
      if (!novncBrowserPath.test(id)) return undefined;
      return { code: stripNoVncTopLevelAwait(source), map: null };
    },
  };
}

const noVncEsbuildPlugin = {
  name: "novnc-dev-top-level-await-esbuild",
  setup(build: { onLoad: (options: { filter: RegExp }, callback: (args: { path: string }) => Promise<{ contents: string; loader: "js" }>) => void }) {
    build.onLoad({ filter: novncBrowserPath }, async ({ path: filePath }) => ({
      contents: stripNoVncTopLevelAwait(await fs.readFile(filePath, "utf8")),
      loader: "js",
    }));
  },
};

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), "");
  const backendUrl = env.VITE_BACKEND_URL || "http://127.0.0.1:8080";
  // Production output is embedded below /static/react by the Panel. Keep
  // the same base for the single release build so staging never copies a
  // bundle whose asset URLs only work at the frontend workspace root.
  const assetBase = process.env.VITE_ASSET_BASE || env.VITE_ASSET_BASE || (mode === "production" ? "/static/react/" : "/");

  return {
    base: assetBase,
    // Chunks and their preloads are resolved relative to the importing
    // module, so the Panel can serve the whole bundle below a per-release
    // path (/static/react/v/<token>/) that browsers cache for good.
    experimental: {
      renderBuiltUrl: (_filename: string, { hostType }: { hostType: string }) =>
        hostType === "js" ? { relative: true } : undefined,
    },
    plugins: [react(), noVncDevCompat()],
    // Vite transforms source modules separately from dependency
    // pre-bundling during `npm run dev`; both paths must support noVNC's
    // top-level await.
    esbuild: {
      target: "es2022",
      supported: {
        "top-level-await": true,
      },
    },
    build: {
      // noVNC 1.7 uses top-level await for feature detection. V8 targets
      // modern Chromium/Firefox/Safari releases where this is supported;
      // lowering it to ES2020 would make the desktop chunk uncompilable.
      target: "es2022",
      // The panel copies the release bundle into a long-lived embedded
      // directory. Stable names prevent each build from creating another
      // unreachable hash asset; the reference gate still reports existing
      // legacy candidates for an explicit, audited cleanup.
      rollupOptions: {
        output: {
          entryFileNames: "assets/index.js",
          chunkFileNames: "assets/chunks/[name].js",
          // React and the dialog/menu primitives change far less often than
          // panel code; separate chunks keep the entry small and load in
          // parallel with it.
          manualChunks: (id: string) => {
            const path = id.split("\\").join("/");
            if (/\/node_modules\/(react|react-dom|scheduler)\//.test(path)) return "react-vendor";
            // tailwind-merge, clsx and cva are single modules every page uses
            // through cn(), so the chunk carries nothing a page alone needs.
            // (Not lucide-react: a manual chunk would gather every icon any
            // page uses into the first load.)
            if (/\/node_modules\/(@radix-ui|react-remove-scroll|react-remove-scroll-bar|react-style-singleton|use-callback-ref|use-sidecar|aria-hidden|@floating-ui|tailwind-merge|clsx|class-variance-authority)\//.test(path)) return "ui-vendor";
            // The generated API client (one module, ~40 KB) changes only with
            // the contract; it loads in parallel with the entry and stays
            // cached across releases that do not touch the contract.
            if (path.endsWith("/src/api/generated/v8.js")) return "api-client";
            return undefined;
          },
          assetFileNames: (assetInfo) =>
            assetInfo.name?.endsWith(".css")
              ? "assets/index.css"
              : "assets/[name][extname]",
        },
      },
    },
    // noVNC uses top-level await for browser capability detection. Keep the
    // dev pre-bundle target aligned with the production build so `npm run dev`
    // can exercise the same remote-desktop route instead of failing during
    // dependency optimization.
    optimizeDeps: {
      // noVNC ships native ESM with top-level await. Serving it directly in
      // dev avoids esbuild's legacy browser target while production still
      // bundles it through Rollup with the ES2022 target above.
      exclude: ["@novnc/novnc", "@novnc/novnc/core/rfb.js"],
      // Do not run the automatic dependency scanner in development. The
      // scanner targets an older browser baseline before it sees the
      // top-level-await override, which makes importing noVNC fail before the
      // page can even load. Vite still resolves and transforms dependencies
      // on demand from their native ESM entry points.
      noDiscovery: true,
      // Keep React's CommonJS-backed client entry on Vite's optimized ESM
      // path even when automatic dependency discovery is disabled.
      include: ["react", "react-dom/client", "@xterm/xterm", "@xterm/addon-fit", "@xterm/addon-search", "@xterm/addon-web-links"],
      // Vite 6 resolves the dependency target separately from
      // optimizeDeps.esbuildOptions. Keep that resolved target at ESNext so
      // noVNC's native top-level await is accepted by the scanner.
      target: "esnext",
      esbuildOptions: {
        target: "es2022",
        plugins: [noVncEsbuildPlugin],
        supported: {
          "top-level-await": true,
        },
      },
    },
    resolve: {
      alias: {
        "@": path.resolve(__dirname, "src"),
        // The user manual (docs/manual) is bundled for the in-page help.
        "@docs": path.resolve(__dirname, "../docs"),
      },
    },
    // The guard tests read the whole source tree; with every worker busy in
    // a full run they can pass 5 s, so a slow disk is not taken for a failure.
    test: { testTimeout: 30_000, setupFiles: ["./src/i18n/test-setup.ts"] },
    server: {
      port: 5173,
      fs: { allow: [__dirname, path.resolve(__dirname, "../docs/manual")] },
      proxy: {
        "/api": backendUrl,
        // The Panel's existing session form is server-rendered. Proxy it during
        // frontend workbench acceptance so login cookies remain scoped to the
        // local Vite origin and subsequent V8 calls use the same browser session.
        "/login": backendUrl,
        "/logout": backendUrl,
        "/ws": {
          target: backendUrl,
          ws: true,
        },
      },
    },
  };
});
