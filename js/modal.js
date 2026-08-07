/** 可复用确认、危险确认和文本输入弹窗。 */
function showModal({ title, message, type = 'confirm', inputValue = '', inputType = 'text', onConfirm, onCancel }) {
  const overlay = document.createElement('div');
  overlay.className = 'modal-overlay';
  overlay.innerHTML = `<div class="modal"><h3>${escapeHtml(title)}</h3><p>${escapeHtml(message || '')}</p>${type === 'input' ? `<input class="modal-input" type="${escapeHtml(inputType)}" value="${escapeHtml(inputValue)}">` : ''}<div class="modal-actions"><button class="btn btn-secondary" data-action="cancel">取消</button><button class="btn ${type === 'danger' ? 'btn-danger' : 'btn-primary'}" data-action="confirm">确认</button></div></div>`;
  const close = () => { overlay.remove(); document.removeEventListener('keydown', onKey); };
  const onKey = event => { if (event.key === 'Escape') { onCancel && onCancel(); close(); } };
  document.addEventListener('keydown', onKey);
  overlay.addEventListener('click', event => { if (event.target === overlay) { onCancel && onCancel(); close(); } });
  overlay.querySelector('[data-action="cancel"]').onclick = () => { onCancel && onCancel(); close(); };
  overlay.querySelector('[data-action="confirm"]').onclick = async () => { await onConfirm?.(overlay.querySelector('.modal-input')?.value); close(); };
  document.body.appendChild(overlay);
  overlay.querySelector('.modal-input')?.focus();
}
