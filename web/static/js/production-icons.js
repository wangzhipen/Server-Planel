/**
 * 3.0 semantic icon seam. Controls reference a stable meaning instead of
 * platform-dependent emoji or font glyphs.
 */
const UI_ICONS = Object.freeze({
  server: '<rect x="3" y="4" width="18" height="13" rx="2"/><path d="M8 21h8M12 17v4"/>',
  plug: '<path d="M8 3v5M16 3v5M6 8h12v2a6 6 0 0 1-6 6v5M9 21h6"/>',
  upload: '<path d="M12 16V4M7 9l5-5 5 5"/><path d="M4 15v4a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-4"/>',
  terminal: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="m7 9 3 3-3 3M13 15h4"/>',
  package: '<path d="m12 3 9 5-9 5-9-5 9-5Z"/><path d="m3 8 9 5 9-5M3 8v8l9 5 9-5V8M12 13v8"/>',
  folder: '<path d="M3 6h7l2 2h9v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6Z"/>',
  chart: '<path d="M4 20V10M10 20V4M16 20v-7M22 20H2"/>',
  log: '<path d="M6 3h9l4 4v14H6z"/><path d="M14 3v5h5M9 12h6M9 16h6"/>',
  settings: '<circle cx="12" cy="12" r="3"/><path d="M12 2v2M12 20v2M2 12h2M20 12h2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M19.1 4.9l-1.4 1.4M6.3 17.7l-1.4 1.4"/>',
  shield: '<path d="M12 3 20 6v6c0 5-3.4 8-8 9-4.6-1-8-4-8-9V6l8-3Z"/><path d="m9 12 2 2 4-5"/>',
  search: '<circle cx="11" cy="11" r="7"/><path d="m20 20-4-4"/>',
  save: '<path d="M5 3h12l2 2v16H5z"/><path d="M8 3v6h8V3M8 21v-7h8v7"/>',
  lock: '<rect x="5" y="10" width="14" height="11" rx="2"/><path d="M8 10V7a4 4 0 0 1 8 0v3M12 14v3"/>',
  bolt: '<path d="m13 2-8 12h7l-1 8 8-12h-7l1-8Z"/>',
  link: '<path d="M10 13a5 5 0 0 0 7.5.5l2-2a5 5 0 0 0-7-7l-1.2 1.2"/><path d="M14 11a5 5 0 0 0-7.5-.5l-2 2a5 5 0 0 0 7 7l1.2-1.2"/>',
  cloud: '<path d="M7 18h11a4 4 0 0 0 .5-8A6 6 0 0 0 7 8.5 4.5 4.5 0 0 0 7 18Z"/>',
  image: '<rect x="3" y="4" width="18" height="16" rx="2"/><circle cx="9" cy="9" r="2"/><path d="m21 15-5-5L5 20"/>',
  trash: '<path d="M4 7h16M9 7V4h6v3M7 7l1 14h8l1-14M10 11v6M14 11v6"/>',
  refresh: '<path d="M20 7v5h-5M4 17v-5h5"/><path d="M6.1 8a7 7 0 0 1 11.7-2.6L20 7M4 17l2.2 1.6A7 7 0 0 0 17.9 16"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  stop: '<rect x="6" y="6" width="12" height="12" rx="2"/>',
  clear: '<path d="m4 15 8-8 8 8-5 5H9l-5-5Z"/><path d="m9 10 5 5"/>',
  copy: '<rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V4H4v12h4"/>',
  fullscreen: '<path d="M8 3H3v5M16 3h5v5M21 16v5h-5M3 16v5h5"/>',
  download: '<path d="M12 3v13M7 11l5 5 5-5"/><path d="M4 21h16"/>',
  edit: '<path d="m4 20 4-.8L19 8.2a2 2 0 0 0-3-3l-11 11L4 20Z"/><path d="m14 7 3 3"/>',
  move: '<path d="M5 12h14M15 8l4 4-4 4"/>',
  close: '<path d="m6 6 12 12M18 6 6 18"/>',
  alert: '<path d="M12 3 2.5 20h19L12 3Z"/><path d="M12 9v5M12 17h.01"/>',
  check: '<path d="m5 12 4 4L19 6"/>',
  network: '<path d="M4 17h2M8 14h2M12 11h2M16 8h2M20 5h.01"/><path d="M4 21h16"/>',
  user: '<circle cx="12" cy="8" r="4"/><path d="M4 21a8 8 0 0 1 16 0"/>',
  clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v6l4 2"/>',
  activity: '<path d="M3 12h4l2-6 4 12 2-6h6"/>',
  layers: '<path d="m12 3 9 5-9 5-9-5 9-5Z"/><path d="m3 12 9 5 9-5M3 17l9 5 9-5"/>',
  home: '<path d="m3 11 9-8 9 8M5 10v11h14V10M9 21v-7h6v7"/>',
  file: '<path d="M6 3h9l4 4v14H6z"/><path d="M14 3v5h5"/>',
  eye: '<path d="M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12Z"/><circle cx="12" cy="12" r="3"/>',
});

const LEGACY_UI_ICON_PREFIXES = Object.freeze([
  ['📊', 'chart'], ['📜', 'log'], ['⚙️', 'settings'], ['📤', 'upload'], ['📦', 'package'], ['📁', 'folder'],
  ['🗂️', 'server'], ['🔌', 'plug'], ['🔍', 'search'], ['💾', 'save'], ['🔐', 'lock'], ['🗑️', 'trash'],
  ['🚀', 'upload'], ['⚡', 'bolt'], ['↻', 'refresh'], ['⇩', 'download'], ['🔗', 'link'], ['✚', 'plus'],
]);

function uiIcon(name, className = '') {
  const icon = Object.prototype.hasOwnProperty.call(UI_ICONS, name) ? name : 'file';
  return `<svg class="ui-icon ${className}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">${UI_ICONS[icon]}</svg>`;
}

function hydrateUiIcons(root = document) {
  root.querySelectorAll('[data-ui-icon]').forEach(element => {
    const name = element.dataset.uiIcon;
    element.innerHTML = uiIcon(name);
    element.classList.add('ui-icon-slot');
  });
  root.querySelectorAll('h2, h3, button').forEach(element => {
    const textNode = [...element.childNodes].find(node => node.nodeType === Node.TEXT_NODE && node.nodeValue.trim());
    if (!textNode) return;
    const text = textNode.nodeValue.trimStart();
    const match = LEGACY_UI_ICON_PREFIXES.find(([prefix]) => text.startsWith(prefix));
    if (!match) return;
    textNode.nodeValue = text.slice(match[0].length).trimStart();
    const slot = document.createElement('span');
    slot.className = element.matches('h2, h3') ? 'section-icon ui-icon-slot' : 'ui-icon-slot';
    slot.innerHTML = uiIcon(match[1]);
    element.insertBefore(slot, element.firstChild);
    if (element.tagName === 'BUTTON') element.classList.add('icon-label');
  });
}

function setIconButton(element, iconName, label) {
  if (!element) return;
  element.innerHTML = `${uiIcon(iconName)}<span>${String(label || '')}</span>`;
  element.classList.add('icon-label');
}
