import "@/i18n/pages/k8s-problems";

type Translate = (key: string, values?: Record<string, string | number>) => string;

// Most specific first: an Agent refusal also mentions the API address.
const PROBLEMS: Array<[RegExp, string]> = [
  [/agent session access denied/i, "k8sProblems.denied"],
  [/agent is offline/i, "k8sProblems.offline"],
  [/agent could not open the target/i, "k8sProblems.target"],
  [/connection refused/i, "k8sProblems.refused"],
  [/timeout|deadline exceeded|timed out/i, "k8sProblems.timeout"],
  [/x509|certificate/i, "k8sProblems.certificate"],
  [/unauthorized|\b401\b|forbidden|\b403\b/i, "k8sProblems.credentials"],
];

/** A cluster's connection error as a sentence; null when it is not one of the
 * known kinds, so the server's own message is shown as it is. */
export function clusterProblem(message: string, t: Translate): string | null {
  const hit = PROBLEMS.find(([pattern]) => pattern.test(message));
  return hit ? t(hit[1]) : null;
}
