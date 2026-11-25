// The host modules, each fetched only when its tab is opened.
import { lazyPage } from "@/lib/stale-bundle";

export const NetworkPage = lazyPage(() =>
  import("@/pages/operations-pages").then((module) => ({
    default: module.NetworkPage,
  })),
);

export const PortsPage = lazyPage(() =>
  import("@/pages/operations-pages").then((module) => ({
    default: module.PortsPage,
  })),
);

export const ProcessesPage = lazyPage(() =>
  import("@/pages/operations-pages").then((module) => ({
    default: module.ProcessesPage,
  })),
);

export const ProductCronPage = lazyPage(() =>
  import("@/pages/cron-page").then((module) => ({
    default: module.ProductCronPage,
  })),
);

export const ProductWebsitePage = lazyPage(() =>
  import("@/pages/operations-pages").then((module) => ({
    default: module.ProductWebsitePage,
  })),
);

export const FileManagerPage = lazyPage(() =>
  import("@/pages/file-manager-page").then((module) => ({
    default: module.FileManagerPage,
  })),
);

export const ProductTerminalPage = lazyPage(() =>
  import("@/pages/terminal-page").then((module) => ({
    default: module.TerminalPage,
  })),
);

export const SoftwareManagementPage = lazyPage(() =>
  import("@/pages/software-management-page").then((module) => ({
    default: module.SoftwareManagementPage,
  })),
);

export const DatabaseManagementPage = lazyPage(() =>
  import("@/pages/database-management-page").then((module) => ({
    default: module.DatabaseManagementPage,
  })),
);

export const ComposePage = lazyPage(() =>
  import("@/pages/compose-page").then((module) => ({
    default: module.ComposePage,
  })),
);

export const BackupCenterPage = lazyPage(() =>
  import("@/pages/backup-center-page").then((module) => ({
    default: module.BackupCenterPage,
  })),
);

export const RemoteDesktopPage = lazyPage(() =>
  import("@/pages/remote-desktop-page").then((module) => ({
    default: module.RemoteDesktopPage,
  })),
);

export const DockerPage = lazyPage(() =>
  import("@/pages/docker-page").then((module) => ({
    default: module.DockerPage,
  })),
);

export const StoragePage = lazyPage(() =>
  import("@/pages/storage/storage-page").then((module) => ({
    default: module.StoragePage,
  })),
);

export const HostAccountsPage = lazyPage(() =>
  import("@/pages/host-accounts").then((module) => ({
    default: module.HostAccountsPage,
  })),
);
