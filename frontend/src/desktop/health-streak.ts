/** Answers in a row needed before the connection counts as changed. */
const SETTLE_AFTER = 2;

export type HealthStreak = { shown: boolean; known: boolean; against: number };

/**
 * A restarting panel answers on and off for a while. The status changes only
 * after two answers in a row disagree with it, so the banner does not flicker.
 * The first answer always counts: there is nothing yet to keep.
 */
export function settleHealth(streak: HealthStreak, online: boolean): HealthStreak {
  if (!streak.known) return { shown: online, known: true, against: 0 };
  if (online === streak.shown) return { ...streak, against: 0 };
  const against = streak.against + 1;
  return against >= SETTLE_AFTER ? { shown: online, known: true, against: 0 } : { ...streak, against };
}
