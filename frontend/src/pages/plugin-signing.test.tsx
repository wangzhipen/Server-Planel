import { describe, expect, it } from "vitest";
import { publisherProblems, signatureBlocks, validPublicKey, validPublisherName } from "./plugin-signing";

const key = btoa(String.fromCharCode(...new Array(32).fill(7)));
const other = btoa(String.fromCharCode(...new Array(32).fill(9)));

describe("plugin signing", () => {
  it("checks keys and names like the server", () => {
    expect(validPublicKey(key)).toBe(true);
    expect(validPublicKey(btoa("short"))).toBe(false);
    expect(validPublicKey("not base64!")).toBe(false);
    expect(validPublisherName("acme")).toBe(true);
    expect(validPublisherName("ACME")).toBe(true);
    expect(validPublisherName("has space")).toBe(false);
    expect(validPublisherName("-lead")).toBe(false);
  });

  it("finds problems row by row", () => {
    expect(publisherProblems([{ name: "acme", publicKey: key }, { name: "beta", publicKey: other }])).toEqual(["", ""]);
    expect(publisherProblems([{ name: "acme", publicKey: key }, { name: "Acme", publicKey: other }])).toEqual(["", "duplicate"]);
    expect(publisherProblems([{ name: "acme", publicKey: key }, { name: "beta", publicKey: key }])).toEqual(["", "duplicate"]);
    expect(publisherProblems([{ name: "bad name", publicKey: key }])).toEqual(["badName"]);
    expect(publisherProblems([{ name: "acme", publicKey: "x" }])).toEqual(["badKey"]);
  });

  it("blocks invalid signatures always and unverified ones under a strict policy", () => {
    expect(signatureBlocks({ state: "invalid", publisher: "acme" }, false)).toBe(true);
    expect(signatureBlocks({ state: "unsigned" }, false)).toBe(false);
    expect(signatureBlocks({ state: "unsigned" }, true)).toBe(true);
    expect(signatureBlocks({ state: "unknownPublisher", publisher: "x" }, true)).toBe(true);
    expect(signatureBlocks({ state: "verified", publisher: "acme" }, true)).toBe(false);
    expect(signatureBlocks(undefined, true)).toBe(false);
  });
});
