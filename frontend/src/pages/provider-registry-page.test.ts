import { describe, expect, it } from "vitest";
import { providerList } from "./provider-registry-page";

describe("Provider Registry projection", () => {
  it("prefers managed metadata when runtime and managed records share an id", () => {
    const providers = providerList({
      providers: [{ id: "same", name: "runtime", model: "model" }],
      managed: [{ id: "same", name: "managed", baseUrl: "https://example.test/v1", hasKey: true }],
    });

    expect(providers).toHaveLength(1);
    expect(providers[0]).toMatchObject({ name: "managed", baseUrl: "https://example.test/v1", hasKey: true });
  });
});
