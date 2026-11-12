import type { Config } from "tailwindcss";

export default {
  darkMode: ["class"],
  content: ["./index.html", "./src/**/*.{ts,tsx}"],
  theme: {
    extend: {
      // One monospace face everywhere: font-mono, code, numbers and terminals (lib/terminal-prefs default).
      fontFamily: {
        mono: ['"JetBrains Mono"', '"Cascadia Mono"', '"Cascadia Code"', "Consolas", '"Sarasa Mono SC"', '"Microsoft YaHei UI"', '"Microsoft YaHei"', '"PingFang SC"', "ui-monospace", "SFMono-Regular", "Menlo", "monospace"],
      },
      // The five text sizes of the type scale (styles/index.css, docs/ui-tokens.md).
      fontSize: {
        micro: ["var(--text-micro)", { lineHeight: "1rem" }],
        caption: ["var(--text-caption)", { lineHeight: "1rem" }],
        "body-sm": ["var(--text-body-sm)", { lineHeight: "1.25rem" }],
        body: ["var(--text-body)", { lineHeight: "1.25rem" }],
        title: ["var(--text-title)", { lineHeight: "1.5rem" }],
        heading: ["var(--text-heading)", { lineHeight: "1.75rem" }],
      },
      // Layout spaces that follow the density setting.
      spacing: {
        page: "var(--page-gap)",
        card: "var(--card-pad)",
        control: "var(--control-h)",
      },
      colors: {
        border: "hsl(var(--border))",
        input: "hsl(var(--input))",
        ring: "hsl(var(--ring))",
        background: "hsl(var(--background))",
        foreground: "hsl(var(--foreground))",
        primary: {
          DEFAULT: "hsl(var(--primary))",
          foreground: "hsl(var(--primary-foreground))",
        },
        muted: {
          DEFAULT: "hsl(var(--muted))",
          foreground: "hsl(var(--muted-foreground))",
        },
        accent: {
          DEFAULT: "hsl(var(--accent))",
          foreground: "hsl(var(--accent-foreground))",
        },
        destructive: { DEFAULT: "hsl(var(--destructive))", foreground: "hsl(var(--destructive-foreground))" },
        success: "hsl(var(--success))",
        warning: "hsl(var(--warning))",
        info: "hsl(var(--info))",
        code: { DEFAULT: "var(--code-bg)", foreground: "var(--code-fg)", muted: "var(--code-muted)", error: "var(--code-error)" },
        rail: {
          DEFAULT: "hsl(var(--rail))",
          foreground: "hsl(var(--rail-foreground))",
        },
        card: {
          DEFAULT: "hsl(var(--card))",
          foreground: "hsl(var(--card-foreground))",
        },
      },
      // Corners stay soft in every palette and theme: a palette may make them
      // rounder, never square.
      borderRadius: {
        DEFAULT: "0.375rem",
        lg: "max(var(--radius), 0.75rem)",
        md: "max(calc(var(--radius) - 2px), 0.5rem)",
        sm: "max(calc(var(--radius) - 4px), 0.25rem)",
      },
      boxShadow: {
        soft: "var(--elev-2)",
        elev1: "var(--elev-1)",
        elev2: "var(--elev-2)",
        elev3: "var(--elev-3)",
      },
    },
  },
  plugins: [],
} satisfies Config;
