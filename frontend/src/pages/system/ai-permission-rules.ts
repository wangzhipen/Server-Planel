// The system layer of the assistant's rule table (DA6) as an administrator
// writes it: one "tool(pattern) action" per line.
export type SystemRule = { rule: string; action: "allow" | "ask" | "deny" };

const ruleShape = /^[A-Za-z0-9_*?]{1,64}(\(.{0,300}\))?$/;

export function systemRulesText(rules: SystemRule[] | undefined) {
  return (rules || []).map((item) => `${item.rule} ${item.action}`).join("\n");
}

/** The rules in the text, or the first line (1-based) that is not one. */
export function parseSystemRules(text: string): { rules: SystemRule[]; badLine?: number } {
  const rules: SystemRule[] = [];
  const lines = text.split(/\r?\n/);
  for (let index = 0; index < lines.length; index++) {
    const line = lines[index].trim();
    if (!line || line.startsWith("#")) continue;
    const match = /^(.*\S)\s+(allow|ask|deny)$/i.exec(line);
    const rule = match?.[1].trim() || "";
    if (!match || !ruleShape.test(rule)) return { rules, badLine: index + 1 };
    rules.push({ rule, action: match[2].toLowerCase() as SystemRule["action"] });
  }
  return { rules };
}
