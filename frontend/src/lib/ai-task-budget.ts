// A conversation's budget and spend (DA11), and the task_budget entry the
// transcript shows at 80% and at the ceiling. Kept free of React.

export type CostRow = { providerId: string; model: string; purpose: string; requests: number; tokens: number; cost?: number };

export type TaskSpend = { maxTokens: number; maxCost: number; tokens: number; cost: number; currency: string; unpriced: number };

export type BudgetEntry = { level: "warning" | "reached"; percent: number; tokens: number; maxTokens: number; cost?: number; maxCost?: number; currency?: string };

function num(value: unknown): number {
  const n = Number(value);
  return Number.isFinite(n) ? n : 0;
}

function record(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" ? (value as Record<string, unknown>) : {};
}

export function parseCostRows(raw: unknown): CostRow[] {
  return (Array.isArray(raw) ? raw : [])
    .map((item) => {
      const row = record(item);
      return { providerId: String(row.providerId || ""), model: String(row.model || ""), purpose: String(row.purpose || "chat"), requests: num(row.requests), tokens: num(row.tokens), cost: typeof row.cost === "number" ? row.cost : undefined };
    })
    .sort((a, b) => b.tokens - a.tokens);
}

export function parseSpend(raw: unknown): TaskSpend {
  const data = record(raw);
  return { maxTokens: num(data.maxTokens), maxCost: num(data.maxCost), tokens: num(data.tokens), cost: num(data.cost), currency: String(data.currency || ""), unpriced: num(data.unpriced) };
}

/** The largest used share of the ceilings set (0 without a budget). */
export function budgetShare(spend: Pick<TaskSpend, "maxTokens" | "maxCost" | "tokens" | "cost">): number {
  let share = 0;
  if (spend.maxTokens > 0) share = spend.tokens / spend.maxTokens;
  if (spend.maxCost > 0) share = Math.max(share, spend.cost / spend.maxCost);
  return share;
}

/** A cost with its currency, to two places (four under one). */
export function costText(value: number, currency: string): string {
  const text = value >= 1 ? value.toFixed(2) : value.toFixed(4).replace(/0+$/, "").replace(/\.$/, ".0");
  return currency ? `${text} ${currency}` : text;
}

/** The task_budget entry, wherever the card keeps it. */
export function parseBudgetEntry(raw: unknown): BudgetEntry | null {
  const data = record(raw);
  const inner = typeof data.level === "string" ? data : record(data.result);
  if (inner.level !== "warning" && inner.level !== "reached") return null;
  return {
    level: inner.level,
    percent: num(inner.percent),
    tokens: num(inner.tokens),
    maxTokens: num(inner.maxTokens),
    cost: typeof inner.cost === "number" ? inner.cost : undefined,
    maxCost: typeof inner.maxCost === "number" ? inner.maxCost : undefined,
    currency: typeof inner.currency === "string" ? inner.currency : undefined,
  };
}

/** The budget raised by half, for "raise and continue": a ceiling below
 * what was spent goes to one and a half times the spend. */
export function raisedBudget(spend: TaskSpend): { maxTokens: number; maxCost: number } {
  const raise = (limit: number, used: number) => (limit > 0 ? Math.ceil(Math.max(limit, used) * 1.5 * 100) / 100 : 0);
  return { maxTokens: Math.ceil(raise(spend.maxTokens, spend.tokens)), maxCost: raise(spend.maxCost, spend.cost) };
}
