/** 软件目录、环境预检与流式一键安装。 */
const softwareState = {
  catalog: [],
  selectedId: '',
  loading: false,
  installing: false,
  ws: null,
  heartbeat: null,
  platform: null,
  compatibilityId: '',
  compatibilityRequest: 0,
  compatibilityLoading: false,
};

function softwareVersionLabel(version) {
  return version === 'system' ? '发行版推荐版' : version;
}

async function loadSoftwareCatalog() {
  if (softwareState.loading || softwareState.catalog.length) return;
  softwareState.loading = true;
  try {
    const data = await http.get('/api/software/catalog');
    softwareState.catalog = data.catalog || [];
    const categories = [...new Set(softwareState.catalog.map(item => item.category))];
    $('#softwareCategory').innerHTML = '<option value="">全部分类</option>'
      + categories.map(category => `<option value="${escapeHtml(category)}">${escapeHtml(category)}</option>`).join('');
    renderSoftwareCatalog();
  } catch (error) {
    $('#softwareCatalog').innerHTML = `<p class="empty-hint">目录加载失败：${escapeHtml(error.message)}</p>`;
  } finally {
    softwareState.loading = false;
  }
}

function renderSoftwareCatalog() {
  const keyword = $('#softwareSearch').value.trim().toLowerCase();
  const category = $('#softwareCategory').value;
  const visible = softwareState.catalog.filter(item => {
    const text = `${item.name} ${item.id} ${item.description} ${item.category}`.toLowerCase();
    return (!keyword || text.includes(keyword)) && (!category || item.category === category);
  });
  $('#softwareCatalog').innerHTML = visible.length ? visible.map(item => `
    <button class="software-card${item.id === softwareState.selectedId ? ' selected' : ''}" data-software-id="${escapeHtml(item.id)}" type="button" aria-pressed="${item.id === softwareState.selectedId}">
      <span class="software-icon">${item.icon}</span>
      <span class="software-card-content">
        <span class="software-card-title"><strong>${escapeHtml(item.name)}</strong><small>${escapeHtml(item.category)}</small></span>
        <span class="software-card-description">${escapeHtml(item.description)}</span>
        <span class="software-card-versions">${item.versions.length} 个可选版本 · 推荐 ${escapeHtml(softwareVersionLabel(item.defaultVersion))}</span>
      </span>
    </button>`).join('') : '<p class="empty-hint">没有匹配的软件</p>';
  $$('.software-card').forEach(card => card.addEventListener('click', () => selectSoftware(card.dataset.softwareId)));
}

function selectSoftware(id) {
  const software = softwareState.catalog.find(item => item.id === id);
  if (!software || softwareState.installing) return;
  softwareState.selectedId = id;
  $('#softwareSelectedTitle').textContent = `${software.icon} 安装 ${software.name}`;
  $('#softwareSelectedDescription').textContent = software.description;
  $('#softwareVersion').disabled = false;
  $('#softwareVersion').innerHTML = software.versions.map(version => `<option value="${escapeHtml(version)}"${version === software.defaultVersion ? ' selected' : ''}>${escapeHtml(softwareVersionLabel(version))}${version === software.defaultVersion ? '（推荐）' : ''}</option>`).join('');
  softwareState.compatibilityId = '';
  $('#softwarePlatform').hidden = true;
  updateSoftwareAvailability();
  renderSoftwareCatalog();
  if (isCurrentSSHConnectionVerified()) refreshSoftwareCompatibility();
}

async function refreshSoftwareCompatibility() {
  if (!softwareState.selectedId || !isCurrentSSHConnectionVerified()) return;
  const software = softwareState.catalog.find(item => item.id === softwareState.selectedId);
  if (!software) return;
  const requestId = ++softwareState.compatibilityRequest;
  softwareState.compatibilityLoading = true;
  softwareState.compatibilityId = '';
  $('#softwareVersion').disabled = true;
  $('#softwareConnectionStatus').textContent = '正在检测目标服务器仓库…';
  updateSoftwareAvailability();

  try {
    const data = await http.post('/api/software/compatibility', {
      ...getSSHConfig(),
      softwareId: software.id,
      targetDir: $('#softwareTargetDir').value.trim(),
    });
    if (requestId !== softwareState.compatibilityRequest || software.id !== softwareState.selectedId) return;
    const compatibility = new Map(data.versions.map(item => [item.version, item]));
    let availableCount = 0;
    [...$('#softwareVersion').options].forEach(option => {
      const result = compatibility.get(option.value);
      option.disabled = !result?.available;
      option.title = result?.available ? `仓库包：${result.packageName}` : (result?.reason || '目标服务器仓库不可用');
      option.textContent = `${softwareVersionLabel(option.value)}${option.value === software.defaultVersion ? '（推荐）' : ''}${result?.fallback ? '（官方镜像最新包）' : result?.available ? '' : '（当前服务器不可用）'}`;
      if (result?.available) availableCount += 1;
    });
    const selected = $('#softwareVersion').selectedOptions[0];
    if (!selected || selected.disabled) {
      const firstAvailable = [...$('#softwareVersion').options].find(option => !option.disabled);
      if (firstAvailable) $('#softwareVersion').value = firstAvailable.value;
    }
    softwareState.platform = data.platform;
    softwareState.compatibilityId = software.id;
    if (data.fallback) showToast('目标仓库版本索引不可用，将改用官方发行版镜像中的最新二进制包', 'info');
    if (!availableCount) showToast(`${software.name} 在当前服务器仓库中没有可安装版本`, 'error');
  } catch (error) {
    if (requestId === softwareState.compatibilityRequest) showToast(`仓库兼容性检测失败：${error.message}`, 'error');
  } finally {
    if (requestId === softwareState.compatibilityRequest) {
      softwareState.compatibilityLoading = false;
      $('#softwareVersion').disabled = false;
      updateSoftwareAvailability();
    }
  }
}

function getSoftwareInstallPayload() {
  if (!isCurrentSSHConnectionVerified()) throw new Error('SSH 配置已变化，请重新测试连接');
  if (!softwareState.selectedId) throw new Error('请先选择要安装的软件');
  const targetDir = $('#softwareTargetDir').value.trim().replace(/\/+$/, '') || '/';
  if (!targetDir.startsWith('/') || /[\r\n;&|`$<>]/.test(targetDir) || targetDir.includes('..')) throw new Error('请输入安全的 Linux 绝对路径');
  return {
    ...getSSHConfig(),
    softwareId: softwareState.selectedId,
    version: $('#softwareVersion').value,
    targetDir,
  };
}

function updateSoftwareAvailability() {
  const ready = isCurrentSSHConnectionVerified() && Boolean(softwareState.selectedId) && !softwareState.installing;
  const selectedVersion = $('#softwareVersion').selectedOptions[0];
  const installReady = ready && softwareState.compatibilityId === softwareState.selectedId && !softwareState.compatibilityLoading && selectedVersion && !selectedVersion.disabled;
  $('#btnSoftwarePreflight').disabled = !ready;
  $('#btnSoftwareInstall').disabled = !installReady;
  const status = $('#softwareConnectionStatus');
  status.classList.toggle('connected', isCurrentSSHConnectionVerified());
  status.textContent = softwareState.compatibilityLoading
    ? '正在检测目标服务器仓库…'
    : isCurrentSSHConnectionVerified() ? `已连接 ${AppState.sshConfig.host}` : '请先测试 SSH 连接';
}

function renderSoftwarePlatform(platform, plan) {
  const el = $('#softwarePlatform');
  el.hidden = false;
  el.innerHTML = `
    <span><small>系统</small><strong>${escapeHtml(platform.os)} ${escapeHtml(platform.version)}</strong></span>
    <span><small>架构</small><strong>${escapeHtml(platform.arch)}</strong></span>
    <span><small>包管理器</small><strong>${escapeHtml(platform.packageManager)}</strong></span>
    <span><small>安装包</small><strong>${escapeHtml(plan.packageName)}</strong></span>
    <span class="software-platform-path"><small>工作目录</small><strong>${escapeHtml(plan.workspace)}</strong></span>
    ${plan.fallback ? `<span class="software-platform-fallback"><small>版本解析</small><strong>官方镜像最新二进制包</strong></span>` : ''}`;
}

async function preflightSoftwareInstall() {
  let payload;
  try { payload = getSoftwareInstallPayload(); } catch (error) { showToast(error.message, 'error'); return; }
  const button = $('#btnSoftwarePreflight');
  button.disabled = true;
  button.textContent = '⏳ 正在检测…';
  try {
    const data = await http.post('/api/software/preflight', payload);
    renderSoftwarePlatform(data.platform, data.plan);
    showToast('环境预检通过', 'success');
  } catch (error) {
    $('#softwarePlatform').hidden = true;
    showToast(`预检失败：${error.message}`, 'error');
  } finally {
    button.textContent = '🔍 环境预检';
    updateSoftwareAvailability();
  }
}

function appendSoftwareOutput(text, stream = 'stdout') {
  const output = $('#softwareOutput');
  const clean = String(text).replace(/\x1B(?:[@-Z\\-_]|\[[0-?]*[ -/]*[@-~])/g, '');
  output.textContent += stream === 'stderr' ? `[stderr] ${clean}` : clean;
  if (output.textContent.length > 200000) output.textContent = output.textContent.slice(-160000);
  output.scrollTop = output.scrollHeight;
}

function setSoftwareProgress(title, state, percent) {
  $('#softwareProgressTitle').textContent = title;
  $('#softwareProgressState').textContent = state;
  $('#softwareProgressFill').style.width = `${percent}%`;
}

async function startSoftwareInstall() {
  let payload;
  try { payload = getSoftwareInstallPayload(); } catch (error) { showToast(error.message, 'error'); return; }
  softwareState.installing = true;
  updateSoftwareAvailability();
  $('#softwareProgress').hidden = false;
  $('#softwareOutput').textContent = '';
  setSoftwareProgress('准备安装', '获取安全连接票据', 5);

  try {
    const ticketData = await http.post('/api/ws-ticket', {});
    const ws = new WebSocket(getWsUrl(ticketData.ticket, CONFIG.softwareWsPath));
    softwareState.ws = ws;
    let terminalEvent = false;

    ws.onopen = () => {
      appendSoftwareOutput(`连接安装服务：${payload.softwareId} ${payload.version}\n`);
      ws.send(JSON.stringify({ type: 'init', ...payload }));
      softwareState.heartbeat = setInterval(() => { if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: 'ping' })); }, 25000);
    };
    ws.onmessage = event => {
      const message = JSON.parse(event.data);
      if (message.type === 'status') {
        const installing = message.stage === 'installing';
        setSoftwareProgress(message.message, installing ? '安装中' : '环境探测', installing ? 35 : 15);
        appendSoftwareOutput(`${message.message}\n`);
      } else if (message.type === 'platform') {
        softwareState.platform = message.platform;
        setSoftwareProgress('服务器环境识别完成', `${message.platform.os} ${message.platform.version}`, 25);
      } else if (message.type === 'plan') {
        renderSoftwarePlatform(softwareState.platform || {}, message.plan);
        appendSoftwareOutput(`安装包：${message.plan.packageName}\n工作目录：${message.plan.workspace}\n`);
      } else if (message.type === 'output') {
        setSoftwareProgress('正在执行二进制安装', '安装中', 70);
        appendSoftwareOutput(message.data, message.stream);
      } else if (message.type === 'complete') {
        terminalEvent = true;
        setSoftwareProgress('安装完成', '成功', 100);
        appendSoftwareOutput(`\n✅ ${message.message}\n`);
        showToast('软件安装成功', 'success');
        ws.close(1000, 'complete');
      } else if (message.type === 'error') {
        terminalEvent = true;
        setSoftwareProgress('安装未完成', '失败', 100);
        appendSoftwareOutput(`\n❌ [${message.stage || 'unknown'}${message.exitCode === null || message.exitCode === undefined ? '' : `/${message.exitCode}`}] ${message.message}\n`, 'stderr');
        showToast(message.message, 'error');
        ws.close(1011, 'install failed');
      }
    };
    ws.onerror = () => { if (!terminalEvent) showToast('安装流连接异常', 'error'); };
    ws.onclose = () => {
      if (!terminalEvent) {
        setSoftwareProgress('安装连接已中断', '中断', 100);
        appendSoftwareOutput('\n❌ 安装连接意外中断\n', 'stderr');
      }
      clearInterval(softwareState.heartbeat);
      softwareState.heartbeat = null;
      softwareState.ws = null;
      softwareState.installing = false;
      updateSoftwareAvailability();
    };
  } catch (error) {
    softwareState.installing = false;
    updateSoftwareAvailability();
    setSoftwareProgress('无法启动安装', '失败', 100);
    appendSoftwareOutput(`❌ ${error.message}\n`, 'stderr');
    showToast(error.message, 'error');
  }
}

function initSoftwareManager() {
  $('#softwareSearch').addEventListener('input', debounce(renderSoftwareCatalog, 150));
  $('#softwareCategory').addEventListener('change', renderSoftwareCatalog);
  $('#softwareVersion').addEventListener('change', () => { $('#softwarePlatform').hidden = true; });
  $('#softwareTargetDir').addEventListener('input', () => { $('#softwarePlatform').hidden = true; });
  $('#btnSoftwarePreflight').addEventListener('click', preflightSoftwareInstall);
  $('#btnSoftwareInstall').addEventListener('click', startSoftwareInstall);
  EventBus.on('connection:changed', () => {
    softwareState.compatibilityId = '';
    softwareState.compatibilityRequest += 1;
    updateSoftwareAvailability();
    if (isCurrentSSHConnectionVerified() && softwareState.selectedId) refreshSoftwareCompatibility();
  });
  EventBus.on('auth:changed', authenticated => { if (authenticated) loadSoftwareCatalog(); });
  updateSoftwareAvailability();
}
