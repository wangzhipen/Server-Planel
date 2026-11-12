// Copy for the abilities a panel's pages may use on this computer (desktop client).
import { definePageMessages } from "@/i18n";

const zh = {
  title: "这台电脑上的授权",
  hint: "这个面板的页面不再询问就能使用的本机能力。撤销后下次使用时会重新弹出系统确认框。",
  none: "还没有授权。使用本机终端、本机文件、启动程序或虚拟机实验室时会先弹出系统确认框。",
  revoke: "撤销",
  shell: "本机终端",
  files: "读取授权的本机文件夹",
  launch: "启动本机程序（远程桌面、本机编辑器）",
  lab: "管理本机虚拟机实验室",
  refused: "已在这台电脑的确认框中拒绝。",
};

const en: typeof zh = {
  title: "Allowed on this computer",
  hint: "Abilities on this computer that this panel's pages may use without asking. Revoke one and the system question appears again next time.",
  none: "Nothing allowed yet. The local terminal, local files, starting programs and the VM lab ask with a system question first.",
  revoke: "Revoke",
  shell: "Local terminal",
  files: "Read the local folders given to the client",
  launch: "Start programs on this computer (Remote Desktop, a local editor)",
  lab: "Manage the VM lab on this computer",
  refused: "Refused in the question on this computer.",
};

definePageMessages("desktopGrants", zh, en);
