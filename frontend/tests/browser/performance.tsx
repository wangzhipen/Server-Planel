// Isolated performance fixture: real pages/hooks, synthetic remote responses.
// Never imported by the product entry point or included in a release bundle.
import React, { Profiler, useState } from "react";
import { createRoot } from "react-dom/client";
import { HostsPage } from "@/pages/hosts-page";
import { AppStoreProvider } from "@/stores/app-store";
import { ThemeProvider } from "@/themes/theme-provider";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/i18n";
import { useV8Query } from "@/hooks/use-v8-query";
import "@/styles/index.css";

const metrics = { commits: 0, renderMs: 0, staleCommits: 0 };
Object.assign(window, { panelPerformance: metrics });
function QueryObserver({ identity }: { identity: string }) {
  const query = useV8Query(`performance:${identity}`, (signal) =>
    fetch(`/api/performance/${identity}`, { signal }).then((r) => r.json()),
  [identity], { retry: 0 });
  if (query.data && query.data.identity !== identity) metrics.staleCommits++;
  return <output data-query={identity}>{query.data?.identity || "loading"}</output>;
}
function Fixture() {
  const [identity, setIdentity] = useState("slow");
  return <>
    <button onClick={() => setIdentity("fast")}>Switch query identity</button>
    <QueryObserver identity={identity} /><QueryObserver identity={identity} />
    <HostsPage onNavigate={() => undefined} />
  </>;
}
createRoot(document.getElementById("root")!).render(
  <I18nProvider><ThemeProvider><AppStoreProvider><ToastProvider>
    <Profiler id="hosts" onRender={(_, __, duration) => { metrics.commits++; metrics.renderMs += duration; }}>
      <Fixture />
    </Profiler>
  </ToastProvider></AppStoreProvider></ThemeProvider></I18nProvider>,
);
