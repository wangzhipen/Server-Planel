// The time-of-day greeting shared by the overview and the AI assistant, so
// both say the same thing at the same hour (see greetingPart in lib/ai-chat).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "greeting",
  {
    night: "夜深了",
    morning: "早上好",
    noon: "中午好",
    afternoon: "下午好",
    evening: "晚上好",
  },
  {
    night: "Good evening",
    morning: "Good morning",
    noon: "Good afternoon",
    afternoon: "Good afternoon",
    evening: "Good evening",
  },
);
