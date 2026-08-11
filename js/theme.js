/**
 * 主题切换（统一版本）
 * 优先读取 localStorage，回退到系统偏好
 */
function initTheme() {
  const saved = localStorage.getItem('panel_theme');
  let theme;

  if (saved) {
    theme = saved;
  } else {
    // 跟随系统
    theme = window.matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
  }

  document.documentElement.setAttribute('data-theme', theme);
  updateThemeIcon(theme);

  // 监听系统主题变化（仅在用户未手动设置时）
  window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', (e) => {
    if (!localStorage.getItem('panel_theme')) {
      const t = e.matches ? 'dark' : 'light';
      document.documentElement.setAttribute('data-theme', t);
      updateThemeIcon(t);
    }
  });
}

function toggleTheme() {
  const cur = document.documentElement.getAttribute('data-theme');
  const next = cur === 'dark' ? 'light' : 'dark';
  document.documentElement.setAttribute('data-theme', next);
  localStorage.setItem('panel_theme', next);
  updateThemeIcon(next);
}

function updateThemeIcon(theme) {
  const btn = $('#themeToggle');
  if (!btn) return;
  btn.innerHTML = `<i data-lucide="${theme === 'dark' ? 'sun' : 'moon'}" aria-hidden="true"></i>`;
  renderIcons(btn);
}
