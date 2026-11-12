// What the desktop VM lab's views share: commands, labels and job titles.
import type { LabMachine } from "@/pages/vmlab-desktop-shared";

// Virtual machines on this computer, run by the client with QEMU. The client
// serves this lab at /__local/vmlab/ on its own gateway; machines install the
// panel's Agent on first boot and then show up as ordinary hosts.


// The panel's one-time Linux install one-liner for a new Agent.
export async function agentInstallCommand(): Promise<string> {
  // One-time, valid 4 hours: a new machine may download its image and boot
  // before its first-boot script uses it.
  const response = await fetch("/api/v8/agent/enrollment-token", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ ttlMinutes: 240 }) });
  const body = await response.json().catch(() => ({}));
  if (!response.ok || typeof body.linuxInstallCommand !== "string" || !body.linuxInstallCommand) {
    throw new Error(typeof body.error === "string" ? body.error : "the panel did not issue an Agent install command");
  }
  return body.linuxInstallCommand;
}

// newPassword is 14 characters without look-alikes (0/O, 1/l/I), easy to
// type on a serial console.
export function newPassword() {
  const alphabet = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789";
  const random = new Uint32Array(14);
  crypto.getRandomValues(random);
  return Array.from(random, (value) => alphabet[value % alphabet.length]).join("");
}

export const memoryChoices =[512, 1024, 2048, 3072, 4096, 6144, 8192, 12288, 16384];

export const statusWords = (machine: LabMachine, tx: (zh: string, en: string) => string) =>
  machine.status === "running" && machine.want === "stopped" ? tx("正在关机", "Shutting down")
    : { running: tx("运行中", "Running"), paused: tx("已暂停", "Paused"), stopped: tx("已关机", "Stopped") }[machine.status];

export function quickSnapshotName() {
  const now = new Date();
  const two = (value: number) => String(value).padStart(2, "0");
  return `quick-${now.getFullYear()}${two(now.getMonth() + 1)}${two(now.getDate())}-${two(now.getHours())}${two(now.getMinutes())}${two(now.getSeconds())}`;
}

export const jobTitles: Record<string, [string, string]> = {
  engine: ["安装 QEMU", "Install QEMU"], image: ["镜像", "Image"], create: ["新建", "Create"], clone: ["克隆", "Clone"], export: ["导出", "Export"],
  import: ["导入", "Import"], enroll: ["接入面板", "Join the panel"], network: ["实验室内网", "Lab network"], setup: ["准备工作", "Preparation"], storage: ["更换存放位置", "Move the lab"],
  template: ["制作模板", "Make a template"], download: ["下载文件", "Download a file"], scenario: ["创建场景", "Build a scenario"],
};
