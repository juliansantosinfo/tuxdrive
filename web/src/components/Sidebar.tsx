import {
  AlertCircle,
  CheckCircle2,
  PauseCircle,
  Plus,
  RefreshCw,
  Settings,
  ShieldAlert,
} from 'lucide-react';
import type { Account, AccountStatus } from '../types/api';
import { formatBytes, getInitials, quotaPercentage } from '../utils/format';

interface SidebarProps {
  accounts: Account[];
  selectedAccountId: string;
  onSelectAccount: (accountId: string) => void;
  onAddAccount: () => void;
  onOpenGlobalSettings: () => void;
}

function getStatusMeta(status: AccountStatus): {
  label: string;
  colorClass: string;
  Icon: typeof CheckCircle2;
  spin?: boolean;
} {
  switch (status) {
    case 'syncing':
      return {
        label: 'Sincronizando',
        colorClass: 'text-blue-700 dark:text-blue-300',
        Icon: RefreshCw,
        spin: true,
      };
    case 'paused':
      return {
        label: 'Pausada',
        colorClass: 'text-slate-600 dark:text-slate-400',
        Icon: PauseCircle,
      };
    case 'mass_delete_paused':
      return {
        label: 'Alerta de Deleção',
        colorClass: 'text-rose-700 dark:text-rose-300',
        Icon: ShieldAlert,
      };
    case 'needs_reauth':
    case 'reauth_required':
      return {
        label: 'Reautenticação',
        colorClass: 'text-amber-700 dark:text-amber-300',
        Icon: AlertCircle,
      };
    case 'error':
      return {
        label: 'Erro',
        colorClass: 'text-rose-700 dark:text-rose-300',
        Icon: AlertCircle,
      };
    case 'active':
    default:
      return {
        label: 'Ativa',
        colorClass: 'text-emerald-700 dark:text-emerald-300',
        Icon: CheckCircle2,
      };
  }
}

export function Sidebar({
  accounts,
  selectedAccountId,
  onSelectAccount,
  onAddAccount,
  onOpenGlobalSettings,
}: SidebarProps) {
  return (
    <aside
      aria-label="Contas conectadas"
      className="flex w-full shrink-0 flex-col border-b border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900 lg:w-72 lg:border-r lg:border-b-0"
    >
      <div className="flex items-center justify-between px-4 pt-4 pb-2">
        <h2 className="text-xs font-bold tracking-wider text-slate-500 uppercase dark:text-slate-400">
          Contas
        </h2>
        <span className="text-xs font-medium text-slate-500 dark:text-slate-400">
          {accounts.length}
        </span>
      </div>

      <div className="flex-1 space-y-2 overflow-y-auto px-3 py-2">
        {accounts.map((acc) => {
          const isSelected = acc.id === selectedAccountId;
          const pct = quotaPercentage(acc.quotaUsedBytes, acc.quotaTotalBytes);
          const meta = getStatusMeta(acc.status);
          const StatusIcon = meta.Icon;

          return (
            <button
              key={acc.id}
              type="button"
              onClick={() => onSelectAccount(acc.id)}
              aria-current={isSelected ? 'true' : undefined}
              className={`w-full rounded-xl border p-3 text-left transition ${
                isSelected
                  ? 'border-blue-500 bg-blue-50/70 shadow-xs dark:border-blue-500 dark:bg-blue-950/40'
                  : 'border-slate-200 bg-white hover:border-slate-300 hover:bg-slate-50 dark:border-slate-800 dark:bg-slate-900 dark:hover:border-slate-700 dark:hover:bg-slate-800/60'
              }`}
            >
              <div className="flex items-start gap-3">
                <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-slate-200 text-sm font-bold text-slate-700 dark:bg-slate-700 dark:text-slate-200">
                  {acc.avatarUrl ? (
                    <img
                      src={acc.avatarUrl}
                      alt=""
                      className="h-10 w-10 rounded-full object-cover"
                    />
                  ) : (
                    getInitials(acc.displayName, acc.email)
                  )}
                </div>
                <div className="min-w-0 flex-1">
                  <div className="flex items-center justify-between gap-1.5">
                    <span className="truncate text-sm font-semibold text-slate-900 dark:text-slate-100">
                      {acc.displayName || acc.email}
                    </span>
                    <span
                      className={`shrink-0 rounded-md px-1.5 py-0.5 text-[11px] font-semibold ${
                        acc.provider === 'google'
                          ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/50 dark:text-emerald-300'
                          : 'bg-indigo-100 text-indigo-800 dark:bg-indigo-900/50 dark:text-indigo-300'
                      }`}
                    >
                      {acc.provider === 'google' ? 'Google' : 'Simulador'}
                    </span>
                  </div>
                  <p className="truncate text-xs text-slate-600 dark:text-slate-400">{acc.email}</p>

                  <div className={`mt-2 flex items-center gap-1.5 text-xs font-medium ${meta.colorClass}`}>
                    <StatusIcon
                      className={`h-3.5 w-3.5 shrink-0 ${meta.spin ? 'animate-spin' : ''}`}
                      aria-hidden="true"
                    />
                    <span>{meta.label}</span>
                    {acc.openConflictsCount > 0 && (
                      <span className="ml-auto rounded-full bg-amber-100 px-1.5 py-0.5 text-[10px] font-bold text-amber-900 dark:bg-amber-900/60 dark:text-amber-200">
                        {acc.openConflictsCount} conflito{acc.openConflictsCount > 1 ? 's' : ''}
                      </span>
                    )}
                    {acc.status === 'mass_delete_paused' && acc.pendingDeletesCount > 0 && (
                      <span className="ml-auto rounded-full bg-rose-100 px-1.5 py-0.5 text-[10px] font-bold text-rose-900 dark:bg-rose-900/60 dark:text-rose-200">
                        {acc.pendingDeletesCount}
                      </span>
                    )}
                  </div>

                  <div className="mt-2">
                    <div className="mb-1 flex justify-between text-[11px] text-slate-500 dark:text-slate-400">
                      <span>{formatBytes(acc.quotaUsedBytes)}</span>
                      <span>{formatBytes(acc.quotaTotalBytes)}</span>
                    </div>
                    <div
                      role="progressbar"
                      aria-label={`Uso de armazenamento de ${acc.email}`}
                      aria-valuenow={pct}
                      aria-valuemin={0}
                      aria-valuemax={100}
                      className="h-1.5 w-full overflow-hidden rounded-full bg-slate-200 dark:bg-slate-700"
                    >
                      <div
                        className="h-full rounded-full bg-blue-600 transition-all dark:bg-blue-500"
                        style={{ width: `${pct}%` }}
                      />
                    </div>
                  </div>
                </div>
              </div>
            </button>
          );
        })}
      </div>

      <div className="space-y-2 border-t border-slate-200 p-3 dark:border-slate-800">
        <button
          type="button"
          onClick={onAddAccount}
          className="flex w-full items-center justify-center gap-2 rounded-xl bg-blue-600 px-3 py-2.5 text-sm font-semibold text-white shadow-xs transition hover:bg-blue-700"
        >
          <Plus className="h-4 w-4" aria-hidden="true" />
          Adicionar Conta
        </button>

        <button
          type="button"
          onClick={onOpenGlobalSettings}
          className="flex w-full items-center justify-center gap-2 rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm font-medium text-slate-700 transition hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
        >
          <Settings className="h-4 w-4" aria-hidden="true" />
          Configurações Globais
        </button>
      </div>
    </aside>
  );
}
