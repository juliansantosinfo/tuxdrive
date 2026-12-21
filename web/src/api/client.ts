import type {
  Account,
  AccountPatch,
  ActivityItem,
  ApiErrorPayload,
  AuthSessionResponse,
  AuthStartRequest,
  AuthStartResponse,
  Conflict,
  ConflictResolution,
  CreateFolderRequest,
  DaemonStatus,
  DiskCheckResult,
  GlobalSettings,
  GlobalSettingsUpdate,
  InjectRemoteChangeRequest,
  PanelAuthStatus,
  RelocateAccountRequest,
  RelocateAccountResponse,
  SearchResponse,
  SelectiveSyncRequest,
  TrashFileResponse,
  TreeItem,
  TreeResponse,
  TreeSection,
} from '../types/api';

export class ApiError extends Error {
  code: string;
  status: number;

  constructor(code: string, message: string, status: number) {
    super(message);
    this.name = 'ApiError';
    this.code = code;
    this.status = status;
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  let res: Response;
  const headers = new Headers(init?.headers);
  if (!(init?.body instanceof FormData) && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }
  try {
    res = await fetch(path, {
      ...init,
      headers,
    });
  } catch {
    throw new ApiError(
      'DAEMON_UNREACHABLE',
      'O serviço TuxDrive parece parado. Execute `tuxdrive` ou reinicie o serviço para continuar.',
      0,
    );
  }

  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = null;
    }
  }

  if (!res.ok) {
    const errPayload = data as Partial<ApiErrorPayload> | null;
    const code = errPayload?.error?.code || `HTTP_${res.status}`;
    const message =
      errPayload?.error?.message || `Erro inesperado na comunicação com o TuxDrive (${res.status}).`;
    throw new ApiError(code, message, res.status);
  }

  return data as T;
}

export const api = {
  getPanelStatus: () => request<PanelAuthStatus>('/api/v1/auth/panel-status'),

  panelLogin: (password: string) =>
    request<{ ok: boolean; authenticated: boolean }>('/api/v1/auth/panel-login', {
      method: 'POST',
      body: JSON.stringify({ password }),
    }),

  panelLogout: () =>
    request<{ ok: boolean }>('/api/v1/auth/panel-logout', {
      method: 'POST',
    }),

  getStatus: () => request<DaemonStatus>('/api/v1/status'),

  getSettings: () => request<GlobalSettings>('/api/v1/settings'),

  updateSettings: (payload: GlobalSettingsUpdate) =>
    request<GlobalSettings>('/api/v1/settings', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),

  startAuth: (payload: AuthStartRequest) =>
    request<AuthStartResponse>('/api/v1/auth/start', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  getAuthSession: (sessionId: string) =>
    request<AuthSessionResponse>(`/api/v1/auth/sessions/${encodeURIComponent(sessionId)}`),

  completeAuthSession: (sessionId: string, callbackUrl: string) =>
    request<AuthSessionResponse>(
      `/api/v1/auth/sessions/${encodeURIComponent(sessionId)}/complete`,
      {
        method: 'POST',
        body: JSON.stringify({ callbackUrl }),
      },
    ),

  listAccounts: () => request<{ accounts: Account[] }>('/api/v1/accounts'),

  getAccount: (accountId: string) =>
    request<Account>(`/api/v1/accounts/${encodeURIComponent(accountId)}`),

  patchAccount: (accountId: string, payload: AccountPatch) =>
    request<Account>(`/api/v1/accounts/${encodeURIComponent(accountId)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  syncAccount: (accountId: string) =>
    request<{ status: string; accountId: string }>(
      `/api/v1/accounts/${encodeURIComponent(accountId)}/sync`,
      { method: 'POST' },
    ),

  pauseAccount: (accountId: string) =>
    request<Account>(`/api/v1/accounts/${encodeURIComponent(accountId)}/pause`, {
      method: 'POST',
    }),

  resumeAccount: (accountId: string) =>
    request<Account>(`/api/v1/accounts/${encodeURIComponent(accountId)}/resume`, {
      method: 'POST',
    }),

  approveDeletions: (accountId: string, action: 'approve_remote_trash' | 'restore_from_remote') =>
    request<Account>(`/api/v1/accounts/${encodeURIComponent(accountId)}/approve-deletions`, {
      method: 'POST',
      body: JSON.stringify({ action }),
    }),

  deleteAccount: (accountId: string, deleteLocalFiles = false) =>
    request<{ deleted: boolean; accountId: string }>(
      `/api/v1/accounts/${encodeURIComponent(accountId)}?deleteLocalFiles=${deleteLocalFiles}`,
      { method: 'DELETE' },
    ),

  relocateAccount: (accountId: string, payload: RelocateAccountRequest) =>
    request<RelocateAccountResponse>(
      `/api/v1/accounts/${encodeURIComponent(accountId)}/relocate`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
      },
    ),

  refreshAccountQuota: (accountId: string) =>
    request<Account>(`/api/v1/accounts/${encodeURIComponent(accountId)}/refresh-quota`, {
      method: 'POST',
    }),

  checkAccountDiskSpace: (accountId: string, path?: string) =>
    request<DiskCheckResult>(
      `/api/v1/accounts/${encodeURIComponent(accountId)}/disk-check${path ? `?path=${encodeURIComponent(path)}` : ''}`,
    ),

  checkSystemDiskSpace: (path: string) =>
    request<DiskCheckResult>(`/api/v1/system/disk-check?path=${encodeURIComponent(path)}`),

  getTree: (accountId: string, section: TreeSection, parentId = 'root') =>
    request<TreeResponse>(
      `/api/v1/accounts/${encodeURIComponent(accountId)}/tree?section=${encodeURIComponent(section)}&parentId=${encodeURIComponent(parentId)}`,
    ),

  searchDrive: (accountId: string, q: string, section?: TreeSection, limit = 50) => {
    const params = new URLSearchParams({ q, limit: String(limit) });
    if (section) params.set('section', section);
    return request<SearchResponse>(
      `/api/v1/accounts/${encodeURIComponent(accountId)}/search?${params.toString()}`,
    );
  },

  createFolder: (accountId: string, payload: CreateFolderRequest) =>
    request<{ item: TreeItem & { section?: TreeSection } }>(
      `/api/v1/accounts/${encodeURIComponent(accountId)}/folders`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
      },
    ),

  uploadFile: (
    accountId: string,
    payload: { section: TreeSection; parentId: string; driveId?: string; file: File },
  ) => {
    const formData = new FormData();
    formData.append('section', payload.section);
    formData.append('parentId', payload.parentId);
    if (payload.driveId) formData.append('driveId', payload.driveId);
    formData.append('file', payload.file);
    return request<{ item: TreeItem & { section?: TreeSection } }>(
      `/api/v1/accounts/${encodeURIComponent(accountId)}/files/upload`,
      {
        method: 'POST',
        body: formData,
      },
    );
  },

  trashFile: (accountId: string, driveFileId: string) =>
    request<TrashFileResponse>(
      `/api/v1/accounts/${encodeURIComponent(accountId)}/files/${encodeURIComponent(driveFileId)}`,
      { method: 'DELETE' },
    ),

  updateSelectiveSync: (accountId: string, payload: SelectiveSyncRequest) =>
    request<{ updated: number; rules: SelectiveSyncRequest['rules'] }>(
      `/api/v1/accounts/${encodeURIComponent(accountId)}/selective-sync`,
      {
        method: 'PUT',
        body: JSON.stringify(payload),
      },
    ),

  listConflicts: (status: 'open' | 'resolved' | 'all' = 'open', accountId = '') => {
    const params = new URLSearchParams({ status });
    if (accountId) params.set('accountId', accountId);
    return request<{ conflicts: Conflict[] }>(`/api/v1/conflicts?${params.toString()}`);
  },

  resolveConflict: (conflictId: string, resolution: ConflictResolution) =>
    request<Conflict>(`/api/v1/conflicts/${encodeURIComponent(conflictId)}/resolve`, {
      method: 'POST',
      body: JSON.stringify({ resolution }),
    }),

  resolveAllConflicts: (accountId: string, resolution: ConflictResolution) =>
    request<{ resolvedCount: number }>('/api/v1/conflicts/resolve-all', {
      method: 'POST',
      body: JSON.stringify({ accountId, resolution }),
    }),

  listActivity: (limit = 50, accountId = '') => {
    const params = new URLSearchParams({ limit: String(limit) });
    if (accountId) params.set('accountId', accountId);
    return request<{ items: ActivityItem[] }>(`/api/v1/activity?${params.toString()}`);
  },

  injectRemoteChange: (payload: InjectRemoteChangeRequest) =>
    request<{ ok: boolean; driveFileId: string; newChangeToken: string }>(
      '/api/v1/simulator/inject-remote-change',
      {
        method: 'POST',
        body: JSON.stringify(payload),
      },
    ),
};
