// Local fixture only. All remote interfaces must be intercepted by the runner.
import React, { useState } from "react";
import { createRoot } from "react-dom/client";
import { FileManagerPage } from "@/pages/file-manager-page";
import { AppStoreProvider } from "@/stores/app-store";
import { ThemeProvider } from "@/themes/theme-provider";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/i18n";
import { WorkspaceRouteContext, requestWorkspaceLeave } from "@/lib/workspace-leave";
import { useVisualViewport } from "@/hooks/use-visual-viewport";
import "@/styles/index.css";
function Fixture(){useVisualViewport(); const [open,setOpen]=useState(true); const [host,setHost]=useState("fixture-a");return <main className="p-4"><p>LOCAL FIXTURE — 非生产证据</p><button onClick={()=>requestWorkspaceLeave("fixture",()=>setOpen(false))}>关闭工作台标签</button><button onClick={()=>requestWorkspaceLeave("fixture",()=>setHost("fixture-b"))}>切换测试主机</button>{open?<WorkspaceRouteContext.Provider value="fixture"><FileManagerPage hostId={host}/></WorkspaceRouteContext.Provider>:<p>标签已关闭</p>}</main>}
createRoot(document.getElementById("root")!).render(<I18nProvider><ThemeProvider><AppStoreProvider><ToastProvider><Fixture/></ToastProvider></AppStoreProvider></ThemeProvider></I18nProvider>);
