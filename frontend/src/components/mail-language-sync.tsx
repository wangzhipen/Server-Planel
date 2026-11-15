// Tells the panel which language this person reads, so their account mail
// (verification links, security notices) arrives in it. Sent once per
// language change, not on every page load.
import { useEffect } from "react";
import { accountApi } from "@/api/account";
import { useI18n } from "@/i18n";

const SENT_KEY = "server-panel-mail-language";

export function MailLanguageSync() {
  const { language } = useI18n();
  useEffect(() => {
    let sent = "";
    try { sent = window.localStorage.getItem(SENT_KEY) || ""; } catch { /* storage blocked: send anyway */ }
    if (sent === language) return;
    accountApi.setLanguage(language).then(() => {
      try { window.localStorage.setItem(SENT_KEY, language); } catch { /* next load sends it again */ }
    }).catch(() => { /* not signed in yet or offline: the next change retries */ });
  }, [language]);
  return null;
}
