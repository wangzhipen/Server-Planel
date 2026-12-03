import { v8Api } from "@/api/v8";
import type { CreationOptionsJSON } from "@/lib/webauthn";

/** Typed wrappers for the account, user-administration extras, host groups
 * and security policy routes (contracts/account.yaml). */

export type Role = "admin" | "member" | "user" | "readonly" | "auditor";
// Per-host permission: view reads, operate changes, manage also deletes,
// uninstalls and opens a terminal. A role caps it (user: operate,
// readonly and auditor: view).
export type GrantLevel = "view" | "operate" | "manage";
export type HostGrant = { hostId: string; level: GrantLevel; expiresAt?: string; expired?: boolean };
export type GroupGrant = { groupId: string; level: GrantLevel; expiresAt?: string; expired?: boolean };
export const roleCap = (role: string): GrantLevel => (role === "readonly" || role === "auditor" ? "view" : role === "user" ? "operate" : "manage");

export interface AccountProfile {
  id: string;
  username: string;
  role: Role;
  displayName: string;
  email: string;
  mfaEnabled: boolean;
  mustChangePassword: boolean;
  mfaSetupRequired: boolean;
  passwordChangedAt?: string;
  passwordExpiresAt?: string;
  lastLoginAt?: string;
  /** The address was confirmed through a link sent to it. */
  emailVerified?: boolean;
  /** A new address waiting for its link, and when that link stops working. */
  pendingEmail?: string;
  pendingEmailExpiresAt?: string;
  /** System mail is set up, so an address can be verified. */
  systemMail?: boolean;
  /** Unused two-factor recovery codes (only while two-factor is on). */
  recoveryCodesLeft?: number;
  /** "oidc" or "ldap" when the account signs in through single sign-on or
   * the directory (no panel password); absent for a local account. */
  authSource?: "oidc" | "ldap";
}

export interface PasswordRules {
  passwordMinLength: number;
  passwordRequireMixed: boolean;
  passwordExpiryDays: number;
  requireMfaForAdmins: boolean;
}

export interface SessionInfo {
  id: string;
  clientIp: string;
  userAgent: string;
  createdAt: string;
  lastSeenAt?: string;
  expiresAt: string;
  current: boolean;
}

export interface ManagedUser {
  id: string;
  username: string;
  role: Role;
  status: string;
  lastLoginAt?: string;
  createdAt?: string;
  displayName: string;
  email: string;
  note: string;
  mfaEnabled: boolean;
  mustChangePassword: boolean;
  lockedUntil?: string;
  /** When a temporary account stops working (RFC 3339). */
  expiresAt?: string;
  /** The address was confirmed through its link. */
  emailVerified?: boolean;
  hostCount: number;
  groupIds: string[];
  sessionCount: number;
  /** "oidc" or "ldap" for an account that signs in through single sign-on
   * or the directory; its password cannot be set in the panel. */
  authSource?: "oidc" | "ldap";
}

export interface LoginEvent {
  at: string;
  action: string;
  outcome: string;
  clientIp?: string;
  message?: string;
}

export interface HostGroup {
  id: string;
  name: string;
  description?: string;
}

export interface HostTag {
  id: string;
  name: string;
  color?: string;
}

export interface HostMeta {
  hostId: string;
  group?: HostGroup;
  tags: HostTag[];
}

export interface SecurityPolicy {
  /** Hides the sign-in page until this path is opened ("/ops-7f3k2"); empty is off. */
  entrancePath?: string;
  passwordMinLength: number;
  passwordRequireMixed: boolean;
  passwordExpiryDays: number;
  maxFailedLogins: number;
  lockoutMinutes: number;
  sessionTimeoutMinutes: number;
  maxSessionsPerUser?: number;
  allowedNetworks: string[];
  requireMfaForAdmins: boolean;
  /** Administrators recover only with the command-line tool, not by email. */
  adminEmailResetDisabled?: boolean;
  passkeySignInDisabled?: boolean;
}

type Options = { signal?: AbortSignal };
const id = (value: string) => encodeURIComponent(value);

export const accountApi = {
  profile: (options?: Options) =>
    v8Api.call<{ success: boolean; profile: AccountProfile; policy: PasswordRules }>("GET", "/api/v8/account", undefined, options),
  updateProfile: (payload: { displayName?: string }) =>
    v8Api.call<{ success: boolean; profile: AccountProfile }>("PUT", "/api/v8/account", payload),
  changePassword: (currentPassword: string, newPassword: string) =>
    v8Api.call<{ success: boolean }>("PUT", "/api/v8/account/password", { currentPassword, newPassword }),
  mfaSetup: (password: string) => v8Api.call<{ success: boolean; secret: string; otpauthUrl: string }>("POST", "/api/v8/account/mfa/setup", { password }),
  mfaEnable: (code: string) => v8Api.call<{ success: boolean; recoveryCodes?: string[] }>("POST", "/api/v8/account/mfa/enable", { code }),
  mfaRecoveryCodes: () => v8Api.call<{ success: boolean; recoveryCodes: string[] }>("POST", "/api/v8/account/mfa/recovery-codes"),
  mfaDisable: (password: string) => v8Api.call<{ success: boolean }>("POST", "/api/v8/account/mfa/disable", { password }),
  sessions: (options?: Options) =>
    v8Api.call<{ success: boolean; sessions: SessionInfo[] }>("GET", "/api/v8/account/sessions", undefined, options),
  revokeOtherSessions: () => v8Api.call<{ success: boolean; revoked: number }>("DELETE", "/api/v8/account/sessions"),
  revokeSession: (sessionId: string) =>
    v8Api.call<{ success: boolean; revoked: number }>("DELETE", `/api/v8/account/sessions/${id(sessionId)}`),
  logins: (options?: Options) =>
    v8Api.call<{ success: boolean; events: LoginEvent[] }>("GET", "/api/v8/account/logins", undefined, options),
  changeEmail: (email: string, language: string) =>
    v8Api.call<{ success: boolean; pendingEmail: string; expiresAt: string }>("POST", "/api/v8/account/email", { email, language }),
  cancelEmailChange: () => v8Api.call<{ success: boolean }>("DELETE", "/api/v8/account/email"),
  setLanguage: (language: string) => v8Api.call<{ success: boolean }>("PUT", "/api/v8/account/language", { language }),
};

export const userAdminApi = {
  list: (options?: Options) => v8Api.call<{ success: boolean; users: ManagedUser[] }>("GET", "/api/v8/users", undefined, options),
  create: (payload: { username: string; password: string; role: Role; displayName?: string; email?: string; note?: string; mustChangePassword?: boolean }) =>
    v8Api.call<{ success: boolean; user: ManagedUser }>("POST", "/api/v8/users", payload),
  update: (userId: string, payload: { role?: Role; status?: string }) =>
    v8Api.call<{ success: boolean }>("PUT", `/api/v8/users/${id(userId)}`, payload),
  profile: (userId: string, payload: { displayName?: string; email?: string; note?: string; expiresAt?: string; mustChangePassword?: boolean }) =>
    v8Api.call<{ success: boolean }>("PUT", `/api/v8/users/${id(userId)}/profile`, payload),
  resetPassword: (userId: string, password: string, mustChangePassword: boolean) =>
    v8Api.call<{ success: boolean }>("PUT", `/api/v8/users/${id(userId)}/password`, { password, mustChangePassword }),
  remove: (userId: string) => v8Api.call<{ success: boolean }>("DELETE", `/api/v8/users/${id(userId)}`),
  batch: (action: "enable" | "disable" | "delete" | "unlock" | "signout", userIds: string[]) =>
    v8Api.call<{ success: boolean; results: Array<{ id: string; success: boolean; message?: string }> }>("POST", "/api/v8/users/batch", { action, userIds }),
  access: (userId: string) =>
    v8Api.call<{ success: boolean; hosts: Array<{ hostId: string; name: string; address: string; enabled: boolean; level: string; source: string }> }>("GET", `/api/v8/users/${id(userId)}/access`),
  cloneAccess: (userId: string, sourceUserId: string) =>
    v8Api.call<{ success: boolean; copiedHosts: number; copiedGroups: number }>("POST", `/api/v8/users/${id(userId)}/clone-access`, { sourceUserId }),
  unlock: (userId: string) => v8Api.call<{ success: boolean }>("POST", `/api/v8/users/${id(userId)}/unlock`),
  resetMfa: (userId: string) => v8Api.call<{ success: boolean }>("POST", `/api/v8/users/${id(userId)}/mfa/reset`),
  sessions: (userId: string) => v8Api.call<{ success: boolean; sessions: SessionInfo[] }>("GET", `/api/v8/users/${id(userId)}/sessions`),
  revokeSessions: (userId: string) => v8Api.call<{ success: boolean; revoked: number }>("DELETE", `/api/v8/users/${id(userId)}/sessions`),
  revokeSession: (userId: string, sessionId: string) =>
    v8Api.call<{ success: boolean; revoked: number }>("DELETE", `/api/v8/users/${id(userId)}/sessions/${id(sessionId)}`),
  logins: (userId: string) => v8Api.call<{ success: boolean; events: LoginEvent[] }>("GET", `/api/v8/users/${id(userId)}/logins`),
  hosts: (userId: string) => v8Api.call<{ success: boolean; hostIds: string[]; grants?: HostGrant[] }>("GET", `/api/v8/users/${id(userId)}/hosts`),
  grantHost: (userId: string, hostId: string, level: GrantLevel = "operate", expiresAt = "") =>
    v8Api.call<{ success: boolean }>("POST", `/api/v8/users/${id(userId)}/hosts`, { hostId, level, expiresAt }),
  revokeHost: (userId: string, hostId: string) =>
    v8Api.call<{ success: boolean }>("DELETE", `/api/v8/users/${id(userId)}/hosts/${id(hostId)}`),
  groups: (userId: string) => v8Api.call<{ success: boolean; groupIds: string[]; grants?: GroupGrant[] }>("GET", `/api/v8/users/${id(userId)}/host-groups`),
  setGroupGrants: (userId: string, grants: GroupGrant[]) =>
    v8Api.call<{ success: boolean }>("PUT", `/api/v8/users/${id(userId)}/host-groups`, { groupIds: grants.map((g) => g.groupId), grants }),
};

export type InviteRole = "admin" | "member" | "readonly" | "auditor";
export interface Invite {
  id: string;
  email: string;
  role: InviteRole;
  level: GrantLevel | "";
  hostIds: string[];
  createdBy: string;
  createdByName?: string;
  createdAt: string;
  expiresAt: string;
  usedAt?: string;
  usedBy?: string;
  revokedAt?: string;
  status: "pending" | "used" | "revoked" | "expired";
}

export const userInviteApi = {
  list: (options?: Options) => v8Api.call<{ success: boolean; invites: Invite[] }>("GET", "/api/v8/users/invites", undefined, options),
  create: (payload: { email: string; role: InviteRole; level: string; hostIds: string[]; days: number; send: boolean; language: string }) =>
    v8Api.call<{ success: boolean; invite: Invite; link: string; mailed: boolean; mailError?: string }>("POST", "/api/v8/users/invites", payload),
  revoke: (inviteId: string) => v8Api.call<{ success: boolean }>("DELETE", `/api/v8/users/invites/${id(inviteId)}`),
  resend: (inviteId: string, language: string, days = 2) =>
    v8Api.call<{ success: boolean; invite: Invite; link: string; mailed: boolean; mailError?: string }>("POST", `/api/v8/users/invites/${id(inviteId)}/resend`, { language, days }),
};

export const hostGroupApi = {
  list: (options?: Options) =>
    v8Api.call<{ success: boolean; groups: HostGroup[]; tags: HostTag[]; hosts: HostMeta[] }>("GET", "/api/v8/host-groups", undefined, options),
  createGroup: (name: string, description = "") =>
    v8Api.call<{ success: boolean; group: HostGroup }>("POST", "/api/v8/host-groups", { name, description }),
  updateGroup: (groupId: string, name: string, description = "") =>
    v8Api.call<{ success: boolean; group: HostGroup }>("PUT", `/api/v8/host-groups/${id(groupId)}`, { name, description }),
  deleteGroup: (groupId: string) => v8Api.call<{ success: boolean }>("DELETE", `/api/v8/host-groups/${id(groupId)}`),
  createTag: (name: string, color = "") => v8Api.call<{ success: boolean; tag: HostTag }>("POST", "/api/v8/host-tags", { name, color }),
  deleteTag: (tagId: string) => v8Api.call<{ success: boolean }>("DELETE", `/api/v8/host-tags/${id(tagId)}`),
  setHostMeta: (hostId: string, groupId: string, tagIds: string[]) =>
    v8Api.call<{ success: boolean; meta: HostMeta }>("PUT", `/api/v8/hosts/${id(hostId)}/meta`, { groupId, tagIds }),
};

export const securityApi = {
  get: (options?: Options) =>
    v8Api.call<{ success: boolean; policy: SecurityPolicy; clientAddress: string }>("GET", "/api/v8/settings/security", undefined, options),
  save: (policy: SecurityPolicy) =>
    v8Api.call<{ success: boolean; policy: SecurityPolicy; clientAddress: string }>("PUT", "/api/v8/settings/security", { policy }),
};

/** Mirrors auth.Policy.CheckPassword so forms can explain a rejection early. */
export function passwordProblem(password: string, rules: Pick<PasswordRules, "passwordMinLength" | "passwordRequireMixed">): string | null {
  const minimum = Math.max(8, rules.passwordMinLength || 8);
  if ([...password].length < minimum) return `min:${minimum}`;
  if (rules.passwordRequireMixed && !(/\p{L}/u.test(password) && /\p{N}/u.test(password))) return "mixed";
  return null;
}

/** Short device description from a user agent string. */
export function describeAgent(agent: string): string {
  if (!agent) return "—";
  const browser = /Edg\//.test(agent) ? "Edge" : /Chrome\//.test(agent) ? "Chrome" : /Firefox\//.test(agent) ? "Firefox" : /Safari\//.test(agent) ? "Safari" : /curl|python|Go-http/i.test(agent) ? "Script" : "Browser";
  const os = /Windows/.test(agent) ? "Windows" : /Mac OS X|Macintosh/.test(agent) ? "macOS" : /Android/.test(agent) ? "Android" : /iPhone|iPad/.test(agent) ? "iOS" : /Linux/.test(agent) ? "Linux" : "";
  return os ? `${browser} · ${os}` : browser;
}

/** Settings → Mail: the e-mail channel system mail goes out through. */
export const systemMailApi = {
  get: (options?: Options) => v8Api.call<{ success: boolean; channelId: string; configured: boolean }>("GET", "/api/v8/settings/mail", undefined, options),
  save: (channelId: string) => v8Api.call<{ success: boolean; channelId: string; configured: boolean }>("PUT", "/api/v8/settings/mail", { channelId }),
  test: (to: string) => v8Api.call<{ success: boolean }>("POST", "/api/v8/settings/mail/test", { to }),
};

export interface Passkey {
  id: string;
  name: string;
  createdAt: string;
  lastUsedAt?: string;
  synced: boolean;
}

export const passkeyApi = {
  list: (options?: Options) =>
    v8Api.call<{ success: boolean; available: boolean; reason?: "domain" | "https"; signInAllowed: boolean; passkeys: Passkey[] }>("GET", "/api/v8/account/passkeys", undefined, options),
  begin: () => v8Api.call<{ success: boolean; ceremony: string; options: CreationOptionsJSON }>("POST", "/api/v8/account/passkeys/register"),
  add: (ceremony: string, name: string, credential: unknown) =>
    v8Api.call<{ success: boolean; passkey: Passkey }>("POST", "/api/v8/account/passkeys", { ceremony, name, credential }),
  rename: (passkeyId: string, name: string) => v8Api.call<{ success: boolean }>("PUT", `/api/v8/account/passkeys/${id(passkeyId)}`, { name }),
  remove: (passkeyId: string) => v8Api.call<{ success: boolean }>("DELETE", `/api/v8/account/passkeys/${id(passkeyId)}`),
};
