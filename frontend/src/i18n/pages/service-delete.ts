// Deleting a service the administrator created (pages/services-unit).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "serviceDelete",
  {
    action: "删除服务",
    title: "删除服务 {name}？",
    confirm: "会停止并取消开机自启 {name}，删除 {path}，并在同一目录留一份副本。软件包安装的服务不能这样删除。",
    done: "已删除 {name}",
    kept: "副本：{backup}",
    failed: "删除失败",
  },
  {
    action: "Delete service",
    title: "Delete the service {name}?",
    confirm: "{name} is stopped and disabled at boot, {path} is deleted, and a copy is kept in the same folder. Services a package installed cannot be deleted this way.",
    done: "Deleted {name}",
    kept: "Copy: {backup}",
    failed: "Delete failed",
  },
);
