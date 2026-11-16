// WebAuthn JSON helpers (account plan A7). The server sends options with
// base64url binary fields; the browser API wants ArrayBuffers, and its
// answer goes back as base64url again. Works without the newer
// PublicKeyCredential.parseCreationOptionsFromJSON, which not every
// browser (or WebView2 build) has.

export function fromBase64URL(value: string): ArrayBuffer {
  const base = value.replace(/-/g, "+").replace(/_/g, "/");
  const raw = atob(base + "===".slice((base.length + 3) % 4));
  return Uint8Array.from(raw, (c) => c.charCodeAt(0)).buffer;
}

export function toBase64URL(buffer: ArrayBuffer | ArrayBufferView): string {
  const bytes = buffer instanceof ArrayBuffer ? new Uint8Array(buffer) : new Uint8Array(buffer.buffer, buffer.byteOffset, buffer.byteLength);
  let raw = "";
  bytes.forEach((b) => { raw += String.fromCharCode(b); });
  return btoa(raw).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

type Descriptor = { id: string; type: string; transports?: string[] };
export type CreationOptionsJSON = {
  publicKey: Record<string, unknown> & { challenge: string; user: { id: string; name: string; displayName: string }; excludeCredentials?: Descriptor[] };
};

/** The options navigator.credentials.create takes. */
export function creationOptions(options: CreationOptionsJSON): CredentialCreationOptions {
  const key = options.publicKey;
  return {
    publicKey: {
      ...key,
      challenge: fromBase64URL(key.challenge),
      user: { ...key.user, id: fromBase64URL(key.user.id) },
      excludeCredentials: (key.excludeCredentials || []).map((c) => ({ ...c, id: fromBase64URL(c.id) })),
    } as unknown as PublicKeyCredentialCreationOptions,
  };
}

/** A new credential as the server reads it. */
export function registrationJSON(credential: PublicKeyCredential) {
  const response = credential.response as AuthenticatorAttestationResponse;
  return {
    id: credential.id,
    rawId: toBase64URL(credential.rawId),
    type: credential.type,
    response: {
      clientDataJSON: toBase64URL(response.clientDataJSON),
      attestationObject: toBase64URL(response.attestationObject),
      transports: typeof response.getTransports === "function" ? response.getTransports() : [],
    },
    clientExtensionResults: credential.getClientExtensionResults ? credential.getClientExtensionResults() : {},
  };
}

/** Why passkeys can't be added here, from the browser's side, or "". */
export function browserPasskeyProblem(win: { PublicKeyCredential?: unknown; isSecureContext?: boolean } = window): "" | "insecure" | "unsupported" {
  if (!win.isSecureContext) return "insecure";
  if (!win.PublicKeyCredential) return "unsupported";
  return "";
}
