// The panel's About card: the public version, with the internal build beside it (plan C12).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "aboutVersion",
  {
    build: "内部版本",
    runtimeClient: "客户端内置界面，接口一致",
    hint: "版本和提交来自面板的运行时清单。在 Windows 客户端里，界面随客户端一起更新。",
  },
  {
    build: "Build",
    runtimeClient: "Client's built-in interface, API aligned",
    hint: "The version and commit come from the panel's runtime manifest. In the Windows client, the interface updates with the client.",
  },
);
