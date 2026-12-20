import { useEffect, useState } from 'react';
import {
  AlertTriangle,
  CheckCircle2,
  Cloud,
  FolderOpen,
  HardDrive,
  Loader2,
  RefreshCw,
  Save,
  Trash2,
} from 'lucide-react';
import { api } from '../api/client';
import type { Account, DiskCheckResult, GoogleDocsMode } from '../types/api';
import { formatBytes, formatQuotaDisplay } from '../utils/format';
import { IgnorePresetsEditor } from './IgnorePresetsEditor';
import { Modal } from './Modal';

interface AccountSettingsTabProps {
  account: Account;
  onAccountUpdated: (account: Account) => void;
  onAccountDeleted: (accountId: string) => void;
}

export function AccountSettingsTab({
  account,
  onAccountUpdated,
  onAccountDeleted,
}: AccountSettingsTabProps) {
  const [googleDocsMode, setGoogleDocsMode] = useState<GoogleDocsMode>(account.googleDocsMode);
  const [syncMyDrive, setSyncMyDrive] = useState(account.syncMyDrive);
  const [syncSharedWithMe, setSyncSharedWithMe] = useState(account.syncSharedWithMe);
  const [syncSharedDrives, setSyncSharedDrives] = useState(account.syncSharedDrives);
  const [ignorePatterns, setIgnorePatterns] = useState(account.accountIgnorePatterns ?? '');
  const [saving, setSaving] = useState(false);
  const [savedMsg, setSavedMsg] = useState('');
  const [error, setError] = useState('');

  // Storage & quota state
  const [refreshingQuota, setRefreshingQuota] = useState(false);
  const [quotaError, setQuotaError] = useState('');
  const [localDiskCheck, setLocalDiskCheck] = useState<DiskCheckResult | null>(null);

  // Relocate modal
  const [relocateOpen, setRelocateOpen] = useState(false);
  const [newLocalRootPath, setNewLocalRootPath] = useState('');
  const [relocateMode, setRelocateMode] = useState<'move' | 'fresh'>('move');
  const [relocating, setRelocating] = useState(false);
  const [relocateError, setRelocateError] = useState('');
  const [relocateDiskCheck, setRelocateDiskCheck] = useState<DiskCheckResult | null>(null);
  const [checkingRelocateDisk, setCheckingRelocateDisk] = useState(false);

  // Disconnect modal
  const [disconnectOpen, setDisconnectOpen] = useState(false);
  const [deleteLocalFiles, setDeleteLocalFiles] = useState(false);
  const [disconnecting, setDisconnecting] = useState(false);

  useEffect(() => {
    setGoogleDocsMode(account.googleDocsMode);
    setSyncMyDrive(account.syncMyDrive);
    setSyncSharedWithMe(account.syncSharedWithMe);
    setSyncSharedDrives(account.syncSharedDrives);
    setSavedMsg('');
    setError('');

    let cancelled = false;
    api
      .getAccount(account.id)
      .then((full) => {
        if (!cancelled) {
          setIgnorePatterns(full.accountIgnorePatterns ?? '');
        }
      })
      .catch(() => {
        // Fallback to prop state if GET fails
      });
    return () => {
      cancelled = true;
    };
  }, [account]);

  useEffect(() => {
    let cancelled = false;
    setLocalDiskCheck(null);
    api
      .checkAccountDiskSpace(account.id)
      .then((res) => {
        if (!cancelled && res && typeof res.freeBytes === 'number') {
          setLocalDiskCheck(res);
        }
      })
      .catch(() => {
        // Fallback silencioso caso o endpoint ainda não esteja disponível em mocks
      });
    return () => {
      cancelled = true;
    };
  }, [account.id, account.localRootPath]);

  useEffect(() => {
    if (!relocateOpen) {
      setRelocateDiskCheck(null);
      setCheckingRelocateDisk(false);
      return;
    }
    const trimmed = newLocalRootPath.trim();
    if (!trimmed) {
      setRelocateDiskCheck(null);
      setCheckingRelocateDisk(false);
      return;
    }

    let cancelled = false;
    setCheckingRelocateDisk(true);
    const timer = window.setTimeout(() => {
      api
        .checkAccountDiskSpace(account.id, trimmed)
        .then((res) => {
          if (!cancelled && res && typeof res.freeBytes === 'number') {
            setRelocateDiskCheck(res);
          }
        })
        .catch(() => {
          if (!cancelled) setRelocateDiskCheck(null);
        })
        .finally(() => {
          if (!cancelled) setCheckingRelocateDisk(false);
        });
    }, 400);

    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [relocateOpen, newLocalRootPath, account.id]);

  const handleRefreshQuota = async () => {
    setRefreshingQuota(true);
    setQuotaError('');
    try {
      const updated = await api.refreshAccountQuota(account.id);
      onAccountUpdated(updated);
    } catch (err) {
      setQuotaError(err instanceof Error ? err.message : 'Não foi possível atualizar a cota.');
    } finally {
      setRefreshingQuota(false);
    }
  };

  const handleSave = async () => {
    setSaving(true);
    setSavedMsg('');
    setError('');
    try {
      const updated = await api.patchAccount(account.id, {
        googleDocsMode,
        syncMyDrive,
        syncSharedWithMe,
        syncSharedDrives,
        accountIgnorePatterns: ignorePatterns,
      });
      onAccountUpdated(updated);
      setSavedMsg('Configurações da conta salvas.');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Erro ao salvar configurações da conta.');
    } finally {
      setSaving(false);
    }
  };

  const handleRelocate = async () => {
    if (!newLocalRootPath.trim()) {
      setRelocateError('Informe o novo diretório local para esta conta.');
      return;
    }
    setRelocating(true);
    setRelocateError('');
    setSavedMsg('');
    try {
      const res = await api.relocateAccount(account.id, {
        newLocalRootPath: newLocalRootPath.trim(),
        mode: relocateMode,
      });
      onAccountUpdated(res.account);
      setRelocateOpen(false);
      setSavedMsg(`Pasta local alterada para ${res.newPath}.`);
    } catch (err) {
      setRelocateError(err instanceof Error ? err.message : 'Não foi possível alterar a pasta local.');
    } finally {
      setRelocating(false);
    }
  };

  const handleDisconnect = async () => {
    setDisconnecting(true);
    setError('');
    try {
      await api.deleteAccount(account.id, deleteLocalFiles);
      setDisconnectOpen(false);
      onAccountDeleted(account.id);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Erro ao desconectar conta.');
    } finally {
      setDisconnecting(false);
    }
  };

  const quota = formatQuotaDisplay(account.quotaUsedBytes, account.quotaTotalBytes);

  return (
    <div className="space-y-6">
      <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-base font-semibold text-slate-900 dark:text-slate-100">
            Armazenamento (Google Drive &amp; Disco Local)
          </h3>
          <button
            type="button"
            disabled={refreshingQuota}
            onClick={() => void handleRefreshQuota()}
            className="inline-flex items-center gap-1.5 rounded-xl border border-slate-300 bg-white px-3 py-1.5 text-xs font-semibold text-slate-700 transition hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
          >
            <RefreshCw
              className={`h-3.5 w-3.5 ${refreshingQuota ? 'animate-spin' : ''}`}
              aria-hidden="true"
            />
            {refreshingQuota ? 'Atualizando...' : 'Atualizar cota'}
          </button>
        </div>

        <div className="mt-4 grid gap-4 sm:grid-cols-2">
          <div className="rounded-xl border border-slate-200 bg-slate-50 p-3.5 dark:border-slate-700 dark:bg-slate-800/50">
            <div className="flex items-center gap-1.5 text-xs font-semibold text-slate-700 dark:text-slate-300">
              <Cloud className="h-4 w-4 text-blue-600 dark:text-blue-400" aria-hidden="true" />
              Nuvem Google Drive
            </div>
            <p className="mt-1.5 text-sm font-semibold text-slate-900 dark:text-slate-100">
              {quota.summary}
            </p>
            <div
              role="progressbar"
              aria-label="Cota do Google Drive"
              aria-valuenow={quota.pct}
              aria-valuemin={0}
              aria-valuemax={100}
              className="mt-2 h-2 w-full overflow-hidden rounded-full bg-slate-200 dark:bg-slate-700"
            >
              <div
                className="h-full rounded-full bg-blue-600 transition-all dark:bg-blue-500"
                style={{ width: `${quota.pct}%` }}
              />
            </div>
          </div>

          <div className="rounded-xl border border-slate-200 bg-slate-50 p-3.5 dark:border-slate-700 dark:bg-slate-800/50">
            <div className="flex items-center gap-1.5 text-xs font-semibold text-slate-700 dark:text-slate-300">
              <HardDrive className="h-4 w-4 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
              Disco Local atual
            </div>
            <p className="mt-1.5 text-sm font-semibold text-slate-900 dark:text-slate-100">
              {localDiskCheck
                ? `${formatBytes(localDiskCheck.freeBytes)} livres de ${formatBytes(localDiskCheck.totalBytes)}`
                : 'Verificando espaço disponível...'}
            </p>
            {localDiskCheck && (
              <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">
                {localDiskCheck.resolvedPath}
              </p>
            )}
          </div>
        </div>

        {quotaError && (
          <div
            role="alert"
            className="mt-3 rounded-xl border border-rose-300 bg-rose-50 px-3.5 py-2 text-xs text-rose-900 dark:border-rose-800 dark:bg-rose-950/60 dark:text-rose-200"
          >
            {quotaError}
          </div>
        )}
      </div>

      <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
        <h3 className="text-base font-semibold text-slate-900 dark:text-slate-100">
          Preferências de Sincronização
        </h3>

        <div className="mt-3 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-slate-200 bg-slate-50 p-3.5 dark:border-slate-700 dark:bg-slate-800/50">
          <div className="min-w-0">
            <div className="flex items-center gap-1.5 text-xs font-semibold text-slate-700 dark:text-slate-300">
              <FolderOpen className="h-4 w-4 text-blue-600 dark:text-blue-400" aria-hidden="true" />
              Pasta Local dos Arquivos
            </div>
            <p className="mt-1 break-all font-mono text-xs text-slate-900 dark:text-slate-100">
              {account.localRootPath}
            </p>
          </div>
          <button
            type="button"
            onClick={() => {
              setNewLocalRootPath(account.localRootPath);
              setRelocateMode('move');
              setRelocateError('');
              setRelocateOpen(true);
            }}
            className="shrink-0 rounded-xl border border-slate-300 bg-white px-3 py-1.5 text-xs font-semibold text-slate-800 transition hover:bg-slate-100 dark:border-slate-600 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
          >
            Alterar Pasta Local...
          </button>
        </div>

        <div className="mt-4 space-y-4">
          <div>
            <label htmlFor="acc-docs-mode" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              Modo de Documentos do Google
            </label>
            <select
              id="acc-docs-mode"
              value={googleDocsMode}
              onChange={(e) => setGoogleDocsMode(e.target.value as GoogleDocsMode)}
              className="mt-1 w-full max-w-md rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
            >
              <option value="shortcut">Atalhos (.gdoc, .gsheet, .gslides)</option>
              <option value="export_office">Exportar para Office (.docx, .xlsx, .pptx)</option>
              <option value="export_pdf">Exportar como PDF (.pdf)</option>
              <option value="ignore">Não baixar</option>
            </select>
          </div>

          <fieldset className="space-y-2">
            <legend className="text-sm font-medium text-slate-700 dark:text-slate-300">
              Seções sincronizadas
            </legend>
            <label className="flex items-center gap-2 text-sm text-slate-800 dark:text-slate-200">
              <input
                type="checkbox"
                checked={syncMyDrive}
                onChange={(e) => setSyncMyDrive(e.target.checked)}
              />
              Meu Drive
            </label>
            <label className="flex items-center gap-2 text-sm text-slate-800 dark:text-slate-200">
              <input
                type="checkbox"
                checked={syncSharedWithMe}
                onChange={(e) => setSyncSharedWithMe(e.target.checked)}
              />
              Compartilhados comigo
            </label>
            <label className="flex items-center gap-2 text-sm text-slate-800 dark:text-slate-200">
              <input
                type="checkbox"
                checked={syncSharedDrives}
                onChange={(e) => setSyncSharedDrives(e.target.checked)}
              />
              Drives Compartilhados
            </label>
          </fieldset>

          <IgnorePresetsEditor
            id="account-driveignore"
            label="Regras .driveignore desta conta"
            value={ignorePatterns}
            onChange={setIgnorePatterns}
          />

          {error && (
            <div role="alert" className="rounded-xl border border-rose-300 bg-rose-50 px-4 py-2.5 text-sm text-rose-900 dark:border-rose-800 dark:bg-rose-950/60 dark:text-rose-200">
              {error}
            </div>
          )}

          {savedMsg && (
            <div role="status" className="rounded-xl border border-emerald-300 bg-emerald-50 px-4 py-2.5 text-sm text-emerald-900 dark:border-emerald-800 dark:bg-emerald-950/60 dark:text-emerald-200">
              {savedMsg}
            </div>
          )}

          <div className="flex justify-end">
            <button
              type="button"
              disabled={saving}
              onClick={handleSave}
              className="inline-flex items-center gap-2 rounded-xl bg-blue-600 px-4 py-2 text-sm font-semibold text-white hover:bg-blue-700 disabled:opacity-50"
            >
              {saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}
              Salvar Preferências
            </button>
          </div>
        </div>
      </div>

      {/* Danger Zone */}
      <div className="rounded-2xl border border-rose-200 bg-rose-50/50 p-5 dark:border-rose-900 dark:bg-rose-950/20">
        <h3 className="text-base font-semibold text-rose-950 dark:text-rose-100">Zona de perigo</h3>
        <p className="mt-1 text-xs text-rose-800 dark:text-rose-300">
          Desconectar esta conta remove apenas os tokens de acesso do TuxDrive. Seus arquivos no computador e no Google Drive continuam intactos por padrão.
        </p>
        <div className="mt-4">
          <button
            type="button"
            onClick={() => {
              setDeleteLocalFiles(false);
              setDisconnectOpen(true);
            }}
            className="inline-flex items-center gap-2 rounded-xl border border-rose-400 bg-white px-4 py-2 text-sm font-semibold text-rose-700 hover:bg-rose-100 dark:border-rose-800 dark:bg-rose-950/60 dark:text-rose-200"
          >
            <Trash2 className="h-4 w-4" aria-hidden="true" />
            Desconectar conta
          </button>
        </div>
      </div>

      <Modal
        open={relocateOpen}
        onClose={() => setRelocateOpen(false)}
        title={`Alterar pasta local de ${account.email}`}
        description="Escolha onde os arquivos desta conta ficarão salvos no computador ou servidor."
        maxWidthClass="max-w-lg"
      >
        <div className="space-y-4">
          <div>
            <label htmlFor="relocate-path" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              Novo diretório no computador ou servidor
            </label>
            <input
              id="relocate-path"
              type="text"
              value={newLocalRootPath}
              onChange={(e) => setNewLocalRootPath(e.target.value)}
              placeholder="~/Dados/GoogleDrive"
              className="mt-1 w-full rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-900 dark:text-slate-100"
            />
            <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">
              Aceita <code>~/</code> ou caminho absoluto (ex.: <code>/mnt/storage/GoogleDrive</code>).
            </p>

            {checkingRelocateDisk && (
              <div className="mt-2 flex items-center gap-1.5 text-xs text-slate-500 dark:text-slate-400">
                <Loader2 className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
                Verificando espaço em disco...
              </div>
            )}

            {!checkingRelocateDisk && relocateDiskCheck && (
              <div
                role="status"
                className={`mt-2 rounded-xl border px-3 py-2 text-xs ${
                  relocateDiskCheck.status === 'ok'
                    ? 'border-emerald-300 bg-emerald-50 text-emerald-900 dark:border-emerald-800 dark:bg-emerald-950/50 dark:text-emerald-200'
                    : relocateDiskCheck.status === 'tight'
                      ? 'border-amber-300 bg-amber-50 text-amber-900 dark:border-amber-800 dark:bg-amber-950/50 dark:text-amber-200'
                      : 'border-rose-300 bg-rose-50 text-rose-900 dark:border-rose-800 dark:bg-rose-950/50 dark:text-rose-200'
                }`}
              >
                <div className="flex items-start gap-2 font-medium">
                  {relocateDiskCheck.status === 'ok' ? (
                    <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
                  ) : (
                    <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
                  )}
                  <div>
                    {relocateDiskCheck.status === 'ok' && (
                      <span>
                        Espaço disponível suficiente: {formatBytes(relocateDiskCheck.freeBytes)} livres de{' '}
                        {formatBytes(relocateDiskCheck.totalBytes)}
                      </span>
                    )}
                    {relocateDiskCheck.status === 'tight' && (
                      <span>
                        Atenção: espaço suficiente, mas com pouca folga ({formatBytes(relocateDiskCheck.freeBytes)}{' '}
                        livres para ~{formatBytes(relocateDiskCheck.driveRequiredBytes)} no Drive)
                      </span>
                    )}
                    {relocateDiskCheck.status === 'insufficient' && (
                      <>
                        <span>
                          Espaço livre insuficiente ({formatBytes(relocateDiskCheck.freeBytes)} livres para ~
                          {formatBytes(relocateDiskCheck.driveRequiredBytes)} no Google Drive)
                        </span>
                        <p className="mt-1 font-normal opacity-90">
                          Nota: mover (<code>move</code>) na mesma partição não exige espaço extra, mas criar pasta
                          limpa (<code>fresh</code>) exigirá espaço para todos os arquivos.
                        </p>
                      </>
                    )}
                  </div>
                </div>
              </div>
            )}
          </div>

          <fieldset className="space-y-2.5">
            <legend className="text-sm font-medium text-slate-700 dark:text-slate-300">
              O que fazer com os arquivos já sincronizados?
            </legend>

            <label className="flex cursor-pointer items-start gap-3 rounded-xl border border-slate-200 p-3 hover:bg-slate-50 dark:border-slate-700 dark:hover:bg-slate-800/60">
              <input
                type="radio"
                name="relocate-mode"
                checked={relocateMode === 'move'}
                onChange={() => setRelocateMode('move')}
                className="mt-1"
              />
              <div>
                <div className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                  Mover arquivos já baixados para a nova pasta (Recomendado)
                </div>
                <p className="mt-0.5 text-xs text-slate-600 dark:text-slate-400">
                  Transfere seus arquivos atuais para o novo local sem precisar baixar tudo novamente do Google Drive.
                </p>
              </div>
            </label>

            <label className="flex cursor-pointer items-start gap-3 rounded-xl border border-slate-200 p-3 hover:bg-slate-50 dark:border-slate-700 dark:hover:bg-slate-800/60">
              <input
                type="radio"
                name="relocate-mode"
                checked={relocateMode === 'fresh'}
                onChange={() => setRelocateMode('fresh')}
                className="mt-1"
              />
              <div>
                <div className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                  Criar pasta limpa e baixar tudo novamente da nuvem
                </div>
                <p className="mt-0.5 text-xs text-slate-600 dark:text-slate-400">
                  Mantém a pasta antiga intacta como cópia local e baixa os arquivos do zero na nova pasta, sem apagar nada no Google Drive.
                </p>
              </div>
            </label>
          </fieldset>

          {relocateError && (
            <div role="alert" className="rounded-xl border border-rose-300 bg-rose-50 px-3.5 py-2.5 text-sm text-rose-900 dark:border-rose-800 dark:bg-rose-950/60 dark:text-rose-200">
              {relocateError}
            </div>
          )}

          <div className="flex justify-end gap-2 pt-2">
            <button
              type="button"
              onClick={() => setRelocateOpen(false)}
              className="rounded-xl border border-slate-300 px-4 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200"
            >
              Cancelar
            </button>
            <button
              type="button"
              disabled={relocating}
              onClick={() => void handleRelocate()}
              className="inline-flex items-center gap-2 rounded-xl bg-blue-600 px-4 py-2 text-sm font-semibold text-white hover:bg-blue-700 disabled:opacity-50"
            >
              {relocating && <Loader2 className="h-4 w-4 animate-spin" />}
              {relocating ? 'Movendo arquivos...' : 'Confirmar Alteração'}
            </button>
          </div>
        </div>
      </Modal>

      <Modal
        open={disconnectOpen}
        onClose={() => setDisconnectOpen(false)}
        title={`Desconectar ${account.email}?`}
        maxWidthClass="max-w-md"
      >
        <div className="space-y-4">
          <p className="text-sm text-slate-700 dark:text-slate-300">
            O TuxDrive deixará de sincronizar esta conta. Nenhuma informação será apagada na nuvem.
          </p>
          <label className="flex items-start gap-2.5 rounded-xl border border-slate-200 p-3 text-sm text-slate-800 dark:border-slate-700 dark:text-slate-200">
            <input
              type="checkbox"
              checked={deleteLocalFiles}
              onChange={(e) => setDeleteLocalFiles(e.target.checked)}
              className="mt-0.5"
            />
            <span>Também apagar arquivos desta pasta no meu computador</span>
          </label>
          <div className="flex justify-end gap-2">
            <button
              type="button"
              onClick={() => setDisconnectOpen(false)}
              className="rounded-xl border border-slate-300 px-4 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200"
            >
              Cancelar
            </button>
            <button
              type="button"
              disabled={disconnecting}
              onClick={handleDisconnect}
              className="inline-flex items-center gap-2 rounded-xl bg-rose-600 px-4 py-2 text-sm font-semibold text-white hover:bg-rose-700 disabled:opacity-50"
            >
              {disconnecting && <Loader2 className="h-4 w-4 animate-spin" />}
              Desconectar
            </button>
          </div>
        </div>
      </Modal>
    </div>
  );
}
