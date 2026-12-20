import { useCallback, useEffect, useState } from 'react';
import { AlertTriangle, CheckCircle2, Cloud, Laptop, Layers, Loader2 } from 'lucide-react';
import { api } from '../api/client';
import type { Conflict, ConflictResolution } from '../types/api';
import { formatBytes, formatDateTime } from '../utils/format';
import { Modal } from './Modal';

interface ConflictsTabProps {
  accountId: string;
  refreshSignal: number;
  onConflictsChanged: () => void;
}

function translateReason(reason: string): string {
  switch (reason) {
    case 'concurrent_edit':
      return 'Alterado no seu computador e na nuvem ao mesmo tempo.';
    case 'remote_deleted_local_modified':
      return 'Apagado na nuvem enquanto você editava no computador.';
    default:
      return reason || 'Conflito detectado entre a versão local e a da nuvem.';
  }
}

function translateResolution(res: string): string {
  switch (res) {
    case 'keep_both':
      return 'Ambos mantidos';
    case 'keep_local':
      return 'Versão local mantida';
    case 'keep_remote':
      return 'Versão da nuvem mantida';
    default:
      return res;
  }
}

export function ConflictsTab({
  accountId,
  refreshSignal,
  onConflictsChanged,
}: ConflictsTabProps) {
  const [statusFilter, setStatusFilter] = useState<'open' | 'resolved' | 'all'>('open');
  const [conflicts, setConflicts] = useState<Conflict[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [busyId, setBusyId] = useState<string | null>(null);

  // Batch resolution
  const [batchResolution, setBatchResolution] = useState<ConflictResolution>('keep_both');
  const [batchConfirmOpen, setBatchConfirmOpen] = useState(false);
  const [batchBusy, setBatchBusy] = useState(false);

  const loadConflicts = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const res = await api.listConflicts(statusFilter, accountId);
      setConflicts(res.conflicts ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Erro ao carregar conflitos.');
    } finally {
      setLoading(false);
    }
  }, [statusFilter, accountId]);

  useEffect(() => {
    void loadConflicts();
  }, [loadConflicts, refreshSignal]);

  const handleResolveOne = async (conflictId: string, resolution: ConflictResolution) => {
    setBusyId(conflictId);
    setError('');
    try {
      await api.resolveConflict(conflictId, resolution);
      await loadConflicts();
      onConflictsChanged();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Não foi possível resolver o conflito.');
    } finally {
      setBusyId(null);
    }
  };

  const executeBatchResolve = async () => {
    setBatchBusy(true);
    setError('');
    try {
      await api.resolveAllConflicts(accountId, batchResolution);
      setBatchConfirmOpen(false);
      await loadConflicts();
      onConflictsChanged();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Erro ao resolver conflitos em lote.');
    } finally {
      setBatchBusy(false);
    }
  };

  const openConflictsCount = conflicts.filter((c) => c.status === 'open').length;

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div role="group" aria-label="Filtrar conflitos" className="flex gap-1.5 rounded-xl bg-slate-100 p-1 dark:bg-slate-800">
          {(
            [
              { id: 'open', label: 'Abertos' },
              { id: 'resolved', label: 'Resolvidos' },
              { id: 'all', label: 'Todos' },
            ] as const
          ).map((f) => (
            <button
              key={f.id}
              type="button"
              onClick={() => setStatusFilter(f.id)}
              className={`rounded-lg px-3 py-1.5 text-sm font-medium transition ${
                statusFilter === f.id
                  ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-900 dark:text-white'
                  : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-100'
              }`}
            >
              {f.label}
            </button>
          ))}
        </div>
      </div>

      {/* Batch Resolution Bar */}
      {openConflictsCount >= 2 && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-amber-300 bg-amber-50 p-4 dark:border-amber-800 dark:bg-amber-950/50">
          <div className="flex items-center gap-2 text-sm font-semibold text-amber-950 dark:text-amber-100">
            <Layers className="h-4 w-4 text-amber-700 dark:text-amber-300" aria-hidden="true" />
            Resolução em lote ({openConflictsCount} conflitos abertos)
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <select
              aria-label="Estratégia de resolução em lote"
              value={batchResolution}
              onChange={(e) => setBatchResolution(e.target.value as ConflictResolution)}
              className="rounded-xl border border-amber-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-amber-700 dark:bg-slate-900 dark:text-slate-100"
            >
              <option value="keep_both">Manter Ambos</option>
              <option value="keep_local">Manter Versão Local</option>
              <option value="keep_remote">Manter Versão da Nuvem</option>
            </select>

            <button
              type="button"
              disabled={batchBusy}
              onClick={() => {
                if (batchResolution === 'keep_both') {
                  void executeBatchResolve();
                } else {
                  setBatchConfirmOpen(true);
                }
              }}
              className="inline-flex items-center gap-2 rounded-xl bg-amber-600 px-4 py-2 text-sm font-semibold text-white hover:bg-amber-700 disabled:opacity-50"
            >
              {batchBusy && <Loader2 className="h-4 w-4 animate-spin" />}
              Resolver Todos ({openConflictsCount})
            </button>
          </div>
        </div>
      )}

      {error && (
        <div role="alert" className="rounded-xl border border-rose-300 bg-rose-50 px-4 py-3 text-sm text-rose-900 dark:border-rose-800 dark:bg-rose-950/60 dark:text-rose-200">
          {error}
        </div>
      )}

      {loading ? (
        <div className="space-y-3">
          <div className="h-36 animate-pulse rounded-2xl bg-slate-100 dark:bg-slate-800" />
          <div className="h-36 animate-pulse rounded-2xl bg-slate-100 dark:bg-slate-800" />
        </div>
      ) : conflicts.length === 0 ? (
        <div className="flex flex-col items-center justify-center rounded-2xl border border-slate-200 bg-white px-6 py-12 text-center dark:border-slate-800 dark:bg-slate-900">
          <CheckCircle2 className="h-10 w-10 text-emerald-500" aria-hidden="true" />
          <p className="mt-3 max-w-md text-sm font-medium text-slate-700 dark:text-slate-300">
            Nenhum conflito pendente. Seus arquivos estão em harmonia entre o computador e a nuvem.
          </p>
        </div>
      ) : (
        <div className="space-y-4">
          {conflicts.map((conflict) => {
            const isResolved = conflict.status === 'resolved';
            const isBusy = busyId === conflict.id;

            return (
              <article
                key={conflict.id}
                className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900"
              >
                <div className="flex flex-wrap items-start justify-between gap-2 border-b border-slate-100 pb-3 dark:border-slate-800">
                  <div>
                    <div className="flex items-center gap-2">
                      {!isResolved ? (
                        <AlertTriangle className="h-4 w-4 text-amber-600 dark:text-amber-400" aria-hidden="true" />
                      ) : (
                        <CheckCircle2 className="h-4 w-4 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                      )}
                      <h3 className="text-sm font-bold text-slate-900 dark:text-slate-100">
                        {conflict.originalRelPath}
                      </h3>
                    </div>
                    <p className="mt-1 text-xs text-slate-600 dark:text-slate-400">
                      {translateReason(conflict.reason)} • {conflict.accountEmail}
                    </p>
                  </div>

                  {isResolved && (
                    <span className="rounded-full bg-emerald-100 px-2.5 py-1 text-xs font-semibold text-emerald-800 dark:bg-emerald-900/50 dark:text-emerald-300">
                      Resolvido: {translateResolution(conflict.resolution)}
                    </span>
                  )}
                </div>

                {/* Side by side comparison */}
                <div className="mt-4 grid gap-3 sm:grid-cols-2">
                  <div className="rounded-xl border border-slate-200 bg-slate-50 p-3.5 dark:border-slate-700 dark:bg-slate-800/50">
                    <div className="flex items-center gap-1.5 text-xs font-bold tracking-wide text-slate-700 uppercase dark:text-slate-300">
                      <Laptop className="h-4 w-4 text-blue-600 dark:text-blue-400" aria-hidden="true" />
                      Sua versão (Computador)
                    </div>
                    <p className="mt-1.5 break-all text-xs font-medium text-slate-800 dark:text-slate-200">
                      {conflict.conflictRelPath}
                    </p>
                    <div className="mt-2 flex flex-wrap gap-3 text-xs text-slate-600 dark:text-slate-400">
                      <span>Tamanho: {formatBytes(conflict.localSizeBytes)}</span>
                      <span>Edição: {formatDateTime(conflict.localModifiedAt)}</span>
                    </div>
                  </div>

                  <div className="rounded-xl border border-slate-200 bg-slate-50 p-3.5 dark:border-slate-700 dark:bg-slate-800/50">
                    <div className="flex items-center gap-1.5 text-xs font-bold tracking-wide text-slate-700 uppercase dark:text-slate-300">
                      <Cloud className="h-4 w-4 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                      Versão da Nuvem (Drive)
                    </div>
                    <p className="mt-1.5 break-all text-xs font-medium text-slate-800 dark:text-slate-200">
                      {conflict.originalRelPath}
                    </p>
                    <div className="mt-2 flex flex-wrap gap-3 text-xs text-slate-600 dark:text-slate-400">
                      <span>Tamanho: {formatBytes(conflict.remoteSizeBytes)}</span>
                      <span>Edição: {formatDateTime(conflict.remoteModifiedAt)}</span>
                    </div>
                  </div>
                </div>

                {!isResolved && (
                  <div className="mt-4 flex flex-wrap gap-2">
                    <button
                      type="button"
                      disabled={isBusy}
                      onClick={() => void handleResolveOne(conflict.id, 'keep_both')}
                      className="rounded-xl bg-blue-600 px-3.5 py-2 text-xs font-semibold text-white transition hover:bg-blue-700 disabled:opacity-50"
                    >
                      Manter Ambos
                    </button>
                    <button
                      type="button"
                      disabled={isBusy}
                      onClick={() => void handleResolveOne(conflict.id, 'keep_local')}
                      className="rounded-xl border border-slate-300 bg-white px-3.5 py-2 text-xs font-semibold text-slate-800 transition hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
                    >
                      Manter Versão Local
                    </button>
                    <button
                      type="button"
                      disabled={isBusy}
                      onClick={() => void handleResolveOne(conflict.id, 'keep_remote')}
                      className="rounded-xl border border-slate-300 bg-white px-3.5 py-2 text-xs font-semibold text-slate-800 transition hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
                    >
                      Manter Versão da Nuvem
                    </button>
                  </div>
                )}
              </article>
            );
          })}
        </div>
      )}

      <Modal
        open={batchConfirmOpen}
        onClose={() => setBatchConfirmOpen(false)}
        title="Confirmar resolução em lote"
        maxWidthClass="max-w-md"
      >
        <div className="space-y-4">
          <p className="text-sm text-slate-700 dark:text-slate-300">
            As cópias substituídas nos <strong>{openConflictsCount} conflitos</strong> serão movidas com segurança para <code>.tuxdrive/trash/</code>. Deseja continuar?
          </p>
          <div className="flex justify-end gap-2">
            <button
              type="button"
              onClick={() => setBatchConfirmOpen(false)}
              className="rounded-xl border border-slate-300 px-4 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200"
            >
              Cancelar
            </button>
            <button
              type="button"
              disabled={batchBusy}
              onClick={() => void executeBatchResolve()}
              className="inline-flex items-center gap-2 rounded-xl bg-amber-600 px-4 py-2 text-sm font-semibold text-white hover:bg-amber-700 disabled:opacity-50"
            >
              {batchBusy && <Loader2 className="h-4 w-4 animate-spin" />}
              Confirmar e Resolver Todos
            </button>
          </div>
        </div>
      </Modal>
    </div>
  );
}
