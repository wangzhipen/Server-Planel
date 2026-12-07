// Copy for pages/operations/processes-page.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "processesPage",
  {
    uptime: "已运行",
    started: "启动于 {time}",
    details: "详情",
    theSystemSFirst: "系统的第一个进程不能结束",
    end: "结束",
    showProcessesByParent: "按父子关系显示进程",
    tree: "进程树",
    searchNameCommandUser: "搜索进程名、命令、用户、PID",
    kernelThreads: "显示内核线程（{n}）",
    sendSigtermToPid: "向进程 {name}（PID {pid}）发送结束信号（SIGTERM）。如果它是系统或面板依赖的服务，结束后相关功能会中断。",
  },
  {
    uptime: "Uptime",
    started: "Started {time}",
    details: "Details",
    theSystemSFirst: "The system's first process cannot be ended",
    end: "End",
    showProcessesByParent: "Show processes by parent",
    tree: "Tree",
    searchNameCommandUser: "Search name, command, user, PID",
    kernelThreads: "Kernel threads ({n})",
    sendSigtermToPid: "Send SIGTERM to {name} (PID {pid}). If it is a system service or something the panel relies on, those features stop.",
  },
);
