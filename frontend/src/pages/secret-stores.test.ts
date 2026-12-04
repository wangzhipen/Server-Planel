import { describe, expect, it } from "vitest";
import { authFields, blankStore, canSaveStore, storeBody, type SecretStoreDraft } from "./secret-stores";

const vault = (patch: Partial<SecretStoreDraft> = {}): SecretStoreDraft => ({ ...blankStore(), name: "prod", address: "https://vault.example.com:8200", auth: { token: "hvs.x" }, ...patch });

describe("secret stores", () => {
  it("asks for the credentials each sign-in method needs", () => {
    expect(authFields("vault", "token")).toEqual(["token"]);
    expect(authFields("vault", "approle")).toEqual(["roleId", "secretId"]);
    expect(authFields("infisical", "token")).toEqual(["clientId", "clientSecret"]);
  });

  it("sends only the fields of the chosen kind and method", () => {
    const body = storeBody(vault({ authMethod: "approle", auth: { token: "left over", roleId: " r ", secretId: "s" }, projectId: "p" }));
    expect(body.auth).toEqual({ roleId: "r", secretId: "s" });
    expect(body.projectId).toBe("");
    const infisical = storeBody({ ...blankStore(), kind: "infisical", name: "inf", address: "https://app.infisical.com", projectId: "p1", environment: "prod", mount: "secret", auth: { clientId: "c", clientSecret: "s", token: "x" } });
    expect(infisical).toMatchObject({ authMethod: "universal", mount: "", projectId: "p1", auth: { clientId: "c", clientSecret: "s" } });
    expect(infisical.auth).not.toHaveProperty("token");
  });

  it("lets an edit keep the saved credentials only for the same method", () => {
    expect(canSaveStore(vault())).toBe(true);
    expect(canSaveStore(vault({ auth: {} }))).toBe(false);
    expect(canSaveStore(vault({ id: "a", auth: {} }), "token")).toBe(true);
    expect(canSaveStore(vault({ id: "a", auth: {}, authMethod: "approle" }), "token")).toBe(false);
    expect(canSaveStore(vault({ id: "a", authMethod: "approle", auth: { roleId: "r" } }), "approle")).toBe(false);
    expect(canSaveStore(vault({ name: "Prod" }))).toBe(false);
    expect(canSaveStore(vault({ address: "vault:8200" }))).toBe(false);
  });
});
