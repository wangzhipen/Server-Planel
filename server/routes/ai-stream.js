/**
 * OpenAI-compatible streaming proxy for the AI workbench. API keys and images are request-scoped only.
 */
const https = require('https');
const { URL } = require('url');

const MAX_IMAGE_BYTES = 3 * 1024 * 1024;

function endpointsFor(baseUrl) {
  const url = new URL(String(baseUrl || ''));
  if (url.protocol !== 'https:') throw new Error('模型接口必须使用 HTTPS 地址');
  const normalized = url.toString().replace(/\/$/, '');
  const rootPath = url.pathname.replace(/\/$/, '');
  if (rootPath && rootPath !== '/') return [`${normalized}/chat/completions`];
  // YunZhiyuan serves its web console at the root /chat/completions path.
  if (url.hostname === 'api.yunzhiyuan.net') return [`${normalized}/v1/chat/completions`, `${normalized}/chat/completions`];
  return [`${normalized}/chat/completions`, `${normalized}/v1/chat/completions`];
}
function safeMessages(messages) {
  if (!Array.isArray(messages)) return [];
  return messages.slice(-12).map(item => ({ role: item?.role === 'assistant' ? 'assistant' : 'user', content: String(item?.content || '').slice(0, 4000) })).filter(item => item.content);
}
function safeImage(value) {
  if (!value) return '';
  const match = String(value).match(/^data:(image\/(?:png|jpeg|webp|gif));base64,([A-Za-z0-9+/=]+)$/);
  if (!match) throw new Error('图片格式无效');
  if (Buffer.byteLength(match[2], 'base64') > MAX_IMAGE_BYTES) throw new Error('图片不能超过 3MB');
  return value;
}
function providerOptions(provider, reasoning, baseUrl) {
  // This gateway otherwise emits hidden reasoning tokens before user-visible content.
  if (!reasoning && new URL(String(baseUrl || '')).hostname === 'api.yunzhiyuan.net') return { enable_thinking: false };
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
function writeProviderPart(payload, res) {
  const { reasoning, content } = extractProviderPart(payload || {});
  if (reasoning) res.write(`data: ${JSON.stringify({ choices: [{ delta: { reasoning_content: reasoning } }] })}\n\n`);
  if (content) res.write(`data: ${JSON.stringify({ choices: [{ delta: { content } }] })}\n\n`);
  return Boolean(reasoning || content);
}
function writeJsonAsStream(raw, res) {
  const lines = String(raw || '').trim().split(/\r?\n/).filter(Boolean);
  let emitted = false;
  for (const line of lines) {
    const candidate = line.replace(/^data:\s*/, '').trim();
    if (!candidate || candidate === '[DONE]') continue;
    try { emitted = writeProviderPart(JSON.parse(candidate), res) || emitted; } catch { /* Try the complete body below. */ }
  }
  if (!emitted) {
    let payload = {}; try { payload = JSON.parse(raw); } catch { throw new Error('模型返回的响应格式无效，预期为 JSON、NDJSON 或 SSE'); }
    emitted = writeProviderPart(payload, res);
  }
  if (!emitted) throw new Error('模型响应不包含可显示的文本字段');
  res.write('data: [DONE]\n\n'); res.end();
}
function streamResponse(endpoints, apiKey, payload, res, index = 0) {
  return new Promise((resolve, reject) => {
    const body = JSON.stringify(payload);
    const request = https.request(endpoints[index], { method: 'POST', headers: { Authorization: `Bearer ${apiKey}`, 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(body), Accept: 'text/event-stream' }, timeout: 70000 }, upstream => {
      if (shouldTryNextEndpoint(upstream.statusCode, upstream.headers['content-type'], index, endpoints.length)) { upstream.resume(); streamResponse(endpoints, apiKey, payload, res, index + 1).then(resolve, reject); return; }
      if ((upstream.statusCode || 502) < 200 || (upstream.statusCode || 502) >= 300) {
        let raw = ''; upstream.setEncoding('utf8'); upstream.on('data', chunk => { raw += chunk; }); upstream.on('end', () => { try { const body = JSON.parse(raw); reject(new Error(body.error?.message || body.message || body.msg || `模型服务请求失败 (HTTP ${upstream.statusCode})`)); } catch { reject(new Error(`模型服务请求失败 (HTTP ${upstream.statusCode})：${raw.slice(0, 180).replace(/\s+/g, ' ') || '上游未返回详情'}`)); } }); return;
      }
      res.status(200); res.setHeader('Content-Type', 'text/event-stream; charset=utf-8'); res.setHeader('Cache-Control', 'no-cache, no-transform'); res.setHeader('Connection', 'keep-alive'); res.flushHeaders?.();
      const type = String(upstream.headers['content-type'] || '');
      if (!type.includes('text/event-stream')) { let raw = ''; upstream.setEncoding('utf8'); upstream.on('data', chunk => { raw += chunk; }); upstream.on('end', () => { try { writeJsonAsStream(raw, res); resolve(); } catch (error) { reject(error); } }); return; }
      upstream.on('data', chunk => res.write(chunk)); upstream.on('end', () => { res.end(); resolve(); }); upstream.on('error', reject);
    });
    request.on('timeout', () => request.destroy(new Error('模型请求超时'))); request.on('error', reject); request.write(body); request.end();
  });
}

module.exports = function createAiStreamRouter() {
  return async (req, res) => {
    const { apiKey, baseUrl, model, messages, context, image, provider = '', reasoning = false, stream = false } = req.body || {};
    if (!stream) return res.status(400).json({ success: false, message: '该接口仅支持流式请求' });
    if (typeof apiKey !== 'string' || apiKey.trim().length < 8) return res.status(400).json({ success: false, message: '请在设置中填写有效的 API Key' });
    if (typeof model !== 'string' || !model.trim() || model.length > 160) return res.status(400).json({ success: false, message: '模型名称无效' });
    const normalized = safeMessages(messages); if (!normalized.length) return res.status(400).json({ success: false, message: '请输入问题' });
    let endpoints; let picture;
    try { endpoints = endpointsFor(baseUrl); picture = safeImage(image); } catch (error) { return res.status(400).json({ success: false, message: error.message }); }
    const prompt = ['你是服务器管理面板内的 AI 助手。根据给定状态提供简洁、可执行的中文建议。', '你不能执行命令、删除文件、修改配置或调用面板功能；高风险建议必须要求用户确认。', reasoning ? '请进行充分分析，但不要输出内部推理过程；仅展示结论、依据和建议。' : '', `系统上下文：${JSON.stringify(context || {}).slice(0, 6000)}`].join('\n');
    const upstreamMessages = [{ role: 'system', content: prompt }, ...normalized];
    if (picture) { const last = upstreamMessages.map(item => item.role).lastIndexOf('user'); if (last >= 0) upstreamMessages[last] = { ...upstreamMessages[last], content: [{ type: 'text', text: upstreamMessages[last].content }, { type: 'image_url', image_url: { url: picture } }] }; }
    try { await streamResponse(endpoints, apiKey.trim(), { model: model.trim(), stream: true, messages: upstreamMessages, temperature: 0.3, max_tokens: 1400, ...providerOptions(String(provider), Boolean(reasoning), baseUrl) }, res); }
    catch (error) { if (!res.headersSent) res.status(502).json({ success: false, message: error.message || '模型服务不可用' }); else res.end(); }
  };
};
module.exports._test = { endpointsFor, extractProviderPart, providerOptions, shouldTryNextEndpoint, writeJsonAsStream };
