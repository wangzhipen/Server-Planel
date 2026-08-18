(() => {
  const root = document.querySelector('#aiAssistant');
  if (!root) return;
  const input = root.querySelector('#aiInput');
  const send = root.querySelector('#btnAiSend');
  const messages = root.querySelector('[data-ai-messages]');
  const status = root.querySelector('[data-ai-provider-status]');
  const state = { provider: null, conversationId: '', sending: false };
  const hostId = () => document.querySelector('#globalHostSelector')?.value || '';
  const request = async (url, options = {}) => {
    const response = await fetch(url, { credentials: 'same-origin', ...options });
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(body.message || 'AI 请求失败');
    return body;
  };
  const append = (role, content) => {
    const item = document.createElement('p'); item.className = `ai-message ${role}`; item.textContent = content; messages.append(item); messages.scrollTop = messages.scrollHeight; return item;
  };
  const loadConversation = async (id, renderMessages = false) => {
    const body = await request(`/api/v4/ai/conversations/${encodeURIComponent(id)}`);
    state.conversationId = body.conversation?.ID || body.conversation?.id || id;
    if (renderMessages) {
      messages.textContent = '';
      for (const item of body.messages || []) append(item.Role || item.role, item.Content || item.content);
    }
    return (body.messages || []).map(item => ({ role: item.Role || item.role, content: item.Content || item.content }));
  };
  const restoreConversation = async () => {
    const currentHost = hostId();
    const body = await request('/api/v4/ai/conversations?limit=50');
    const conversations = body.conversations || [];
    const selected = conversations.find(item => (item.DefaultHostID || item.defaultHostId || '') === currentHost);
    if (selected) await loadConversation(selected.ID || selected.id, true);
  };
  const load = async () => {
    const body = await request('/api/v4/ai/providers'); state.provider = body.providers?.[0] || null;
    status.textContent = state.provider ? `${state.provider.name} / ${state.provider.model}` : '未配置 Provider';
    send.disabled = !state.provider;
    messages.textContent = ''; append('system', state.provider ? 'AI 已连接，可进行只读运维分析。' : '服务端尚未配置 AI Provider。');
    await restoreConversation();
  };
  const ensureConversation = async (title) => {
    if (state.conversationId) return;
    const body = await request('/api/v4/ai/conversations', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ title: title.trim().slice(0, 80) || '运维分析', hostId: hostId() }) });
    state.conversationId = body.conversation.id;
  };
  const consume = async response => {
    const reader = response.body.getReader(); const decoder = new TextDecoder(); let buffer = ''; let assistant = null;
    while (true) {
      const next = await reader.read(); if (next.done) break; buffer += decoder.decode(next.value, { stream: true });
      const records = buffer.split(/\r?\n\r?\n/); buffer = records.pop() || '';
      for (const record of records) { const line = record.split(/\r?\n/).find(item => item.startsWith('data:')); if (!line) continue; let event; try { event = JSON.parse(line.slice(5).trim()); } catch { continue; } if (event.type === 'error') throw new Error(event.message || 'AI 流式响应失败'); if (event.type === 'delta') { if (!assistant) assistant = append('assistant', ''); assistant.textContent += event.content || ''; } }
    }
    return assistant?.textContent || '';
  };
  const sendMessage = async () => {
    const content = input.value.trim(); if (!content || state.sending || !state.provider) return;
    state.sending = true; send.disabled = true; input.value = ''; append('user', content);
    try {
      await ensureConversation(content);
      const history = await loadConversation(state.conversationId);
      const messagesToSend = [...history, { role: 'user', content }].slice(-8);
      const response = await fetch('/api/v4/ai/chat', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' }, body: JSON.stringify({ providerId: state.provider.id, model: state.provider.model, conversationId: state.conversationId, hostId: hostId(), messages: messagesToSend, reasoning: false }) });
      if (!response.ok) { const body = await response.json().catch(() => ({})); throw new Error(body.message || 'AI 请求失败'); }
      await consume(response);
    } catch (error) { append('error', error.message); } finally { state.sending = false; send.disabled = !state.provider; }
  };
  send.addEventListener('click', sendMessage);
  input.addEventListener('keydown', event => { if (event.key === 'Enter' && !event.shiftKey) { event.preventDefault(); sendMessage(); } });
  root.querySelectorAll('[data-ai-suggestion]').forEach(button => button.addEventListener('click', () => { input.value = button.dataset.aiSuggestion === 'monitor' ? '请分析当前主机的监控趋势和风险。' : '请总结当前平台状态和异常。'; input.focus(); }));
  load().catch(error => { status.textContent = '不可用'; messages.textContent = ''; append('error', error.message); });
})();
