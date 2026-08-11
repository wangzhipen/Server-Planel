/**
 * 统一图标层：将静态和动态界面的 Lucide 占位元素转换为线性 SVG 图标。
 */
function renderIcons(root) {
  if (!window.lucide || typeof window.lucide.createIcons !== 'function') return;
  window.lucide.createIcons({
    root: root || document,
    attrs: { 'aria-hidden': 'true', 'stroke-width': 1.8 }
  });
}

function initIcons() {
  renderIcons();
  const observer = new MutationObserver(mutations => {
    const hasIcon = mutations.some(mutation => [...mutation.addedNodes].some(node => node.nodeType === Node.ELEMENT_NODE && (node.matches?.('[data-lucide]') || node.querySelector?.('[data-lucide]'))));
    if (hasIcon) window.requestAnimationFrame(() => renderIcons());
  });
  observer.observe(document.body, { childList: true, subtree: true });
}
