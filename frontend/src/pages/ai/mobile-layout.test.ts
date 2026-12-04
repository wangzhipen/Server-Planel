import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

// The AI assistant on a phone (about 414px wide). The header held every
// button and three meters in one row: the meters wrapped, the buttons were
// squeezed under each other, and the side panel button took several taps to
// hit. These guards keep the phone layout from sliding back.
const page = readFileSync(new URL("../ai-assistant-page.tsx", import.meta.url), "utf8");
const parts = readFileSync(new URL("./use-ai-parts.tsx", import.meta.url), "utf8");
const state = readFileSync(new URL("./use-ai-state.tsx", import.meta.url), "utf8");
const layout = readFileSync(new URL("../../layouts/workbench-layout.tsx", import.meta.url), "utf8");

describe("AI assistant on a phone", () => {
  it("never squeezes the header buttons", () => {
    expect(page).toContain('<header className="flex h-12 shrink-0 items-center gap-1 px-2 [&>button]:shrink-0">');
  });

  it("moves the occasional actions into a menu and the meters onto their own line", () => {
    expect(page).toContain("const compact = width > 0 && width < 640;");
    for (const guarded of ["{!compact && canWriteUp &&", "{!compact && !empty && <Button", "{!compact && meters}"]) expect(page).toContain(guarded);
    expect(page).toContain('{compact && moreItems.length > 0 && <DropdownMenu');
    expect(page).toContain('data-testid="ai-header-meters"');
    // The side panel button stays in the header in both layouts.
    expect(page).toMatch(/\{side\.available && !side\.open && <Button[^\n]*data-testid="side-panel-toggle"/);
  });

  it("keeps the meters on one line", () => {
    for (const file of ["../../components/ai-context-meter.tsx", "../../components/ai-conversation-usage.tsx", "./messages.tsx"]) {
      expect(readFileSync(new URL(file, import.meta.url), "utf8")).toContain("whitespace-nowrap");
    }
  });

  it("shows an empty chat from the top, composer first", () => {
    expect(state).toContain("if (items.length === 0) node.scrollTop = 0;");
  });

  it("keeps the task pill off the assistant's composer", () => {
    expect(layout).toContain('<TaskTray onNavigate={onNavigate} className={activeRoute === "ai" ? "max-md:hidden" : undefined} />');
  });

  it("gives the composer and greeting phone spacing", () => {
    expect(parts).toContain('"px-4 pb-4 max-md:px-2 max-md:pb-2"');
    expect(parts).toContain("text-3xl max-md:text-xl");
  });
});
