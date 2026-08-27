// Code generated from frontend/contracts/core.yaml; DO NOT EDIT.
export interface CoreRequestOptions { query?: Record<string, string | number | boolean | undefined>; signal?: AbortSignal; headers?: Record<string, string>; }
export interface CoreResult { success: boolean; [key: string]: unknown; }
export interface CoreHost { id: string; name: string; address: string; connectionMode?: string; os?: string; environment?: string; monitorType?: string; sshPort?: number; rdpPort?: number; enabled?: boolean; [key: string]: unknown; }
export interface CoreHostInput { id?: string; name?: string; address: string; connectionMode?: string; os?: string; credentialId?: string; sshPort?: number; rdpPort?: number; enabled?: boolean; [key: string]: unknown; }
export interface CoreHostListResponse { success: boolean; hosts: CoreHost[]; [key: string]: unknown; }
export interface CoreHostResponse { success: boolean; host: CoreHost; [key: string]: unknown; }
export interface CoreWorkspaceResponse { success: boolean; workspace: Record<string, any>; [key: string]: unknown; }
export interface CoreMonitorResponse { success: boolean; sample: CoreMonitorSample; [key: string]: unknown; }
export interface CoreMonitorHistoryResponse { success: boolean; range: string; points: CoreMonitorPoint[]; [key: string]: unknown; }
export interface CoreMonitorSample { source?: string; connectionStatus?: string; capturedAt?: string; hostname?: string; os?: string; osVersion?: string; kernel?: string; architecture?: string; uptimeSeconds?: number; processCount?: number; tcpConnections?: number; cpu?: Record<string, number>; memory?: Record<string, number>; swap?: Record<string, number>; load?: Record<string, number>; disk?: Array<Record<string, any>>; network?: Array<Record<string, any>>; processTop?: Array<Record<string, any>>; [key: string]: any; }
export interface CoreMonitorPoint { timestamp?: string; capturedAt?: string; cpu?: number; memory?: number; disk?: number; networkRxRate?: number; networkTxRate?: number; [key: string]: any; }
export interface CoreAgentResponse { success: boolean; agent: Record<string, any>; [key: string]: unknown; }
export interface CoreInventoryResponse { success: boolean; source?: string; items: Array<Record<string, any>>; [key: string]: unknown; }
export interface CoreOperationRequest { area: string; action: string; name?: string; pid?: number; confirm?: boolean; schedule?: string; command?: string; scope?: string; user?: string; domain?: string; root?: string; proxy?: string; [key: string]: unknown; }
export interface CoreOperationResponse { success: boolean; result?: Record<string, any>; task?: Record<string, any>; [key: string]: unknown; }
export interface CoreTaskListResponse { success: boolean; tasks: Array<Record<string, any>>; total?: number; [key: string]: unknown; }
export interface CoreTaskResponse { success: boolean; task: Record<string, any>; [key: string]: unknown; }
export interface CoreTaskLogsResponse { success: boolean; logs: Array<Record<string, any>>; [key: string]: unknown; }
export interface CoreTransferInput { sourceHostId?: string; destinationHostId?: string; sourcePath?: string; destinationPath?: string; [key: string]: unknown; }
export interface CoreTransferResponse { success: boolean; task: Record<string, any>; [key: string]: unknown; }
export interface CoreTransferListResponse { success: boolean; tasks: Array<Record<string, any>>; [key: string]: unknown; }
export interface CoreSoftwareCatalogResponse { success: boolean; software: Array<Record<string, any>>; [key: string]: unknown; }
export interface CoreInstalledSoftwareResponse { success: boolean; installed: Array<Record<string, any>>; [key: string]: unknown; }
export interface CoreSoftwareTaskInput { hostId: string; operation: string; softwareId: string; version?: string; targetDir?: string; [key: string]: unknown; }
export interface CoreSoftwareTaskListResponse { success: boolean; tasks: Array<Record<string, any>>; total?: number; [key: string]: unknown; }
export interface CoreSoftwareTaskResponse { success: boolean; task: Record<string, any>; [key: string]: unknown; }
export interface CoreSoftwareTaskLogsResponse { success: boolean; task: Record<string, any>; logs: Array<Record<string, any>>; [key: string]: unknown; }
export interface CoreAuditListResponse { success: boolean; events: Array<Record<string, any>>; hasMore?: boolean; [key: string]: unknown; }
export interface CoreUserListResponse { success: boolean; users: Array<Record<string, any>>; [key: string]: unknown; }
export interface CoreUserInput { username: string; password: string; role: string; [key: string]: unknown; }
export interface CoreUserUpdate { role?: string; status?: string; [key: string]: unknown; }
export interface CoreUserResponse { success: boolean; user: Record<string, any>; [key: string]: unknown; }
export interface CoreUserHostsResponse { success: boolean; hostIds: string[]; [key: string]: unknown; }
export interface CoreHostGrant { hostId: string; }
export interface CoreSettingsResponse { success: boolean; settings: Record<string, any>; [key: string]: unknown; }
export interface CoreBackupInput { kind: string; }
export interface CoreBackupListResponse { success: boolean; backups: Array<Record<string, any>>; [key: string]: unknown; }
export interface CoreBackupResponse { success: boolean; backup?: Record<string, any>; [key: string]: unknown; }
export interface CoreAppCatalogResponse { success: boolean; templates: Array<Record<string, any>>; [key: string]: unknown; }
export interface CoreDashboardResponse { success: boolean; dashboard: Record<string, any>; [key: string]: unknown; }
export interface CoreFeaturesResponse { success: boolean; features: Record<string, any>; [key: string]: unknown; }
export declare const SERVER_PANEL_CORE_API: {
  getDashboard(options?: CoreRequestOptions): Promise<CoreDashboardResponse>;
  listHosts(options?: CoreRequestOptions): Promise<CoreHostListResponse>;
  getHost(hostId: string, options?: CoreRequestOptions): Promise<CoreHostResponse>;
  createHost(payload: CoreHostInput, options?: CoreRequestOptions): Promise<CoreHostResponse>;
  updateHost(hostId: string, payload: CoreHostInput, options?: CoreRequestOptions): Promise<CoreHostResponse>;
  deleteHost(hostId: string, options?: CoreRequestOptions): Promise<CoreResult>;
  getWorkspace(hostId: string, options?: CoreRequestOptions): Promise<CoreWorkspaceResponse>;
  getMonitorCurrent(hostId: string, options?: CoreRequestOptions): Promise<CoreMonitorResponse>;
  getMonitorHistory(hostId: string, range: string, options?: CoreRequestOptions): Promise<CoreMonitorHistoryResponse>;
  getAgent(hostId: string, options?: CoreRequestOptions): Promise<CoreAgentResponse>;
  getInventory(hostId: string, options?: CoreRequestOptions): Promise<CoreInventoryResponse>;
  refreshInventory(hostId: string, options?: CoreRequestOptions): Promise<CoreInventoryResponse>;
  runOperation(hostId: string, area: string, payload: CoreOperationRequest, options?: CoreRequestOptions): Promise<CoreOperationResponse>;
  listTasks(options?: CoreRequestOptions): Promise<CoreTaskListResponse>;
  getTask(taskId: string, options?: CoreRequestOptions): Promise<CoreTaskResponse>;
  getTaskLogs(taskId: string, options?: CoreRequestOptions): Promise<CoreTaskLogsResponse>;
  cancelTask(taskId: string, options?: CoreRequestOptions): Promise<CoreTaskResponse>;
  retryTask(taskId: string, options?: CoreRequestOptions): Promise<CoreTaskResponse>;
  listTransfers(options?: CoreRequestOptions): Promise<CoreTransferListResponse>;
  createTransfer(payload: CoreTransferInput, options?: CoreRequestOptions): Promise<CoreTransferResponse>;
  listSoftwareCatalog(options?: CoreRequestOptions): Promise<CoreSoftwareCatalogResponse>;
  listInstalledSoftware(hostId: string, options?: CoreRequestOptions): Promise<CoreInstalledSoftwareResponse>;
  listSoftwareTasks(options?: CoreRequestOptions): Promise<CoreSoftwareTaskListResponse>;
  createSoftwareTask(payload: CoreSoftwareTaskInput, options?: CoreRequestOptions): Promise<CoreSoftwareTaskResponse>;
  getSoftwareTask(taskId: string, options?: CoreRequestOptions): Promise<CoreSoftwareTaskResponse>;
  getSoftwareTaskLogs(taskId: string, options?: CoreRequestOptions): Promise<CoreSoftwareTaskLogsResponse>;
  listAudit(options?: CoreRequestOptions): Promise<CoreAuditListResponse>;
  listUsers(options?: CoreRequestOptions): Promise<CoreUserListResponse>;
  createUser(payload: CoreUserInput, options?: CoreRequestOptions): Promise<CoreUserResponse>;
  updateUser(userId: string, payload: CoreUserUpdate, options?: CoreRequestOptions): Promise<CoreUserResponse>;
  deleteUser(userId: string, options?: CoreRequestOptions): Promise<CoreResult>;
  listUserHosts(userId: string, options?: CoreRequestOptions): Promise<CoreUserHostsResponse>;
  grantUserHost(userId: string, payload: CoreHostGrant, options?: CoreRequestOptions): Promise<CoreResult>;
  revokeUserHost(userId: string, hostId: string, options?: CoreRequestOptions): Promise<CoreResult>;
  getSettings(options?: CoreRequestOptions): Promise<CoreSettingsResponse>;
  saveSettings(payload: Record<string, any>, options?: CoreRequestOptions): Promise<CoreSettingsResponse>;
  listBackups(options?: CoreRequestOptions): Promise<CoreBackupListResponse>;
  createBackup(payload: CoreBackupInput, options?: CoreRequestOptions): Promise<CoreBackupResponse>;
  restoreBackup(backupId: string, options?: CoreRequestOptions): Promise<CoreBackupResponse>;
  listApps(options?: CoreRequestOptions): Promise<CoreAppCatalogResponse>;
  getFeatures(options?: CoreRequestOptions): Promise<CoreFeaturesResponse>;
  terminalURL(hostId: string, mode?: string): string;
  fileURL(hostId: string, mode?: string): string;
  contractVersion: string;
};
