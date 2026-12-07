// Copy for pages/docker/use-docker-actions.ts, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "useDockerActions",
  {
    theImageAndResource: "镜像与资源策略未返回",
    theImageAndResource2: "镜像与资源策略不可用",
    imagesHaveANewer: "{n} 个镜像有新版本",
    allImagesAreUp: "镜像都是最新的",
    checkFailed: "检查失败",
    theCommandMustBe: "启动命令须为不超过32项的JSON字符串数组；留空数组使用镜像默认命令",
    theOriginalTaskIs: "原任务仍在执行；继续查询原任务，不会重新提交写操作",
  },
  {
    theImageAndResource: "The image and resource policy was not returned",
    theImageAndResource2: "The image and resource policy is unavailable",
    imagesHaveANewer: "{n} images have a newer version",
    allImagesAreUp: "All images are up to date",
    checkFailed: "Check failed",
    theCommandMustBe: "The command must be a JSON array of at most 32 strings; an empty array uses the image default",
    theOriginalTaskIs: "The original task is still running; keep checking it. The change will not be resubmitted",
  },
);
