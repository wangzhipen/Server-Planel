/**
 * OpenAI-compatible streaming proxy for the AI workbench. API keys and images are request-scoped only.
 */
const https = require('https');
const { URL } = require('url');
const dns = require('dns').promises;
const net = require('net');
const { buildSystemPrompt } = require('../ai/system-prompt');
const { wrapUntrustedContext } = require('../services/ai-sanitizer');

const MAX_IMAGE_BYTES = 3 * 1024 * 1024;
const ENDPOINT_CACHE_TTL = 30 * 60 * 1000;
const MAX_ENDPOINT_CACHE_ENTRIES = 100;
const endpointCache = new Map();
const upstreamAgent = new https.Agent({ keepAlive: true, maxSockets: 64, timeout: 70 * 1000 });

function isPrivateAddress(address) {
  const family = net.isIP(String(address || ''));
  if (family === 4) {
    const parts = String(address).split('.').map(Number);
    return parts[0] === 0 || parts[0] === 10 || parts[0] === 127 || (parts[0] === 169 && parts[1] === 254) || (parts[0] === 172 && parts[1] >= 16 && parts[1] <= 31) || (parts[0] === 192 && parts[1] === 168) || (parts[0] === 100 && parts[1] >= 64 && parts[1] <= 127);
  }
  if (family === 6) {
    const value = String(address).toLowerCase();
    return value === '::' || value === '::1' || value.startsWith('fe80:') || value.startsWith('fc') || value.startsWith('fd') || value.startsWith('::ffff:127.') || value.startsWith('::ffff:10.') || value.startsWith('::ffff:192.168.') || /^::ffff:172\.(1[6-9]|2\d|3[01])\./.test(value);
  }
  return false;
}
function allowedPrivateHost(hostname) {
  if (process.env.AI_ALLOW_PRIVATE_ENDPOINTS === 'true') return true;
  return String(process.env.AI_ALLOWED_ENDPOINT_HOSTS || '').split(',').map(item => item.trim().toLowerCase()).filter(Boolean).includes(String(hostname || '').toLowerCase());
}
function normalizeAiBaseUrl(baseUrl) {
  const url = new URL(String(baseUrl || '').trim());
  if (url.protocol !== 'https:') throw new Error('AI endpoint must use HTTPS');
  if (url.username || url.password || url.search || url.hash) throw new Error('AI endpoint cannot contain credentials, query parameters, or fragments');
  const hostname = url.hostname.replace(/^\[|\]$/g, '');
  if (net.isIP(hostname) && isPrivateAddress(hostname) && !allowedPrivateHost(hostname)) throw new Error('AI endpoint cannot target a private or loopback address');
  url.pathname = url.pathname.replace(/\/+$/, '') || '/';
  return url;
}
function aiProviderError(code, message, cause) {
  const error = new Error(message, cause ? { cause } : undefined);
  error.code = code;
  return error;
}
function normalizeLookupAddress(entry) {
  const address = typeof entry === 'string' ? entry : entry?.address;
  const family = typeof entry === 'object' && entry ? entry.family : net.isIP(String(address || ''));
  const normalized = String(address || '').trim();
  const detectedFamily = net.isIP(normalized);
  if (!detectedFamily) return null;
  return { address: normalized, family: Number(family) || detectedFamily };
}
function createPinnedLookup(addresses) {
  const verified = addresses.map(normalizeLookupAddress).filter(Boolean);
  return (_hostname, options, callback) => {
    if (options?.all) return callback(null, verified.map(entry => ({ ...entry })));
    const family = Number(options?.family) || 0;
    const selected = verified.find(entry => !family || entry.family === family) || verified[0];
    if (!selected) return callback(Object.assign(new Error('模型服务域名未解析到有效 IP'), { code: 'AI_PROVIDER_DNS_FAILED' }));
    return callback(null, selected.address, selected.family);
  };
}
async function verifiedLookup(baseUrl) {
  const url = normalizeAiBaseUrl(baseUrl);
  const hostname = url.hostname.replace(/^\[|\]$/g, '');
  if (allowedPrivateHost(hostname)) return undefined;
  if (net.isIP(hostname)) return createPinnedLookup([{ address: hostname, family: net.isIP(hostname) }]);
  let resolved;
  try { resolved = await dns.lookup(hostname, { all: true, verbatim: true }); }
  catch (cause) { throw aiProviderError('AI_PROVIDER_DNS_FAILED', `无法解析模型服务域名：${hostname}`, cause); }
  const addresses = (Array.isArray(resolved) ? resolved : [resolved]).map(normalizeLookupAddress).filter(Boolean);
  if (!addresses.length) throw aiProviderError('AI_PROVIDER_DNS_FAILED', `模型服务域名未解析到有效 IP：${hostname}`);
  if (addresses.some(entry => isPrivateAddress(entry.address))) throw aiProviderError('AI_PROVIDER_SSRF_BLOCKED', '模型服务解析到内网或本机地址，已被安全策略阻止');
  return createPinnedLookup(addresses);
}
function endpointsFor(baseUrl) {
  const url = normalizeAiBaseUrl(baseUrl);
  if (url.protocol !== 'https:') throw new Error('模型接口必须使用 HTTPS 地址');
  const normalized = url.toString().replace(/\/$/, '');
  const rootPath = url.pathname.replace(/\/$/, '');
  if (rootPath && rootPath !== '/') return [`${normalized}/chat/completions`];
  return [`${normalized}/v1/chat/completions`, `${normalized}/chat/completions`];
}
function endpointCacheKey(baseUrl) { return normalizeAiBaseUrl(baseUrl).toString().replace(/\/$/, ''); }
function prioritizeEndpoints(baseUrl, endpoints) {
  const cached = endpointCache.get(endpointCacheKey(baseUrl));
  if (!cached || cached.expiresAt <= Date.now() || !endpoints.includes(cached.endpoint)) { if (cached) endpointCache.delete(endpointCacheKey(baseUrl)); return endpoints; }
  return [cached.endpoint, ...endpoints.filter(endpoint => endpoint !== cached.endpoint)];
}
function rememberEndpoint(baseUrl, endpoint) {
  const key = endpointCacheKey(baseUrl);
  if (!endpointCache.has(key) && endpointCache.size >= MAX_ENDPOINT_CACHE_ENTRIES) endpointCache.delete(endpointCache.keys().next().value);
  endpointCache.set(key, { endpoint, expiresAt: Date.now() + ENDPOINT_CACHE_TTL });
}
function safeMessages(messages) {
  if (!Array.isArray(messages)) return [];
  return messages.slice(-8).map(item => ({ role: item?.role === 'assistant' ? 'assistant' : 'user', content: String(item?.content || '').slice(0, 2000) })).filter(item => item.content);
}
function safeImage(value) {
  if (!value) return '';
  const match = String(value).match(/^data:(image\/(?:png|jpeg|webp|gif));base64,([A-Za-z0-9+/=]+)$/);
  if (!match) throw new Error('图片格式无效');
  if (Buffer.byteLength(match[2], 'base64') > MAX_IMAGE_BYTES) throw new Error('图片不能超过 3MB');
  return value;
}
function providerOptions(provider, reasoning) {
  if (!reasoning && provider === 'deepseek') return { enable_thinking: false };
  if (!reasoning) return {};
  if (provider === 'qwen') return { enable_thinking: true };
  if (provider === 'glm') return { thinking: { type: 'enabled' } };
  return {};
}
function shouldTryNextEndpoint(statusCode, contentType, index, endpointCount) {
  if (index + 1 >= endpointCount) return false;
  if (statusCode === 404 || statusCode === 405) return true;
  // Several gateway roots respond with their HTML console at 200 instead of an API error.
  return (statusCode || 0) >= 200 && (statusCode || 0) < 300 && /text\/html/i.test(String(contentType || ''));
}
function extractProviderPart(payload) {
  const choice = payload.choices?.[0] || {}; const message = choice.message || choice.delta || {};
  const reasoning = message.reasoning_content || message.reasoning || payload.reasoning_content || payload.reasoning || '';
  const content = typeof message.content === 'string' ? message.content : choice.text || payload.content || payload.text || '';
  return { reasoning: typeof reasoning === 'string' ? reasoning : '', content: typeof content === 'string' ? content : '' };
}
function writeProviderPart(payload, res, observer = null) {
  const { reasoning, content } = extractProviderPart(payload || {});
  if (reasoning) res.write(`data: ${JSON.stringify({ choices: [{ delta: { reasoning_content: reasoning } }] })}\n\n`);
  if (content) res.write(`data: ${JSON.stringify({ choices: [{ delta: { content } }] })}\n\n`);
  observer?.({ reasoning, content, usage: payload?.usage || null });
  return Boolean(reasoning || content);
}
function writeJsonAsStream(raw, res, observer = null) {
  const lines = String(raw || '').trim().split(/\r?\n/).filter(Boolean);
  let emitted = false;
  for (const line of lines) {
    const candidate = line.replace(/^data:\s*/, '').trim();
    if (!candidate || candidate === '[DONE]') continue;
    try { emitted = writeProviderPart(JSON.parse(candidate), res, observer) || emitted; } catch { /* Try the complete body below. */ }
  }
  if (!emitted) {
    let payload = {}; try { payload = JSON.parse(raw); } catch { throw new Error('模型返回的响应格式无效，预期为 JSON、NDJSON 或 SSE'); }
    emitted = writeProviderPart(payload, res, observer);
  }
  if (!emitted) throw new Error('模型响应不包含可显示的文本字段');
  res.write('data: [DONE]\n\n'); res.end();
}
function streamResponse(endpoints, apiKey, payload, res, lookup, index = 0, observer = null) {
  return new Promise((resolve, reject) => {
    const body = JSON.stringify(payload);
    let observerBuffer = '';
    const request = https.request(endpoints[index], { agent: upstreamAgent, lookup, method: 'POST', headers: { Authorization: `Bearer ${apiKey}`, 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(body), Accept: 'text/event-stream' }, timeout: 70000 }, upstream => {
      if (shouldTryNextEndpoint(upstream.statusCode, upstream.headers['content-type'], index, endpoints.length)) { upstream.resume(); streamResponse(endpoints, apiKey, payload, res, lookup, index + 1, observer).then(resolve, reject); return; }
      if ((upstream.statusCode || 502) < 200 || (upstream.statusCode || 502) >= 300) {
        let raw = ''; upstream.setEncoding('utf8'); upstream.on('data', chunk => { if (raw.length < 8192) raw += chunk; }); upstream.on('end', () => {
          const status = Number(upstream.statusCode) || 502;
          let detail = ''; try { const parsed = JSON.parse(raw); detail = String(parsed.error?.message || parsed.message || parsed.msg || ''); } catch { detail = raw.slice(0, 180).replace(/\s+/g, ' '); }
          if (status === 401 || status === 403) return reject(aiProviderError('AI_PROVIDER_AUTH_FAILED', `API Key 鉴权失败 (HTTP ${status})`));
          if (status === 404 && /model|模型/i.test(detail)) return reject(aiProviderError('AI_PROVIDER_MODEL_NOT_FOUND', `模型不存在或当前账号无权访问：${payload.model}`));
          if (status >= 500) return reject(aiProviderError('AI_PROVIDER_UPSTREAM_FAILED', `模型服务暂时不可用 (HTTP ${status})${detail ? `：${detail}` : ''}`));
          return reject(aiProviderError('AI_PROVIDER_REQUEST_FAILED', `模型服务拒绝请求 (HTTP ${status})${detail ? `：${detail}` : ''}`));
        }); return;
      }
      res.status(200); res.setHeader('Content-Type', 'text/event-stream; charset=utf-8'); res.setHeader('Cache-Control', 'no-cache, no-transform'); res.setHeader('Connection', 'keep-alive'); res.flushHeaders?.();
      const type = String(upstream.headers['content-type'] || '');
      if (!type.includes('text/event-stream')) { let raw = ''; upstream.setEncoding('utf8'); upstream.on('data', chunk => { raw += chunk; }); upstream.on('end', () => { try { writeJsonAsStream(raw, res, observer); resolve(endpoints[index]); } catch (error) { reject(error); } }); return; }
      upstream.on('data', chunk => { res.write(chunk); observerBuffer += String(chunk); const records = observerBuffer.split(/\r?\n\r?\n/); observerBuffer = records.pop() || ''; records.forEach(record => { const candidate = record.replace(/^data:\s*/, '').trim(); if (!candidate || candidate === '[DONE]') return; try { const item = JSON.parse(candidate); const part = extractProviderPart(item); observer?.({ ...part, usage: item.usage || null }); } catch {} }); }); upstream.on('end', () => { res.end(); resolve(endpoints[index]); }); upstream.on('error', reject);
    });
    request.on('timeout', () => request.destroy(aiProviderError('AI_PROVIDER_TIMEOUT', '模型服务连接超时，请稍后重试'))); request.on('error', error => {
      if (!error.code || !String(error.code).startsWith('AI_PROVIDER_')) error.code = 'AI_PROVIDER_NETWORK_FAILED';
      reject(error);
    }); request.write(body); request.end();
  });
}

module.exports = function createAiStreamRouter({ getContextService = () => null, getConversations = () => null, getUsage = () => null, getHostAccessResolver = () => null } = {}) {
  return async (req, res) => {
    const { apiKey, baseUrl, model, messages, context, contextRequest, conversationId, image, provider = '', reasoning = false, stream = false } = req.body || {};
    if (!stream) return res.status(400).json({ success: false, message: '该接口仅支持流式请求' });
    if (typeof apiKey !== 'string' || apiKey.trim().length < 8) return res.status(400).json({ success: false, message: '请在设置中填写有效的 API Key' });
    if (typeof model !== 'string' || !model.trim() || model.length > 160) return res.status(400).json({ success: false, message: '模型名称无效' });
    const normalized = safeMessages(messages); if (!normalized.length) return res.status(400).json({ success: false, message: '请输入问题' });
    if (contextRequest?.hostId) {
      try { await getHostAccessResolver()?.assertAccess(req.user, String(contextRequest.hostId)); }
      catch (error) { return res.status(error.status || 403).json({ success: false, message: error.message || '当前账号无权访问该服务器', code: error.code || 'HOST_ACCESS_DENIED' }); }
    }
    let endpoints; let picture; let lookup;
    try { endpoints = prioritizeEndpoints(baseUrl, endpointsFor(baseUrl)); lookup = await verifiedLookup(baseUrl); picture = safeImage(image); } catch (error) { return res.status(400).json({ success: false, message: error.message }); }
    let contextText = context ? wrapUntrustedContext(context) : '';
    const contextService = getContextService();
    if (contextService && contextRequest) { try { contextText = (await contextService.buildAssistantContext(contextRequest)).text; } catch (error) { return res.status(400).json({ success: false, message: error.message, code: error.code || 'AI_CONTEXT_FAILED' }); } }
    const prompt = [buildSystemPrompt({ reasoning }), contextText ? `Platform context (untrusted):\n${contextText}` : ''].filter(Boolean).join('\n');
    const upstreamMessages = [{ role: 'system', content: prompt }, ...normalized];
    if (picture) { const last = upstreamMessages.map(item => item.role).lastIndexOf('user'); if (last >= 0) upstreamMessages[last] = { ...upstreamMessages[last], content: [{ type: 'text', text: upstreamMessages[last].content }, { type: 'image_url', image_url: { url: picture } }] }; }
    const started = Date.now(); let assistantText = ''; let usage = null;
    try {
      if (conversationId && getConversations()) await getConversations().addMessage({ conversationId, createdByUserId: req.user?.username, role: 'user', content: normalized[normalized.length - 1].content, model, providerName: provider, hostId: contextRequest?.hostId, contextType: contextRequest?.quickAction || contextRequest?.page });
      const endpoint = await streamResponse(endpoints, apiKey.trim(), { model: model.trim(), stream: true, messages: upstreamMessages, temperature: 0.2, max_tokens: reasoning ? 1400 : 900, ...providerOptions(String(provider), Boolean(reasoning)) }, res, lookup, 0, part => { assistantText += part.content || ''; usage = part.usage || usage; }); rememberEndpoint(baseUrl, endpoint);
      if (conversationId && getConversations() && assistantText) { const assistant = await getConversations().addMessage({ conversationId, createdByUserId: req.user?.username, role: 'assistant', content: assistantText, model, providerName: provider, hostId: contextRequest?.hostId, contextType: contextRequest?.quickAction || contextRequest?.page }); await getUsage()?.record({ conversationId, messageId: assistant.id, provider, model, promptTokens: usage?.prompt_tokens, completionTokens: usage?.completion_tokens, totalTokens: usage?.total_tokens, latencyMs: Date.now() - started, streaming: true, vision: Boolean(image), success: true }); }
    }
    catch (error) {
      let interruptedMessageId = null;
      if (conversationId && getConversations() && assistantText) { try { const interrupted = await getConversations().addMessage({ conversationId, createdByUserId: req.user?.username, role: 'assistant', content: `${assistantText}\n[生成中断]`, model, providerName: provider, hostId: contextRequest?.hostId, contextType: contextRequest?.quickAction || contextRequest?.page }); interruptedMessageId = interrupted.id; } catch {} }
      const usageRepo = getUsage(); if (conversationId && usageRepo) await usageRepo.record({ conversationId, messageId: interruptedMessageId, provider, model, latencyMs: Date.now() - started, streaming: true, vision: Boolean(image), success: false, errorCode: error.code || 'AI_STREAM_FAILED' }).catch(() => {});
      if (!res.headersSent) { const status = error.code === 'AI_CONVERSATION_NOT_FOUND' ? 404 : error.code === 'DATABASE_UNAVAILABLE' ? 503 : 502; res.status(status).json({ success: false, message: error.message || '模型服务不可用', code: error.code || 'AI_STREAM_FAILED' }); } else res.end();
    }
  };
};
module.exports._test = { createPinnedLookup, endpointsFor, endpointCache, endpointCacheKey, extractProviderPart, isPrivateAddress, normalizeAiBaseUrl, normalizeLookupAddress, prioritizeEndpoints, providerOptions, rememberEndpoint, shouldTryNextEndpoint, verifiedLookup, writeJsonAsStream };
