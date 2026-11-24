// Copy for the host workspace tabs where a Windows host differs from Linux.
import { definePageMessages } from "@/i18n";

const zh = {
  windowsServices: "Windows 服务",
  installedPrograms: "已安装程序",
};

const en = {
  windowsServices: "Windows services",
  installedPrograms: "Installed programs",
};

definePageMessages("hostWorkspace", zh, en);
