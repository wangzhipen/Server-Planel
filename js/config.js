/**
 * 全局配置
 * CONFIG: 基础API配置
 * APP_CONFIG: 功能模块配置（OSS、目录、预览、限制等）
 */

const CONFIG = {
  apiBase: '',          // 留空表示同源，如 http://localhost:3000
  wsPath: '/ws/terminal',
  softwareWsPath: '/ws/software-install',
  maxFileSize: 5 * 1024 * 1024 * 1024,   // 5GB
  maxFiles: 50,
};

const APP_CONFIG = {
  version: '2.10.5',
  auth: { tokenExpiry: 2 * 60 * 60 * 1000, storageKey: 'panel_auth_token' },
  debug: { showErrorToast: true },
  // ========== OSS 配置 ==========
  oss: {
    region: 'oss-cn-hangzhou',           // 你的 OSS 区域
    bucket: '',                          // 由服务端短期 STS 响应填充
    stsTokenUrl: '/api/sts-token',       // 获取 STS 临时凭证的接口
    uploadPrefix: 'uploads/',            // OSS 上传路径前缀
    cdnDomain: '',                       // CDN 域名（可选）
  },

  // ========== 上传限制 ==========
  limits: {
    maxFileSize: 5 * 1024 * 1024 * 1024,  // 5GB
    maxFiles: 50,
    allowedExtensions: [],                // 空数组 = 不限制
    chunkSize: 5 * 1024 * 1024,
    chunkThreshold: 100 * 1024 * 1024,
  },

  // ========== 目录管理 ==========
  directory: {
    storageKey: 'panel_dir_history',
    maxHistory: 20,
    presets: [
      { label: '根目录', value: '' },
      { label: '视频', value: 'videos/' },
      { label: '图片', value: 'images/' },
      { label: '文档', value: 'docs/' },
      { label: '备份', value: 'backup/' },
    ],
  },

  // ========== 预览配置 ==========
  preview: {
    maxImageSize: 20 * 1024 * 1024,      // 20MB
    maxVideoSize: 500 * 1024 * 1024,     // 500MB
    maxTextSize: 2 * 1024 * 1024,        // 2MB
    textExtensions: ['txt', 'md', 'json', 'js', 'css', 'html', 'xml', 'yaml', 'yml', 'log', 'sh', 'py', 'java', 'go', 'ts', 'jsx', 'tsx', 'vue', 'sql', 'ini', 'conf', 'env'],
    imageExtensions: ['jpg', 'jpeg', 'png', 'gif', 'bmp', 'webp', 'svg', 'ico'],
    videoExtensions: ['mp4', 'webm', 'ogg', 'avi', 'mkv', 'mov'],
    audioExtensions: ['mp3', 'wav', 'flac', 'aac', 'ogg'],
  },

  // ========== UI 配置 ==========
  ui: {
    toastDuration: 3500,
    animDuration: 300,
  },
  terminal: {
    maxSessions: 5,
    quickCommands: ['pwd', 'ls -la', 'df -h', 'free -m', 'uptime'],
  },
  ai: {
    maxImageSize: 3 * 1024 * 1024,
    providers: [
      { id: 'deepseek', label: 'DeepSeek', baseUrl: 'https://api.deepseek.com', models: ['deepseek-chat', 'deepseek-reasoner'], vision: false, docs: 'https://api-docs.deepseek.com/zh-cn/' },
      { id: 'glm', label: '智谱 GLM', baseUrl: 'https://open.bigmodel.cn/api/paas/v4', models: ['glm-4.5', 'glm-4.5v'], vision: true, docs: 'https://docs.bigmodel.cn/cn/guide/start/quick-start' },
      { id: 'kimi', label: 'Kimi', baseUrl: 'https://api.moonshot.cn/v1', models: ['moonshot-v1-8k', 'moonshot-v1-8k-vision-preview'], vision: true, docs: 'https://platform.moonshot.cn/docs/guide/start-using-kimi-api' },
      { id: 'qwen', label: '通义千问 Qwen', baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1', models: ['qwen-plus', 'qwen-vl-plus'], vision: true, docs: 'https://help.aliyun.com/zh/model-studio/developer-reference/compatibility-of-openai-with-dashscope' },
      { id: 'custom', label: '自定义兼容接口', baseUrl: '', models: [], vision: true, docs: '' },
    ],
  },
  monitor: { refreshInterval: 10000 },
};

function validateConfig() {
  const warnings = [];
  if (!APP_CONFIG.oss.region) warnings.push('OSS region 未配置');
  if (!Number.isFinite(APP_CONFIG.limits.maxFileSize) || APP_CONFIG.limits.maxFileSize <= 0) warnings.push('文件大小限制无效');
  if (CONFIG.apiBase && !/^https?:\/\//.test(CONFIG.apiBase)) warnings.push('API 地址格式无效');
  warnings.forEach(message => console.warn('[Config]', message));
  return warnings;
}
