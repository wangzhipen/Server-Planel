// Passkey sign-in on the sign-in page (account plan A7): on its own from the
// password form, or instead of the code at the two-factor step. Served as
// /login/passkey.js; the buttons stay hidden in browsers without WebAuthn.
(() => {
  const en = () => (document.documentElement.lang || "").startsWith("en");
  const say = {
    busy: ["正在等待 Passkey…", "Waiting for your passkey…"],
    cancelled: ["已取消。", "Cancelled."],
    failed: ["Passkey 登录失败，请重试或改用密码。", "Passkey sign-in failed. Try again or use your password."],
  };
  const text = (key) => say[key][en() ? 1 : 0];
  const fromB64 = (value) => {
    const base = value.replace(/-/g, "+").replace(/_/g, "/");
    const raw = atob(base + "===".slice((base.length + 3) % 4));
    return Uint8Array.from(raw, (c) => c.charCodeAt(0)).buffer;
  };
  const toB64 = (buffer) => {
    let raw = "";
    new Uint8Array(buffer).forEach((b) => { raw += String.fromCharCode(b); });
    return btoa(raw).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  };
  const request = (options) => {
    const key = Object.assign({}, options.publicKey);
    key.challenge = fromB64(key.challenge);
    if (key.allowCredentials) key.allowCredentials = key.allowCredentials.map((c) => Object.assign({}, c, { id: fromB64(c.id) }));
    return { publicKey: key, mediation: options.mediation || undefined };
  };
  const answer = (credential) => ({
    id: credential.id,
    rawId: toB64(credential.rawId),
    type: credential.type,
    response: {
      clientDataJSON: toB64(credential.response.clientDataJSON),
      authenticatorData: toB64(credential.response.authenticatorData),
      signature: toB64(credential.response.signature),
      userHandle: credential.response.userHandle ? toB64(credential.response.userHandle) : "",
    },
  });
  const post = async (path, body) => {
    const response = await fetch(path, { method: "POST", credentials: "same-origin", cache: "no-store", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
    const data = await response.json().catch(() => ({}));
    if (!response.ok || !data.success) throw new Error(data.message || text("failed"));
    return data;
  };
  const run = async (button, status, mfaToken, remember) => {
    button.disabled = true;
    status.textContent = text("busy");
    status.hidden = false;
    try {
      const begun = await post("/login/passkey/begin", { mfaToken });
      const credential = await navigator.credentials.get(request(begun.options));
      if (!credential) throw new Error(text("cancelled"));
      const done = await post("/login/passkey/finish", { ceremony: begun.ceremony, mfaToken, remember, credential: answer(credential) });
      window.location.assign(done.redirect || "/servers");
    } catch (error) {
      status.textContent = error && error.name === "NotAllowedError" ? text("cancelled") : (error && error.message) || text("failed");
      button.disabled = false;
    }
  };
  if (!window.PublicKeyCredential || !navigator.credentials) return;
  const signIn = document.getElementById("passkey-signin");
  if (signIn) {
    signIn.hidden = false;
    signIn.addEventListener("click", () => {
      const remember = document.getElementById("remember-me");
      void run(signIn, document.getElementById("submit-status"), "", Boolean(remember && remember.checked));
    });
  }
  const mfa = document.getElementById("passkey-mfa");
  if (mfa) {
    mfa.hidden = false;
    const form = mfa.closest("form");
    const status = document.getElementById("passkey-status");
    mfa.addEventListener("click", () => {
      void run(mfa, status, form.querySelector('input[name="mfa_token"]').value, form.querySelector('input[name="remember"]').value === "1");
    });
  }
})();
