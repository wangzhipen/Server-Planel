import { v8Api } from "@/api/v8";
import type { Role } from "@/api/account";

/** Single sign-on settings (contracts/account.yaml settings.sso*).
 * Secrets are write-only: the server says whether one is stored. */

export interface SSOOIDC {
  enabled: boolean;
  displayName: string;
  issuer: string;
  clientId: string;
  /** Sent only to set a new secret; empty keeps the stored one. */
  clientSecret?: string;
  clientSecretSet: boolean;
  clearClientSecret?: boolean;
  scopes: string[];
  usernameClaim: string;
  groupsClaim: string;
  emailClaim: string;
  nameClaim: string;
}

export interface SSOLDAP {
  enabled: boolean;
  url: string;
  startTls: boolean;
  caCert: string;
  bindDn: string;
  bindPassword?: string;
  bindPasswordSet: boolean;
  clearBindPassword?: boolean;
  baseDn: string;
  userFilter: string;
  usernameAttribute: string;
  emailAttribute: string;
  nameAttribute: string;
  idAttribute: string;
  groupAttribute: string;
  groupBaseDn: string;
  groupFilter: string;
  timeoutSeconds: number;
}

export interface SSOGroupRole {
  group: string;
  role: Role;
}

export interface SSOMapping {
  autoCreate: boolean;
  /** Empty refuses everyone outside the listed groups; never admin. */
  defaultRole: "" | Exclude<Role, "admin">;
  groupRoles: SSOGroupRole[];
  syncRole: boolean;
  linkExisting: boolean;
}

export interface SSOConfig {
  oidc: SSOOIDC;
  ldap: SSOLDAP;
  mapping: SSOMapping;
}

export interface SSOSettings {
  success: boolean;
  /** False without PostgreSQL or the credential key. */
  supported: boolean;
  config: SSOConfig;
  /** The redirect URI to register at the OIDC provider. */
  callbackUrl: string;
}

export interface SSOTestResult {
  ok: boolean;
  message: string;
  username?: string;
  email?: string;
  name?: string;
  groups?: string[];
  role?: string;
}

export const ssoApi = {
  get: () => v8Api.call<SSOSettings>("GET", "/api/v8/settings/sso"),
  save: (config: SSOConfig) => v8Api.call<SSOSettings>("PUT", "/api/v8/settings/sso", { config }),
  test: (kind: "oidc" | "ldap", config: SSOConfig, username = "", password = "") =>
    v8Api.call<{ success: boolean; result: SSOTestResult }>("POST", "/api/v8/settings/sso/test", { kind, config, username, password }),
};

/** Where the browser goes to confirm its owner at the identity provider. */
export function ssoReauthURL(returnTo: string): string {
  return "/login/sso/oidc?reauth=1&return=" + encodeURIComponent(returnTo);
}
