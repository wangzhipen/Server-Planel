// Copy for pages/k8s/k8s-unlock.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "k8sUnlock",
  {
    unlockedFor15Minutes: "已解锁 {ns} 15 分钟",
    unlockFailed: "解锁失败",
    isUnlockedUntil: "{ns} 已临时解锁，{time} 前可以修改和删除其中的对象。",
    isASystemNamespace: "{ns} 是系统命名空间，默认只读，防止误改集群组件。需要修改时先临时解锁。",
    isASystemNamespace2: "{ns} 是系统命名空间，只有管理员临时解锁后才能修改。",
    unlockFor15Min: "临时解锁 15 分钟",
  },
  {
    unlockedFor15Minutes: "{ns} unlocked for 15 minutes",
    unlockFailed: "Unlock failed",
    isUnlockedUntil: "{ns} is unlocked until {time}.",
    isASystemNamespace: "{ns} is a system namespace, read-only to protect cluster components. Unlock it for a while to change it.",
    isASystemNamespace2: "{ns} is a system namespace; only an administrator can unlock it.",
    unlockFor15Min: "Unlock for 15 min",
  },
);
