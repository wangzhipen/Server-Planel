import { describe, expect, it } from "vitest";
import { askTaker } from "./ask-ai";

describe("which assistant takes an ask-AI request", () => {
  it("leaves it to what the user can see", () => {
    // The client's Agent panel takes what the terminal hands it, even while
    // an AI page waits in a background tab.
    expect(askTaker(true, true, "terminal")).toBe(true);
    expect(askTaker(false, false, "terminal")).toBe(false);
    // On the AI page the panel steps aside and the page takes it.
    expect(askTaker(true, true, "ai")).toBe(false);
    expect(askTaker(false, true, "ai")).toBe(true);
  });
});
