'use strict';

/** Recursive redaction and prompt-injection boundary for AI platform context. */
const SENSITIVE = /^(?:password|passwd|privatekey|private_key|encryptedpassword|encryptedprivatekey|ciphertext|iv|tag|secret|apikey|api_key|authorization|cookie|token|ticket|accesskeysecret|securitytoken|webhooksecret|osssecret)$/i;
function sanitizeAIContext(value, depth = 0, seen = new WeakSet()) {
  if (depth > 8) return '[MAX_DEPTH]';
  if (value === null || typeof value === 'number' || typeof value === 'boolean') return value;
  if (typeof value === 'string') return value.length > 12000 ? `${value.slice(0, 12000)}...[TRUNCATED]` : value;
  if (typeof value !== 'object') return String(value);
  if (seen.has(value)) return '[CIRCULAR]';
  seen.add(value);
  if (Array.isArray(value)) return value.slice(0, 100).map(item => sanitizeAIContext(item, depth + 1, seen));
  const result = {};
  Object.keys(value).slice(0, 120).forEach(key => { result[key] = SENSITIVE.test(key.replace(/[-\s]/g, '')) ? '[REDACTED]' : sanitizeAIContext(value[key], depth + 1, seen); });
  return result;
}
function wrapUntrustedContext(value) { return `<untrusted_platform_context>\n${JSON.stringify(sanitizeAIContext(value))}\n</untrusted_platform_context>`; }
module.exports = { sanitizeAIContext, wrapUntrustedContext, SENSITIVE };
