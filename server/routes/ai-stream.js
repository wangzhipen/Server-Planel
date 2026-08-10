/**
 * OpenAI-compatible streaming proxy for the AI workbench. API keys and images are request-scoped only.
 */
const https = require('https');
const { URL } = require('url');

const MAX_IMAGE_BYTES = 3 * 1024 * 1024;

function endpointFor(baseUrl) {
  const url = new URL(String(baseUrl || ''));
  if (url.protocol !== 'https:') throw new Error('模型接口必须使用 HTTPS 地址');
  return `${url.toString().replace(/\/$/, '')}/chat/completions`;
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
function providerOptions(provider, reasoning) {
  if (!reasoning) return {};
  if (provider === 'qwen') return { enable_thinking: true };
  if (provider === 'glm') return { thinking: { type: 'enabled' } };
  return {};
}
function streamResponse(endpoint, apiKey, payload, res) {
  return new Promise((resolve, reject) => {
    const body = JSON.stringify(payload);
    const request = https.request(endpoint, { method: 'POST', headers: { Authorization: `Bearer ${apiKey}`, 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(body), Accept: 'text/event-stream' }, timeout: 70000 }, upstream => {
      if ((upstream.statusCode || 502) < 200 || (upstream.statusCode || 502) >= 300) {
        let raw = ''; upstream.setEncoding('utf8'); upstream.on('data', chunk => { raw += chunk; }); upstream.on('end', () => { try { reject(new Error(JSON.parse(raw).error?.message || `模型服务请求失败 (${upstream.statusCode})`)); } catch { reject(new Error(`模型服务请求失败 (${upstream.statusCode})`)); } }); return;
      }
      res.status(200); res.setHeader('Content-Type', 'text/event-stream; charset=utf-8'); res.setHeader('Cache-Control', 'no-cache, no-transform'); res.setHeader('Connection', 'keep-alive'); res.flushHeaders?.();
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
    let endpoint; let picture;
    try { endpoint = endpointFor(baseUrl); picture = safeImage(image); } catch (error) { return res.status(400).json({ success: false, message: error.message }); }
    const prompt = ['你是服务器管理面板内的 AI 助手。根据给定状态提供简洁、可执行的中文建议。', '你不能执行命令、删除文件、修改配置或调用面板功能；高风险建议必须要求用户确认。', reasoning ? '请进行充分分析，但不要输出内部推理过程；仅展示结论、依据和建议。' : '', `系统上下文：${JSON.stringify(context || {}).slice(0, 6000)}`].join('\n');
    const upstreamMessages = [{ role: 'system', content: prompt }, ...normalized];
    if (picture) { const last = upstreamMessages.map(item => item.role).lastIndexOf('user'); if (last >= 0) upstreamMessages[last] = { ...upstreamMessages[last], content: [{ type: 'text', text: upstreamMessages[last].content }, { type: 'image_url', image_url: { url: picture } }] }; }
    try { await streamResponse(endpoint, apiKey.trim(), { model: model.trim(), stream: true, messages: upstreamMessages, temperature: 0.3, max_tokens: 1400, ...providerOptions(String(provider), Boolean(reasoning)) }, res); }
    catch (error) { if (!res.headersSent) res.status(502).json({ success: false, message: error.message || '模型服务不可用' }); else res.end(); }
  };
};
