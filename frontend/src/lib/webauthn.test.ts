import { describe, expect, it } from "vitest";
import { browserPasskeyProblem, creationOptions, fromBase64URL, registrationJSON, toBase64URL } from "./webauthn";

describe("webauthn helpers", () => {
  it("round-trips base64url, padding included", () => {
    for (const bytes of [[], [0], [251, 255], [1, 2, 3, 4, 5]]) {
      const encoded = toBase64URL(new Uint8Array(bytes));
      expect(encoded).not.toMatch(/[+/=]/);
      expect(Array.from(new Uint8Array(fromBase64URL(encoded)))).toEqual(bytes);
    }
  });
  it("turns the server's options into buffers", () => {
    const options = creationOptions({ publicKey: { challenge: "AQID", rp: { id: "panel.example.com", name: "Server Panel" }, user: { id: "BAU", name: "alice", displayName: "alice" }, excludeCredentials: [{ id: "Bw", type: "public-key" }] } });
    const key = options.publicKey!;
    expect(Array.from(new Uint8Array(key.challenge as ArrayBuffer))).toEqual([1, 2, 3]);
    expect(Array.from(new Uint8Array(key.user.id as ArrayBuffer))).toEqual([4, 5]);
    expect(Array.from(new Uint8Array(key.excludeCredentials![0].id as ArrayBuffer))).toEqual([7]);
    expect(creationOptions({ publicKey: { challenge: "", user: { id: "", name: "a", displayName: "a" } } }).publicKey!.excludeCredentials).toEqual([]);
  });
  it("encodes a new credential for the server", () => {
    const credential = {
      id: "Bw", type: "public-key", rawId: new Uint8Array([7]).buffer,
      response: { clientDataJSON: new Uint8Array([1]).buffer, attestationObject: new Uint8Array([2]).buffer, getTransports: () => ["internal"] },
      getClientExtensionResults: () => ({}),
    } as unknown as PublicKeyCredential;
    expect(registrationJSON(credential)).toMatchObject({ id: "Bw", rawId: "Bw", response: { clientDataJSON: "AQ", attestationObject: "Ag", transports: ["internal"] } });
  });
  it("names what the browser lacks", () => {
    expect(browserPasskeyProblem({ isSecureContext: false, PublicKeyCredential: {} })).toBe("insecure");
    expect(browserPasskeyProblem({ isSecureContext: true })).toBe("unsupported");
    expect(browserPasskeyProblem({ isSecureContext: true, PublicKeyCredential: {} })).toBe("");
  });
});
