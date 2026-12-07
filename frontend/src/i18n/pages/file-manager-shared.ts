// Copy for pages/file-manager/shared.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "fileManagerShared",
  {
    thisIsASystem: "这是系统目录，不能在这里删除或移动",
    thisPathIsOutside: "该路径不在主机允许访问的范围内",
    theTargetAlreadyExists: "目标已存在，未做任何更改",
    theDirectoryDoesNot: "目录不存在",
    theDirectoryIsNot: "目录不为空或无法删除",
    theFileChangedOn: "文件已被其他人修改，请重新读取后再保存",
    theArchiveHasPaths: "压缩包里有指向目录外的路径（如 ../ 或绝对路径），已拒绝解压。",
    overTheLimit4: "超过单次上限（4 GiB 或 5 万个文件），请分批处理。",
    theTargetExistsNothing: "目标已存在，未覆盖。",
    onlyZipTarGz: "只支持 .zip、.tar.gz、.tgz 和 .tar。",
    theFileIsNot: "文件不是有效的压缩包或已损坏。",
  },
  {
    thisIsASystem: "This is a system directory and cannot be deleted or moved here",
    thisPathIsOutside: "This path is outside the host's allowed roots",
    theTargetAlreadyExists: "The target already exists; nothing was changed",
    theDirectoryDoesNot: "The directory does not exist",
    theDirectoryIsNot: "The directory is not empty or cannot be removed",
    theFileChangedOn: "The file changed on the host; reload before saving",
    theArchiveHasPaths: "The archive has paths that leave the folder (../ or absolute); nothing was extracted.",
    overTheLimit4: "Over the limit (4 GiB or 50,000 files); split the work.",
    theTargetExistsNothing: "The target exists; nothing was overwritten.",
    onlyZipTarGz: "Only .zip, .tar.gz, .tgz and .tar are supported.",
    theFileIsNot: "The file is not a valid archive or is damaged.",
  },
);
