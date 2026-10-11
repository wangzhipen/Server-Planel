// LOCAL FIXTURE: real product components, intercepted APIs, no production proof.
import React from "react";
import { createRoot } from "react-dom/client";
import { AppStoreProvider } from "@/stores/app-store";
import { ThemeProvider } from "@/themes/theme-provider";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/i18n";
import { SoftwareManagementPage } from "@/pages/software-management-page";
import "@/styles/index.css";
createRoot(document.getElementById("root")!).render(<I18nProvider><ThemeProvider><AppStoreProvider><ToastProvider><main className="p-3"><p>LOCAL FIXTURE — 非生产证据</p><SoftwareManagementPage hostId="fixture-a" hostReady /></main></ToastProvider></AppStoreProvider></ThemeProvider></I18nProvider>);
