// Thin upload-panel UI runtime. Go remains the owner of transfer tasks and
// host authorization; this code only manages the source file picker/list.
(() => {
  const picker = document.querySelector('#fileInput');
  const list = document.querySelector('#uploadList');
  const upload = document.querySelector('#btnUpload');
  const clear = document.querySelector('#btnClearFiles');
  if (!picker || !list || !upload || !clear) return;
  let files = [];
  const render = () => {
    list.innerHTML = files.map(file => `<div class="upload-item"><span>${String(file.name).replace(/[&<>\"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','\"':'&quot;',"'":'&#39;'}[c]))}</span><span>${file.size} bytes</span></div>`).join('');
    upload.disabled = files.length === 0;
  };
  picker.addEventListener('change', () => { files = [...picker.files]; render(); });
  clear.addEventListener('click', () => { files = []; picker.value = ''; render(); });
  document.querySelectorAll('[data-mode]').forEach(button => button.addEventListener('click', () => document.querySelectorAll('[data-mode]').forEach(item => item.classList.toggle('active', item === button))));
  document.querySelector('#dropZone')?.addEventListener('click', event => { if (event.target !== picker) picker.click(); });
  document.querySelector('#dropZone')?.addEventListener('dragover', event => { event.preventDefault(); });
  document.querySelector('#dropZone')?.addEventListener('drop', event => { event.preventDefault(); files = [...(event.dataTransfer?.files || [])]; render(); });
  upload.addEventListener('click', () => { document.querySelector('#uploadLocationHint').textContent = '文件已选择；Go TransferService 上传会话接线进行中。'; });
})();
