import { describe, expect, it } from "vitest";
import { hostModuleTabs, visibleHostTabs } from "@/pages/host-workspace/workspace-tabs";
import { displayKernel, preferredAddresses, systemDisk } from "@/pages/host-workspace/overview-facts";

const keys = (tabs: Array<[string, string]>) => tabs.map(([key]) => key);

describe("visibleHostTabs", () => {
  it("keeps every tab on Linux", () => {
    expect(visibleHostTabs({ windows: false, agentCapabilities: [] })).toEqual(hostModuleTabs);
  });
  it("hides unreported Docker and database on Windows while keeping storage, accounts and promoting remote desktop", () => {
    const tabs = keys(visibleHostTabs({ windows: true, agentCapabilities: ["monitoring", "cron", "website"] }));
    expect(tabs).not.toContain("docker");
    expect(tabs).not.toContain("compose");
    expect(tabs).not.toContain("database");
    expect(tabs).toContain("storage");
    expect(tabs).toContain("accounts");
    expect(tabs).toContain("cron");
    expect(tabs).toContain("websites");
    expect(tabs).toContain("remote-desktop");
    expect(tabs.indexOf("remote-desktop")).toBe(tabs.indexOf("files") + 1);
  });
  it("shows Docker when Docker Desktop is found", () => {
    const tabs = keys(visibleHostTabs({ windows: true, agentCapabilities: ["docker", "docker_compose", "database_management"] }));
    expect(tabs).toEqual(expect.arrayContaining(["docker", "compose", "database"]));
  });
  it("renames services, software, storage and accounts on Windows", () => {
    const labels = Object.fromEntries(visibleHostTabs({ windows: true }));
    expect(labels.services).toBe("hostWorkspace.windowsServices");
    expect(labels.software).toBe("hostWorkspace.installedPrograms");
    expect(labels.storage).toBe("hostWorkspace.windowsStorage");
    expect(labels.accounts).toBe("hostWorkspace.windowsAccounts");
  });
});

describe("overview facts", () => {
  it("turns the old Windows kernel into the NT build", () => {
    expect(displayKernel("windows", "22H2 (19045)")).toBe("10.0.19045");
    expect(displayKernel("10.0.19045.5131", "22H2 (19045)")).toBe("10.0.19045.5131");
    expect(displayKernel("6.8.0-45-generic", "24.04")).toBe("6.8.0-45-generic");
  });
  it("prefers real addresses over loopback", () => {
    expect(preferredAddresses(["127.0.0.1/8", "fe80::1/64"], ["198.18.0.1", "192.168.1.20", "169.254.3.4", "127.0.0.2"])).toEqual(["192.168.1.20"]);
  });
  it("picks C: on Windows and / on Linux", () => {
    const disks = [{ mount: "D:" }, { mount: "C:" }, { mountpoint: "/" }];
    expect(systemDisk(disks, true)).toEqual({ mount: "C:" });
    expect(systemDisk(disks, false)).toEqual({ mountpoint: "/" });
  });
});

describe("Windows adapter kinds", async () => {
  const { interfaceKind } = await import("@/lib/host-network");
  it("ranks Windows adapters", () => {
    expect(interfaceKind("以太网")).toBe("physical");
    expect(interfaceKind("Wi-Fi")).toBe("wireless");
    expect(interfaceKind("vEthernet (WSL)")).toBe("virtual");
    expect(interfaceKind("VMware Network Adapter VMnet8")).toBe("virtual");
    expect(interfaceKind("eth0")).toBe("physical");
  });
});
