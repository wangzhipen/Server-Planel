// The three groups the settings sections sit in (pages/settings-groups.ts).
import { definePageMessages } from "@/i18n";

const zh = {
  label: "设置分组",
  mine: "我的",
  panel: "面板",
  integrations: "集成",
};

const en: typeof zh = {
  label: "Settings groups",
  mine: "Mine",
  panel: "Panel",
  integrations: "Integrations",
};

definePageMessages("settingsGroups", zh, en);
