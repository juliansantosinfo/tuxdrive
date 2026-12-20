import { useCallback, useEffect, useState } from 'react';
import {
  AlertCircle,
  AlertTriangle,
  ArrowDownCircle,
  ArrowUpCircle,
  CheckCircle2,
  Info,
  Trash2,
} from 'lucide-react';
import { api } from '../api/client';
import type { ActivityItem } from '../types/api';
import { formatBytes, formatDateTime, formatRelativeTime } from '../utils/format';

interface ActivityTabProps {
  accountId: string;
  liveItems: ActivityItem[];
}

function ActionIcon({ action, severity }: { action: string; severity: string }) {
  if (severity === 'error') {
    return <AlertCircle className="h-4 w-4 text-rose-600 dark:text-rose-400" aria-hidden="true" />;
  }
  if (severity === 'warning' || action === 'conflict') {
    return <AlertTriangle className="h-4 w-4 text-amber-600 dark:text-amber-400" aria-hidden="true" />;
  }
  if (action === 'upload') {
    return <ArrowUpCircle className="h-4 w-4 text-blue-600 dark:text-blue-400" aria-hidden="true" />;
  }
  if (action === 'download') {
    return <ArrowDownCircle className="h-4 w-4 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />;
  }
  if (action === 'trash' || action === 'delete') {
    return <Trash2 className="h-4 w-4 text-slate-600 dark:text-slate-400" aria-hidden="true" />;
  }
  if (severity === 'success') {
    return <CheckCircle2 className="h-4 w-4 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />;
  }
  return <Info className="h-4 w-4 text-slate-500 dark:text-slate-400" aria-hidden="true" />;
}

export function ActivityTab({ accountId, liveItems }: ActivityTabProps) {
  const [scope, setScope] = useState<'account' | 'all'>('account');
  const [items, setItems] = useState<ActivityItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  const loadActivity = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const res = await api.listActivity(50, scope === 'account' ? accountId : '');
      setItems(res.items ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Erro ao carregar histórico de atividades.');
    } finally {
      setLoading(false);
    }
  }, [accountId, scope]);

  useEffect(() => {
    void loadActivity();
  }, [loadActivity]);

  // Merge SSE liveItems at the top without duplicates
  const mergedItems = (() => {
    const filteredLive =
      scope === 'account' ? liveItems.filter((it) => it.accountId === accountId) : liveItems;
    const seen = new Set<number>();
    const combined: ActivityItem[] = [];
    for (const item of [...filteredLive, ...items]) {
      if (!seen.has(item.id)) {
        seen.add(item.id);
        combined.push(item);
      }
    }
    return combined;
  })();

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div role="group" aria-label="Filtrar atividades" className="flex gap-1.5 rounded-xl bg-slate-100 p-1 dark:bg-slate-800">
          <button
            type="button"
            onClick={() => setScope('account')}
            className={`rounded-lg px-3 py-1.5 text-sm font-medium transition ${
              scope === 'account'
                ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-900 dark:text-white'
                : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-100'
            }`}
          >
            Conta selecionada
          </button>
          <button
            type="button"
            onClick={() => setScope('all')}
            className={`rounded-lg px-3 py-1.5 text-sm font-medium transition ${
              scope === 'all'
                ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-900 dark:text-white'
                : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-100'
            }`}
          >
            Todas as contas
          </button>
        </div>
      </div>

      {error && (
        <div role="alert" className="rounded-xl border border-rose-300 bg-rose-50 px-4 py-3 text-sm text-rose-900 dark:border-rose-800 dark:bg-rose-950/60 dark:text-rose-200">
          {error}
        </div>
      )}

      {loading && mergedItems.length === 0 ? (
        <div className="space-y-2">
          <div className="h-14 animate-pulse rounded-xl bg-slate-100 dark:bg-slate-800" />
          <div className="h-14 animate-pulse rounded-xl bg-slate-100 dark:bg-slate-800" />
        </div>
      ) : mergedItems.length === 0 ? (
        <div className="rounded-2xl border border-slate-200 bg-white px-6 py-12 text-center text-sm text-slate-600 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-400">
          Nenhuma atividade registrada ainda. As próximas sincronizações aparecerão aqui ao vivo.
        </div>
      ) : (
        <ul className="divide-y divide-slate-100 overflow-hidden rounded-2xl border border-slate-200 bg-white dark:divide-slate-800 dark:border-slate-800 dark:bg-slate-900">
          {mergedItems.map((item) => (
            <li key={item.id} className="flex flex-wrap items-start justify-between gap-3 px-4 py-3.5">
              <div className="flex min-w-0 flex-1 items-start gap-3">
                <div className="mt-0.5 shrink-0">
                  <ActionIcon action={item.action} severity={item.severity} />
                </div>
                <div className="min-w-0">
                  <div className="truncate text-sm font-medium text-slate-900 dark:text-slate-100">
                    {item.itemPath || item.message}
                  </div>
                  <div className="mt-0.5 text-xs text-slate-600 dark:text-slate-400">
                    {item.message}
                    {item.accountEmail ? ` • ${item.accountEmail}` : ''}
                    {item.bytesTransferred > 0 ? ` • ${formatBytes(item.bytesTransferred)}` : ''}
                  </div>
                </div>
              </div>
              <time
                dateTime={item.createdAt}
                title={formatDateTime(item.createdAt)}
                className="shrink-0 text-xs text-slate-500 dark:text-slate-400"
              >
                {formatRelativeTime(item.createdAt)}
              </time>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
