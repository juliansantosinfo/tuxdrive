import { useState, type FormEvent } from 'react';
import { HardDrive, Loader2, Lock } from 'lucide-react';
import { api } from '../api/client';

interface PanelLoginScreenProps {
  onUnlocked: () => Promise<void>;
}

export function PanelLoginScreen({ onUnlocked }: PanelLoginScreenProps) {
  const [password, setPassword] = useState('');
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!password) {
      setError('Digite a senha do painel para continuar.');
      return;
    }
    setLoading(true);
    setError('');
    try {
      const res = await api.panelLogin(password);
      if (res.authenticated) {
        setPassword('');
        await onUnlocked();
      } else {
        setError('Senha incorreta.');
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Senha incorreta.');
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="flex min-h-screen flex-col items-center justify-center bg-slate-50 p-4 text-slate-900 dark:bg-slate-950 dark:text-slate-100">
      <main className="w-full max-w-md rounded-3xl border border-slate-200 bg-white p-7 shadow-lg dark:border-slate-800 dark:bg-slate-900">
        <div className="flex items-center gap-3">
          <div className="flex h-11 w-11 items-center justify-center rounded-2xl bg-blue-600 text-white shadow-xs">
            <HardDrive className="h-6 w-6" aria-hidden="true" />
          </div>
          <div>
            <h1 className="text-xl font-bold tracking-tight text-slate-900 dark:text-white">
              Painel Remoto TuxDrive
            </h1>
            <p className="text-xs text-slate-600 dark:text-slate-400">
              Acesso pela rede protegido por senha.
            </p>
          </div>
        </div>

        <form onSubmit={handleSubmit} className="mt-6 space-y-4">
          <div>
            <label
              htmlFor="panel-password"
              className="flex items-center gap-1.5 text-sm font-medium text-slate-700 dark:text-slate-300"
            >
              <Lock className="h-4 w-4 text-slate-500" aria-hidden="true" />
              Senha do painel
            </label>
            <input
              id="panel-password"
              type="password"
              autoFocus
              autoComplete="current-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder="Digite sua senha de acesso"
              className="mt-1.5 w-full rounded-xl border border-slate-300 bg-white px-3.5 py-2.5 text-sm text-slate-900 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
            />
          </div>

          {error && (
            <div
              role="alert"
              className="rounded-xl border border-rose-300 bg-rose-50 px-3.5 py-2.5 text-sm text-rose-900 dark:border-rose-800 dark:bg-rose-950/60 dark:text-rose-200"
            >
              {error}
            </div>
          )}

          <button
            type="submit"
            disabled={loading}
            className="inline-flex w-full items-center justify-center gap-2 rounded-xl bg-blue-600 px-4 py-2.5 text-sm font-semibold text-white shadow-xs transition hover:bg-blue-700 disabled:opacity-50"
          >
            {loading && <Loader2 className="h-4 w-4 animate-spin" />}
            Entrar no Painel
          </button>
        </form>

        <p className="mt-5 rounded-xl border border-slate-200 bg-slate-50 p-3 text-xs text-slate-600 dark:border-slate-800 dark:bg-slate-800/50 dark:text-slate-400">
          Esqueceu a senha? Redefina via SSH no servidor:{' '}
          <code className="break-all font-mono text-[11px] text-slate-800 dark:text-slate-200">
            tuxdrive config set-remote --enable --password NOVA_SENHA
          </code>
        </p>
      </main>
    </div>
  );
}
