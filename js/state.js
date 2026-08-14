/**
 * 全局应用状态
 */
const AppState = {
  token: sessionStorage.getItem('panel_auth_token') || '',
  username: '',
  currentUser: null,
  authGeneration: 0,
  authStatus: 'unknown',
  isAuthenticated: false,
  masterKey: null,
  isOnline: navigator.onLine,
  networkState: 'offline',
  // 连接状态
  connected: false,
  connectionMode: 'direct',
  sshConfig: { host: '', port: 22, desktopPort: 3389, username: '', platform: 'linux', environment: 'physical', monitorBackend: 'auto', password: '', privateKey: '' },
  connectionTicket: '',
  connectionTicketExpiresAt: 0,
  hosts: [],
  activeHostId: '',

  // 上传相关
  files: [],              // 待上传文件列表
  isUploading: false,
  uploadMode: 'server',   // 'server' | 'remote' | 'oss'

  // 目录相关
  targetDir: '',
  dirHistory: [],

  // OSS 相关
  stsCache: null,         // { accessKeyId, accessKeySecret, securityToken, expiration }
  stsRefreshing: false,
  transfers: [],
  selectedTransferId: '',
  transferPoller: null,
  transferRequest: 0,
  activeUploads: new Map(),  // 正在进行的上传任务

  // WebSocket / Terminal
  ws: null,
  terminal: null,
  wsReconnectAttempts: 0,
  wsReconnecting: false,

  // 文件列表
  fileList: [],
  fileListDir: '',
  visibleLogs: [],
  aiSettings: null,
  aiMessages: [],
  aiImage: null,
  aiUpstreamReady: false,
  aiConversationId: '',
  aiConversations: [],
  aiContextRequest: null,
};

function isConnectionTicketFresh(bufferMs = 30000) {
  return Boolean(AppState.connected && AppState.connectionTicket && Number(AppState.connectionTicketExpiresAt) > Date.now() + bufferMs);
}
