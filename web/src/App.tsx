import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  Cloud,
  FlaskConical,
  FolderTree,
  Plus,
  RefreshCw,
  Settings,
} from 'lucide-react';
import { api, ApiError } from './api/client';
import { AccountSettingsTab } from './components/AccountSettingsTab';
import { ActivityTab } from './components/ActivityTab';
import { ConflictsTab } from './components/ConflictsTab';
import { GlobalSettingsModal } from './components/GlobalSettingsModal';
import { Header } from './components/Header';
import { MassDeleteBanner } from './components/MassDeleteBanner';
import { OnboardingModal } from './components/OnboardingModal';
import { PanelLoginScreen } from './components/PanelLoginScreen';
import { SelectiveSyncTab } from './components/SelectiveSyncTab';
import { Sidebar } from './components/Sidebar';
import { useEventStream } from './hooks/useEventStream';
import { humanizeSyncError } from './utils/format';
import type {
  Account,
  ActivityItem,
  DaemonStatus,
  GlobalSettings,
  PanelAuthStatus,
  SseEventData,
} from './types/api';

type AccountTab = 'overview' | 'conflicts' | 'activity' | 'settings';

export function App() {
  const [status, setStatus] = useState<DaemonStatus | null>(null);
  const [panelStatus, setPanelStatus] = useState<PanelAuthStatus>({
    authRequired: false,
    authenticated: true,
    remoteAccessEnabled: false,
    listenAddr: '127.0.0.1:58384',
    activeListenAddr: '127.0.0.1:58384',
    restartRequired: false,
  });
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [settings, setSettings] = useState<GlobalSettings | null>(null);
  const [selectedAccountId, setSelectedAccountId] = useState<string>('');
  const [activeTab, setActiveTab] = useState<AccountTab>('overview');

  const [initialLoading, setInitialLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [busyAction, setBusyAction] = useState(false);
  const [syncingItemLabel, setSyncingItemLabel] = useState('');
  const [toastMessage, setToastMessage] = useState('');

  const [onboardingOpen, setOnboardingOpen] = useState(false);
  const [reconnectAccount, setReconnectAccount] = useState<Account | null>(null);
  const [globalSettingsOpen, setGlobalSettingsOpen] = useState(false);
  const [conflictRefreshSignal, setConflictRefreshSignal] = useState(0);
  const [liveActivities, setLiveActivities] = useState<ActivityItem[]>([]);

  const showToast = useCallback((msg: string) => {
    setToastMessage(msg);
    window.setTimeout(() => {
      setToastMessage((cur) => (cur === msg ? '' : cur));
    }, 4000);
  }, []);

  const refreshCore = useCallback(async () => {
    try {
      const [st, accRes, setRes] = await Promise.all([
        api.getStatus(),
        api.listAccounts(),
        api.getSettings(),
      ]);
      setStatus(st);
      const list = accRes.accounts ?? [];
      setAccounts(list);
      setSettings({
        ...setRes,
        scheduleEnabled: Boolean(setRes.scheduleEnabled),
        scheduleRules: setRes.scheduleRules ?? [],
      });
      setSelectedAccountId((prev) => {
        if (prev && list.some((a) => a.id === prev)) return prev;
        return list[0]?.id ?? '';
      });
    } catch (err) {
      if (err instanceof ApiError && (err.status === 401 || err.code === 'PANEL_AUTH_REQUIRED')) {
        setPanelStatus((prev) => ({ ...prev, authRequired: true, authenticated: false }));
      }
      throw err;
    }
  }, []);

  const loadInitial = useCallback(async () => {
    setInitialLoading(true);
    setLoadError('');
    try {
      let currentPanel: PanelAuthStatus = {
        authRequired: false,
        authenticated: true,
        remoteAccessEnabled: false,
        listenAddr: '127.0.0.1:58384',
        activeListenAddr: '127.0.0.1:58384',
        restartRequired: false,
      };
      try {
        currentPanel = await api.getPanelStatus();
      } catch (err) {
        // Fallback for older backends/mocks without panel-status route (404)
        if (!(err instanceof ApiError && err.status === 404)) {
          throw err;
        }
      }
      setPanelStatus(currentPanel);

      if (currentPanel.authRequired && !currentPanel.authenticated) {
        return;
      }

      await refreshCore();
    } catch (err) {
      if (err instanceof ApiError && (err.status === 401 || err.code === 'PANEL_AUTH_REQUIRED')) {
        setPanelStatus((prev) => ({ ...prev, authRequired: true, authenticated: false }));
        return;
      }
      setLoadError(
        err instanceof Error
          ? err.message
          : 'O serviço TuxDrive parece parado. Execute `tuxdrive` ou reinicie o serviço para continuar.',
      );
    } finally {
      setInitialLoading(false);
    }
  }, [refreshCore]);

  useEffect(() => {
    void loadInitial();
  }, [loadInitial]);

  const handleSseEvent = useCallback(
    (ev: SseEventData) => {
      if (ev.type === 'heartbeat') return;

      if (ev.type === 'daemon_status' && ev.daemonState) {
        setStatus((prev) => (prev ? { ...prev, daemonState: ev.daemonState! } : prev));
        if (ev.daemonState !== 'syncing') {
          setSyncingItemLabel('');
        }
      }

      if (ev.type === 'sync_progress') {
        setStatus((prev) =>
          prev ? { ...prev, daemonState: ev.daemonState ?? 'syncing' } : prev,
        );
        if (ev.itemPath) {
          const parts = ev.itemPath.split('/');
          setSyncingItemLabel(parts[parts.length - 1] || ev.itemPath);
        }
      }

      if (ev.type === 'activity_added' && ev.activity) {
        setLiveActivities((prev) => [ev.activity!, ...prev].slice(0, 50));
      }

      if (
        ev.type === 'account_updated' ||
        ev.type === 'conflict_created' ||
        ev.type === 'conflict_resolved' ||
        ev.type === 'daemon_status'
      ) {
        if (ev.type === 'conflict_created' || ev.type === 'conflict_resolved') {
          setConflictRefreshSignal((n) => n + 1);
        }
        void refreshCore().catch(() => {
          // Ignore transient polling error during SSE refresh
        });
      }
    },
    [refreshCore],
  );

  const isPanelLocked = panelStatus.authRequired && !panelStatus.authenticated;

  useEventStream(handleSseEvent, !isPanelLocked && !initialLoading);

  const activeAccount = useMemo(
    () => accounts.find((a) => a.id === selectedAccountId) ?? accounts[0] ?? null,
    [accounts, selectedAccountId],
  );

  const handleSyncNow = async () => {
    if (!activeAccount) return;
    setBusyAction(true);
    try {
      await api.syncAccount(activeAccount.id);
      showToast(`Sincronização iniciada para ${activeAccount.email}.`);
      await refreshCore();
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Erro ao iniciar sincronização.');
    } finally {
      setBusyAction(false);
    }
  };

  const handleTogglePause = async () => {
    if (!activeAccount) return;
    setBusyAction(true);
    try {
      const updated =
        activeAccount.status === 'paused'
          ? await api.resumeAccount(activeAccount.id)
          : await api.pauseAccount(activeAccount.id);
      setAccounts((prev) => prev.map((a) => (a.id === updated.id ? updated : a)));
      await refreshCore();
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Erro ao alterar estado da conta.');
    } finally {
      setBusyAction(false);
    }
  };

  const handleApproveDeletions = async (
    action: 'restore_from_remote' | 'approve_remote_trash',
  ) => {
    if (!activeAccount) return;
    const updated = await api.approveDeletions(activeAccount.id, action);
    setAccounts((prev) => prev.map((a) => (a.id === updated.id ? updated : a)));
    await refreshCore();
    showToast(
      action === 'restore_from_remote'
        ? 'Restauração dos arquivos iniciada.'
        : 'Exclusões enviadas para a Lixeira do Google Drive.',
    );
  };

  const handleSimulateEvent = async (operation: 'upsert' | 'create_google_doc' | 'trash') => {
    if (!activeAccount) return;
    setBusyAction(true);
    try {
      const stamp = new Date().toISOString().slice(11, 19).replace(/:/g, '-');
      const payload =
        operation === 'create_google_doc'
          ? {
              accountEmail: activeAccount.email,
              section: 'my_drive' as const,
              remoteRelPath: `Notas-${stamp}`,
              operation: 'create_google_doc' as const,
              mimeType: 'application/vnd.google-apps.document',
              content: 'Documento criado via simulador TuxDrive',
            }
          : operation === 'trash'
            ? {
                accountEmail: activeAccount.email,
                section: 'my_drive' as const,
                remoteRelPath: 'orcamento.xlsx',
                operation: 'trash' as const,
              }
            : {
                accountEmail: activeAccount.email,
                section: 'my_drive' as const,
                remoteRelPath: 'orcamento.xlsx',
                operation: 'upsert' as const,
                mimeType: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
                content: `Planilha atualizada remotamente (${stamp})`,
              };

      await api.injectRemoteChange(payload);
      await api.syncAccount(activeAccount.id);
      await refreshCore();
      showToast('Evento simulado na nuvem e sincronização disparada!');
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Erro ao simular evento na nuvem.');
    } finally {
      setBusyAction(false);
    }
  };

  const handleAccountUpdated = (updated: Account) => {
    setAccounts((prev) => prev.map((a) => (a.id === updated.id ? updated : a)));
    void refreshCore();
  };

  const handleAccountDeleted = (deletedId: string) => {
    setAccounts((prev) => prev.filter((a) => a.id !== deletedId));
    setSelectedAccountId('');
    setActiveTab('overview');
    void refreshCore();
  };

  const handleLogout = async () => {
    try {
      await api.panelLogout();
    } catch {
      // Proceed to lock UI locally
    }
    setPanelStatus((prev) => ({ ...prev, authRequired: true, authenticated: false }));
  };

  if (isPanelLocked && !initialLoading) {
    return (
      <PanelLoginScreen
        onUnlocked={async () => {
          setPanelStatus((prev) => ({ ...prev, authenticated: true }));
          await loadInitial();
        }}
      />
    );
  }

  const openConflictsCount = activeAccount?.openConflictsCount ?? 0;
  const needsReauth =
    activeAccount?.status === 'needs_reauth' ||
    activeAccount?.status === 'reauth_required' ||
    activeAccount?.status === 'error';

  return (
    <div className="flex min-h-screen flex-col bg-slate-50 text-slate-900 dark:bg-slate-950 dark:text-slate-100">
      <Header
        status={status}
        activeAccount={activeAccount}
        syncingItemLabel={syncingItemLabel}
        onSyncNow={handleSyncNow}
        onTogglePause={handleTogglePause}
        onOpenConflicts={() => setActiveTab('conflicts')}
        onSimulateEvent={handleSimulateEvent}
        busyAction={busyAction}
        showLogout={panelStatus.authRequired && panelStatus.authenticated}
        onLogout={() => void handleLogout()}
      />

      {toastMessage && (
        <div
          role="status"
          aria-live="polite"
          className="fixed right-4 bottom-4 z-40 rounded-xl border border-slate-700 bg-slate-900 px-4 py-2.5 text-sm font-medium text-white shadow-lg dark:border-slate-600 dark:bg-slate-800"
        >
          {toastMessage}
        </div>
      )}

      {initialLoading ? (
        <main className="mx-auto w-full max-w-6xl flex-1 p-6">
          <div className="space-y-4">
            <div className="h-12 animate-pulse rounded-2xl bg-slate-200 dark:bg-slate-800" />
            <div className="h-64 animate-pulse rounded-2xl bg-slate-200 dark:bg-slate-800" />
          </div>
        </main>
      ) : loadError ? (
        <main className="mx-auto flex w-full max-w-xl flex-1 flex-col items-center justify-center p-6 text-center">
          <div role="alert" className="w-full rounded-2xl border border-rose-300 bg-rose-50 p-6 dark:border-rose-800 dark:bg-rose-950/50">
            <AlertTriangle className="mx-auto h-10 w-10 text-rose-600 dark:text-rose-400" aria-hidden="true" />
            <h1 className="mt-3 text-lg font-bold text-rose-950 dark:text-rose-100">
              Não foi possível conectar ao TuxDrive
            </h1>
            <p className="mt-2 text-sm text-rose-900 dark:text-rose-200">{loadError}</p>
            <button
              type="button"
              onClick={() => void loadInitial()}
              className="mt-4 inline-flex items-center gap-2 rounded-xl bg-rose-600 px-4 py-2 text-sm font-semibold text-white hover:bg-rose-700"
            >
              <RefreshCw className="h-4 w-4" aria-hidden="true" />
              Tentar novamente
            </button>
          </div>
        </main>
      ) : accounts.length === 0 ? (
        <main className="mx-auto flex w-full max-w-3xl flex-1 flex-col items-center justify-center p-6">
          <div className="w-full rounded-3xl border border-slate-200 bg-white p-8 text-center shadow-sm dark:border-slate-800 dark:bg-slate-900">
            <h1 className="text-2xl font-bold tracking-tight text-slate-900 dark:text-white">
              Bem-vindo ao TuxDrive
            </h1>
            <p className="mx-auto mt-2 max-w-lg text-sm text-slate-600 dark:text-slate-400">
              Sincronize seu Google Drive no Linux com controle total das suas pastas, proteção contra perdas e múltiplas contas sem limites.
            </p>

            <div className="mt-8 grid gap-4 text-left sm:grid-cols-2">
              <div className="rounded-2xl border border-slate-200 p-5 dark:border-slate-800">
                <Cloud className="h-7 w-7 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                <h2 className="mt-3 text-base font-semibold text-slate-900 dark:text-slate-100">
                  Conta Google Real
                </h2>
                <p className="mt-1 text-xs text-slate-600 dark:text-slate-400">
                  Conecte via OAuth2 PKCE usando sua chave gratuita do Google Cloud.
                </p>
              </div>
              <div className="rounded-2xl border border-slate-200 p-5 dark:border-slate-800">
                <FlaskConical className="h-7 w-7 text-indigo-600 dark:text-indigo-400" aria-hidden="true" />
                <h2 className="mt-3 text-base font-semibold text-slate-900 dark:text-slate-100">
                  Simulador Local Drive v3
                </h2>
                <p className="mt-1 text-xs text-slate-600 dark:text-slate-400">
                  Experimente tudo em 1 clique sem precisar de conta Google externa.
                </p>
              </div>
            </div>

            <div className="mt-6 flex flex-wrap justify-center gap-3">
              <button
                type="button"
                onClick={() => {
                  setReconnectAccount(null);
                  setOnboardingOpen(true);
                }}
                className="inline-flex items-center gap-2 rounded-xl bg-blue-600 px-5 py-2.5 text-sm font-semibold text-white shadow-xs hover:bg-blue-700"
              >
                <Plus className="h-4 w-4" aria-hidden="true" />
                Conectar Primeira Conta
              </button>
              <button
                type="button"
                onClick={() => setGlobalSettingsOpen(true)}
                className="inline-flex items-center gap-2 rounded-xl border border-slate-300 bg-white px-4 py-2.5 text-sm font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
              >
                <Settings className="h-4 w-4" aria-hidden="true" />
                Configurações Globais
              </button>
            </div>
          </div>
        </main>
      ) : (
        <div className="flex flex-1 flex-col lg:flex-row">
          <Sidebar
            accounts={accounts}
            selectedAccountId={activeAccount?.id ?? ''}
            onSelectAccount={(id) => {
              setSelectedAccountId(id);
              setActiveTab('overview');
            }}
            onAddAccount={() => {
              setReconnectAccount(null);
              setOnboardingOpen(true);
            }}
            onOpenGlobalSettings={() => setGlobalSettingsOpen(true)}
          />

          <main className="min-w-0 flex-1 p-4 sm:p-6">
            {activeAccount && (
              <div className="mx-auto max-w-5xl space-y-5">
                <MassDeleteBanner
                  account={activeAccount}
                  onApprove={handleApproveDeletions}
                />

                {needsReauth && (
                  <div
                    role="alert"
                    className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-amber-300 bg-amber-50 p-4 dark:border-amber-800 dark:bg-amber-950/60"
                  >
                    <div className="flex items-start gap-2.5">
                      <AlertTriangle className="mt-0.5 h-5 w-5 shrink-0 text-amber-600 dark:text-amber-400" />
                      <div>
                        <div className="text-sm font-bold text-amber-950 dark:text-amber-100">
                          {activeAccount.status === 'error'
                            ? 'Erro na sincronização da conta'
                            : 'Reautenticação necessária'}
                        </div>
                        <p className="mt-0.5 text-xs text-amber-900 dark:text-amber-200">
                          {activeAccount.lastError
                            ? humanizeSyncError(activeAccount.lastError)
                            : 'Sua sessão do Google expirou. Reconecte para retomar a sincronização.'}
                        </p>
                      </div>
                    </div>
                    <button
                      type="button"
                      onClick={() => {
                        setReconnectAccount(activeAccount);
                        setOnboardingOpen(true);
                      }}
                      className="rounded-xl bg-amber-600 px-3.5 py-2 text-xs font-semibold text-white hover:bg-amber-700"
                    >
                      Reconectar
                    </button>
                  </div>
                )}

                {/* Account Tabs */}
                <div className="border-b border-slate-200 dark:border-slate-800">
                  <div role="tablist" aria-label="Opções da conta" className="flex flex-wrap gap-1">
                    <button
                      type="button"
                      role="tab"
                      aria-selected={activeTab === 'overview'}
                      onClick={() => setActiveTab('overview')}
                      className={`inline-flex items-center gap-2 border-b-2 px-4 py-2.5 text-sm font-medium transition ${
                        activeTab === 'overview'
                          ? 'border-blue-600 text-blue-700 dark:border-blue-400 dark:text-blue-300'
                          : 'border-transparent text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-100'
                      }`}
                    >
                      <FolderTree className="h-4 w-4" aria-hidden="true" />
                      Visão Geral / Pastas
                    </button>

                    <button
                      type="button"
                      role="tab"
                      aria-selected={activeTab === 'conflicts'}
                      onClick={() => setActiveTab('conflicts')}
                      className={`inline-flex items-center gap-2 border-b-2 px-4 py-2.5 text-sm font-medium transition ${
                        activeTab === 'conflicts'
                          ? 'border-blue-600 text-blue-700 dark:border-blue-400 dark:text-blue-300'
                          : 'border-transparent text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-100'
                      }`}
                    >
                      <AlertTriangle className="h-4 w-4" aria-hidden="true" />
                      Conflitos
                      {openConflictsCount > 0 && (
                        <span className="rounded-full bg-amber-100 px-2 py-0.5 text-xs font-bold text-amber-900 dark:bg-amber-900/60 dark:text-amber-200">
                          {openConflictsCount}
                        </span>
                      )}
                    </button>

                    <button
                      type="button"
                      role="tab"
                      aria-selected={activeTab === 'activity'}
                      onClick={() => setActiveTab('activity')}
                      className={`inline-flex items-center gap-2 border-b-2 px-4 py-2.5 text-sm font-medium transition ${
                        activeTab === 'activity'
                          ? 'border-blue-600 text-blue-700 dark:border-blue-400 dark:text-blue-300'
                          : 'border-transparent text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-100'
                      }`}
                    >
                      <Activity className="h-4 w-4" aria-hidden="true" />
                      Atividades
                    </button>

                    <button
                      type="button"
                      role="tab"
                      aria-selected={activeTab === 'settings'}
                      onClick={() => setActiveTab('settings')}
                      className={`inline-flex items-center gap-2 border-b-2 px-4 py-2.5 text-sm font-medium transition ${
                        activeTab === 'settings'
                          ? 'border-blue-600 text-blue-700 dark:border-blue-400 dark:text-blue-300'
                          : 'border-transparent text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-100'
                      }`}
                    >
                      <Settings className="h-4 w-4" aria-hidden="true" />
                      Configurações
                    </button>
                  </div>
                </div>

                {activeTab === 'overview' && (
                  <SelectiveSyncTab
                    account={activeAccount}
                    onAccountUpdated={handleAccountUpdated}
                  />
                )}

                {activeTab === 'conflicts' && (
                  <ConflictsTab
                    accountId={activeAccount.id}
                    refreshSignal={conflictRefreshSignal}
                    onConflictsChanged={() => void refreshCore()}
                  />
                )}

                {activeTab === 'activity' && (
                  <ActivityTab accountId={activeAccount.id} liveItems={liveActivities} />
                )}

                {activeTab === 'settings' && (
                  <AccountSettingsTab
                    account={activeAccount}
                    onAccountUpdated={handleAccountUpdated}
                    onAccountDeleted={handleAccountDeleted}
                  />
                )}
              </div>
            )}
          </main>
        </div>
      )}

      <OnboardingModal
        open={onboardingOpen}
        onClose={() => {
          setOnboardingOpen(false);
          setReconnectAccount(null);
        }}
        oauthConfigured={Boolean(
          status?.oauthConfigured ||
            settings?.oauthSource === 'builtin' ||
            (settings?.oauthClientId && settings?.hasOauthClientSecret),
        )}
        builtinOauthAvailable={Boolean(
          status?.builtinOauthAvailable ?? settings?.builtinOauthAvailable,
        )}
        settings={settings}
        reconnectAccount={reconnectAccount}
        onConnected={async (account) => {
          await refreshCore();
          setSelectedAccountId(account.id);
          setActiveTab('overview');
          setReconnectAccount(null);
          showToast(`Conta ${account.email} conectada com sucesso!`);
        }}
        onSettingsUpdated={(updated) => {
          setSettings(updated);
          setStatus((prev) =>
            prev
              ? {
                  ...prev,
                  oauthConfigured: Boolean(
                    updated.oauthSource === 'builtin' ||
                      (updated.oauthClientId && updated.hasOauthClientSecret),
                  ),
                  oauthSource: updated.oauthSource ?? prev.oauthSource,
                  builtinOauthAvailable:
                    updated.builtinOauthAvailable ?? prev.builtinOauthAvailable,
                }
              : prev,
          );
        }}
      />

      <GlobalSettingsModal
        open={globalSettingsOpen}
        onClose={() => setGlobalSettingsOpen(false)}
        settings={settings}
        restartRequired={panelStatus.restartRequired}
        onSaved={(updated) => {
          setSettings(updated);
          setStatus((prev) =>
            prev
              ? {
                  ...prev,
                  oauthConfigured: Boolean(
                    updated.oauthSource === 'builtin' ||
                      (updated.oauthClientId && updated.hasOauthClientSecret),
                  ),
                  oauthSource: updated.oauthSource ?? prev.oauthSource,
                  builtinOauthAvailable:
                    updated.builtinOauthAvailable ?? prev.builtinOauthAvailable,
                }
              : prev,
          );
          void api
            .getPanelStatus()
            .then((p) => setPanelStatus(p))
            .catch(() => {});
          showToast('Configurações globais salvas.');
        }}
      />
    </div>
  );
}

export default App;
