'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');

const root = path.join(__dirname, '..', '..');
const read = file => fs.readFileSync(path.join(root, file), 'utf8');

test('Agent onboarding is a first-class outbound workflow rather than an SSH test form', () => {
  const index = read('index.html');
  const connection = read('js/connection.js');
  const agents = read('server/routes/agents.js');
  assert.match(index, /id="agentInstallCommand"/);
  assert.match(index, /id="btnIssueAgentToken"/);
  assert.match(index, /Agent 接入方法/);
  assert.match(connection, /保存并生成接入命令/);
  assert.match(connection, /agentVersion/);
  assert.match(connection, /lastHeartbeat/);
  assert.match(agents, /agents\/install\.sh/);
  assert.doesNotMatch(connection, /Agent: \$\{data\.message\}/);
});

test('Agent onboarding keeps the server-issued command and exposes live registration state', () => {
  const index = read('index.html');
  const connection = read('js/connection.js');
  const hosts = read('js/hosts.js');
  assert.match(index, /id="agentHostIdValue"/);
  assert.match(index, /id="agentMetricCpu"/);
  assert.match(index, /id="connectionModeHint"/);
  assert.match(connection, /registration\.installCommand/);
  assert.doesNotMatch(connection, /const panelUrl = location\.origin/);
  assert.match(connection, /AgentStatusPolling/);
  assert.match(hosts, /agentRegistration/);
  assert.match(connection, /Agent 接入命令已生成，请复制到目标服务器执行/);
  assert.match(connection, /finally[\s\S]*testButton\.disabled = false/);
  assert.match(connection, /ConnectionTestState/);
  assert.match(connection, /if \(!ConnectionTestState\.current\(generation\)\) return/);
});

test('Agent save always resolves and reveals an install command before reporting success', () => {
  const connection = read('js/connection.js');
  assert.match(connection, /async function ensureAgentRegistration/);
  assert.match(connection, /await ensureAgentRegistration\(saved\.id, saved\.agentRegistration\)/);
  assert.match(connection, /scrollIntoView/);
  assert.match(connection, /Agent 接入命令已生成/);
});

test('remote desktop preserves the browser user gesture while awaiting its launch ticket', () => {
  const hosts = read('js/hosts.js');
  const styles = read('css/styles.css');
  assert.match(hosts, /const popup = window\.open\('about:blank', '_blank', 'noopener,noreferrer'\)/);
  assert.match(hosts, /popup\.location\.replace\(data\.url\)/);
  assert.match(hosts, /popup\.close\(\)/);
  assert.match(styles, /\.agent-install-command code, \.agent-connection-info__token code \{[^}]*white-space: pre-wrap/);
  assert.match(styles, /overflow-wrap: anywhere/);
});

test('monitoring UI exposes alerts without notification channel controls', () => {
  const index = read('index.html');
  const alerts = read('js/alerts.js');
  assert.match(index, /告警监控/);
  assert.doesNotMatch(index, /Webhook 渠道|alertChannelForm|alertRuleChannel/);
  assert.doesNotMatch(alerts, /\/api\/notifications\/channels|renderChannels|testAlertChannel/);
});

test('Host Operations renders one active tab with bounded pagination', () => {
  const index = read('index.html');
  const operations = read('js/host-operations.js');
  for (const tab of ['overview', 'services', 'processes', 'ports']) assert.match(index, new RegExp(`data-host-operations-tab="${tab}"`));
  assert.match(index, /id="hostOperationsServicePageSize"/);
  assert.match(index, /id="hostOperationsProcessPageSize"/);
  assert.match(index, /id="hostOperationsPortPageSize"/);
  assert.match(operations, /activeTab: 'overview'/);
  assert.match(operations, /pageSize/);
  assert.doesNotMatch(operations, /section = 'all'/);
  assert.match(operations, /loadAgentHostOperationsOverview/);
});

test('software deployment sidebar separates configuration from durable tasks', () => {
  const index = read('index.html');
  const software = read('js/software.js');
  assert.match(index, /data-software-workspace-tab="configuration"/);
  assert.match(index, /data-software-workspace-tab="tasks"/);
  assert.match(index, /data-software-workspace-pane="configuration"/);
  assert.match(index, /data-software-workspace-pane="tasks"/);
  assert.match(software, /activateSoftwareWorkspaceTab/);
});

test('AI DNS verification validates resolved addresses without requiring a literal IP', () => {
  const stream = read('server/routes/ai-stream.js');
  assert.match(stream, /normalizeLookupAddress/);
  assert.match(stream, /AI_PROVIDER_DNS_FAILED/);
  assert.match(stream, /AI_PROVIDER_AUTH_FAILED/);
  assert.match(stream, /AI_PROVIDER_MODEL_NOT_FOUND/);
});

test('V2 AI requests use the server context request without depending on the unloaded legacy assistant', () => {
  const index = read('index.html');
  const assistant = read('js/ai-assistant-v2.js');
  assert.match(index, /js\/ai-assistant-v2\.js/);
  assert.doesNotMatch(index, /js\/ai-assistant\.js/);
  assert.match(assistant, /contextRequest: aiV2ContextRequest\(\)/);
  assert.doesNotMatch(assistant, /buildAiContext\(/);
});

test('Linux Agent installer is HTTPS-only and performs registration before durable heartbeat', () => {
  const installer = read('server/agent-installer.js');
  const agents = read('server/routes/agents.js');
  assert.match(agents, /agents\/install\.sh/);
  assert.match(installer, /case "\$SERVER" in https:\/\/*/);
  assert.match(installer, /\/api\/agents\/register/);
  assert.match(installer, /json\.dumps/);
  assert.match(installer, /--data-binary "\$REGISTER_PAYLOAD"/);
  assert.match(installer, /\/heartbeat/);
  assert.match(installer, /--tls-spki-sha256/);
  assert.doesNotMatch(installer, /CURL_TLS=\(--cacert "\$AGENT_CA" --pinnedpubkey/);
  assert.match(installer, /CURL_TLS=\(--cacert "\$AGENT_CA"\)/);
  assert.match(installer, /cafile=config\.get\('AGENT_CA'\)/);
  assert.doesNotMatch(installer, /ssl\._create_unverified_context/);
  assert.match(installer, /chmod 600 "\$INSTALL_DIR\/agent\.env"/);
  assert.doesNotMatch(installer, /REGISTRATION_TOKEN.*agent\.env/);
});
