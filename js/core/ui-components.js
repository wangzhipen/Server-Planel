/** Shared UI helpers: small semantic primitives for status, loading, and empty states. */
(function (root) {
  function icon(name) { return typeof root.uiIcon === 'function' ? root.uiIcon(name) : ''; }
  function escape(value) { return typeof root.escapeHtml === 'function' ? root.escapeHtml(value ?? '') : String(value ?? ''); }
  root.PanelUI = {
    statusBadge(status = 'pending', label = '') {
      const tone = ['good', 'bad', 'pending'].includes(status) ? status : 'pending';
      const glyph = tone === 'good' ? 'check' : tone === 'bad' ? 'alert' : 'clock';
      return `<span class="panel-status-badge ${tone}">${icon(glyph)}<span>${escape(label || status)}</span></span>`;
    },
    emptyState(message = '暂无数据。', action = '') { return `<div class="panel-empty-state">${icon('folder')}<strong>${escape(message)}</strong>${action}</div>`; },
    loadingState(label = '加载中…') { return `<div class="panel-loading-state" role="status">${icon('refresh')}<span>${escape(label)}</span></div>`; },
    errorState(message = '加载失败。', action = '') { return `<div class="panel-error-state" role="alert">${icon('alert')}<strong>${escape(message)}</strong>${action}</div>`; },
  };
})(typeof window !== 'undefined' ? window : globalThis);
