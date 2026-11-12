// What GET /api/v8/hosts/{hostId}/storage returns (internal/hoststorage).

export type StorageDevice = {
  name: string;
  kname: string;
  path: string;
  parent?: string;
  type: string;
  size: number;
  fstype?: string;
  mountpoint?: string;
  uuid?: string;
  label?: string;
  model?: string;
  rotational: boolean;
  readOnly: boolean;
  unallocated?: number;
};

export type StorageFilesystem = {
  source: string;
  type: string;
  size: number;
  used: number;
  available: number;
  mountpoint: string;
  inodesUsedPercent: number;
  deviceSize?: number;
  growable: boolean;
  protected: boolean;
  inFstab: boolean;
};

export type FstabEntry = { spec: string; mountpoint: string; type: string; options: string; mounted: boolean };

export type SwapEntry = { path: string; kind: string; size: number; used: number; priority: number; inFstab: boolean };

export type StorageOverview = {
  devices: StorageDevice[];
  filesystems: StorageFilesystem[];
  fstab: FstabEntry[];
  swap: { entries: SwapEntry[]; total: number; used: number; swappiness: number; memTotal: number; memAvailable: number };
  tools: Record<string, boolean>;
};

export type StorageResult = { message: string; output?: string; fstabBackup?: string; before?: number; after?: number };

export const storageBase = (hostId: string) => `/api/v8/hosts/${encodeURIComponent(hostId)}/storage`;
