import { afterEach, describe, expect, it, vi } from "vitest";
import { localToken } from "@/desktop/quick-ask";
import { attachToAgent, takeAskAI } from "@/lib/ask-ai";

describe("quick-ask window (CA6)", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("asks for a screenshot with a token the program accepts", () => {
    const token = localToken();
    expect(token).toMatch(/^ct_[0-9a-f]{32}$/);
    expect(localToken()).not.toBe(token);
  });

  it("puts only PNG or JPEG pictures in the composer, unsent", () => {
    vi.stubGlobal("window", new EventTarget());
    attachToAgent("data:image/png;base64,iVBORw0KGgo=");
    expect(takeAskAI()).toEqual({ prompt: "", draft: true, images: ["data:image/png;base64,iVBORw0KGgo="] });
    attachToAgent("data:text/html;base64,PHNjcmlwdD4=");
    expect(takeAskAI()).toBeNull();
  });
});
