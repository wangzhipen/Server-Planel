// LOCAL FIXTURE: real product components, intercepted APIs, no production proof.
import React from "react";
import { createRoot } from "react-dom/client";
import { AppStoreProvider } from "@/stores/app-store";
import { ThemeProvider } from "@/themes/theme-provider";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/i18n";
import { SoftwareManagementPage } from "@/pages/software-management-page";
import { ComposePage } from "@/pages/compose-page";
import { DockerPage } from "@/pages/docker-page";
import { ApplicationCenterPage } from "@/pages/application-center-page";
import "@/styles/index.css";
const module = new URLSearchParams(location.search).get("module");
createRoot(document.getElementById("root")!).render(<I18nProvider><ThemeProvider><AppStoreProvider><ToastProvider><main className="p-3"><p>LOCAL FIXTURE — 非生产证据</p>{module === "apps" ? <ApplicationCenterPage pathname="/app/apps/nginx" onNavigate={path => document.getElementById("root")!.setAttribute("data-navigation", path)} /> : module === "compose" ? <ComposePage hostId="fixture-a" hostReady /> : module === "docker" ? <DockerPage hostId="fixture-a" hostReady /> : <SoftwareManagementPage hostId="fixture-a" hostReady />}</main></ToastProvider></AppStoreProvider></ThemeProvider></I18nProvider>);
