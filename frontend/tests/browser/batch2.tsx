// LOCAL FIXTURE: all API/WS requests intercepted; never production evidence.
import React, { useState } from "react";
import { createRoot } from "react-dom/client";
import { AppStoreProvider } from "@/stores/app-store";
import { ThemeProvider } from "@/themes/theme-provider";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/i18n";
import { WorkbenchLayout } from "@/layouts/workbench-layout";
import { TerminalPage } from "@/pages/terminal-page";
import { MonitoringPage } from "@/pages/core-pages";
import { PenetrationPage } from "@/pages/penetration-page";
import { HostsPage } from "@/pages/hosts-page";
import { useV8Query } from "@/hooks/use-v8-query";
import "@/styles/index.css";
function Probe() { const [host,setHost]=useState("a"); const query=useV8Query(signal=>fetch(`/fixture-query/${host}`,{signal}).then(r=>r.json()),[host],{dedupKey:`probe:${host}`,retry:0}); return <div><button onClick={()=>setHost("b")}>读取B</button><span data-probe>{query.data?.name || "等待新主机"}</span></div>; }
function Fixture() {
 const [active,setActive]=useState("/hosts/fixture-a/terminal");
 const [paths,setPaths]=useState([active,"/hosts/fixture-b/terminal","/hosts/fixture-a/monitor","/penetration","/hosts","/probe"]);
 const [split,setSplit]=useState("");const [direction,setDirection]=useState<"columns"|"rows">("columns");const [ratio,setRatio]=useState(.5);
 const navigate=(path:string)=>{setPaths(p=>p.includes(path)?p:[...p,path]);setActive(path);};
 const tabs=paths.map(path=>{const hostId=path.includes("fixture-b")?"fixture-b":"fixture-a";const monitor=path.endsWith("monitor");return {path,hostId:path.startsWith("/hosts/")?hostId:undefined,route:(monitor?"monitor":path==="/penetration"?"penetration":path==="/hosts"?"hosts":"terminal") as any,title:monitor?"监控":path==="/penetration"?"Tunnel":path==="/hosts"?"主机":"终端",content:path==="/probe"?<Probe/>:path==="/penetration"?<PenetrationPage/>:path==="/hosts"?<HostsPage onNavigate={navigate}/>:monitor?<MonitoringPage hostId={hostId} compact/>:<TerminalPage hostId={hostId} compact/>};});
 return <WorkbenchLayout activeRoute={tabs.find(t=>t.path===active)?.route || "terminal"} activePath={active} title="本地夹具" description="非生产证据" tabs={tabs} splitPath={split} splitDirection={direction} splitRatio={ratio} onNavigate={navigate} onActivateTab={setActive} onCloseTab={path=>{setPaths(p=>p.filter(t=>t!==path));if(active===path)setActive(paths.find(t=>t!==path)!);if(split===path)setSplit("");}} onReorderTabs={(source,target)=>setPaths(p=>{const next=[...p];next.splice(next.indexOf(target),0,...next.splice(next.indexOf(source),1));return next;})} onToggleSplit={()=>setSplit(split?"":paths.find(p=>p!==active)!)} onSplitRatioChange={setRatio} onSplitDirectionChange={setDirection} onSplitPathChange={setSplit}/>;
}
createRoot(document.getElementById("root")!).render(<I18nProvider><ThemeProvider><AppStoreProvider><ToastProvider><Fixture/></ToastProvider></AppStoreProvider></ThemeProvider></I18nProvider>);
