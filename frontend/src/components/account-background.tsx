// Per-account work that can wait for the first page: the getting-started
// tour (and the checklist steps that are page visits), telling the panel
// which language this person's mail should use, and the note after a
// sign-in with a recovery code. One lazy chunk, so
// none of it is in the entry script.
import { MailLanguageSync } from "@/components/mail-language-sync";
import { RecoveryNotice } from "@/components/recovery-notice";
import { WelcomeTour } from "@/components/guide/welcome-tour";

export function AccountBackground({ pathname, onNavigate }: { pathname: string; onNavigate: (path: string) => void }) {
  return (
    <>
      <MailLanguageSync />
      <RecoveryNotice onNavigate={onNavigate} />
      <WelcomeTour pathname={pathname} onNavigate={onNavigate} />
    </>
  );
}
