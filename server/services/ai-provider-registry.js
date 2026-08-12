'use strict';

/** Provider profile registry with OpenAI-compatible capability and connection testing. */
const https = require('node:https');
const { URL } = require('node:url');
const profiles = new Map();
function normalizeProfile(input = {}) {
  const baseUrl = new URL(String(input.baseUrl || '')); if (baseUrl.protocol !== 'https:' || baseUrl.username || baseUrl.password || baseUrl.search || baseUrl.hash) throw new Error('Provider endpoint must be a clean HTTPS URL');
  const hostname = baseUrl.hostname.replace(/^\[|\]$/g, '').toLowerCase();
  if (hostname === 'localhost' || hostname === '::1' || /^127\./.test(hostname) || /^10\./.test(hostname) || /^192\.168\./.test(hostname) || /^172\.(1[6-9]|2\d|3[01])\./.test(hostname)) throw new Error('Provider endpoint cannot target a private or loopback address');
  const model = String(input.model || '').trim(); if (!model || model.length > 160) throw new Error('Provider model is invalid');
  return { type: String(input.type || 'openai-compatible').slice(0, 64), name: String(input.name || input.type || 'OpenAI-compatible').slice(0, 120), baseUrl: baseUrl.toString().replace(/\/$/, ''), model, capabilities: { streaming: input.streaming !== false, vision: Boolean(input.vision), reasoning: input.reasoning !== false } };
}
function endpoints(profile) { const root = profile.baseUrl; return root.endsWith('/v1') ? [`${root}/chat/completions`] : [`${root}/chat/completions`, `${root}/v1/chat/completions`]; }
function requestTest(profile, apiKey, endpoint) {
  return new Promise((resolve, reject) => { const body = JSON.stringify({ model: profile.model, messages: [{ role: 'user', content: 'Reply with OK.' }], max_tokens: 4, stream: false }); const started = Date.now(); const req = https.request(endpoint, { method: 'POST', timeout: 15000, headers: { Authorization: `Bearer ${apiKey}`, 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(body) } }, res => { let raw = ''; res.setEncoding('utf8'); res.on('data', chunk => { raw += chunk.slice(0, 200000); }); res.on('end', () => { if (res.statusCode < 200 || res.statusCode >= 300) return reject(Object.assign(new Error(`Provider returned HTTP ${res.statusCode}`), { code: 'AI_PROVIDER_HTTP_ERROR' })); let payload = {}; try { payload = JSON.parse(raw || '{}'); } catch {} resolve({ reachable: true, modelUsable: Boolean(payload.choices?.[0]), latencyMs: Date.now() - started, streaming: false }); }); }); req.on('timeout', () => req.destroy(new Error('Provider test timed out'))); req.on('error', reject); req.end(body); });
}
function createAIProviderRegistry() {
  return { getProvider: type => profiles.get(String(type)) || null, listProviders: () => [...profiles.values()], getCapabilities: type => profiles.get(String(type))?.capabilities || {}, register: input => { const profile = normalizeProfile(input); profiles.set(profile.type, profile); return profile; }, normalizeProfile, async testConnection(input) { const profile = normalizeProfile(input); const apiKey = String(input.apiKey || '').trim(); if (apiKey.length < 8) throw new Error('API Key is required for provider test'); let last; for (const endpoint of endpoints(profile)) { try { return await requestTest(profile, apiKey, endpoint); } catch (error) { last = error; if (!/HTTP 404|HTTP 405/.test(error.message)) break; } } throw last || new Error('Provider is unavailable'); }, chat: null, streamChat: null, normalizeError: error => ({ code: error?.code || 'AI_PROVIDER_ERROR', message: String(error?.message || 'Provider request failed') }) };
}
module.exports = { createAIProviderRegistry, normalizeProfile };
