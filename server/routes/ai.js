/**
 * OpenAI compatible chat proxy. API keys are request-scoped and never persisted or logged.
 */
const https = require('https');
const { URL } = require('url');

const MAX_MESSAGE_COUNT = 12;
const MAX_MESSAGE_LENGTH = 4000;
const MAX_IMAGE_BYTES = 3 * 1024 * 1024;

function requestJson(url, options, body) {
  return new Promise((resolve, reject) => {
    const payload = JSON.stringify(body);
    const request = https.request(url, { ...options, method: 'POST', headers: { ...options.headers, 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(payload) }, timeout: 45000 }, response => {
      let raw = '';
      response.setEncoding('utf8');
      response.on('data', chunk => { raw += chunk; if (raw.length > 2 * 1024 * 1024) request.destroy(new Error('模型响应过大')); });
      response.on('end', () => resolve({ status: response.statusCode || 502, raw }));
    });
    request.on('timeout', () => request.destroy(new Error('模型请求超时')));
    request.on('error', reject);
    request.write(payload);
    request.end();
  });
}

function normalizeBaseUrl(value) {
  const url = new URL(String(value || ''));
  if (url.protocol !== 'https:') throw new Error('模型接口必须使用 HTTPS 地址');
  return url.toString().replace(/\/$/, '');
}

function normalizeMessages(messages) {
  if (!Array.isArray(messages)) return [];
  return messages.slice(-MAX_MESSAGE_COUNT).map(item => ({
    role: item?.role === 'assistant' ? 'assistant' : 'user',
    content: String(item?.content || '').slice(0, MAX_MESSAGE_LENGTH),
  })).filter(item => item.content);
}

function extractReply(payload) {
  const content = payload?.choices?.[0]?.message?.content;
  if (typeof content === 'string' && content.trim()) return content.trim();
  if (Array.isArray(content)) return content.map(part => part?.text || '').join('').trim();
  return '';
}

function normalizeImage(value) {
  if (typeof value !== 'string' || !value) return '';
  const match = value.match(/^data:(image\/(?:png|jpeg|webp|gif));base64,([A-Za-z0-9+/=]+)$/);
  if (!match) throw new Error('图片格式无效');
  if (Buffer.byteLength(match[2], 'base64') > MAX_IMAGE_BYTES) throw new Error('图片不能超过 3MB');
  return value;
}

function reasoningOptions(provider, enabled) {
  if (!enabled) return {};
  if (provider === 'qwen') return { enable_thinking: true };
  if (provider === 'glm') return { thinking: { type: 'enabled' } };
  return {};
}

module.exports = function createAiRouter() {
  return async (req, res) => {
    const { apiKey, baseUrl, model, messages, context, image, provider = '', reasoning = false } = req.body || {};
    if (typeof apiKey !== 'string' || apiKey.trim().length < 8) return res.status(400).json({ success: false, message: '请在设置中填写有效的 API Key' });
    if (typeof model !== 'string' || !model.trim() || model.length > 160) return res.status(400).json({ success: false, message: '模型名称无效' });
    const normalizedMessages = normalizeMessages(messages);
    if (!normalizedMessages.length) return res.status(400).json({ success: false, message: '请输入问题' });
    let normalizedImage = '';
    try { normalizedImage = normalizeImage(image); } catch (error) { return res.status(400).json({ success: false, message: error.message }); }
    let endpoint;
    try { endpoint = `${normalizeBaseUrl(baseUrl)}/chat/completions`; }
    catch (error) { return res.status(400).json({ success: false, message: error.message }); }

    const system = [
      '你是服务器管理面板内的 AI 助手。只依据提供的系统上下文回答，给出简洁、可执行的中文建议。',
      '你不能执行命令、删除文件、修改 SSH 配置或调用面板功能；对有风险的操作必须提示用户确认。',
      reasoning ? '请在内部充分分析后，再给出结论、依据和下一步建议；不要展示冗长的内部推理过程。' : '',
      `系统上下文：${JSON.stringify(context || {}).slice(0, 6000)}`,
    ].join('\n');
    try {
      const upstreamMessages = [{ role: 'system', content: system }, ...normalizedMessages];
      if (normalizedImage) {
        const lastUserIndex = upstreamMessages.map(message => message.role).lastIndexOf('user');
        if (lastUserIndex >= 0) upstreamMessages[lastUserIndex] = { ...upstreamMessages[lastUserIndex], content: [{ type: 'text', text: upstreamMessages[lastUserIndex].content }, { type: 'image_url', image_url: { url: normalizedImage } }] };
      }
      const upstream = await requestJson(endpoint, { headers: { Authorization: `Bearer ${apiKey.trim()}` } }, { model: model.trim(), messages: upstreamMessages, temperature: 0.3, max_tokens: 900, ...reasoningOptions(String(provider), Boolean(reasoning)) });
      let payload;
      try { payload = JSON.parse(upstream.raw || '{}'); } catch { payload = {}; }
      if (upstream.status < 200 || upstream.status >= 300) return res.status(502).json({ success: false, message: payload?.error?.message || `模型服务请求失败 (${upstream.status})` });
      const reply = extractReply(payload);
      if (!reply) return res.status(502).json({ success: false, message: '模型未返回可用内容' });
      res.json({ success: true, reply });
    } catch (error) { res.status(502).json({ success: false, message: error.message || '模型服务不可用' }); }
  };
};
