// Folders in the file manager: dropping one to upload it, copying one.
import { definePageMessages } from "@/i18n";

definePageMessages(
  "fileFolders",
  {
    folderExists: "当前目录已有同名的「{name}」，没有上传：改名或换一个目录再拖入",
    tooMany: "拖入的文件夹里超过 {limit} 个文件，没有上传：请先压缩成一个文件再上传",
    readFailed: "读取拖入的文件夹失败，没有上传：{error}",
    mkdirFailed: "创建文件夹 {name} 失败，没有继续上传：{error}",
    copyTooMany: "文件夹里超过 {limit} 个文件，复制已停止，已复制的内容保留在目标位置：可以打包后再复制",
    copyNotList: "无法读取文件夹 {name} 的内容",
    copyIntoItself: "不能把文件夹复制到它自己里面",
  },
  {
    folderExists: "\"{name}\" already exists in this folder, so nothing was uploaded; rename it or drop it into another folder",
    tooMany: "The dropped folders hold more than {limit} files, so nothing was uploaded; compress them into one file first",
    readFailed: "The dropped folder could not be read, so nothing was uploaded: {error}",
    mkdirFailed: "Creating the folder {name} failed, so the upload stopped: {error}",
    copyTooMany: "The folder holds more than {limit} files, so copying stopped; what was copied stays at the target. Compress it and copy that instead",
    copyNotList: "The contents of {name} could not be read",
    copyIntoItself: "A folder cannot be copied into itself",
  },
);
