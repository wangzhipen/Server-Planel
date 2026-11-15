// A container's state in words (pages/docker/shared containerStateText).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "dockerState",
  {
    running: "运行中",
    paused: "已暂停",
    restarting: "正在重启",
    created: "已创建，未启动",
    exited: "已停止",
    exitedCode: "已停止（退出码 {code}）",
    dead: "已失效",
    removing: "正在删除",
    healthy: "健康",
    unhealthy: "不健康",
    starting: "健康检查中",
    asOf: "Docker 报告：{raw}（刷新时的状态）",
  },
  {
    running: "Running",
    paused: "Paused",
    restarting: "Restarting",
    created: "Created, not started",
    exited: "Stopped",
    exitedCode: "Stopped (exit code {code})",
    dead: "Dead",
    removing: "Being removed",
    healthy: "healthy",
    unhealthy: "unhealthy",
    starting: "health check starting",
    asOf: "Docker said: {raw} (when last refreshed)",
  },
);
