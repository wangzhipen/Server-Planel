import { describe, expect, it } from "vitest";
import { canFormat, canMount, deviceTree } from "./storage-page";
import type { StorageDevice, StorageOverview } from "./types";

const device = (name: string, type: string, extra: Partial<StorageDevice> = {}): StorageDevice => ({
  name, kname: name, path: `/dev/${name}`, type, size: 1, rotational: true, readOnly: false, ...extra,
});

// vda with / on vda1, empty vdb, vdc holding an LVM volume, a formatted vdd,
// a snap loop device and a DVD drive.
const devices: StorageDevice[] = [
  device("vda", "disk"),
  device("vda1", "part", { parent: "vda", fstype: "ext4", mountpoint: "/" }),
  device("vdb", "disk"),
  device("vdc", "disk"),
  device("vdc1", "part", { parent: "vdc", fstype: "LVM2_member" }),
  device("data-lv", "lvm", { kname: "dm-0", path: "/dev/mapper/data-lv", parent: "vdc1", fstype: "xfs", mountpoint: "/data" }),
  device("vdd", "disk", { fstype: "ext4", uuid: "vdd-uuid" }),
  device("vde", "disk", { fstype: "ext4", uuid: "vde-uuid" }),
  device("loop0", "loop", { fstype: "squashfs", mountpoint: "/snap/core/1" }),
  device("sr0", "rom", { readOnly: true }),
];

const overview: StorageOverview = {
  devices,
  filesystems: [],
  fstab: [{ spec: "UUID=vde-uuid", mountpoint: "/old", type: "ext4", options: "defaults", mounted: false }],
  swap: { entries: [], total: 0, used: 0, swappiness: 60, memTotal: 0, memAvailable: 0 },
  tools: {},
};

describe("storage device tree", () => {
  const rows = deviceTree(devices);
  const row = (name: string) => rows.find((item) => item.name === name)!;

  it("lists each disk followed by what sits on it, without loops and optical drives", () => {
    expect(rows.map((item) => `${"-".repeat(item.depth)}${item.name}`)).toEqual(["vda", "-vda1", "vdb", "vdc", "-vdc1", "--data-lv", "vdd", "vde"]);
    expect(row("vdc").children).toBe(1);
  });

  it("offers formatting only for devices nothing uses", () => {
    expect(canFormat(row("vdb"), overview)).toBe(true);
    expect(canFormat(row("vdd"), overview)).toBe(true);
    expect(canFormat(row("vda"), overview)).toBe(false); // has partitions
    expect(canFormat(row("vda1"), overview)).toBe(false); // mounted at /
    expect(canFormat(row("vdc1"), overview)).toBe(false); // LVM physical volume
    expect(canFormat(row("data-lv"), overview)).toBe(false); // mounted
    expect(canFormat(row("vde"), overview)).toBe(false); // listed in /etc/fstab
  });

  it("offers mounting for formatted, unmounted devices", () => {
    expect(canMount(row("vdd"))).toBe(true);
    expect(canMount(row("vdb"))).toBe(false); // no filesystem
    expect(canMount(row("vda1"))).toBe(false); // already mounted
    expect(canMount(row("vdc1"))).toBe(false); // LVM member
  });
});

describe("disk health", () => {
  it("flags the same signs the panel alerts on", async () => {
    const { diskProblems } = await import("./disk-health");
    expect(diskProblems({ device: "/dev/sda", passed: true, reallocated: 0, percentUsed: 7 })).toEqual([]);
    expect(diskProblems({ device: "/dev/sdb", passed: true, pending: 3 })).toEqual(["pending"]);
    expect(diskProblems({ device: "/dev/nvme0", passed: false, mediaErrors: 1, criticalWarning: 4, percentUsed: 100 })).toEqual(["failed", "mediaErrors", "criticalWarning", "wornOut"]);
  });
});

describe("the system disk", () => {
  it("does not offer to format an unmounted partition next to the root filesystem", () => {
    const list: StorageDevice[] = [
      device("vda", "disk"),
      device("vda1", "part", { parent: "vda" }),
      device("vda2", "part", { parent: "vda", fstype: "LVM2_member" }),
      device("root", "lvm", { kname: "dm-0", parent: "vda2", fstype: "xfs", mountpoint: "/" }),
      device("vdb", "disk"),
      device("vdb1", "part", { parent: "vdb", mountpoint: "/data", fstype: "ext4" }),
      device("vdb2", "part", { parent: "vdb" }),
    ];
    const rows = deviceTree(list);
    const row = (name: string) => rows.find((item) => item.name === name)!;
    const view = { ...overview, devices: list, fstab: [] };
    expect(canFormat(row("vda1"), view)).toBe(false);
    expect(canFormat(row("vdb2"), view)).toBe(true);
  });
});
