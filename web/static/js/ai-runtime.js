// AI assistant runtime bound to the production shell aside (#aiAssistant).
// All controls mirror the original index.html AI workbench markup.
(() => {
  const root = document.querySelector('#aiAssistant');
  if (!root) return;
  const $ = (selector) => root.querySelector(selector);
  const input = $('#aiInput');
  const send = $('#btnSendAi');
  const messages = $('[data-ai-messages]');
  const status = $('[data-ai-provider-status]');
  const reasoningBtn = $('#btnAiReasoning');
  const clearBtn = $('#btnClearAi');
  const modelSelect = $('#aiQuickModel');
  const newBtn = $('#btnAiNewConversation');
  const convSelect = $('#aiConversationSelect');
  const renameBtn = $('#btnAiRenameConversation');
  const deleteBtn = $('#btnAiDeleteConversation');
  const usage = $('#aiUsageSummary');
  const contextSummary = $('#aiContextSummary');
  const contextPreview = $('#btnAiContextPreview');
  const mcpToolsStatus = $('#aiMcpToolsStatus');
  const state = { providers: [], provider: null, conversationId: '', sending: false, reasoning: false, mcpTools: [] };

  const escapeHtml = (value) => String(value ?? '').replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
  const request = async (url, options = {}) => {
    const response = await serverPanelApi.fetch(url, { credentials: 'same-origin', ...options });
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(body.message || 'AI 请求失败');
    return body;
  };
  const append = (role, content) => {
    if (!messages) return null;
    const labels = { user: '我', assistant: 'AI 助手', system: '系统', error: '错误' };
    const item = document.createElement('div');
    item.className = `ai-message ${role}`;
    const meta = document.createElement('span');
    meta.textContent = labels[role] || role;
    const bubble = document.createElement('p');
    bubble.textContent = content;
    item.append(meta, bubble);
    messages.append(item);
    messages.scrollTop = messages.scrollHeight;
    return bubble;
  };
  const hostId = () => document.querySelector('#globalHostSelector')?.value || '';
  const selectedProvider = () => state.providers.find((p) => p.id === modelSelect?.value) || state.provider;

  const loadUsage = async () => {
    if (!usage) return;
    try {
      const body = await request('/api/v4/ai/usage/summary');
      usage.textContent = `今日 ${body.summary?.Requests ?? 0} 次`;
    } catch (_) { usage.textContent = '今日 0 次'; }
  };
  const loadConversations = async (selectId) => {
    if (!convSelect) return;
    try {
      const body = await request('/api/v4/ai/conversations?limit=50');
      const items = body.conversations || [];
      convSelect.innerHTML = '<option value="">临时对话</option>' + items.map((item) => {
        const id = item.ID || item.id;
        const title = item.Title || item.title || '未命名对话';
        return `<option value="${escapeHtml(id)}">${escapeHtml(title)}</option>`;
      }).join('');
      if (selectId) convSelect.value = selectId;
    } catch (_) { /* conversation list is optional */ }
  };
  const loadConversation = async (id, renderMessages) => {
    const body = await request(`/api/v4/ai/conversations/${encodeURIComponent(id)}`);
    state.conversationId = body.conversation?.ID || body.conversation?.id || id;
    if (renderMessages && messages) {
      messages.textContent = '';
      for (const item of body.messages || []) append(item.Role || item.role, item.Content || item.content);
    }
    return (body.messages || []).map((item) => ({ role: item.Role || item.role, content: item.Content || item.content }));
  };
  const load = async () => {
    try {
      const body = await request('/api/v4/ai/providers');
      state.providers = body.providers || [];
      state.provider = state.providers[0] || null;
      if (modelSelect) {
        modelSelect.innerHTML = state.providers.map((p) => `<option value="${escapeHtml(p.id)}">${escapeHtml(p.model || p.name || p.id)}</option>`).join('');
        modelSelect.disabled = state.providers.length === 0;
      }
      if (status) status.textContent = state.provider ? `${state.provider.name} / ${state.provider.model}` : '未配置模型';
      if (send) send.disabled = !state.provider;
      try {
        const mcpBody = await request('/api/v7/mcp/tools');
        state.mcpTools = mcpBody.tools || [];
        if (mcpToolsStatus) mcpToolsStatus.textContent = `MCP Tools: ${state.mcpTools.length}`;
      } catch (_) {
        if (mcpToolsStatus) mcpToolsStatus.textContent = 'MCP Tools: unavailable';
      }
      if (messages) {
        messages.textContent = '';
        append('system', state.provider ? 'AI 已连接，可进行只读运维分析。' : '服务端尚未配置 AI Provider。');
      }
      const currentHost = hostId();
      const list = await request('/api/v4/ai/conversations?limit=50');
      const selected = (list.conversations || []).find((item) => (item.DefaultHostID || item.defaultHostId || '') === currentHost);
      if (selected) {
        await loadConversation(selected.ID || selected.id, true);
        await loadConversations(selected.ID || selected.id);
      } else {
        await loadConversations('');
      }
    } catch (error) {
      if (status) status.textContent = '不可用';
      if (messages) { messages.textContent = ''; append('error', error.message); }
    }
    loadUsage();
  };
  const ensureConversation = async (title) => {
    if (state.conversationId) return;
    const body = await request('/api/v4/ai/conversations', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ title: title.trim().slice(0, 80) || '运维分析', hostId: effectiveHostId() }) });
    state.conversationId = body.conversation.id;
    await loadConversations(state.conversationId);
  };
  const consume = async (response) => {
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let buffer = '';
    let assistant = null;
    while (true) {
      const next = await reader.read();
      if (next.done) break;
      buffer += decoder.decode(next.value, { stream: true });
      const records = buffer.split(/\r?\n\r?\n/);
      buffer = records.pop() || '';
      for (const record of records) {
        const line = record.split(/\r?\n/).find((item) => item.startsWith('data:'));
        if (!line) continue;
        let event;
        try { event = JSON.parse(line.slice(5).trim()); } catch { continue; }
        if (event.type === 'error') throw new Error(event.message || 'AI 流式响应失败');
        if (event.type === 'delta') {
          if (!assistant) assistant = append('assistant', '');
          assistant.textContent += event.content || '';
        }
      }
    }
    return assistant?.textContent || '';
  };
  const sendMessage = async () => {
    const provider = selectedProvider();
    const content = input?.value.trim() || '';
    if (!content || state.sending || !provider) return;
    state.sending = true;
    if (send) send.disabled = true;
    if (input) input.value = '';
    append('user', content);
    try {
      await ensureConversation(content);
      const history = state.conversationId ? await loadConversation(state.conversationId, false) : [];
      const messagesToSend = [...history, { role: 'user', content }].slice(-8);
      const response = await serverPanelApi.fetch('/api/v4/ai/chat', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' }, body: JSON.stringify({ providerId: provider.id, model: provider.model, conversationId: state.conversationId, hostId: effectiveHostId(), messages: messagesToSend, reasoning: state.reasoning }) });
      if (!response.ok) {
        const body = await response.json().catch(() => ({}));
        throw new Error(body.message || 'AI 请求失败');
      }
      await consume(response);
      loadUsage();
    } catch (error) {
      append('error', error.message);
    } finally {
      state.sending = false;
      if (send) send.disabled = !selectedProvider();
    }
  };

  send?.addEventListener('click', sendMessage);
  input?.addEventListener('keydown', (event) => { if (event.key === 'Enter' && !event.shiftKey) { event.preventDefault(); sendMessage(); } });
  clearBtn?.addEventListener('click', async () => {
    if (messages) messages.textContent = '';
    if (state.conversationId) {
      try { await request(`/api/v4/ai/conversations/${encodeURIComponent(state.conversationId)}`, { method: 'DELETE' }); } catch (_) { /* ignore */ }
      state.conversationId = '';
      if (convSelect) convSelect.value = '';
      await loadConversations('');
    }
    append('system', '对话已清空。');
  });
  reasoningBtn?.addEventListener('click', () => {
    state.reasoning = !state.reasoning;
    reasoningBtn.classList.toggle('active', state.reasoning);
  });
  root.querySelectorAll('[data-ai-prompt]').forEach((button) => button.addEventListener('click', () => {
    if (input) { input.value = button.dataset.aiPrompt || ''; input.focus(); }
  }));
  const maturityQuestions = [
    '为什么 CPU 高？', '磁盘为什么快满？', '哪个进程占内存？',
    '网站为什么打不开？', '容器为什么退出？', '数据库状态如何？', '最近有什么异常？',
  ];
  const suggestionBox = root.querySelector('#aiSuggestions');
  if (suggestionBox && !suggestionBox.dataset.maturityQuestions) {
    suggestionBox.dataset.maturityQuestions = 'true';
    for (const prompt of maturityQuestions) {
      const button = document.createElement('button');
      button.type = 'button';
      button.dataset.aiPrompt = prompt;
      button.textContent = prompt;
      button.addEventListener('click', () => { if (input) { input.value = prompt; input.focus(); } });
      suggestionBox.appendChild(button);
    }
  }
  newBtn?.addEventListener('click', async () => {
    state.conversationId = '';
    if (convSelect) convSelect.value = '';
    if (messages) messages.textContent = '';
    append('system', '已切换到临时对话，发送消息后自动创建。');
  });
  convSelect?.addEventListener('change', async () => {
    const id = convSelect.value;
    if (!id) { state.conversationId = ''; if (messages) messages.textContent = ''; return; }
    try { await loadConversation(id, true); } catch (error) { append('error', error.message); }
  });
  renameBtn?.addEventListener('click', async () => {
    if (!state.conversationId) return;
    const title = window.prompt('新的对话标题');
    if (!title) return;
    try {
      await request(`/api/v4/ai/conversations/${encodeURIComponent(state.conversationId)}`, { method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ title }) });
      await loadConversations(state.conversationId);
    } catch (error) { append('error', error.message); }
  });
  deleteBtn?.addEventListener('click', async () => {
    if (!state.conversationId) return;
    if (!window.confirm('删除当前对话？')) return;
    try {
      await request(`/api/v4/ai/conversations/${encodeURIComponent(state.conversationId)}`, { method: 'DELETE' });
      state.conversationId = '';
      if (messages) messages.textContent = '';
      await loadConversations('');
    } catch (error) { append('error', error.message); }
  });
  contextPreview?.addEventListener('click', () => append('system', `本次上下文：页面 ${location.pathname} · 当前服务器 ${document.querySelector('#globalHostSelector')?.selectedOptions?.[0]?.textContent || '未选择'}`));

  // draggable panel via the header handle (original behavior)
  const handle = root.querySelector('[data-ai-drag-handle]');
  if (handle) {
    handle.style.cursor = 'grab';
    handle.addEventListener('mousedown', (event) => {
      if (event.target.closest('button')) return;
      const rect = root.getBoundingClientRect();
      const offsetX = event.clientX - rect.left;
      const offsetY = event.clientY - rect.top;
      root.style.right = 'auto';
      root.style.bottom = 'auto';
      root.style.left = `${rect.left}px`;
      root.style.top = `${rect.top}px`;
      const move = (e) => {
        root.style.left = `${Math.min(Math.max(0, e.clientX - offsetX), window.innerWidth - 80)}px`;
        root.style.top = `${Math.min(Math.max(0, e.clientY - offsetY), window.innerHeight - 48)}px`;
      };
      const up = () => {
        window.removeEventListener('mousemove', move);
        window.removeEventListener('mouseup', up);
      };
      window.addEventListener('mousemove', move);
      window.addEventListener('mouseup', up);
    });
  }

  const contextToggle = $('#aiContextToggle');
  const suggestBtn = $('#btnAiSuggest');
  const state2 = { contextEnabled: true };

  const effectiveHostId = () => (state2.contextEnabled ? hostId() : '');

  const renderSuggestions = (items) => {
    if (!messages) return;
    const wrap = document.createElement('div');
    wrap.className = 'ai-message system';
    const meta = document.createElement('span');
    meta.textContent = '命令建议';
    const box = document.createElement('p');
    box.textContent = '';
    items.forEach((item) => {
      const line = document.createElement('div');
      line.style.marginBottom = '6px';
      const risk = document.createElement('b');
      risk.textContent = `[${item.risk === 'low' ? '低' : item.risk === 'medium' ? '中' : '高'}风险] `;
      const cmd = document.createElement('code');
      cmd.textContent = item.command;
      const desc = document.createElement('span');
      desc.textContent = ` — ${item.description} `;
      const copy = document.createElement('button');
      copy.type = 'button';
      copy.textContent = '复制';
      copy.addEventListener('click', () => {
        // Never auto-execute: copy only, and require the user to paste + confirm in a terminal.
        (navigator.clipboard ? navigator.clipboard.writeText(item.command) : Promise.reject()).then(() => { copy.textContent = '已复制'; }).catch(() => { copy.textContent = '失败'; });
      });
      line.append(risk, cmd, desc, copy);
      box.append(line);
    });
    const note = document.createElement('span');
    note.textContent = '仅建议，不会自动执行；请在终端中人工确认后运行。';
    wrap.append(meta, box, note);
    messages.append(wrap);
    messages.scrollTop = messages.scrollHeight;
  };
  const loadSuggestions = async () => {
    const host = hostId();
    if (!host) { append('system', '请先在顶栏选择服务器。'); return; }
    try {
      const body = await request(`/api/v4/ai/suggest?hostId=${encodeURIComponent(host)}`);
      renderSuggestions(body.suggestions || []);
    } catch (error) { append('error', error.message); }
  };
  suggestBtn?.addEventListener('click', loadSuggestions);
  contextToggle?.addEventListener('change', () => {
    state2.contextEnabled = contextToggle.checked;
    append('system', state2.contextEnabled ? '已启用主机上下文。' : '已关闭主机上下文（AI 不再读取主机信息）。');
  });

  const runOpsAnalysis = async (topic) => {
    const host = hostId();
    if (!host) { append('system', '请先在顶栏选择服务器。'); return; }
    const provider = selectedProvider();
    const prompt = `只读分析当前主机的${topic}，给出证据、可能根因、风险等级和安全验证步骤。`;
    append('user', prompt);
    try {
      const body = await request('/api/v4/ai/ops-analysis', { method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'application/json' }, body: JSON.stringify({ hostId: host, providerId: provider?.id || '', model: provider?.model || '' }) });
      append('assistant', body.report || '未生成分析报告。');
    } catch (error) { append('error', error.message); }
  };

  // Fault-analysis entry points on monitoring/alerts/terminal pages use the
  // read-only Ops Analysis endpoint so the browser exercises the same API
  // contract as the productized AI workflow.
  document.querySelectorAll('[data-ai-analyze]').forEach((button) => button.addEventListener('click', async () => {
    root.classList.add('open');
    const topic = button.dataset.aiAnalyze || 'cpu';
    const labels = { cpu: 'CPU 异常', disk: '磁盘异常', service: '服务异常', network: '网络异常', docker: 'Docker 异常' };
    await runOpsAnalysis(labels[topic] || topic);
  }));

  load();
})();
