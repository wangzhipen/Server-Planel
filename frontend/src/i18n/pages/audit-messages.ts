// Audit messages the server stores in English, read in the interface
// language on the audit page.
import { definePageMessages } from "@/i18n";

const zh = {
  newDevice: "新设备登录：{device}，网段 {network}",
  addressesMasked: "地址已打码",
};

const en = {
  newDevice: "Sign-in from a new device: {device}, network {network}",
  addressesMasked: "Addresses masked",
};

definePageMessages("auditMessages", zh, en);
