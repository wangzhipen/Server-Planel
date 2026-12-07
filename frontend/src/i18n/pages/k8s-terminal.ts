// Copy for pages/k8s/k8s-terminal.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "k8sTerminal",
  {
    startingADebugContainer: "正在创建临时调试容器（busybox），首次需要拉取镜像…",
    connecting: "正在连接…",
    sessionEnded: "会话已结束",
    container: "容器",
    debugContainerSharesThe: "临时调试容器（共享目标容器的进程，可以看到它的文件：/proc/1/root）",
    shellInTheContainer: "容器内的 shell",
    reconnect: "重新连接",
    debugContainer: "用调试容器进入",
    thisImageHasNo: "这个镜像里没有 shell。可以改用临时调试容器：它和目标容器共享进程，用完 Pod 重建时会消失。",
  },
  {
    startingADebugContainer: "Starting a debug container (busybox)…",
    connecting: "Connecting…",
    sessionEnded: "Session ended",
    container: "Container",
    debugContainerSharesThe: "Debug container (shares the target's processes; its files are under /proc/1/root)",
    shellInTheContainer: "Shell in the container",
    reconnect: "Reconnect",
    debugContainer: "Debug container",
    thisImageHasNo: "This image has no shell. Use a debug container: it shares the target's processes and disappears when the pod is recreated.",
  },
);
