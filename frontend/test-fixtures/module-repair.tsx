// Development-only: actual components with isolated API data from Playwright.
import React, { useState } from "react";
import { createRoot } from "react-dom/client";
import { I18nProvider } from "../src/i18n";
import { AppStoreProvider } from "../src/stores/app-store";
import { ToastProvider } from "../src/components/ui/toast";
import { RedisManager } from "../src/pages/redis-manager";
import { DatabaseDataBrowser } from "../src/pages/database-data-browser";
import { useSiteCerts } from "../src/pages/website-ssl";
import "../src/styles/index.css";

function Certificates() {
  const [host, setHost] = useState("A");
  const { certs, error, reload } = useSiteCerts(host);
  return <><button onClick={() => setHost("B")}>Switch certificate host</button><button onClick={reload}>Reload certificates</button><output data-testid="cert-host">{host}</output><output data-testid="certs">{certs.map(c => c.hostId).join(",")}</output>{error && <p role="alert">Certificate read failed</p>}</>;
}
function Fixture() {
  const component = new URLSearchParams(location.search).get("component");
  if (component === "certificates") return <Certificates />;
  if (component === "database") return <DatabaseDataBrowser hostId="fixture" database="fixture" credentialId="fixture" port={3306} engine="mysql" onClose={() => undefined} />;
  return <RedisManager hostId="fixture" />;
}
createRoot(document.getElementById("root")!).render(<I18nProvider><AppStoreProvider><ToastProvider><Fixture /></ToastProvider></AppStoreProvider></I18nProvider>);
