import { useEffect, useRef, useState } from 'react';
import {
  AlertTriangle,
  CheckCircle2,
  ChevronDown,
  CloudLightning,
  FilePlus2,
  FileText,
  HardDrive,
  LogOut,
  Pause,
  Play,
  RefreshCw,
  Trash2,
} from 'lucide-react';
import type { Account, DaemonStatus } from '../types/api';

interface HeaderProps {
  status: DaemonStatus | null;
  activeAccount: Account | null;
  syncingItemLabel: string;
  onSyncNow: () => void;
  onTogglePause: () => void;
  onOpenConflicts: () => void;
  onSimulateEvent: (operation: 'upsert' | 'create_google_doc' | 'trash') => Promise<void>;
  busyAction: boolean;
  showLogout?: boolean;
  onLogout?: () => void;
}

export function Header({
  status,
  activeAccount,
  syncingItemLabel,
  onSyncNow,
  onTogglePause,
  onOpenConflicts,
  onSimulateEvent,
  busyAction,
  showLogout = false,
  onLogout,
}: HeaderProps) {
  const [simMenuOpen, setSimMenuOpen] = useState(false);
  const menuRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!simMenuOpen) return;
    const close = (e: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) {
        setSimMenuOpen(false);
      }
    };
    document.addEventListener('mousedown', close);
    return () => document.removeEventListener('mousedown', close);
  }, [simMenuOpen]);

  const daemonState = status?.daemonState ?? 'idle';
  const totalFiles = status?.summary.totalTrackedFiles ?? 0;
  const openConflicts = status?.summary.openConflicts ?? 0;
  const pendingDeletes = status?.summary.pendingDeleteApprovals ?? 0;
  const showSimulatorMenu =
    Boolean(status?.simulatorRunning) && activeAccount?.provider === 'simulator';

  return (
    <header className="sticky top-0 z-30 border-b border-slate-200 bg-white/95 px-4 py-3 backdrop-blur-sm dark:border-slate-800 dark:bg-slate-900/95 sm:px-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-3">
          <div className="flex items-center gap-2.5">
            <div className="flex h-9 w-9 items-center justify-center rounded-xl bg-blue-600 text-white shadow-xs">
              <HardDrive className="h-5 w-5" aria-hidden="true" />
            </div>
            <div>
              <span className="text-base font-bold tracking-tight text-slate-900 dark:text-white">
                TuxDrive
              </span>
              {status?.version && (
                <span className="ml-2 rounded-md bg-slate-100 px-1.5 py-0.5 text-xs font-medium text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                  v{status.version}
                </span>
              )}
            </div>
          </div>

          <div
            aria-live="polite"
            className="flex items-center gap-2 rounded-full border border-slate-200 bg-slate-50 px-3 py-1 text-sm dark:border-slate-700 dark:bg-slate-800/80"
          >
            {daemonState === 'idle' && (
              <>
                <CheckCircle2 className="h-4 w-4 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                <span className="font-medium text-slate-800 dark:text-slate-200">
                  Tudo sincronizado ({totalFiles} {totalFiles === 1 ? 'arquivo' : 'arquivos'})
                </span>
              </>
            )}
            {daemonState === 'syncing' && (
              <>
                <RefreshCw className="h-4 w-4 animate-spin text-blue-600 dark:text-blue-400" aria-hidden="true" />
                <span className="font-medium text-blue-800 dark:text-blue-200">
                  Sincronizando...{syncingItemLabel ? ` ${syncingItemLabel}` : ''}
                </span>
              </>
            )}
            {daemonState === 'paused' && (
              <>
                <Pause className="h-4 w-4 text-slate-600 dark:text-slate-300" aria-hidden="true" />
                <span className="font-medium text-slate-700 dark:text-slate-300">
                  Sincronização pausada
                </span>
              </>
            )}
            {daemonState === 'attention_required' && (
              <>
                <AlertTriangle className="h-4 w-4 text-amber-600 dark:text-amber-400" aria-hidden="true" />
                <span className="font-medium text-amber-800 dark:text-amber-200">
                  Atenção necessária
                </span>
              </>
            )}
          </div>

          {openConflicts > 0 && (
            <button
              type="button"
              onClick={onOpenConflicts}
              className="inline-flex items-center gap-1.5 rounded-full bg-amber-100 px-3 py-1 text-xs font-semibold text-amber-900 transition hover:bg-amber-200 dark:bg-amber-900/50 dark:text-amber-200 dark:hover:bg-amber-900/80"
            >
              <AlertTriangle className="h-3.5 w-3.5" aria-hidden="true" />
              {openConflicts} {openConflicts === 1 ? 'conflito' : 'conflitos'}
            </button>
          )}

          {pendingDeletes > 0 && (
            <span className="inline-flex items-center gap-1.5 rounded-full bg-rose-100 px-3 py-1 text-xs font-semibold text-rose-900 dark:bg-rose-900/50 dark:text-rose-200">
              <AlertTriangle className="h-3.5 w-3.5" aria-hidden="true" />
              {pendingDeletes} {pendingDeletes === 1 ? 'deleção pendente' : 'deleções pendentes'}
            </span>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {showSimulatorMenu && (
            <div className="relative" ref={menuRef}>
              <button
                type="button"
                onClick={() => setSimMenuOpen((v) => !v)}
                aria-expanded={simMenuOpen}
                aria-haspopup="menu"
                className="inline-flex items-center gap-1.5 rounded-xl border border-indigo-300 bg-indigo-50 px-3 py-2 text-sm font-medium text-indigo-800 transition hover:bg-indigo-100 dark:border-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-200 dark:hover:bg-indigo-900/60"
              >
                <CloudLightning className="h-4 w-4" aria-hidden="true" />
                Simular evento na nuvem
                <ChevronDown className="h-4 w-4" aria-hidden="true" />
              </button>

              {simMenuOpen && (
                <div
                  role="menu"
                  className="absolute right-0 mt-2 w-72 rounded-xl border border-slate-200 bg-white p-1.5 shadow-xl dark:border-slate-700 dark:bg-slate-900"
                >
                  <button
                    type="button"
                    role="menuitem"
                    onClick={() => {
                      setSimMenuOpen(false);
                      void onSimulateEvent('upsert');
                    }}
                    className="flex w-full items-start gap-2.5 rounded-lg px-3 py-2 text-left text-sm text-slate-800 transition hover:bg-slate-100 dark:text-slate-200 dark:hover:bg-slate-800"
                  >
                    <FilePlus2 className="mt-0.5 h-4 w-4 shrink-0 text-blue-600 dark:text-blue-400" />
                    <div>
                      <div className="font-medium">Criar/Editar arquivo na nuvem</div>
                      <div className="text-xs text-slate-500 dark:text-slate-400">
                        Demonstra download ou conflito ao vivo
                      </div>
                    </div>
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    onClick={() => {
                      setSimMenuOpen(false);
                      void onSimulateEvent('create_google_doc');
                    }}
                    className="flex w-full items-start gap-2.5 rounded-lg px-3 py-2 text-left text-sm text-slate-800 transition hover:bg-slate-100 dark:text-slate-200 dark:hover:bg-slate-800"
                  >
                    <FileText className="mt-0.5 h-4 w-4 shrink-0 text-emerald-600 dark:text-emerald-400" />
                    <div>
                      <div className="font-medium">Criar Google Doc na nuvem</div>
                      <div className="text-xs text-slate-500 dark:text-slate-400">
                        Demonstra atalho .gdoc ou exportação
                      </div>
                    </div>
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    onClick={() => {
                      setSimMenuOpen(false);
                      void onSimulateEvent('trash');
                    }}
                    className="flex w-full items-start gap-2.5 rounded-lg px-3 py-2 text-left text-sm text-slate-800 transition hover:bg-slate-100 dark:text-slate-200 dark:hover:bg-slate-800"
                  >
                    <Trash2 className="mt-0.5 h-4 w-4 shrink-0 text-rose-600 dark:text-rose-400" />
                    <div>
                      <div className="font-medium">Apagar arquivo na nuvem</div>
                      <div className="text-xs text-slate-500 dark:text-slate-400">
                        Move cópia local para .tuxdrive/trash/
                      </div>
                    </div>
                  </button>
                </div>
              )}
            </div>
          )}

          {activeAccount && (
            <>
              <button
                type="button"
                disabled={busyAction || activeAccount.status === 'mass_delete_paused'}
                onClick={onTogglePause}
                className="inline-flex items-center gap-1.5 rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm font-medium text-slate-700 transition hover:bg-slate-50 disabled:cursor-not-allowed disabled:opacity-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
              >
                {activeAccount.status === 'paused' ? (
                  <>
                    <Play className="h-4 w-4" aria-hidden="true" />
                    Retomar
                  </>
                ) : (
                  <>
                    <Pause className="h-4 w-4" aria-hidden="true" />
                    Pausar
                  </>
                )}
              </button>

              <button
                type="button"
                disabled={busyAction || activeAccount.status === 'paused' || activeAccount.status === 'mass_delete_paused'}
                onClick={onSyncNow}
                className="inline-flex items-center gap-1.5 rounded-xl bg-blue-600 px-3.5 py-2 text-sm font-semibold text-white shadow-xs transition hover:bg-blue-700 disabled:cursor-not-allowed disabled:opacity-50"
              >
                <RefreshCw className={`h-4 w-4 ${busyAction ? 'animate-spin' : ''}`} aria-hidden="true" />
                Sincronizar agora
              </button>
            </>
          )}

          {showLogout && onLogout && (
            <button
              type="button"
              onClick={onLogout}
              className="inline-flex items-center gap-1.5 rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm font-medium text-slate-700 transition hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
            >
              <LogOut className="h-4 w-4" aria-hidden="true" />
              Sair
            </button>
          )}
        </div>
      </div>
    </header>
  );
}
