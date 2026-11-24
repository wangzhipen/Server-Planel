import { describe, expect, it } from "vitest";
import { browserZone, secretField } from "./system-settings";

describe("notification channel fields", () => {
  it("names the secret of each channel type", () => {
    expect(secretField("serverchan")?.required).toBe(true);
    expect(secretField("gotify")?.en).toBe("Application token");
    expect(secretField("ntfy")?.required).toBe(false);
    expect(secretField("webhook")?.required).toBe(false);
    expect(secretField("email")).toBeNull();
  });
  it("reads the browser time zone", () => {
    expect(typeof browserZone()).toBe("string");
  });
});
