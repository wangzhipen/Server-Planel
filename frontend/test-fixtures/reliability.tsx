// Development-only fixture: exercise the actual product components without
// opening production sessions or changing the application layout.
import React from "react";
import { createRoot } from "react-dom/client";
import { I18nProvider } from "../src/i18n";
import { AppStoreProvider } from "../src/stores/app-store";
import { ToastProvider } from "../src/components/ui/toast";
import { DatabaseManagementPage } from "../src/pages/database-management-page";
import { SiteBackupDialog } from "../src/pages/website-backup";
import "../src/styles/index.css";

const backup = new URLSearchParams(location.search).get("component") === "site-backup";
const switchable = new URLSearchParams(location.search).has("switchable");
createRoot(document.getElementById("root")!).render(
  <I18nProvider><AppStoreProvider><ToastProvider>
    {backup
      ? <SiteBackupDialog hostId="reliability-host" domain="example.test" root="/srv/example" open onOpenChange={() => undefined} />
      : <DatabaseManagementPage hostId={switchable ? undefined : "reliability-host"} hostReady />}
  </ToastProvider></AppStoreProvider></I18nProvider>,
);
