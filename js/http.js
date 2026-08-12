/** 统一 HTTP 请求层：鉴权、超时、错误转换和网络重试。 */
const http = {
  async request(url, options = {}, timeout = 30000, retries) {
    const method = String(options.method || 'GET').toUpperCase();
    const retrySafe = options.retrySafe === true || ['GET', 'HEAD', 'OPTIONS'].includes(method);
    const requestOptions = { ...options };
    delete requestOptions.retrySafe;
    const remainingRetries = retries === undefined ? (retrySafe ? 2 : 0) : Math.max(0, Number(retries) || 0);
    const headers = new Headers(options.headers || {});
    if (AppState.token) headers.set('Authorization', `Bearer ${AppState.token}`);
    const requestGeneration = AppState.authGeneration;
    const wasAuthenticated = Boolean(AppState.token);
    const controller = new AbortController();
    const requestId = `http_${Date.now()}_${Math.random().toString(36).slice(2)}`;
    AppState.activeUploads?.set(requestId, controller);
    const timer = timeout > 0 ? setTimeout(() => controller.abort(), timeout) : null;
    try {
      const response = await fetch(getApiUrl(url), { ...requestOptions, headers, signal: controller.signal });
      if (wasAuthenticated && requestGeneration !== AppState.authGeneration) throw new Error('登录态已失效');
      if (response.status === 401) {
        clearAuthState();
        throw new Error('登录已失效，请重新登录');
      }
      if (requestOptions.responseType === 'blob') return await response.blob();
      if (requestOptions.responseType === 'text') return await response.text();
      const payload = await response.json().catch(() => ({}));
      if (response.status === 429) {
        const retryHeader = Number(response.headers.get('Retry-After'));
        const retryAfter = Number.isFinite(retryHeader) && retryHeader > 0 ? Math.ceil(retryHeader) : 0;
        const error = new Error(retryAfter
          ? `${payload.message || '操作过于频繁'}，请在 ${retryAfter} 秒后重试`
          : (payload.message || '操作过于频繁，请等待当前任务完成'));
        error.code = payload.code || 'RATE_LIMITED';
        error.retryAfter = retryAfter;
        throw error;
      }
      if (!response.ok) throw new Error(payload.message || `请求失败 (${response.status})`);
      return payload;
    } catch (error) {
      if (wasAuthenticated && requestGeneration !== AppState.authGeneration) throw error;
      if (retrySafe && (error.name === 'AbortError' || error instanceof TypeError) && remainingRetries > 0 && AppState.isOnline) {
        await new Promise(resolve => setTimeout(resolve, 1000));
        return this.request(url, requestOptions, timeout, remainingRetries - 1);
      }
      throw error;
    } finally {
      if (timer) clearTimeout(timer);
      AppState.activeUploads?.delete(requestId);
    }
  },
  get(url) { return this.request(url); },
  blob(url, options = {}, timeout = 0) { return this.request(url, { ...options, responseType: 'blob' }, timeout, 0); },
  text(url, options = {}, timeout = 30000) { return this.request(url, { ...options, responseType: 'text' }, timeout); },
  post(url, body) { return this.request(url, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }); },
  put(url, body) { return this.request(url, { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }); },
  patch(url, body) { return this.request(url, { method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }); },
  delete(url, body) { return this.request(url, { method: 'DELETE', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }); },
};
