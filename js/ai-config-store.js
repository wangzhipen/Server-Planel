/** Server-backed AI provider configuration without persisting API keys. */
const AIConfigStore = (() => {
  let config = null;
  function get() { return config ? { ...config, capabilities: { ...(config.capabilities || {}) } } : null; }
  async function load() {
    try { const data = await http.get('/api/ai/config'); config = data.config || null; EventBus.emit('ai-config:changed', get()); return get(); }
    catch (error) { if (error.status !== 401) console.warn('[AI_CONFIG_LOAD_FAILED]', error.message); return null; }
  }
  async function save(input = {}) {
    const payload = { providerId: input.providerId || input.provider || '', providerName: input.providerName || input.name || '', type: input.providerId || input.provider || '', name: input.providerName || input.name || '', baseUrl: input.baseUrl, model: input.model, streaming: input.capabilities?.streaming !== false, vision: Boolean(input.capabilities?.vision), reasoning: input.capabilities?.reasoning !== false };
    const data = await http.put('/api/ai/config', payload); config = data.config || null; EventBus.emit('ai-config:changed', get()); return get();
  }
  return { get, load, save };
})();
