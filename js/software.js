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
  page: 1,
  pageSize: 6,
  totalPages: 1,
  detailsOpen: false,
  generation: 0,
  operationToken: null,
  hostLoading: false,
  pendingHostId: '',
  hostRequest: 0,
  bundles: [],
  selectedBundleId: '',
};

async function postSoftwareWithTicket(url, body) {
  const hostId = body?.hostId || AppState.activeHostId;
  if (!hostId) throw new Error('请先选择目标主机');
  const connectionTicket = await HostStore.issueTicket(hostId, 'software');
  return http.request(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-Connection-Ticket': connectionTicket },
    body: JSON.stringify({ ...body, hostId }),
  });
}

function resetSoftwareUserState() {
  softwareState.generation += 1;
  softwareState.selectedId = '';
  softwareState.selectedBundleId = '';
  softwareState.platform = null;
  softwareState.compatibilityId = '';
  softwareState.compatibilityLoading = false;
  softwareState.compatibilityRequest += 1;
  softwareState.detailsOpen = false;
  softwareState.operationToken = null;
  softwareState.hostLoading = false;
  softwareState.pendingHostId = '';
  softwareState.hostRequest += 1;
  const version = $('#softwareVersion');
  if (version) { version.disabled = true; version.innerHTML = '<option value="">请先选择软件</option>'; }
  const platform = $('#softwarePlatform');
  if (platform) { platform.hidden = true; platform.textContent = ''; }
  const progress = $('#softwareProgress');
  if (progress) progress.hidden = true;
  const output = $('#softwareOutput');
  if (output) output.textContent = '';
  const bundleConfig = $('#softwareBundleConfig');
  if (bundleConfig) bundleConfig.hidden = true;
  if (typeof updateSoftwareAvailability === 'function') updateSoftwareAvailability();
}

function softwareVersionLabel(version) {
  return version === 'system' ? '发行版推荐版' : version;
}

async function loadSoftwareCatalog() {
  if (softwareState.loading || softwareState.catalog.length) return;
  softwareState.loading = true;
  try {
    const data = await http.get('/api/software/catalog');
    softwareState.catalog = data.catalog || [];
    await loadSoftwareBundles();
    const categories = [...new Set([...softwareState.bundles, ...softwareState.catalog].map(item => item.category))];
    $('#softwareCategory').innerHTML = '<option value="">全部分类</option>'
      + categories.map(category => `<option value="${escapeHtml(category)}">${escapeHtml(category)}</option>`).join('');
    renderSoftwareCatalog();
  } catch (error) {
    $('#softwareCatalog').innerHTML = `<p class="empty-hint">目录加载失败：${escapeHtml(error.message)}</p>`;
  } finally {
    softwareState.loading = false;
  }
}

async function loadSoftwareBundles() {
  if (softwareState.bundles.length) return;
  const data = await http.get('/api/software/bundles');
  softwareState.bundles = data.bundles || [];
}

function selectedSoftwareBundle() { return softwareState.bundles.find(item => item.id === softwareState.selectedBundleId); }
function selectedBundleComponentVersions() {
  return Object.fromEntries([...document.querySelectorAll('[data-bundle-component]')].map(select => [select.dataset.bundleComponent, select.value]));
}

function updateSoftwareBundleSelection() {
  const bundle = selectedSoftwareBundle();
  const versions = $('#softwareBundleVersion');
  const button = $('#btnSoftwareBundlePlan');
  const deploy = $('#btnSoftwareBundleDeploy');
  if (!bundle) {
    versions.disabled = true;
    versions.innerHTML = '<option value="">请先选择方案</option>';
    button.disabled = true;
    deploy.disabled = true;
    $('#softwareBundlePlan').hidden = true;
    return;
  }
  versions.disabled = false;
  if (![...versions.options].some(option => option.value === bundle.versions[0])) versions.innerHTML = bundle.versions.map(version => `<option value="${escapeHtml(version)}">${escapeHtml(version === 'stable' ? '发行版稳定版' : version === 'common-lts' ? '常用长期支持版' : version === 'custom' ? '自定义模块版本' : version)}</option>`).join('');
  const profile = bundle.profiles?.[versions.value] || bundle.profiles?.stable || [];
  $('#softwareBundleModules').innerHTML = bundle.components.length ? bundle.components.map((softwareId, index) => {
    const software = softwareState.catalog.find(item => item.id === softwareId);
    const current = versions.value === 'custom'
      ? (document.querySelector(`[data-bundle-component="${softwareId}"]`)?.value || bundle.profiles?.stable?.[index] || software?.defaultVersion || 'system')
      : (profile[index] || software?.defaultVersion || 'system');
    return `<label class="software-bundle-module"><span>${escapeHtml(software?.name || softwareId)}</span><select data-bundle-component="${escapeHtml(softwareId)}">${(software?.versions || ['system']).map(item => `<option value="${escapeHtml(item)}"${item === current ? ' selected' : ''}>${escapeHtml(softwareVersionLabel(item))}</option>`).join('')}</select></label>`;
  }).join('') : '<p class="software-directory-hint">K8s 单节点使用经完整性校验的固定版本 K3s 官方安装器。</p>';
  document.querySelectorAll('[data-bundle-component]').forEach(select => select.addEventListener('change', () => { versions.value = 'custom'; $('#softwareBundlePlan').hidden = true; }));
  button.disabled = false;
  const deployable = bundle.installMode === 'sequential' || bundle.id === 'k3s-single';
  deploy.disabled = !deployable || !isCurrentSSHConnectionVerified() || softwareState.installing;
  $('#btnSoftwareBundlePreflight').disabled = !isCurrentSSHConnectionVerified() || softwareState.installing;
  deploy.title = bundle.id === 'k3s-single' ? '使用固定版本 K3s 官方安装器部署并等待节点 Ready' : deployable ? '按顺序执行组件预检、安装和验证' : '该方案需要专用部署器，当前先查看部署清单';
}

async function showSoftwareBundlePlan() {
  const bundleId = softwareState.selectedBundleId;
  if (!bundleId) return;
  const targetDir = $('#softwareTargetDir').value.trim() || '/opt/server-panel/software';
  try {
    const data = await http.post('/api/software/bundles/plan', { bundleId, version: $('#softwareBundleVersion').value, componentVersions: selectedBundleComponentVersions(), targetDir });
    const plan = data.plan;
    const container = $('#softwareBundlePlan');
    container.hidden = false;
    container.innerHTML = `<strong>${escapeHtml(plan.name)} ${escapeHtml(plan.version)}</strong><span>部署方式：${escapeHtml(plan.installMode)}</span><span>组件：${plan.steps.length ? plan.steps.map(step => `${escapeHtml(step.softwareId)} ${escapeHtml(step.version)}`).join(' → ') : '官方安装器'}</span><span>验收：${plan.healthChecks.map(check => escapeHtml(check)).join('；')}</span>${plan.requires.length ? `<span>前置条件：${plan.requires.map(item => escapeHtml(item)).join('；')}</span>` : ''}`;
  } catch (error) { showToast(`部署清单生成失败：${error.message}`, 'error'); }
}

function confirmSoftwareBundleDeployment() {
  const bundle = selectedSoftwareBundle();
  if (!bundle) return showToast('请先选择架构方案', 'error');
  if (bundle.installMode !== 'sequential' && bundle.id !== 'k3s-single') return showToast('该方案需要专用部署器，请先查看前置条件和部署清单', 'info');
  if (!isCurrentSSHConnectionVerified()) return showToast('请先测试目标 SSH 主机连接', 'error');
  if (getSSHConfig().platform === 'windows') return showToast('架构方案仅支持 Linux 主机', 'error');
  showModal({
    title: `确认部署 ${bundle.name}`,
    message: bundle.id === 'k3s-single' ? `将使用固定版本 ${$('#softwareBundleVersion').value} 的 K3s 官方安装器部署单节点 Kubernetes，并等待节点进入 Ready。` : `将按顺序安装 ${bundle.components.join('、')}，每个组件都会执行环境预检和安装后验证；失败时停止后续步骤且不自动删除已存在的软件。`,
    type: 'confirm',
    onConfirm: startSoftwareBundleDeployment,
  });
}

async function startSoftwareBundleDeployment() {
  showSoftwareDetails();
  const selectedBundle = selectedSoftwareBundle();
  if (selectedBundle) {
    $('#softwareSelectedTitle').textContent = `部署 ${selectedBundle.name}`;
    $('#softwareSelectedDescription').textContent = '组合部署会逐项预检、安装并执行可用性验收，失败时停止后续步骤。';
  }
  const bundleId = softwareState.selectedBundleId;
  const operationToken = {};
  softwareState.operationToken = operationToken;
  softwareState.installing = true;
  updateSoftwareAvailability();
  updateSoftwareBundleSelection();
  $('#softwareProgress').hidden = false;
  $('#softwareOutput').textContent = '';
  setSoftwareProgress('准备架构部署', '获取安全连接票据', 5);
  const generation = softwareState.generation;
  try {
    const connectionTicket = await HostStore.issueTicket(AppState.activeHostId, 'software');
    const ticketData = await http.post('/api/ws-ticket', {});
    if (!AppState.isAuthenticated || generation !== softwareState.generation || softwareState.operationToken !== operationToken) return finishSoftwareOperation(operationToken);
    const ws = new WebSocket(getWsUrl(ticketData.ticket, CONFIG.softwareWsPath));
    softwareState.ws = ws;
    let completed = false;
    const cleanup = () => { finishSoftwareOperation(operationToken, ws); updateSoftwareBundleSelection(); };
    ws.onopen = () => {
      if (!AppState.isAuthenticated || softwareState.ws !== ws || softwareState.operationToken !== operationToken) { cleanup(); ws.close(); return; }
      ws.send(JSON.stringify({ type: 'init', hostId: AppState.activeHostId, connectionTicket, bundleId, version: $('#softwareBundleVersion').value, componentVersions: selectedBundleComponentVersions(), targetDir: $('#softwareTargetDir').value.trim() || '/opt/server-panel/software' }));
    };
    ws.onmessage = event => {
      if (softwareState.ws !== ws || softwareState.operationToken !== operationToken) return;
      let message;
      try { message = JSON.parse(event.data); } catch { return; }
      if (message.type === 'status') { setSoftwareProgress(message.message, '部署中', 35); appendSoftwareOutput(`${message.message}\n`); }
      else if (message.type === 'platform') { softwareState.platform = message.platform; appendSoftwareOutput(`目标系统：${message.platform.os} ${message.platform.version} ${message.platform.arch}\n`); }
      else if (message.type === 'bundle-step') {
        const done = message.completed?.length || 0;
        setSoftwareProgress(message.event === 'complete' ? `${message.software.name} 已验证` : `正在部署 ${message.software.name}`, `${done} 个组件完成`, Math.min(90, 20 + done * 22));
        appendSoftwareOutput(`${message.event === 'complete' ? '✅' : '▶'} ${message.software.name}\n`);
      } else if (message.type === 'bundle-plan') appendSoftwareOutput(`安装源：${message.plan.sourceLabel || message.plan.packageName}\n`);
      else if (message.type === 'output') appendSoftwareOutput(message.data, message.stream);
      else if (message.type === 'complete') { completed = true; setSoftwareProgress('架构部署完成', '成功', 100); appendSoftwareOutput(`\n✅ ${message.message}\n`); showToast(message.message, 'success'); cleanup(); ws.close(1000, 'complete'); }
      else if (message.type === 'error') { completed = true; setSoftwareProgress('架构部署未完成', '失败', 100); appendSoftwareOutput(`\n❌ ${message.message}\n`, 'stderr'); showToast(message.message, 'error'); cleanup(); ws.close(1011, 'failed'); }
    };
    ws.onerror = () => { if (!completed) showToast('架构部署连接异常', 'error'); cleanup(); };
    ws.onclose = () => { if (!completed && softwareState.ws === ws) appendSoftwareOutput('\n❌ 架构部署连接意外中断\n', 'stderr'); cleanup(); };
  } catch (error) {
    finishSoftwareOperation(operationToken);
    updateSoftwareBundleSelection();
    setSoftwareProgress('无法启动架构部署', '失败', 100);
    showToast(error.message, 'error');
  }
}

function renderSoftwareCatalog() {
  const keyword = $('#softwareSearch').value.trim().toLowerCase();
  const category = $('#softwareCategory').value;
  const products = [
    ...softwareState.bundles.map(item => ({ ...item, productKind: 'bundle', icon: uiIcon(item.id === 'k3s-single' ? 'cloud' : 'layers') })),
    ...softwareState.catalog.map(item => ({ ...item, productKind: 'software' })),
  ];
  const visible = products.filter(item => {
    const text = `${item.name} ${item.id} ${item.description} ${item.category} ${item.searchTerms || ''}`.toLowerCase();
    return (!keyword || text.includes(keyword)) && (!category || item.category === category);
  });
  softwareState.totalPages = Math.max(1, Math.ceil(visible.length / softwareState.pageSize));
  softwareState.page = Math.min(softwareState.page, softwareState.totalPages);
  const start = (softwareState.page - 1) * softwareState.pageSize;
  const pageItems = visible.slice(start, start + softwareState.pageSize);
  $('#softwareCatalog').innerHTML = pageItems.length ? pageItems.map(item => {
    const selected = item.productKind === 'bundle' ? item.id === softwareState.selectedBundleId : item.id === softwareState.selectedId;
    return `
    <button class="software-card${selected ? ' selected' : ''}" data-product-kind="${item.productKind}" data-software-id="${escapeHtml(item.id)}" type="button" aria-pressed="${selected}">
      <span class="software-icon">${item.icon}</span>
      <span class="software-card-content">
        <span class="software-card-title"><strong>${escapeHtml(item.name)}</strong><small>${escapeHtml(item.category)}</small></span>
        <span class="software-card-description">${escapeHtml(item.description)}</span>
        <span class="software-card-versions">${item.productKind === 'bundle' ? `${item.components.length || 1} 个部署模块 · ${item.versions.length} 套版本配置 · 支持预检与验收` : `${item.versions.length} 个可选版本 · 推荐 ${escapeHtml(softwareVersionLabel(item.defaultVersion))}${item.officialFallback ? ` · 仓库无包可探测 ${escapeHtml(item.officialFallback.provider)} 官方源` : ''}`}</span>
      </span>
    </button>`;
  }).join('') : '<p class="empty-hint">没有匹配的软件</p>';
  $$('.software-card').forEach(card => card.addEventListener('click', () => card.dataset.productKind === 'bundle' ? selectSoftwareBundle(card.dataset.softwareId) : selectSoftware(card.dataset.softwareId)));
  renderSoftwarePagination(visible.length);
}

function renderSoftwarePagination(total) {
  const container = $('#softwarePagination');
  if (!container) return;
  container.hidden = total <= softwareState.pageSize;
  if (container.hidden) { container.innerHTML = ''; return; }
  container.innerHTML = `<button class="btn btn-secondary btn-sm" id="btnSoftwarePrev" ${softwareState.page <= 1 ? 'disabled' : ''}>上一页</button><span>第 ${softwareState.page} / ${softwareState.totalPages} 页 · 共 ${total} 个软件</span><button class="btn btn-secondary btn-sm" id="btnSoftwareNext" ${softwareState.page >= softwareState.totalPages ? 'disabled' : ''}>下一页</button>`;
  $('#btnSoftwarePrev').addEventListener('click', () => { softwareState.page -= 1; renderSoftwareCatalog(); });
  $('#btnSoftwareNext').addEventListener('click', () => { softwareState.page += 1; renderSoftwareCatalog(); });
}

function showSoftwareDetails() {
  const card = $('#softwareInstallCard');
  if (!card || softwareState.detailsOpen) return;
  softwareState.detailsOpen = true;
  card.hidden = false;
  $('#panel-software').classList.add('software-details-open');
}

function requireSoftwareDetails(action) {
  if (!softwareState.detailsOpen) {
    showSoftwareDetails();
    showToast('请先确认版本和安装目录，再次点击操作按钮执行', 'info');
    return;
  }
  action();
}

function selectSoftware(id) {
  const software = softwareState.catalog.find(item => item.id === id);
  if (!software || softwareState.installing) return;
  softwareState.selectedId = id;
  softwareState.selectedBundleId = '';
  $('#softwareBundleSelect').value = '';
  $('#softwareBundleConfig').hidden = true;
  $('#softwareSingleVersionField').hidden = false;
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

function selectSoftwareBundle(id) {
  const bundle = softwareState.bundles.find(item => item.id === id);
  if (!bundle || softwareState.installing) return;
  softwareState.selectedId = '';
  softwareState.selectedBundleId = id;
  $('#softwareBundleSelect').value = id;
  $('#softwareSelectedTitle').textContent = `部署 ${bundle.name}`;
  $('#softwareSelectedDescription').textContent = bundle.description;
  $('#softwareBundleConfig').hidden = false;
  $('#softwareSingleVersionField').hidden = true;
  $('#softwarePlatform').hidden = true;
  softwareState.compatibilityId = '';
  showSoftwareDetails();
  updateSoftwareBundleSelection();
  updateSoftwareAvailability();
  renderSoftwareCatalog();
}

async function refreshSoftwareCompatibility() {
  if (!softwareState.selectedId || !isCurrentSSHConnectionVerified()) return;
  if (getSSHConfig().platform === 'windows') { showToast('Windows 主机不执行 Linux 软件仓库检测', 'info'); return; }
  const software = softwareState.catalog.find(item => item.id === softwareState.selectedId);
  if (!software) return;
  const requestId = ++softwareState.compatibilityRequest;
  softwareState.compatibilityLoading = true;
  softwareState.compatibilityId = '';
  $('#softwareVersion').disabled = true;
  const hostSelector = $('#softwareConnectionStatus');
  if (hostSelector) { hostSelector.title = '正在检测目标服务器仓库…'; hostSelector.setAttribute('aria-busy', 'true'); }
  updateSoftwareAvailability();

  try {
    const data = await postSoftwareWithTicket('/api/software/compatibility', {
      hostId: AppState.activeHostId,
      softwareId: software.id,
      targetDir: $('#softwareTargetDir').value.trim(),
    });
    if (requestId !== softwareState.compatibilityRequest || software.id !== softwareState.selectedId) return;
    const compatibility = new Map(data.versions.map(item => [item.version, item]));
    let availableCount = 0;
    [...$('#softwareVersion').options].forEach(option => {
      const result = compatibility.get(option.value);
      option.disabled = !result?.available;
      const sourceLabel = result?.sourceLabel || (result?.source === 'official-binary' ? '官网二进制' : result?.source === 'nginx-official' ? 'nginx.org 官方仓库' : '发行版仓库');
      option.title = result?.available ? `${sourceLabel}：${result.packageName}` : (result?.reason || '目标服务器仓库不可用');
      option.textContent = `${softwareVersionLabel(option.value)}${option.value === software.defaultVersion ? '（推荐）' : ''}${result?.available && result.source && result.source !== 'native-package' ? `（${sourceLabel}）` : result?.available ? '' : '（当前服务器不可用）'}`;
      if (result?.available) availableCount += 1;
    });
    const selected = $('#softwareVersion').selectedOptions[0];
    if (!selected || selected.disabled) {
      const firstAvailable = [...$('#softwareVersion').options].find(option => !option.disabled);
      if (firstAvailable) $('#softwareVersion').value = firstAvailable.value;
    }
    softwareState.platform = data.platform;
    softwareState.compatibilityId = software.id;
    if (data.fallbackReason) showToast(data.fallbackReason, 'info');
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

function getSoftwareOperationPayload(operation = 'install') {
  if (!isCurrentSSHConnectionVerified()) throw new Error('SSH 配置已变化，请重新测试连接');
  if (getSSHConfig().platform === 'windows') throw new Error('当前软件安装器仅支持 Linux 主机；Windows 请使用远程桌面或专用软件管理工具');
  if (!softwareState.selectedId) throw new Error('请先选择要安装的软件');
  const targetDir = $('#softwareTargetDir').value.trim().replace(/\/+$/, '') || '/';
  if (!targetDir.startsWith('/') || /[\r\n;&|`$<>]/.test(targetDir) || targetDir.includes('..')) throw new Error('请输入安全的 Linux 绝对路径');
  return {
    hostId: AppState.activeHostId,
    operation,
    softwareId: softwareState.selectedId,
    version: $('#softwareVersion').value,
    targetDir,
  };
}

function getSoftwareInstallPayload() { return getSoftwareOperationPayload('install'); }
function getSoftwareRemovePayload() { return getSoftwareOperationPayload('uninstall'); }

function softwareHostEntries() {
  if (!AppState.isAuthenticated) return [];
  const hosts = HostStore.list().map(host => ({ ...host, tested: Boolean(host.lastConnectedAt) }));
  const current = AppState.sshConfig || {};
  const matchesCurrent = host => host.host === current.host && Number(host.port) === Number(current.port || 22) && host.username === current.username;
  if (isCurrentSSHConnectionVerified() && !hosts.some(matchesCurrent)) {
    hosts.unshift({ id: '__current__', name: $('#sshHostName')?.value.trim() || `${current.username}@${current.host}`, host: current.host, port: current.port || 22, username: current.username, tested: true });
  }
  return hosts;
}

function currentSoftwareHostId(entries = softwareHostEntries()) {
  const current = AppState.sshConfig || {};
  const active = entries.find(host => host.id === AppState.activeHostId);
  if (active) return active.id;
  return entries.find(host => host.host === current.host && Number(host.port) === Number(current.port || 22) && host.username === current.username)?.id || '';
}

function renderSoftwareHostSelector() {
  const select = $('#softwareConnectionStatus');
  if (!select) return;
  const entries = softwareHostEntries();
  const currentId = currentSoftwareHostId(entries);
  const selectedId = softwareState.hostLoading && softwareState.pendingHostId ? softwareState.pendingHostId : currentId;
  if (!entries.length) {
    select.innerHTML = '<option value="">请先测试 SSH 连接</option>';
    select.value = '';
  } else {
    select.innerHTML = entries.map(host => {
      const suffix = host.tested ? '已测试' : '未测试';
      const label = `${host.name || host.host} · ${host.username}@${host.host}:${host.port}（${suffix}）`;
      return `<option value="${escapeHtml(host.id)}">${escapeHtml(label)}</option>`;
    }).join('');
    select.value = entries.some(host => host.id === selectedId) ? selectedId : entries[0].id;
  }
  const verified = isCurrentSSHConnectionVerified();
  select.disabled = softwareState.hostLoading || softwareState.compatibilityLoading || !entries.length;
  select.classList.toggle('connected', verified);
  select.title = softwareState.hostLoading ? '正在切换服务器…' : softwareState.compatibilityLoading ? '正在检测目标服务器仓库…' : verified ? `当前服务器：${getCurrentSoftwareHostName()}` : '请选择并测试服务器连接';
  select.setAttribute('aria-busy', String(softwareState.hostLoading || softwareState.compatibilityLoading));
}

async function switchSoftwareHost(id) {
  if (!id || softwareState.hostLoading || softwareState.installing) return;
  if (id === '__current__') { renderSoftwareHostSelector(); return; }
  if (id === currentSoftwareHostId() && isCurrentSSHConnectionVerified()) return;
  const requestId = (softwareState.hostRequest || 0) + 1;
  softwareState.hostRequest = requestId;
  softwareState.hostLoading = true;
  softwareState.pendingHostId = id;
  renderSoftwareHostSelector();
  try {
    await testSavedHost(id, { silent: true });
    if (requestId !== softwareState.hostRequest) return;
    const host = HostStore.list().find(item => item.id === id);
    showToast(`已切换到 ${host?.name || '目标服务器'}`, 'success');
  } catch (error) {
    if (requestId === softwareState.hostRequest) showToast(`切换服务器失败：${error.message}`, 'error');
  } finally {
    if (requestId !== softwareState.hostRequest) return;
    softwareState.hostLoading = false;
    softwareState.pendingHostId = '';
    renderSoftwareHostSelector();
    updateSoftwareAvailability();
  }
}

function getCurrentSoftwareHostName() {
  const current = AppState.sshConfig || {};
  const saved = HostStore.list().find(host => host.id === AppState.activeHostId || (host.host === current.host && Number(host.port) === Number(current.port || 22) && host.username === current.username));
  return saved?.name || $('#sshHostName')?.value.trim() || '当前主机';
}

function updateSoftwareAvailability() {
  const verified = isCurrentSSHConnectionVerified();
  const ready = verified && Boolean(softwareState.selectedId) && !softwareState.installing && !softwareState.hostLoading;
  const selectedVersion = $('#softwareVersion').selectedOptions[0];
  const installReady = ready && softwareState.compatibilityId === softwareState.selectedId && !softwareState.compatibilityLoading && selectedVersion && !selectedVersion.disabled;
  $('#btnSoftwarePreflight').disabled = !ready;
  $('#btnSoftwareInstall').disabled = !installReady;
  $('#btnSoftwareRemove').disabled = !ready;
  if (softwareState.selectedBundleId) {
    $('#btnSoftwarePreflight').disabled = true;
    $('#btnSoftwareInstall').disabled = true;
    $('#btnSoftwareRemove').disabled = true;
  }
  const status = $('#softwareConnectionStatus');
  renderSoftwareHostSelector();
  if (status) status.setAttribute('aria-label', verified ? `选择当前服务器，当前为 ${getCurrentSoftwareHostName()}` : '选择当前服务器');
  if (softwareState.bundles.length && $('#softwareBundleSelect')) updateSoftwareBundleSelection();
}

async function preflightSoftwareBundle() {
  const bundle = selectedSoftwareBundle();
  if (!bundle) return;
  const button = $('#btnSoftwareBundlePreflight');
  button.disabled = true;
  setIconButton(button, 'clock', '正在预检…');
  try {
    const data = await postSoftwareWithTicket('/api/software/bundles/preflight', {
      hostId: AppState.activeHostId, bundleId: bundle.id, version: $('#softwareBundleVersion').value,
      componentVersions: selectedBundleComponentVersions(), targetDir: $('#softwareTargetDir').value.trim() || '/opt/server-panel/software',
    });
    const container = $('#softwareBundlePlan');
    container.hidden = false;
    container.innerHTML = `<strong>${escapeHtml(bundle.name)} 预检查通过</strong><span>系统：${escapeHtml(`${data.platform.os} ${data.platform.version} ${data.platform.arch}`)}</span><span>模块：${data.steps.length ? data.steps.map(step => `${escapeHtml(step.softwareId)} ${escapeHtml(step.version)} · ${escapeHtml(step.sourceLabel || step.packageName || '已解析')}`).join('；') : 'K8s 单节点前置条件与官方安装源已验证'}</span>`;
    showToast(`${bundle.name} 模块预检查通过`, 'success');
  } catch (error) { showToast(`${bundle.name} 预检查失败：${error.message}`, 'error'); }
  finally { setIconButton(button, 'search', '模块预检查'); updateSoftwareAvailability(); }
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
    ${plan.fallbackReason ? `<span class="software-platform-fallback"><small>版本解析</small><strong>${escapeHtml(plan.fallbackReason)}</strong></span>` : ''}`;
}

async function preflightSoftwareInstall() {
  let payload;
  try { payload = getSoftwareInstallPayload(); } catch (error) { showToast(error.message, 'error'); return; }
  const button = $('#btnSoftwarePreflight');
  button.disabled = true;
  setIconButton(button, 'clock', '正在检测…');
  try {
    const data = await postSoftwareWithTicket('/api/software/preflight', payload);
    renderSoftwarePlatform(data.platform, data.plan);
    showToast('环境预检通过', 'success');
  } catch (error) {
    $('#softwarePlatform').hidden = true;
    showToast(`预检失败：${error.message}`, 'error');
  } finally {
    setIconButton(button, 'search', '环境预检');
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

function finishSoftwareOperation(token, ws = null) {
  if (token && softwareState.operationToken !== token) return false;
  if (ws && softwareState.ws && softwareState.ws !== ws) return false;
  if (softwareState.heartbeat) clearInterval(softwareState.heartbeat);
  softwareState.heartbeat = null;
  if (!ws || softwareState.ws === ws) softwareState.ws = null;
  softwareState.operationToken = null;
  softwareState.installing = false;
  updateSoftwareAvailability();
  return true;
}

async function startSoftwareOperation(operation = 'install') {
  let payload;
  try { payload = operation === 'uninstall' ? getSoftwareRemovePayload() : getSoftwareInstallPayload(); } catch (error) { showToast(error.message, 'error'); return; }
  const operationToken = {};
  softwareState.operationToken = operationToken;
  softwareState.installing = true;
  const generation = softwareState.generation;
  updateSoftwareAvailability();
  $('#softwareProgress').hidden = false;
  $('#softwareOutput').textContent = '';
  setSoftwareProgress(operation === 'uninstall' ? '准备卸载' : '准备安装', '获取安全连接票据', 5);

  try {
    if (!AppState.isAuthenticated || generation !== softwareState.generation) {
      finishSoftwareOperation(operationToken);
      return;
    }
    const connectionTicket = await HostStore.issueTicket(AppState.activeHostId, 'software');
    const ticketData = await http.post('/api/ws-ticket', {});
    if (!AppState.isAuthenticated || generation !== softwareState.generation || softwareState.operationToken !== operationToken) {
      finishSoftwareOperation(operationToken);
      return;
    }
    const ws = new WebSocket(getWsUrl(ticketData.ticket, CONFIG.softwareWsPath));
    softwareState.ws = ws;
    let terminalEvent = false;
    let heartbeat = null;
    const cleanup = () => {
      if (heartbeat) clearInterval(heartbeat);
      heartbeat = null;
      finishSoftwareOperation(operationToken, ws);
    };

    ws.onopen = () => {
      if (!AppState.isAuthenticated || generation !== softwareState.generation || softwareState.operationToken !== operationToken || softwareState.ws !== ws) { cleanup(); ws.close(1000, '登录态已失效'); return; }
      appendSoftwareOutput(`${operation === 'uninstall' ? '连接卸载服务' : '连接安装服务'}：${payload.softwareId} ${payload.version}\n`);
      ws.send(JSON.stringify({ type: 'init', ...payload, connectionTicket }));
      heartbeat = setInterval(() => { if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: 'ping' })); }, 25000);
      softwareState.heartbeat = heartbeat;
    };
    ws.onmessage = event => {
      if (softwareState.operationToken !== operationToken || softwareState.ws !== ws || generation !== softwareState.generation) return;
      let message;
      try { message = JSON.parse(event.data); } catch { appendSoftwareOutput('收到无效的安装服务消息\n', 'stderr'); return; }
      if (message.type === 'status') {
        const installing = message.stage === 'installing' || message.stage === 'uninstalling';
        setSoftwareProgress(message.message, installing ? (operation === 'uninstall' ? '卸载中' : '安装中') : '环境探测', installing ? 35 : 15);
        appendSoftwareOutput(`${message.message}\n`);
      } else if (message.type === 'platform') {
        softwareState.platform = message.platform;
        setSoftwareProgress('服务器环境识别完成', `${message.platform.os} ${message.platform.version}`, 25);
      } else if (message.type === 'plan') {
        renderSoftwarePlatform(softwareState.platform || {}, message.plan);
        appendSoftwareOutput(`${operation === 'uninstall' ? '卸载包' : '安装包'}：${message.plan.packageName}\n${message.plan.installedVersion ? `已安装版本：${message.plan.installedVersion}\n` : ''}工作目录：${message.plan.workspace}\n`);
      } else if (message.type === 'output') {
        setSoftwareProgress(operation === 'uninstall' ? '正在卸载二进制包' : '正在执行二进制安装', operation === 'uninstall' ? '卸载中' : '安装中', 70);
        appendSoftwareOutput(message.data, message.stream);
      } else if (message.type === 'complete') {
        terminalEvent = true;
        setSoftwareProgress(operation === 'uninstall' ? '卸载完成' : '安装完成', '成功', 100);
        appendSoftwareOutput(`\n✅ ${message.message}\n`);
        showToast(operation === 'uninstall' ? '软件删除成功' : '软件安装成功', 'success');
        cleanup();
        ws.close(1000, 'complete');
      } else if (message.type === 'error') {
        terminalEvent = true;
        setSoftwareProgress(operation === 'uninstall' ? '软件删除未完成' : '软件安装未完成', '失败', 100);
        appendSoftwareOutput(`\n❌ [${message.stage || 'unknown'}${message.exitCode === null || message.exitCode === undefined ? '' : `/${message.exitCode}`}] ${message.message}\n`, 'stderr');
        showToast(message.message, 'error');
        cleanup();
        ws.close(1011, 'install failed');
      }
    };
    ws.onerror = () => {
      if (softwareState.operationToken !== operationToken || softwareState.ws !== ws) return;
      if (!terminalEvent) showToast(operation === 'uninstall' ? '卸载流连接异常' : '安装流连接异常', 'error');
      cleanup();
    };
    ws.onclose = () => {
      if (softwareState.operationToken !== operationToken || softwareState.ws !== ws) return;
      if (!terminalEvent) {
        setSoftwareProgress(operation === 'uninstall' ? '卸载连接已中断' : '安装连接已中断', '中断', 100);
        appendSoftwareOutput(`\n❌ ${operation === 'uninstall' ? '卸载' : '安装'}连接意外中断\n`, 'stderr');
      }
      cleanup();
    };
  } catch (error) {
    finishSoftwareOperation(operationToken);
    setSoftwareProgress(operation === 'uninstall' ? '无法启动卸载' : '无法启动安装', '失败', 100);
    appendSoftwareOutput(`❌ ${error.message}\n`, 'stderr');
    showToast(error.message, 'error');
  }
}

function startSoftwareInstall() { return startSoftwareOperation('install'); }

function confirmSoftwareRemove() {
  const software = softwareState.catalog.find(item => item.id === softwareState.selectedId);
  const version = $('#softwareVersion').value;
  if (!software) return showToast('请先选择要删除的软件', 'error');
  showModal({
    title: '确认删除软件',
    message: `将停止并卸载 ${software.name} ${version} 的二进制包，安装工作目录和日志会保留。确定继续吗？`,
    type: 'danger',
    onConfirm: () => startSoftwareOperation('uninstall'),
  });
}

function initSoftwareManager() {
  $('#softwareSearch').addEventListener('input', debounce(() => { softwareState.page = 1; renderSoftwareCatalog(); }, 150));
  $('#softwareCategory').addEventListener('change', () => { softwareState.page = 1; renderSoftwareCatalog(); });
  $('#softwareVersion').addEventListener('change', () => { $('#softwarePlatform').hidden = true; });
  $('#softwareBundleVersion')?.addEventListener('change', () => { $('#softwareBundlePlan').hidden = true; updateSoftwareBundleSelection(); });
  $('#softwareTargetDir').addEventListener('input', () => { $('#softwarePlatform').hidden = true; });
  $('#btnSoftwarePreflight').addEventListener('click', () => requireSoftwareDetails(preflightSoftwareInstall));
  $('#btnSoftwareInstall').addEventListener('click', () => requireSoftwareDetails(startSoftwareInstall));
  $('#btnSoftwareRemove').addEventListener('click', () => requireSoftwareDetails(confirmSoftwareRemove));
  $('#softwareConnectionStatus').addEventListener('change', event => switchSoftwareHost(event.target.value));
  $('#btnSoftwareBundlePreflight')?.addEventListener('click', preflightSoftwareBundle);
  $('#btnSoftwareBundlePlan')?.addEventListener('click', showSoftwareBundlePlan);
  $('#btnSoftwareBundleDeploy')?.addEventListener('click', confirmSoftwareBundleDeployment);
  EventBus.on('connection:changed', () => {
    softwareState.compatibilityId = '';
    softwareState.compatibilityRequest += 1;
    updateSoftwareAvailability();
    if (isCurrentSSHConnectionVerified() && softwareState.selectedId) refreshSoftwareCompatibility();
  });
  EventBus.on('auth:changed', authenticated => {
    if (authenticated) { renderSoftwareHostSelector(); loadSoftwareCatalog(); }
    else { softwareState.hostLoading = false; softwareState.pendingHostId = ''; renderSoftwareHostSelector(); updateSoftwareAvailability(); }
  });
  updateSoftwareAvailability();
}
