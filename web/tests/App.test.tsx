import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from '../src/App';
import type {
  Account,
  ActivityItem,
  Conflict,
  DaemonStatus,
  DiskCheckResult,
  GlobalSettings,
  TreeItem,
} from '../src/types/api';

class MockEventSource {
  static instances: MockEventSource[] = [];
  url: string;
  listeners: Record<string, ((ev: MessageEvent) => void)[]> = {};
  onmessage: ((ev: MessageEvent) => void) | null = null;
  closed = false;

  constructor(url: string) {
    this.url = url;
    MockEventSource.instances.push(this);
  }

  addEventListener(type: string, cb: (ev: MessageEvent) => void) {
    this.listeners[type] = this.listeners[type] ?? [];
    this.listeners[type].push(cb);
  }

  removeEventListener(type: string, cb: (ev: MessageEvent) => void) {
    this.listeners[type] = (this.listeners[type] ?? []).filter((f) => f !== cb);
  }

  emit(type: string, payload: unknown) {
    const ev = new MessageEvent(type, { data: JSON.stringify(payload) });
    for (const cb of this.listeners[type] ?? []) {
      cb(ev);
    }
    if (type === 'message' && this.onmessage) {
      this.onmessage(ev);
    }
  }

  close() {
    this.closed = true;
  }
}

function makeAccount(overrides: Partial<Account> = {}): Account {
  return {
    id: 'acc_01',
    email: 'julian@simulador.local',
    displayName: 'Julian Santos',
    avatarUrl: '',
    provider: 'simulator',
    localRootPath: '/var/lib/openbot/TuxDrive/julian',
    status: 'active',
    lastError: '',
    googleDocsMode: 'shortcut',
    syncMyDrive: true,
    syncSharedWithMe: true,
    syncSharedDrives: true,
    quotaUsedBytes: 10485760,
    quotaTotalBytes: 16106127360,
    trackedFilesCount: 42,
    openConflictsCount: 0,
    pendingDeletesCount: 0,
    lastSyncedAt: '2026-12-20T06:15:00Z',
    accountIgnorePatterns: '*.tmp',
    ...overrides,
  };
}

function makeSettings(overrides: Partial<GlobalSettings> = {}): GlobalSettings {
  return {
    oauthClientId: '',
    hasOauthClientSecret: false,
    syncIntervalSeconds: 30,
    maxConcurrentTransfers: 4,
    massDeleteThreshold: 25,
    desktopNotifications: true,
    bandwidthLimitKbps: 0,
    globalIgnorePatterns: '.tuxdrive/**\n*.swp',
    scheduleEnabled: false,
    scheduleRules: [],
    ...overrides,
  };
}

function makeStatus(accounts: Account[], settings: GlobalSettings): DaemonStatus {
  const openConflicts = accounts.reduce((sum, a) => sum + a.openConflictsCount, 0);
  const pendingDeleteApprovals = accounts.reduce((sum, a) => sum + a.pendingDeletesCount, 0);
  const totalTrackedFiles = accounts.reduce((sum, a) => sum + a.trackedFilesCount, 0);
  return {
    version: '1.0.0',
    uptimeSeconds: 120,
    daemonState: openConflicts > 0 || pendingDeleteApprovals > 0 ? 'attention_required' : 'idle',
    simulatorRunning: true,
    simulatorUrl: 'http://127.0.0.1:8385',
    oauthConfigured: Boolean(
      settings.oauthSource === 'builtin' ||
        (settings.oauthClientId && settings.hasOauthClientSecret) ||
        settings.builtinOauthAvailable,
    ),
    builtinOauthAvailable: Boolean(settings.builtinOauthAvailable),
    oauthSource:
      settings.oauthSource ??
      (settings.oauthClientId && settings.hasOauthClientSecret
        ? 'custom'
        : settings.builtinOauthAvailable
          ? 'builtin'
          : 'none'),
    summary: {
      totalAccounts: accounts.length,
      activeAccounts: accounts.filter((a) => a.status === 'active').length,
      syncingItems: 0,
      openConflicts,
      pendingDeleteApprovals,
      totalTrackedFiles,
    },
  };
}

interface MockBackendState {
  accounts: Account[];
  settings: GlobalSettings;
  treeItems: TreeItem[];
  conflicts: Conflict[];
  activities: ActivityItem[];
  panelAuthRequired?: boolean;
  panelAuthenticated?: boolean;
  diskCheckResolver?: (path: string) => DiskCheckResult;
  refreshedQuota?: { quotaUsedBytes: number; quotaTotalBytes: number };
  calls: { method: string; url: string; body?: unknown }[];
}

function setupMockFetch(initial: Partial<MockBackendState> = {}): MockBackendState {
  const state: MockBackendState = {
    accounts: initial.accounts ?? [],
    settings: initial.settings ?? makeSettings(),
    treeItems: initial.treeItems ?? [
      {
        driveFileId: 'fld_projetos',
        parentId: 'root',
        name: 'Projetos 2026',
        mimeType: 'application/vnd.google-apps.folder',
        isFolder: true,
        isGoogleDoc: false,
        sizeBytes: 0,
        modifiedTime: '2026-12-20T05:00:00Z',
        webViewLink: 'https://drive.google.com/drive/folders/fld_projetos',
        selected: true,
        syncState: 'synced',
        localRelPath: 'Meu Drive/Projetos 2026',
      },
    ],
    conflicts: initial.conflicts ?? [],
    activities: initial.activities ?? [],
    panelAuthRequired: initial.panelAuthRequired ?? false,
    panelAuthenticated: initial.panelAuthenticated ?? true,
    diskCheckResolver: initial.diskCheckResolver,
    refreshedQuota: initial.refreshedQuota,
    calls: [],
  };

  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input.toString();
      const method = (init?.method || 'GET').toUpperCase();
      const body =
        init?.body instanceof FormData
          ? init.body
          : init?.body
            ? JSON.parse(init.body as string)
            : undefined;
      state.calls.push({ method, url, body });

      const json = (data: unknown, status = 200) =>
        new Response(JSON.stringify(data), {
          status,
          headers: { 'Content-Type': 'application/json' },
        });

      if (url === '/api/v1/auth/panel-status' && method === 'GET') {
        return json({
          authRequired: Boolean(state.panelAuthRequired),
          authenticated: Boolean(state.panelAuthenticated),
          remoteAccessEnabled: Boolean(state.panelAuthRequired),
          listenAddr: state.panelAuthRequired ? '0.0.0.0:58384' : '127.0.0.1:58384',
          activeListenAddr: state.panelAuthRequired ? '0.0.0.0:58384' : '127.0.0.1:58384',
          restartRequired: false,
        });
      }

      if (url === '/api/v1/auth/panel-login' && method === 'POST') {
        if (body.password === 'segredo123') {
          state.panelAuthenticated = true;
          return json({ ok: true, authenticated: true });
        }
        return json({ error: { code: 'INVALID_PASSWORD', message: 'Senha incorreta.' } }, 401);
      }

      if (url === '/api/v1/auth/panel-logout' && method === 'POST') {
        state.panelAuthenticated = false;
        return json({ ok: true });
      }

      if (url === '/api/v1/status' && method === 'GET') {
        return json(makeStatus(state.accounts, state.settings));
      }

      if (url === '/api/v1/settings' && method === 'GET') {
        return json(state.settings);
      }

      if (url === '/api/v1/settings' && method === 'PUT') {
        state.settings = {
          ...state.settings,
          ...body,
          hasOauthClientSecret: Boolean(body.oauthClientSecret) || state.settings.hasOauthClientSecret,
        };
        return json(state.settings);
      }

      if (url === '/api/v1/accounts' && method === 'GET') {
        return json({ accounts: state.accounts });
      }

      if (url === '/api/v1/auth/start' && method === 'POST') {
        if (body.provider === 'simulator') {
          const newAcc = makeAccount({
            id: `acc_0${state.accounts.length + 1}`,
            email: body.simulatorEmail || 'julian@simulador.local',
            displayName: body.simulatorDisplayName || 'Julian Workspace',
            localRootPath: body.localRootPath,
            googleDocsMode: body.googleDocsMode,
          });
          state.accounts.push(newAcc);
          return json({
            sessionId: 'auth_sim_01',
            status: 'completed',
            authUrl: '',
            callbackUrl: '',
            account: newAcc,
          });
        }
        return json({
          sessionId: 'auth_google_01',
          status: 'pending_browser',
          authUrl: 'https://accounts.google.com/o/oauth2/v2/auth?client_id=test',
          callbackUrl: 'http://127.0.0.1:43125/oauth/callback',
          account: null,
        });
      }

      if (url === '/api/v1/auth/sessions/auth_google_01/complete' && method === 'POST') {
        const googleAcc = makeAccount({
          id: 'acc_google_remoto',
          email: 'remoto@gmail.com',
          displayName: 'Remoto Google',
          provider: 'google',
          localRootPath: '/home/julian/TuxDrive/google',
        });
        state.accounts.push(googleAcc);
        return json({
          sessionId: 'auth_google_01',
          status: 'completed',
          error: '',
          account: googleAcc,
        });
      }

      if (url.endsWith('/relocate') && method === 'POST') {
        const previousPath = state.accounts[0]?.localRootPath || '';
        if (state.accounts[0]) {
          state.accounts[0].localRootPath = body.newLocalRootPath;
        }
        return json({
          account: state.accounts[0],
          previousPath,
          newPath: body.newLocalRootPath,
          mode: body.mode,
        });
      }

      if (url.startsWith('/api/v1/accounts/') && url.includes('/tree')) {
        const u = new URL(url, 'http://127.0.0.1');
        const parentId = u.searchParams.get('parentId') || 'root';
        const items = state.treeItems.filter((it) => (it.parentId || 'root') === parentId);
        return json({
          accountId: state.accounts[0]?.id ?? 'acc_01',
          section: u.searchParams.get('section') || 'my_drive',
          parentId,
          items,
        });
      }

      if (url.startsWith('/api/v1/accounts/') && url.includes('/search?')) {
        const u = new URL(url, 'http://127.0.0.1');
        const q = (u.searchParams.get('q') || '').trim().toLowerCase();
        const items = state.treeItems
          .filter((it) => it.name.toLowerCase().includes(q))
          .map((it) => ({
            ...it,
            section: (it as TreeItem & { section?: string }).section || 'my_drive',
          }));
        return json({
          query: q,
          section: u.searchParams.get('section') || '',
          items,
          truncated: false,
        });
      }

      if (url.match(/^\/api\/v1\/accounts\/[^/]+\/folders$/) && method === 'POST') {
        const created: TreeItem = {
          driveFileId: `fld_new_${state.treeItems.length + 1}`,
          parentId: body.parentId || 'root',
          name: body.name,
          mimeType: 'application/vnd.google-apps.folder',
          isFolder: true,
          isGoogleDoc: false,
          sizeBytes: 0,
          modifiedTime: '2026-12-21T10:00:00Z',
          webViewLink: `https://drive.google.com/drive/folders/fld_new_${state.treeItems.length + 1}`,
          selected: true,
          syncState: 'synced',
          localRelPath: `Meu Drive/${body.name}`,
        };
        state.treeItems.push(created);
        return json({ item: { ...created, section: body.section } }, 201);
      }

      if (url.match(/^\/api\/v1\/accounts\/[^/]+\/files\/upload$/) && method === 'POST') {
        const fd = body as FormData;
        const file = fd.get('file') as File;
        const parentId = (fd.get('parentId') as string) || 'root';
        const section = (fd.get('section') as string) || 'my_drive';
        const created: TreeItem = {
          driveFileId: `file_up_${state.treeItems.length + 1}`,
          parentId,
          name: file?.name || 'upload.bin',
          mimeType: file?.type || 'application/octet-stream',
          isFolder: false,
          isGoogleDoc: false,
          sizeBytes: file?.size || 128,
          modifiedTime: '2026-12-21T10:05:00Z',
          webViewLink: `https://drive.google.com/file/d/file_up_${state.treeItems.length + 1}`,
          selected: true,
          syncState: 'synced',
          localRelPath: `Meu Drive/${file?.name || 'upload.bin'}`,
        };
        state.treeItems.push(created);
        return json({ item: { ...created, section } }, 201);
      }

      if (url.match(/^\/api\/v1\/accounts\/[^/]+\/files\/[^/]+$/) && method === 'DELETE') {
        const driveFileId = decodeURIComponent(url.split('/').pop() || '');
        state.treeItems = state.treeItems.filter((it) => it.driveFileId !== driveFileId);
        return json({ trashed: true, driveFileId });
      }

      if (url.endsWith('/selective-sync') && method === 'PUT') {
        for (const rule of body.rules) {
          const item = state.treeItems.find((i) => i.driveFileId === rule.driveFolderId);
          if (item) item.selected = rule.enabled;
        }
        return json({ updated: body.rules.length, rules: body.rules });
      }

      if (url.endsWith('/sync') && method === 'POST') {
        return json({ status: 'sync_triggered', accountId: 'acc_01' }, 202);
      }

      if (url.endsWith('/approve-deletions') && method === 'POST') {
        const acc = state.accounts[0];
        if (acc) {
          acc.status = 'active';
          acc.pendingDeletesCount = 0;
        }
        return json(acc);
      }

      if (url === '/api/v1/simulator/inject-remote-change' && method === 'POST') {
        return json({ ok: true, driveFileId: 'sim_file_99', newChangeToken: '20' });
      }

      if (url.startsWith('/api/v1/conflicts?') && method === 'GET') {
        const u = new URL(url, 'http://127.0.0.1');
        const st = u.searchParams.get('status') || 'open';
        const filtered =
          st === 'all' ? state.conflicts : state.conflicts.filter((c) => c.status === st);
        return json({ conflicts: filtered });
      }

      if (url === '/api/v1/conflicts/resolve-all' && method === 'POST') {
        let resolvedCount = 0;
        for (const c of state.conflicts) {
          if (c.status === 'open') {
            c.status = 'resolved';
            c.resolution = body.resolution;
            resolvedCount += 1;
          }
        }
        if (state.accounts[0]) state.accounts[0].openConflictsCount = 0;
        return json({ resolvedCount });
      }

      if (url.match(/\/api\/v1\/conflicts\/[^/]+\/resolve$/) && method === 'POST') {
        const id = url.split('/')[4];
        const c = state.conflicts.find((x) => x.id === id);
        if (c) {
          c.status = 'resolved';
          c.resolution = body.resolution;
        }
        if (state.accounts[0]) {
          state.accounts[0].openConflictsCount = state.conflicts.filter(
            (x) => x.status === 'open',
          ).length;
        }
        return json(c);
      }

      if (url.startsWith('/api/v1/activity?') && method === 'GET') {
        return json({ items: state.activities });
      }

      if (url.match(/^\/api\/v1\/accounts\/[^/]+\/refresh-quota$/) && method === 'POST') {
        const acc = state.accounts[0];
        if (acc && state.refreshedQuota) {
          acc.quotaUsedBytes = state.refreshedQuota.quotaUsedBytes;
          acc.quotaTotalBytes = state.refreshedQuota.quotaTotalBytes;
        }
        return json(acc);
      }

      if (url.match(/^\/api\/v1\/accounts\/[^/]+\/disk-check/) && method === 'GET') {
        const u = new URL(url, 'http://127.0.0.1');
        const requestedPath = u.searchParams.get('path') || state.accounts[0]?.localRootPath || '/home/julian/TuxDrive';
        if (state.diskCheckResolver) {
          return json(state.diskCheckResolver(requestedPath));
        }
        return json({
          resolvedPath: requestedPath,
          checkedPath: requestedPath,
          freeBytes: 120 * 1024 ** 3,
          totalBytes: 500 * 1024 ** 3,
          usedBytes: 380 * 1024 ** 3,
          driveRequiredBytes: 10 * 1024 ** 3,
          sufficient: true,
          status: 'ok',
          message: 'Espaço disponível suficiente.',
        });
      }

      if (url.startsWith('/api/v1/system/disk-check') && method === 'GET') {
        const u = new URL(url, 'http://127.0.0.1');
        const requestedPath = u.searchParams.get('path') || '/home/julian/TuxDrive';
        if (state.diskCheckResolver) {
          return json(state.diskCheckResolver(requestedPath));
        }
        return json({
          resolvedPath: requestedPath,
          checkedPath: requestedPath,
          freeBytes: 120 * 1024 ** 3,
          totalBytes: 500 * 1024 ** 3,
          usedBytes: 380 * 1024 ** 3,
          driveRequiredBytes: 0,
          sufficient: true,
          status: 'ok',
          message: 'Espaço disponível suficiente.',
        });
      }

      if (url.match(/^\/api\/v1\/accounts\/[^/]+$/) && method === 'GET') {
        return json(state.accounts[0]);
      }

      if (url.match(/^\/api\/v1\/accounts\/[^/]+$/) && method === 'PATCH') {
        state.accounts[0] = { ...state.accounts[0], ...body };
        return json(state.accounts[0]);
      }

      return json({ error: { code: 'NOT_FOUND', message: `Rota não mockada: ${method} ${url}` } }, 404);
    }),
  );

  return state;
}

describe('TuxDrive Web UI', () => {
  beforeEach(() => {
    const storageMap = new Map<string, string>();
    const mockStorage = {
      getItem: (key: string) => storageMap.get(key) ?? null,
      setItem: (key: string, value: string) => {
        storageMap.set(key, String(value));
      },
      removeItem: (key: string) => {
        storageMap.delete(key);
      },
      clear: () => {
        storageMap.clear();
      },
      key: (index: number) => Array.from(storageMap.keys())[index] ?? null,
      get length() {
        return storageMap.size;
      },
    };
    Object.defineProperty(window, 'localStorage', {
      value: mockStorage,
      configurable: true,
    });
    MockEventSource.instances = [];
    vi.stubGlobal('EventSource', MockEventSource as unknown as typeof EventSource);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('exibe estado zero e conecta conta no Simulador em 1 clique', async () => {
    const user = userEvent.setup();
    const state = setupMockFetch({ accounts: [] });

    render(<App />);

    expect(await screen.findByText('Bem-vindo ao TuxDrive')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /Conectar Primeira Conta/i }));

    const dialog = screen.getByRole('dialog');
    expect(within(dialog).getByText('Conectar nova conta ao TuxDrive')).toBeInTheDocument();

    await user.click(within(dialog).getByRole('button', { name: /Conectar no Simulador \(1 clique\)/i }));

    await waitFor(() => {
      expect(screen.getByText('julian@simulador.local')).toBeInTheDocument();
    });
    expect(state.calls.some((c) => c.url === '/api/v1/auth/start' && c.method === 'POST')).toBe(true);
    expect(screen.getByText('Projetos 2026')).toBeInTheDocument();
  });

  it('abre diálogo de proteção ao desmarcar pasta no Selective Sync', async () => {
    const user = userEvent.setup();
    const state = setupMockFetch({ accounts: [makeAccount()] });

    render(<App />);

    const checkbox = await screen.findByLabelText('Sincronizar pasta Projetos 2026');
    expect(checkbox).toBeChecked();

    await user.click(checkbox);
    expect(screen.getByText('1 alteração pendente')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Aplicar Seleção' }));
    expect(
      screen.getByText('O que fazer com as cópias locais das pastas desmarcadas?'),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Confirmar Seleção' }));

    await waitFor(() => {
      const putCall = state.calls.find((c) => c.url.endsWith('/selective-sync') && c.method === 'PUT');
      expect(putCall).toBeDefined();
      expect((putCall?.body as { removeUnselectedLocalCopies: boolean }).removeUnselectedLocalCopies).toBe(false);
    });
  });

  it('exibe conflitos lado a lado e permite resolução em lote (Resolver Todos)', async () => {
    const user = userEvent.setup();
    const conflicts: Conflict[] = [
      {
        id: 'cfl_01',
        accountId: 'acc_01',
        accountEmail: 'julian@simulador.local',
        driveFileId: 'file_1',
        originalRelPath: 'Meu Drive/orcamento.xlsx',
        conflictRelPath: 'Meu Drive/orcamento (Conflito Local).xlsx',
        reason: 'concurrent_edit',
        localSizeBytes: 48200,
        remoteSizeBytes: 51900,
        localModifiedAt: '2026-12-20T06:09:50Z',
        remoteModifiedAt: '2026-12-20T06:09:55Z',
        status: 'open',
        resolution: '',
        detectedAt: '2026-12-20T06:10:00Z',
        resolvedAt: '',
      },
      {
        id: 'cfl_02',
        accountId: 'acc_01',
        accountEmail: 'julian@simulador.local',
        driveFileId: 'file_2',
        originalRelPath: 'Meu Drive/contrato.pdf',
        conflictRelPath: 'Meu Drive/contrato (Conflito Local).pdf',
        reason: 'concurrent_edit',
        localSizeBytes: 12000,
        remoteSizeBytes: 14000,
        localModifiedAt: '2026-12-20T06:11:00Z',
        remoteModifiedAt: '2026-12-20T06:11:10Z',
        status: 'open',
        resolution: '',
        detectedAt: '2026-12-20T06:11:20Z',
        resolvedAt: '',
      },
    ];

    const state = setupMockFetch({
      accounts: [makeAccount({ openConflictsCount: 2 })],
      conflicts,
    });

    render(<App />);

    const conflictsTab = await screen.findByRole('tab', { name: /Conflitos/i });
    await user.click(conflictsTab);

    expect(await screen.findByRole('heading', { name: 'Meu Drive/orcamento.xlsx' })).toBeInTheDocument();
    expect(screen.getByText('Resolução em lote (2 conflitos abertos)')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Resolver Todos (2)' }));

    await waitFor(() => {
      expect(
        state.calls.some((c) => c.url === '/api/v1/conflicts/resolve-all' && c.method === 'POST'),
      ).toBe(true);
    });
    expect(
      await screen.findByText(
        'Nenhum conflito pendente. Seus arquivos estão em harmonia entre o computador e a nuvem.',
      ),
    ).toBeInTheDocument();
  });

  it('exibe banner crítico do disjuntor anti-deleção e restaura arquivos da nuvem', async () => {
    const user = userEvent.setup();
    const state = setupMockFetch({
      accounts: [makeAccount({ status: 'mass_delete_paused', pendingDeletesCount: 31 })],
    });

    render(<App />);

    const alert = await screen.findByRole('alert');
    expect(within(alert).getByText('Sincronização pausada por segurança')).toBeInTheDocument();
    expect(within(alert).getByText(/31 arquivos/)).toBeInTheDocument();

    await user.click(within(alert).getByRole('button', { name: 'Restaurar arquivos da nuvem' }));

    await waitFor(() => {
      const call = state.calls.find((c) => c.url.endsWith('/approve-deletions'));
      expect(call).toBeDefined();
      expect((call?.body as { action: string }).action).toBe('restore_from_remote');
    });
  });

  it('dispara simulação de evento na nuvem pelo menu do cabeçalho', async () => {
    const user = userEvent.setup();
    const state = setupMockFetch({ accounts: [makeAccount()] });

    render(<App />);

    const simBtn = await screen.findByRole('button', { name: /Simular evento na nuvem/i });
    await user.click(simBtn);
    await user.click(screen.getByRole('menuitem', { name: /Criar\/Editar arquivo na nuvem/i }));

    await waitFor(() => {
      expect(
        state.calls.some(
          (c) => c.url === '/api/v1/simulator/inject-remote-change' && c.method === 'POST',
        ),
      ).toBe(true);
    });
  });

  it('adiciona preset .driveignore em 1 clique nas configurações globais e recebe SSE ao vivo', async () => {
    const user = userEvent.setup();
    const state = setupMockFetch({ accounts: [makeAccount()] });

    render(<App />);

    await screen.findByText('julian@simulador.local');

    // Emit SSE activity_added
    act(() => {
      MockEventSource.instances[0].emit('sync_update', {
        type: 'activity_added',
        activity: {
          id: 99,
          accountId: 'acc_01',
          accountEmail: 'julian@simulador.local',
          action: 'upload',
          severity: 'success',
          itemPath: 'Meu Drive/relatorio-ao-vivo.pdf',
          message: 'Enviado via SSE',
          bytesTransferred: 2048,
          createdAt: '2026-12-20T06:20:00Z',
        },
      });
    });

    await user.click(screen.getByRole('tab', { name: 'Atividades' }));
    expect(await screen.findByText('Meu Drive/relatorio-ao-vivo.pdf')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Configurações Globais' }));
    const dialog = screen.getByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: 'node_modules/**' }));
    await user.click(within(dialog).getByRole('button', { name: 'Salvar Configurações' }));

    await waitFor(() => {
      const putCall = state.calls.find((c) => c.url === '/api/v1/settings' && c.method === 'PUT');
      expect(putCall).toBeDefined();
      expect((putCall?.body as { globalIgnorePatterns: string }).globalIgnorePatterns).toContain(
        'node_modules/**',
      );
    });
  });

  it('exige Client Secret obrigatório ao conectar Conta Google Real e envia Client ID + Secret', async () => {
    const user = userEvent.setup();
    const state = setupMockFetch({ accounts: [] });

    render(<App />);

    await screen.findByText('Bem-vindo ao TuxDrive');
    await user.click(screen.getByRole('button', { name: /Conectar Primeira Conta/i }));

    const dialog = screen.getByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: /Conta Google Real/i }));

    expect(within(dialog).getByLabelText('Pasta no computador')).toHaveValue('~/TuxDrive/google');

    const clientIdInput = within(dialog).getByLabelText('Client ID do Google Cloud');
    await user.type(clientIdInput, '999-demo.apps.googleusercontent.com');

    await user.click(within(dialog).getByRole('button', { name: 'Conectar com Google' }));

    expect(
      within(dialog).getByText(
        /Informe o Client Secret \(GOCSPX-\.\.\.\) da sua credencial Desktop App do Google Cloud/i,
      ),
    ).toBeInTheDocument();
    expect(state.calls.some((c) => c.url === '/api/v1/auth/start')).toBe(false);

    const secretInput = within(dialog).getByLabelText('Client Secret do Google Cloud (obrigatório)');
    await user.type(secretInput, 'GOCSPX-segredo-teste-123');
    await user.click(within(dialog).getByRole('button', { name: 'Conectar com Google' }));

    await waitFor(() => {
      const startCall = state.calls.find((c) => c.url === '/api/v1/auth/start' && c.method === 'POST');
      expect(startCall).toBeDefined();
      expect(startCall?.body).toMatchObject({
        provider: 'google',
        oauthClientId: '999-demo.apps.googleusercontent.com',
        oauthClientSecret: 'GOCSPX-segredo-teste-123',
      });
    });

    const putCall = state.calls.find((c) => c.url === '/api/v1/settings' && c.method === 'PUT');
    expect(putCall?.body).toMatchObject({
      oauthClientId: '999-demo.apps.googleusercontent.com',
      oauthClientSecret: 'GOCSPX-segredo-teste-123',
    });
  });

  it('importa JSON installed do Google Cloud e preenche Client ID + Client Secret automaticamente', async () => {
    const user = userEvent.setup();
    setupMockFetch({ accounts: [] });

    render(<App />);

    await screen.findByText('Bem-vindo ao TuxDrive');
    await user.click(screen.getByRole('button', { name: /Conectar Primeira Conta/i }));

    const dialog = screen.getByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: /Conta Google Real/i }));

    const fileInput = within(dialog).getByLabelText('Importar JSON do Google Cloud') as HTMLInputElement;
    const jsonPayload = JSON.stringify({
      installed: {
        client_id: 'imported-123.apps.googleusercontent.com',
        client_secret: 'GOCSPX-imported-secret',
      },
    });
    const file = new File([jsonPayload], 'client_secret_demo.json', { type: 'application/json' });
    await user.upload(fileInput, file);

    expect(
      await within(dialog).findByText('Credenciais importadas do JSON! Clique em Salvar ou Conectar.'),
    ).toBeInTheDocument();
    expect(within(dialog).getByLabelText('Client ID do Google Cloud')).toHaveValue(
      'imported-123.apps.googleusercontent.com',
    );
    expect(
      within(dialog).getByLabelText('Client Secret do Google Cloud (obrigatório)'),
    ).toHaveValue('GOCSPX-imported-secret');
  });

  it('exibe badge de cofre criptografado quando hasOauthClientSecret é true', async () => {
    const user = userEvent.setup();
    setupMockFetch({
      accounts: [],
      settings: makeSettings({
        oauthClientId: 'saved-id.apps.googleusercontent.com',
        hasOauthClientSecret: true,
      }),
    });

    render(<App />);

    await screen.findByText('Bem-vindo ao TuxDrive');
    await user.click(screen.getByRole('button', { name: /Conectar Primeira Conta/i }));

    const dialog = screen.getByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: /Conta Google Real/i }));

    expect(within(dialog).getByText('Salvo no cofre criptografado ✓')).toBeInTheDocument();
  });

  it('traduz ACCESS_TOKEN_SCOPE_INSUFFICIENT e abre Reconectar já em modo Google com a pasta da conta', async () => {
    const user = userEvent.setup();
    setupMockFetch({
      accounts: [
        makeAccount({
          id: 'acc_google',
          email: 'julian.santos.info@gmail.com',
          displayName: 'Julian Santos',
          provider: 'google',
          localRootPath: '/home/julian/TuxDrive/google',
          googleDocsMode: 'export_office',
          status: 'needs_reauth',
          lastError: 'googleapi: Error 403: Request had insufficient authentication scopes. ACCESS_TOKEN_SCOPE_INSUFFICIENT',
        }),
      ],
      settings: makeSettings({
        oauthClientId: 'saved-id.apps.googleusercontent.com',
        hasOauthClientSecret: true,
      }),
    });

    render(<App />);

    const alert = await screen.findByRole('alert');
    expect(
      within(alert).getByText(
        /Faltou marcar a permissão do Google Drive durante o login\. Clique em Reconectar/i,
      ),
    ).toBeInTheDocument();

    await user.click(within(alert).getByRole('button', { name: 'Reconectar' }));

    const dialog = screen.getByRole('dialog');
    expect(
      within(dialog).getByText('Reconectar julian.santos.info@gmail.com'),
    ).toBeInTheDocument();
    expect(within(dialog).getByLabelText('Pasta no computador')).toHaveValue(
      '/home/julian/TuxDrive/google',
    );
    expect(
      within(dialog).getByText(/Atenção na tela do Google: marque a caixinha/i),
    ).toBeInTheDocument();
  });

  it('exibe PanelLoginScreen quando acesso remoto exige senha e desbloqueia com panelLogin', async () => {
    const user = userEvent.setup();
    const state = setupMockFetch({
      accounts: [makeAccount()],
      panelAuthRequired: true,
      panelAuthenticated: false,
    });

    render(<App />);

    expect(await screen.findByText('Painel Remoto TuxDrive')).toBeInTheDocument();
    expect(MockEventSource.instances).toHaveLength(0);

    await user.type(screen.getByLabelText('Senha do painel'), 'segredo123');
    await user.click(screen.getByRole('button', { name: 'Entrar no Painel' }));

    expect(await screen.findByText('julian@simulador.local')).toBeInTheDocument();
    expect(
      state.calls.some((c) => c.url === '/api/v1/auth/panel-login' && c.method === 'POST'),
    ).toBe(true);
    expect(screen.getByRole('button', { name: /Sair/i })).toBeInTheDocument();
  });

  it('permite concluir OAuth2 Google manualmente colando URL de callback em servidor remoto', async () => {
    const user = userEvent.setup();
    const state = setupMockFetch({
      accounts: [],
      settings: makeSettings({
        oauthClientId: 'saved-id.apps.googleusercontent.com',
        hasOauthClientSecret: true,
      }),
    });

    render(<App />);

    await screen.findByText('Bem-vindo ao TuxDrive');
    await user.click(screen.getByRole('button', { name: /Conectar Primeira Conta/i }));

    const dialog = screen.getByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: /Conta Google Real/i }));
    await user.click(within(dialog).getByRole('button', { name: 'Conectar com Google' }));

    const callbackInput = await within(dialog).findByLabelText('URL de retorno do Google OAuth2');
    expect(
      within(dialog).getByRole('link', { name: /Abrir página de login do Google/i }),
    ).toBeInTheDocument();

    await user.type(callbackInput, 'http://127.0.0.1:43125/oauth/callback?code=abc123');
    await user.click(within(dialog).getByRole('button', { name: 'Concluir Conexão' }));

    expect(await screen.findByText('remoto@gmail.com')).toBeInTheDocument();
    expect(
      state.calls.some(
        (c) =>
          c.url === '/api/v1/auth/sessions/auth_google_01/complete' &&
          c.method === 'POST',
      ),
    ).toBe(true);
  });

  it('altera pasta local da conta via modal Alterar Pasta Local e envia POST /relocate', async () => {
    const user = userEvent.setup();
    const state = setupMockFetch({ accounts: [makeAccount()] });

    render(<App />);

    await screen.findByText('julian@simulador.local');
    await user.click(screen.getByRole('tab', { name: 'Configurações' }));

    await user.click(screen.getByRole('button', { name: 'Alterar Pasta Local...' }));

    const dialog = screen.getByRole('dialog');
    expect(
      within(dialog).getByText('Alterar pasta local de julian@simulador.local'),
    ).toBeInTheDocument();

    const pathInput = within(dialog).getByLabelText('Novo diretório no computador ou servidor');
    await user.clear(pathInput);
    await user.type(pathInput, '/mnt/storage/GoogleDrive');

    await user.click(within(dialog).getByRole('button', { name: 'Confirmar Alteração' }));

    await waitFor(() => {
      const relocateCall = state.calls.find((c) => c.url.endsWith('/relocate') && c.method === 'POST');
      expect(relocateCall).toBeDefined();
      expect(relocateCall?.body).toEqual({
        newLocalRootPath: '/mnt/storage/GoogleDrive',
        mode: 'move',
      });
    });

    const pathElements = await screen.findAllByText('/mnt/storage/GoogleDrive');
    expect(pathElements.length).toBeGreaterThanOrEqual(1);
  });

  it('OnboardingModal com builtinOauthAvailable conecta Google em 1 clique com dica beta e BYO recolhido', async () => {
    const user = userEvent.setup();
    const state = setupMockFetch({
      accounts: [],
      settings: makeSettings({
        builtinOauthAvailable: true,
        oauthSource: 'builtin',
      }),
    });

    render(<App />);

    await screen.findByText('Bem-vindo ao TuxDrive');
    await user.click(screen.getByRole('button', { name: /Conectar Primeira Conta/i }));

    const dialog = screen.getByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: /Conta Google Real/i }));

    expect(within(dialog).getByText('Credencial oficial do TuxDrive pronta ✓')).toBeInTheDocument();
    expect(within(dialog).getByText(/App não verificado/i)).toBeInTheDocument();
    expect(within(dialog).queryByLabelText('Client ID do Google Cloud')).not.toBeInTheDocument();

    await user.click(within(dialog).getByRole('button', { name: 'Conectar com Google' }));

    await waitFor(() => {
      const startCall = state.calls.find((c) => c.url === '/api/v1/auth/start' && c.method === 'POST');
      expect(startCall).toBeDefined();
      expect(startCall?.body).toMatchObject({
        provider: 'google',
        localRootPath: '~/TuxDrive/google',
      });
    });

    expect(state.calls.some((c) => c.url === '/api/v1/settings' && c.method === 'PUT')).toBe(false);
  });

  it('GlobalSettingsModal permite voltar para credencial oficial enviando clearOauthClientSecret', async () => {
    const user = userEvent.setup();
    const state = setupMockFetch({
      accounts: [makeAccount()],
      settings: makeSettings({
        oauthClientId: 'byo-123.apps.googleusercontent.com',
        hasOauthClientSecret: true,
        builtinOauthAvailable: true,
        oauthSource: 'custom',
      }),
    });

    render(<App />);

    await screen.findByText('julian@simulador.local');
    await user.click(screen.getByRole('button', { name: 'Configurações Globais' }));

    const dialog = screen.getByRole('dialog');
    expect(within(dialog).getByText('Credencial própria (BYO) ativa')).toBeInTheDocument();

    await user.click(
      within(dialog).getByRole('button', { name: 'Voltar a usar credencial oficial' }),
    );

    await waitFor(() => {
      const putCall = state.calls.find((c) => c.url === '/api/v1/settings' && c.method === 'PUT');
      expect(putCall).toBeDefined();
      expect(putCall?.body).toEqual({
        oauthClientId: '',
        clearOauthClientSecret: true,
      });
    });
  });

  it('exibe cota real (300 GB / 5 TB) e atualiza cota via botão Atualizar cota em AccountSettingsTab', async () => {
    const user = userEvent.setup();
    const gb = 1024 ** 3;
    const tb = 1024 ** 4;
    const state = setupMockFetch({
      accounts: [
        makeAccount({
          quotaUsedBytes: 0,
          quotaTotalBytes: 0,
        }),
      ],
      refreshedQuota: {
        quotaUsedBytes: 300 * gb,
        quotaTotalBytes: 5 * tb,
      },
    });

    render(<App />);

    expect(await screen.findByText('Cota pendente')).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: 'Configurações' }));
    expect(await screen.findByText('Aguardando leitura')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Atualizar cota' }));

    await waitFor(() => {
      expect(
        state.calls.some((c) => c.url === '/api/v1/accounts/acc_01/refresh-quota' && c.method === 'POST'),
      ).toBe(true);
    });

    expect(await screen.findByText('300 GB de 5.0 TB (6%)')).toBeInTheDocument();
    expect(screen.getByText('300 GB')).toBeInTheDocument();
    expect(screen.getByText('5.0 TB')).toBeInTheDocument();
  });

  it('exibe alerta vermelho de espaço insuficiente no modal Alterar Pasta Local', async () => {
    const user = userEvent.setup();
    const gb = 1024 ** 3;
    setupMockFetch({
      accounts: [makeAccount()],
      diskCheckResolver: (path) => {
        if (path.includes('/disco-cheio')) {
          return {
            resolvedPath: path,
            checkedPath: path,
            freeBytes: 5 * gb,
            totalBytes: 50 * gb,
            usedBytes: 45 * gb,
            driveRequiredBytes: 100 * gb,
            sufficient: false,
            status: 'insufficient',
            message: 'Espaço insuficiente.',
          };
        }
        return {
          resolvedPath: path,
          checkedPath: path,
          freeBytes: 120 * gb,
          totalBytes: 500 * gb,
          usedBytes: 380 * gb,
          driveRequiredBytes: 100 * gb,
          sufficient: true,
          status: 'ok',
          message: 'Espaço suficiente.',
        };
      },
    });

    render(<App />);

    await screen.findByText('julian@simulador.local');
    await user.click(screen.getByRole('tab', { name: 'Configurações' }));

    await user.click(screen.getByRole('button', { name: 'Alterar Pasta Local...' }));

    const dialog = screen.getByRole('dialog');
    const pathInput = within(dialog).getByLabelText('Novo diretório no computador ou servidor');
    await user.clear(pathInput);
    await user.type(pathInput, '/mnt/disco-cheio/Drive');

    expect(
      await within(dialog).findByText(
        /Espaço livre insuficiente \(5\.0 GB livres para ~100 GB no Google Drive\)/i,
        {},
        { timeout: 2000 },
      ),
    ).toBeInTheDocument();
  });

  it('permite ativar agendamento, adicionar e editar regra de horário e salvar em PUT /api/v1/settings', async () => {
    const user = userEvent.setup();
    const state = setupMockFetch({ accounts: [makeAccount()] });

    render(<App />);

    await screen.findByText('julian@simulador.local');
    await user.click(screen.getByRole('button', { name: 'Configurações Globais' }));

    const dialog = screen.getByRole('dialog');
    expect(within(dialog).getByText('Agendamento e Janelas de Horário')).toBeInTheDocument();

    await user.click(within(dialog).getByLabelText('Ativar agendamento de horários'));
    await user.click(within(dialog).getByRole('button', { name: 'Adicionar regra' }));

    expect(within(dialog).getByText('Regra 1')).toBeInTheDocument();

    await user.click(within(dialog).getByRole('button', { name: 'Sáb' }));

    const startInput = within(dialog).getByLabelText('Início');
    await user.clear(startInput);
    await user.type(startInput, '08:30');

    const endInput = within(dialog).getByLabelText('Fim');
    await user.clear(endInput);
    await user.type(endInput, '17:30');

    await user.selectOptions(within(dialog).getByLabelText('Ação na janela'), 'limit_bandwidth');

    const bwInput = within(dialog).getByLabelText('Limite de banda (KB/s)');
    await user.clear(bwInput);
    await user.type(bwInput, '256');

    await user.click(within(dialog).getByRole('button', { name: 'Salvar Configurações' }));

    await waitFor(() => {
      const putCall = state.calls.find((c) => c.url === '/api/v1/settings' && c.method === 'PUT');
      expect(putCall).toBeDefined();
      const payload = putCall?.body as {
        scheduleEnabled: boolean;
        scheduleRules: Array<{
          enabled: boolean;
          days: number[];
          startTime: string;
          endTime: string;
          action: string;
          bandwidthLimitKbps: number;
        }>;
      };
      expect(payload.scheduleEnabled).toBe(true);
      expect(payload.scheduleRules).toHaveLength(1);
      expect(payload.scheduleRules[0]).toMatchObject({
        enabled: true,
        days: [1, 2, 3, 4, 5, 6],
        startTime: '08:30',
        endTime: '17:30',
        action: 'limit_bandwidth',
        bandwidthLimitKbps: 256,
      });
    });
  });

  it('alterna entre Lista e Cartões no explorador com persistência em localStorage e navega com Voltar', async () => {
    const user = userEvent.setup();
    setupMockFetch({
      accounts: [makeAccount()],
      treeItems: [
        {
          driveFileId: 'fld_alpha',
          parentId: 'root',
          name: 'Alpha',
          mimeType: 'application/vnd.google-apps.folder',
          isFolder: true,
          isGoogleDoc: false,
          sizeBytes: 0,
          modifiedTime: '2026-12-20T05:00:00Z',
          webViewLink: 'https://drive.google.com/drive/folders/fld_alpha',
          selected: true,
          syncState: 'synced',
          localRelPath: 'Meu Drive/Alpha',
        },
        {
          driveFileId: 'file_sub',
          parentId: 'fld_alpha',
          name: 'subarquivo.pdf',
          mimeType: 'application/pdf',
          isFolder: false,
          isGoogleDoc: false,
          sizeBytes: 2048,
          modifiedTime: '2026-12-20T06:00:00Z',
          webViewLink: 'https://drive.google.com/file/d/file_sub',
          selected: true,
          syncState: 'synced',
          localRelPath: 'Meu Drive/Alpha/subarquivo.pdf',
        },
      ],
    });

    render(<App />);
    await screen.findByText('Alpha');

    const listBtn = screen.getByRole('button', { name: 'Lista' });
    const gridBtn = screen.getByRole('button', { name: 'Cartões' });
    expect(listBtn).toHaveAttribute('aria-pressed', 'true');
    expect(gridBtn).toHaveAttribute('aria-pressed', 'false');

    await user.click(gridBtn);
    expect(gridBtn).toHaveAttribute('aria-pressed', 'true');
    expect(window.localStorage.getItem('tuxdrive_explorer_view_mode')).toBe('grid');

    const card = screen.getByTestId('explorer-card-fld_alpha');
    await user.click(card);

    expect(await screen.findByText('subarquivo.pdf')).toBeInTheDocument();
    const backBtn = screen.getByRole('button', { name: 'Voltar' });
    await user.click(backBtn);

    expect(await screen.findByText('Alpha')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Voltar' })).not.toBeInTheDocument();
  });

  it('ordena itens por Nome, Data e Tamanho mantendo pastas antes de arquivos e permite seleção em lote', async () => {
    const user = userEvent.setup();
    setupMockFetch({
      accounts: [makeAccount()],
      treeItems: [
        {
          driveFileId: 'file_pequeno',
          parentId: 'root',
          name: 'a-pequeno.txt',
          mimeType: 'text/plain',
          isFolder: false,
          isGoogleDoc: false,
          sizeBytes: 100,
          modifiedTime: '2026-12-20T01:00:00Z',
          webViewLink: 'https://drive.google.com/file/d/file_pequeno',
          selected: true,
          syncState: 'synced',
          localRelPath: 'Meu Drive/a-pequeno.txt',
        },
        {
          driveFileId: 'fld_zeta',
          parentId: 'root',
          name: 'Zeta',
          mimeType: 'application/vnd.google-apps.folder',
          isFolder: true,
          isGoogleDoc: false,
          sizeBytes: 0,
          modifiedTime: '2026-12-20T02:00:00Z',
          webViewLink: 'https://drive.google.com/drive/folders/fld_zeta',
          selected: true,
          syncState: 'synced',
          localRelPath: 'Meu Drive/Zeta',
        },
        {
          driveFileId: 'fld_beta',
          parentId: 'root',
          name: 'Beta',
          mimeType: 'application/vnd.google-apps.folder',
          isFolder: true,
          isGoogleDoc: false,
          sizeBytes: 0,
          modifiedTime: '2026-12-20T04:00:00Z',
          webViewLink: 'https://drive.google.com/drive/folders/fld_beta',
          selected: false,
          syncState: 'ignored',
          localRelPath: 'Meu Drive/Beta',
        },
        {
          driveFileId: 'file_grande',
          parentId: 'root',
          name: 'z-grande.bin',
          mimeType: 'application/octet-stream',
          isFolder: false,
          isGoogleDoc: false,
          sizeBytes: 50000,
          modifiedTime: '2026-12-20T03:00:00Z',
          webViewLink: 'https://drive.google.com/file/d/file_grande',
          selected: true,
          syncState: 'synced',
          localRelPath: 'Meu Drive/z-grande.bin',
        },
      ],
    });

    render(<App />);
    await screen.findByText('Beta');

    const getOrder = () => {
      const tree = screen.getByRole('tree');
      const labels = Array.from(tree.querySelectorAll('[role="treeitem"]')).map(
        (el) => el.textContent || '',
      );
      return labels;
    };

    // Default: name asc, folders before files -> Beta, Zeta, a-pequeno.txt, z-grande.bin
    let order = getOrder();
    expect(order[0]).toContain('Beta');
    expect(order[1]).toContain('Zeta');
    expect(order[2]).toContain('a-pequeno.txt');
    expect(order[3]).toContain('z-grande.bin');

    // Sort by modifiedAt asc -> Zeta (02:00), Beta (04:00), a-pequeno.txt (01:00), z-grande.bin (03:00)
    await user.selectOptions(screen.getByLabelText('Ordenar por'), 'modifiedAt');
    order = getOrder();
    expect(order[0]).toContain('Zeta');
    expect(order[1]).toContain('Beta');
    expect(order[2]).toContain('a-pequeno.txt');
    expect(order[3]).toContain('z-grande.bin');

    // Sort by sizeBytes desc -> folders still first, z-grande.bin (50000) before a-pequeno.txt (100)
    await user.selectOptions(screen.getByLabelText('Ordenar por'), 'sizeBytes');
    await user.click(screen.getByRole('button', { name: 'Ordem crescente' }));
    order = getOrder();
    expect(order[0]).toContain('Beta');
    expect(order[1]).toContain('Zeta');
    expect(order[2]).toContain('z-grande.bin');
    expect(order[3]).toContain('a-pequeno.txt');

    // Batch check all visible folders (Beta goes false -> true)
    await user.click(screen.getByRole('button', { name: 'Marcar pastas' }));
    expect(screen.getByLabelText('Sincronizar pasta Beta')).toBeChecked();
    expect(screen.getByLabelText('Sincronizar pasta Zeta')).toBeChecked();

    // Batch uncheck all visible folders (Zeta goes true -> false, Beta returns to false)
    await user.click(screen.getByRole('button', { name: 'Desmarcar pastas' }));
    expect(screen.getByLabelText('Sincronizar pasta Beta')).not.toBeChecked();
    expect(screen.getByLabelText('Sincronizar pasta Zeta')).not.toBeChecked();

    await user.click(screen.getByRole('button', { name: 'Aplicar Seleção' }));
    expect(
      await screen.findByText('O que fazer com as cópias locais das pastas desmarcadas?'),
    ).toBeInTheDocument();
  });

  it('realiza busca global no Drive e navega até a pasta do item via Ir para pasta', async () => {
    const user = userEvent.setup();
    const state = setupMockFetch({
      accounts: [makeAccount()],
      treeItems: [
        {
          driveFileId: 'fld_fin',
          parentId: 'root',
          name: 'Financeiro',
          mimeType: 'application/vnd.google-apps.folder',
          isFolder: true,
          isGoogleDoc: false,
          sizeBytes: 0,
          modifiedTime: '2026-12-21T08:00:00Z',
          webViewLink: 'https://drive.google.com/drive/folders/fld_fin',
          selected: true,
          syncState: 'synced',
          localRelPath: 'Compartilhados comigo/Financeiro',
          section: 'shared_with_me',
        } as TreeItem,
        {
          driveFileId: 'file_balanco',
          parentId: 'fld_fin',
          name: 'balanco-2026.pdf',
          mimeType: 'application/pdf',
          isFolder: false,
          isGoogleDoc: false,
          sizeBytes: 4096,
          modifiedTime: '2026-12-21T09:00:00Z',
          webViewLink: 'https://drive.google.com/file/d/file_balanco',
          selected: true,
          syncState: 'synced',
          localRelPath: 'Compartilhados comigo/Financeiro/balanco-2026.pdf',
          section: 'shared_with_me',
        } as TreeItem,
      ],
    });

    render(<App />);
    await screen.findByText('Financeiro');

    await user.click(screen.getByRole('button', { name: 'Todo o Drive' }));
    const searchInput = screen.getByLabelText('Filtrar pastas e arquivos por nome');
    await user.type(searchInput, 'balanco');

    expect(await screen.findByText('balanco-2026.pdf')).toBeInTheDocument();
    expect(
      state.calls.some((c) => c.url.includes('/api/v1/accounts/acc_01/search?q=balanco')),
    ).toBe(true);

    const searchContainer = screen.getByLabelText('Resultados da busca global no Drive');
    expect(within(searchContainer).getByText('Compartilhados comigo')).toBeInTheDocument();

    await user.click(within(searchContainer).getByRole('button', { name: 'Ir para pasta' }));

    await waitFor(() => {
      expect(screen.getByRole('tab', { name: 'Compartilhados comigo' })).toHaveAttribute(
        'aria-selected',
        'true',
      );
      expect(screen.getByText('balanco-2026.pdf')).toBeInTheDocument();
    });
  });

  it('cria nova pasta, envia arquivo via FormData e move item para a lixeira com confirmação', async () => {
    const user = userEvent.setup();
    const state = setupMockFetch({ accounts: [makeAccount()] });

    render(<App />);
    await screen.findByText('Projetos 2026');

    // 1. Criar Nova Pasta
    await user.click(screen.getByRole('button', { name: 'Nova Pasta' }));
    const folderDialog = screen.getByRole('dialog');
    await user.type(within(folderDialog).getByLabelText('Nome da pasta'), 'Contratos 2026');
    await user.click(within(folderDialog).getByRole('button', { name: 'Criar Pasta' }));

    expect(await screen.findByText('Contratos 2026')).toBeInTheDocument();
    expect(
      state.calls.some(
        (c) =>
          c.url === '/api/v1/accounts/acc_01/folders' &&
          c.method === 'POST' &&
          (c.body as { name: string }).name === 'Contratos 2026',
      ),
    ).toBe(true);

    // 2. Enviar Arquivo via FormData
    const fileInput = screen.getByLabelText('Selecionar arquivo para enviar') as HTMLInputElement;
    const testFile = new File(['conteudo teste'], 'nota-fiscal.txt', { type: 'text/plain' });
    await user.upload(fileInput, testFile);

    expect(await screen.findByText('nota-fiscal.txt')).toBeInTheDocument();
    const uploadCall = state.calls.find(
      (c) => c.url === '/api/v1/accounts/acc_01/files/upload' && c.method === 'POST',
    );
    expect(uploadCall).toBeDefined();
    expect(uploadCall?.body).toBeInstanceOf(FormData);
    expect(((uploadCall?.body as FormData).get('file') as File).name).toBe('nota-fiscal.txt');

    // 3. Mover para Lixeira com confirmação explícita
    await user.click(screen.getByRole('button', { name: 'Mover nota-fiscal.txt para lixeira' }));
    const trashDialog = screen.getByRole('dialog');
    expect(within(trashDialog).getByText('Mover para a lixeira?')).toBeInTheDocument();
    await user.click(within(trashDialog).getByRole('button', { name: 'Mover para Lixeira' }));

    await waitFor(() => {
      expect(screen.queryByText('nota-fiscal.txt')).not.toBeInTheDocument();
      expect(
        state.calls.some(
          (c) => c.url.startsWith('/api/v1/accounts/acc_01/files/') && c.method === 'DELETE',
        ),
      ).toBe(true);
    });
  });
});
