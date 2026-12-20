import { useState } from 'react';
import { Loader2, RotateCcw, ShieldAlert, Trash2 } from 'lucide-react';
import type { Account } from '../types/api';
import { Modal } from './Modal';

interface MassDeleteBannerProps {
  account: Account;
  onApprove: (action: 'restore_from_remote' | 'approve_remote_trash') => Promise<void>;
}

export function MassDeleteBanner({ account, onApprove }: MassDeleteBannerProps) {
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [loading, setLoading] = useState<'restore' | 'trash' | null>(null);

  if (account.status !== 'mass_delete_paused') return null;

  const handleRestore = async () => {
    setLoading('restore');
    try {
      await onApprove('restore_from_remote');
    } finally {
      setLoading(null);
    }
  };

  const handleConfirmTrash = async () => {
    setLoading('trash');
    try {
      await onApprove('approve_remote_trash');
      setConfirmOpen(false);
    } finally {
      setLoading(null);
    }
  };

  return (
    <>
      <div
        role="alert"
        aria-live="assertive"
        className="rounded-2xl border-2 border-rose-300 bg-rose-50 p-4 shadow-sm dark:border-rose-800 dark:bg-rose-950/60"
      >
        <div className="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
          <div className="flex items-start gap-3">
            <ShieldAlert className="mt-0.5 h-6 w-6 shrink-0 text-rose-600 dark:text-rose-400" aria-hidden="true" />
            <div>
              <h2 className="text-base font-bold text-rose-950 dark:text-rose-100">
                Sincronização pausada por segurança
              </h2>
              <p className="mt-1 text-sm text-rose-900 dark:text-rose-200">
                Detectamos que <strong>{account.pendingDeletesCount} arquivos</strong> foram removidos da sua pasta local. Para evitar que seus arquivos sumam do Google Drive por acidente, pausamos o envio dessas exclusões.
              </p>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2.5 sm:shrink-0">
            <button
              type="button"
              disabled={loading !== null}
              onClick={handleRestore}
              className="inline-flex items-center gap-1.5 rounded-xl bg-blue-600 px-3.5 py-2 text-sm font-semibold text-white shadow-xs transition hover:bg-blue-700 disabled:opacity-50"
            >
              {loading === 'restore' ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <RotateCcw className="h-4 w-4" aria-hidden="true" />
              )}
              Restaurar arquivos da nuvem
            </button>

            <button
              type="button"
              disabled={loading !== null}
              onClick={() => setConfirmOpen(true)}
              className="inline-flex items-center gap-1.5 rounded-xl border border-rose-400 bg-white px-3.5 py-2 text-sm font-semibold text-rose-800 transition hover:bg-rose-100 disabled:opacity-50 dark:border-rose-700 dark:bg-rose-900/40 dark:text-rose-200 dark:hover:bg-rose-900/70"
            >
              <Trash2 className="h-4 w-4" aria-hidden="true" />
              Confirmar envio à Lixeira do Drive
            </button>
          </div>
        </div>
      </div>

      <Modal
        open={confirmOpen}
        onClose={() => setConfirmOpen(false)}
        title="Confirmar envio à Lixeira do Drive"
        description="Os arquivos serão movidos para a Lixeira do Google Drive (nunca apagados em definitivo) e a sincronização será retomada."
        maxWidthClass="max-w-md"
      >
        <div className="space-y-4">
          <p className="text-sm text-slate-700 dark:text-slate-300">
            Você confirma o envio de <strong>{account.pendingDeletesCount} itens</strong> da conta{' '}
            <strong>{account.email}</strong> para a Lixeira do Google Drive?
          </p>
          <div className="flex justify-end gap-2">
            <button
              type="button"
              onClick={() => setConfirmOpen(false)}
              className="rounded-xl border border-slate-300 px-4 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200"
            >
              Cancelar
            </button>
            <button
              type="button"
              disabled={loading === 'trash'}
              onClick={handleConfirmTrash}
              className="inline-flex items-center gap-2 rounded-xl bg-rose-600 px-4 py-2 text-sm font-semibold text-white hover:bg-rose-700 disabled:opacity-50"
            >
              {loading === 'trash' && <Loader2 className="h-4 w-4 animate-spin" />}
              Confirmar envio à Lixeira
            </button>
          </div>
        </div>
      </Modal>
    </>
  );
}
