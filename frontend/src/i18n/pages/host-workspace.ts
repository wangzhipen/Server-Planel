// Copy for the host workspace tabs where a Windows host differs from Linux.
import { definePageMessages } from "@/i18n";

const zh = {
  windowsServices: "Windows 服务",
  installedPrograms: "已安装程序",
  windowsStorage: "磁盘与存储",
  windowsStorageDescription: "逻辑盘符容量、物理磁盘健康状态与临时缓存清理。",
  windowsAccounts: "本地账号",
  windowsAccountsDescription: "Windows 本地用户、管理员组与 OpenSSH 公钥管理。",
  accounts: "账号",
  accountsDescription: "系统用户、用户组、sudo 权限和 FTP 账号。",
};

const en = {
  windowsServices: "Windows services",
  installedPrograms: "Installed programs",
  windowsStorage: "Disks & storage",
  windowsStorageDescription: "Logical drive usage, physical disk health and temp cleanup.",
  windowsAccounts: "Local accounts",
  windowsAccountsDescription: "Windows local users, Administrators group and OpenSSH keys.",
  accounts: "Accounts",
  accountsDescription: "System users, groups, sudo and FTP accounts.",
};

definePageMessages("hostWorkspace", zh, en);
