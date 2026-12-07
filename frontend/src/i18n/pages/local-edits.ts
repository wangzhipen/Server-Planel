// Copy for desktop/local-edits.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "localEdits",
  {
    theFileIsOver: "文件超过 256 KiB，无法保存回服务器",
    thisExecutorHasNo: "当前执行器没有版本保护，请更新 Agent",
    whatWasReadBack: "写入后读回的内容不一致",
    savedToTheServer: "已保存到服务器：{name}",
    readBackAndVerified: "读回核验一致",
    couldnTSaveBack: "没能保存回服务器：{name}",
    theFileOnThe: "服务器上的文件刚被改过，请再保存一次以比较",
    theFileIsnT: "文件不是 UTF-8 编码，请用 UTF-8 保存",
    theFileIsToo: "文件超过大小限制",
    theFileChangedOn: "服务器上的文件已被改过",
    wasChangedBySomeone: "{name} 在你本机编辑期间被别人或别的程序改过。用你的版本覆盖，还是放弃这次保存？",
    dropThisSave: "放弃这次保存",
    overwriteWithMine: "用我的版本覆盖",
  },
  {
    theFileIsOver: "The file is over 256 KiB and can't be saved back",
    thisExecutorHasNo: "This executor has no version protection; update the Agent",
    whatWasReadBack: "What was read back after writing doesn't match",
    savedToTheServer: "Saved to the server: {name}",
    readBackAndVerified: "Read back and verified",
    couldnTSaveBack: "Couldn't save back to the server: {name}",
    theFileOnThe: "The file on the server just changed; save again to compare",
    theFileIsnT: "The file isn't UTF-8; save it as UTF-8",
    theFileIsToo: "The file is too large",
    theFileChangedOn: "The file changed on the server",
    wasChangedBySomeone: "{name} was changed by someone or something else while you edited it here. Overwrite it with your version, or drop this save?",
    dropThisSave: "Drop this save",
    overwriteWithMine: "Overwrite with mine",
  },
);
