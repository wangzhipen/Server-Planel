// Copy for lib/file-experience.ts, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "fileExperience",
  {
    enterAName: "请输入名称",
    theNameCannotStart: "名称首尾不能有空格",
    theNameCannotContain: "名称不能包含路径分隔符、控制字符或 . / ..",
    theNameExceeds255: "名称超过 255 字节",
    theResponseIsNot: "读取响应不是文本",
    thisFileContainsBinary: "该文件包含二进制数据，请下载后查看",
    theResponseContainsReplacement: "响应包含替换字符，无法确认原始编码；请下载后查看，不会覆盖原文件",
    theFileExceedsThe: "文件超过完整文本编辑范围（256 KiB），请下载后编辑；不会保存截断内容",
  },
  {
    enterAName: "Enter a name",
    theNameCannotStart: "The name cannot start or end with spaces",
    theNameCannotContain: "The name cannot contain path separators, control characters, or be . / ..",
    theNameExceeds255: "The name exceeds 255 bytes",
    theResponseIsNot: "The response is not text",
    thisFileContainsBinary: "This file contains binary data; download it to view",
    theResponseContainsReplacement: "The response contains replacement characters, so the original encoding is unknown; download it to view. The original file will not be overwritten",
    theFileExceedsThe: "The file exceeds the full-text editing limit (256 KiB); download it to edit. Truncated content is never saved",
  },
);
