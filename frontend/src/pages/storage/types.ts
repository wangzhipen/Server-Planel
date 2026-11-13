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

const list = <T,>(value: unknown): T[] => (Array.isArray(value) ? (value as T[]) : []);
const count = (value: unknown) => (typeof value === "number" && Number.isFinite(value) ? value : 0);

/** The overview with every list an array: a server sent null for an empty
 * list (a host without swap), which crashed the page. */
export function normalizeOverview(value: unknown): StorageOverview {
  const raw = (value && typeof value === "object" ? value : {}) as Partial<Record<keyof StorageOverview, unknown>>;
  const swap = (raw.swap && typeof raw.swap === "object" ? raw.swap : {}) as Record<string, unknown>;
  return {
    devices: list<StorageDevice>(raw.devices),
    filesystems: list<StorageFilesystem>(raw.filesystems),
    fstab: list<FstabEntry>(raw.fstab),
    swap: { entries: list<SwapEntry>(swap.entries), total: count(swap.total), used: count(swap.used), swappiness: count(swap.swappiness), memTotal: count(swap.memTotal), memAvailable: count(swap.memAvailable) },
    tools: raw.tools && typeof raw.tools === "object" ? (raw.tools as Record<string, boolean>) : {},
  };
}
