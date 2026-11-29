// The card shown while the pointer rests on a container's name.
import { definePageMessages } from "@/i18n";

definePageMessages(
  "containerCard",
  { image: "镜像", ports: "端口", host: "主机", open: "打开容器", gone: "这台主机上没有这个容器，可能已被删除。", failed: "读不到这台主机的容器", loading: "正在读取…" },
  { image: "Image", ports: "Ports", host: "Host", open: "Open container", gone: "This host has no such container; it may have been removed.", failed: "The host's containers could not be read", loading: "Loading…" },
);
