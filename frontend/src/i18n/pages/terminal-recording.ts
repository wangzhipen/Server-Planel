// Copy for terminal recording playback.
import { definePageMessages } from "@/i18n";

const zh = {
  loadFailed: "录像读取失败",
};

const en: typeof zh = {
  loadFailed: "The recording could not be loaded",
};

definePageMessages("terminalRecording", zh, en);
