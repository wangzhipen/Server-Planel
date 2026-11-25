// Copy for the host workspace tabs where a Windows host differs from Linux.
import { definePageMessages } from "@/i18n";

const zh = {
  windowsServices: "Windows 服务",
  installedPrograms: "已安装程序",
  accounts: "账号",
  accountsDescription: "系统用户、用户组、sudo 权限和 FTP 账号。",
};

const en = {
  windowsServices: "Windows services",
  installedPrograms: "Installed programs",
  accounts: "Accounts",
  accountsDescription: "System users, groups, sudo and FTP accounts.",
};

definePageMessages("hostWorkspace", zh, en);
