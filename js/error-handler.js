/** 捕获全局错误，避免未处理异常造成页面无反馈。 */
function initErrorHandler() {
  const report = error => {
    console.error('[Panel]', error);
    if (APP_CONFIG.debug.showErrorToast && typeof showToast === 'function') showToast(error.message || '发生未预期错误', 'error');
  };
  window.addEventListener('error', event => report(event.error || new Error(event.message)));
  window.addEventListener('unhandledrejection', event => report(event.reason instanceof Error ? event.reason : new Error(String(event.reason))));
}
