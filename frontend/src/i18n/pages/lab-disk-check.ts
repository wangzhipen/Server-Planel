// The lab's disk check after a machine stopped without shutting down.
import { definePageMessages } from "@/i18n";

definePageMessages(
  "labDiskCheck",
  {
    repaired: "{when} 上次没有正常关机，开机前检查了硬盘并修复了遗留问题",
    damaged: "{when} 上次没有正常关机，硬盘已损坏，没有开机：从快照恢复，或用 qemu-img check -r all 修复",
  },
  {
    repaired: "{when}: it last stopped without shutting down, so its disks were checked and repaired before starting",
    damaged: "{when}: it last stopped without shutting down and its disk is damaged, so it was not started; restore a snapshot or repair it with qemu-img check -r all",
  },
);
