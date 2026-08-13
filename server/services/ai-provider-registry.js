'use strict';

/** Provider profile registry with OpenAI-compatible capability and connection testing. */
const https = require('node:https');
const { URL } = require('node:url');
const createAiStreamRouter = require('../routes/ai-stream');
const { verifiedLookup } = createAiStreamRouter._test;
const profiles = new Map();
function normalizeProfile(input = {}) {
  const baseUrl = new URL(String(input.baseUrl || '')); if (baseUrl.protocol !== 'https:' || baseUrl.username || baseUrl.password || baseUrl.search || baseUrl.hash) throw new Error('Provider endpoint must be a clean HTTPS URL');
  const hostname = baseUrl.hostname.replace(/^\[|\]$/g, '').toLowerCase();
  if (hostname === 'localhost' || hostname === '::1' || /^127\./.test(hostname) || /^10\./.test(hostname) || /^192\.168\./.test(hostname) || /^172\.(1[6-9]|2\d|3[01])\./.test(hostname)) throw new Error('Provider endpoint cannot target a private or loopback address');
  const model = String(input.model || '').trim(); if (!model || model.length > 160) throw new Error('Provider model is invalid');
  return { type: String(input.type || 'openai-compatible').slice(0, 64), name: String(input.name || input.type || 'OpenAI-compatible').slice(0, 120), baseUrl: baseUrl.toString().replace(/\/$/, ''), model, capabilities: { streaming: input.streaming !== false, vision: Boolean(input.vision), reasoning: input.reasoning !== false } };
}
function providerEndpoints(profile) { const root = profile.baseUrl; return root.endsWith('/v1') ? [`${root}/chat/completions`] : [`${root}/v1/chat/completions`, `${root}/chat/completions`]; }
function providerDetail(raw) { try { const value = JSON.parse(raw || '{}'); return String(value.error?.message || value.message || '').slice(0, 300); } catch { return ''; } }
function requestTest(profile, apiKey, endpoint, lookup) {
  return new Promise((resolve, reject) => { const body = JSON.stringify({ model: profile.model, messages: [{ role: 'user', content: 'Reply with OK.' }], max_tokens: 4, stream: false }); const started = Date.now(); const req = https.request(endpoint, { method: 'POST', timeout: 15000, lookup, headers: { Authorization: `Bearer ${apiKey}`, 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(body) } }, res => { let raw = ''; res.setEncoding('utf8'); res.on('data', chunk => { if (raw.length < 200000) raw += chunk.slice(0, 200000 - raw.length); }); res.on('end', () => { const status = Number(res.statusCode) || 0; const detail = providerDetail(raw); if (status < 200 || status >= 300) { const code = status === 401 || status === 403 ? 'AI_PROVIDER_AUTH_FAILED' : status === 404 && /model/i.test(detail) ? 'AI_PROVIDER_MODEL_NOT_FOUND' : status >= 500 ? 'AI_PROVIDER_UPSTREAM_FAILED' : 'AI_PROVIDER_HTTP_ERROR'; return reject(Object.assign(new Error(status === 401 || status === 403 ? `API Key 鉴权失败 (HTTP ${status})` : status >= 500 ? `模型服务暂时不可用 (HTTP ${status})${detail ? `：${detail}` : ''}` : `模型服务拒绝请求 (HTTP ${status})${detail ? `：${detail}` : ''}`), { code, httpStatus: status })); } let payload = {}; try { payload = JSON.parse(raw || '{}'); } catch {} resolve({ reachable: true, modelUsable: Boolean(payload.choices?.[0]), latencyMs: Date.now() - started, streaming: false, httpStatus: status, providerResponse: String(payload.choices?.[0]?.message?.content || 'OK').slice(0, 120) }); }); }); req.on('timeout', () => req.destroy(Object.assign(new Error('模型服务连接超时，请稍后重试'), { code: 'AI_PROVIDER_TIMEOUT' }))); req.on('error', reject); req.end(body); });
}
function createAIProviderRegistry({ resolveLookup = verifiedLookup, request = requestTest } = {}) {
  return { getProvider: type => profiles.get(String(type)) || null, listProviders: () => [...profiles.values()], getCapabilities: type => profiles.get(String(type))?.capabilities || {}, register: input => { const profile = normalizeProfile(input); profiles.set(profile.type, profile); return profile; }, normalizeProfile, async testConnection(input) { const profile = normalizeProfile(input); const apiKey = String(input.apiKey || '').trim(); if (apiKey.length < 8) throw Object.assign(new Error('请输入 API Key 后再测试'), { code: 'AI_PROVIDER_KEY_REQUIRED' }); const lookup = await resolveLookup(profile.baseUrl); let last; for (const [index, endpoint] of providerEndpoints(profile).entries()) { try { return await request(profile, apiKey, endpoint, lookup); } catch (error) { last = error; if (index + 1 >= providerEndpoints(profile).length || ![404, 405].includes(Number(error.httpStatus))) break; } } throw last || new Error('模型服务不可用'); }, chat: null, streamChat: null, normalizeError: error => ({ code: error?.code || 'AI_PROVIDER_ERROR', message: String(error?.message || 'Provider request failed') }) };
}
module.exports = { createAIProviderRegistry, normalizeProfile, providerEndpoints };
