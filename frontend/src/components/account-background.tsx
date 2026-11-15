// Per-account work that can wait for the first page: the getting-started
// tour (and the checklist steps that are page visits) and telling the
// panel which language this person's mail should use. One lazy chunk, so
// none of it is in the entry script.
import { MailLanguageSync } from "@/components/mail-language-sync";
import { WelcomeTour } from "@/components/guide/welcome-tour";

export function AccountBackground({ pathname, onNavigate }: { pathname: string; onNavigate: (path: string) => void }) {
  return (
    <>
      <MailLanguageSync />
      <WelcomeTour pathname={pathname} onNavigate={onNavigate} />
    </>
  );
}
