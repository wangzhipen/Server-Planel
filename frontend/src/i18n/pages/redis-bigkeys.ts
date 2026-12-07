// Copy for pages/redis-bigkeys.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "redisBigkeys",
  {
    keyPattern: "键名匹配",
    stop: "停止",
    scan: "开始扫描",
    continue: "继续扫描",
    keysScanned: "已扫描 {n} 个键",
    done: "，已完成",
    n500KeysAStep: "每次取 500 个键，用 MEMORY USAGE 估算占用（Redis 4 以上），对线上影响很小；键很多时可以随时停止。",
    keys: "{n} 个",
    key: "键",
    type: "类型",
    lengthMembers: "长度 / 成员",
    memory: "占用",
    noMatchingKeys: "没有匹配的键",
  },
  {
    keyPattern: "Key pattern",
    stop: "Stop",
    scan: "Scan",
    continue: "Continue",
    keysScanned: "{n} keys scanned",
    done: ", done",
    n500KeysAStep: "500 keys a step, sized with MEMORY USAGE (Redis 4+); light on a live server, and you can stop at any time.",
    keys: "{n} keys",
    key: "Key",
    type: "Type",
    lengthMembers: "Length / members",
    memory: "Memory",
    noMatchingKeys: "No matching keys",
  },
);
