/** 基于 PBKDF2 与 AES-GCM 的 SSH 密码本地加密。 */
const CRYPTO_SALT_KEY = 'panel_crypto_salt';
function requireWebCrypto() {
  if (!window.isSecureContext || !window.crypto?.subtle) throw new Error('面板主密码需要 HTTPS 安全连接，请使用 https 地址访问。');
  return window.crypto;
}
function toBase64(bytes) { return btoa(String.fromCharCode(...new Uint8Array(bytes))); }
function fromBase64(value) { return Uint8Array.from(atob(value), char => char.charCodeAt(0)); }
async function setMasterPassword(password) {
  const webCrypto = requireWebCrypto();
  let salt = localStorage.getItem(CRYPTO_SALT_KEY);
  if (!salt) { salt = toBase64(webCrypto.getRandomValues(new Uint8Array(16))); localStorage.setItem(CRYPTO_SALT_KEY, salt); }
  const material = await webCrypto.subtle.importKey('raw', new TextEncoder().encode(password), 'PBKDF2', false, ['deriveKey']);
  AppState.masterKey = await webCrypto.subtle.deriveKey({ name: 'PBKDF2', salt: fromBase64(salt), iterations: 120000, hash: 'SHA-256' }, material, { name: 'AES-GCM', length: 256 }, false, ['encrypt', 'decrypt']);
}
async function encryptField(plaintext) {
  if (!plaintext) return '';
  if (!AppState.masterKey) throw new Error('请先设置面板主密码');
  const webCrypto = requireWebCrypto();
  const iv = webCrypto.getRandomValues(new Uint8Array(12));
  const value = await webCrypto.subtle.encrypt({ name: 'AES-GCM', iv }, AppState.masterKey, new TextEncoder().encode(plaintext));
  return `${toBase64(iv)}.${toBase64(value)}`;
}
async function decryptField(ciphertext) {
  if (!ciphertext) return '';
  if (!AppState.masterKey) throw new Error('需要面板主密码才能解密 SSH 密码');
  const [iv, value] = ciphertext.split('.');
  const raw = await requireWebCrypto().subtle.decrypt({ name: 'AES-GCM', iv: fromBase64(iv) }, AppState.masterKey, fromBase64(value));
  return new TextDecoder().decode(raw);
}
