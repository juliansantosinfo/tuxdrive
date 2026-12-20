import { useEffect, useState } from 'react';
import {
  Check,
  Cloud,
  Copy,
  ExternalLink,
  FlaskConical,
  FolderOpen,
  Loader2,
  ShieldCheck,
} from 'lucide-react';
import { api, ApiError } from '../api/client';
import type { Account, GlobalSettings, GoogleDocsMode } from '../types/api';
import { Modal } from './Modal';

interface OnboardingModalProps {
  open: boolean;
  onClose: () => void;
  oauthConfigured: boolean;
  settings: GlobalSettings | null;
  onConnected: (account: Account) => Promise<void>;
  onSettingsUpdated: (settings: GlobalSettings) => void;
}

const DOCS_OPTIONS: {
  value: GoogleDocsMode;
  title: string;
  badge?: string;
  description: string;
}[] = [
  {
    value: 'shortcut',
    title: 'Atalhos (.gdoc, .gsheet, .gslides)',
    badge: 'Recomendado',
    description: 'Abre direto no navegador ao clicar.',
  },
  {
    value: 'export_office',
    title: 'Exportar para Office (.docx, .xlsx, .pptx)',
    description: 'Ideal para editar no LibreOffice ou OnlyOffice.',
  },
  {
    value: 'export_pdf',
    title: 'Exportar como PDF (.pdf)',
    description: 'Cópia fixa para leitura e impressão offline.',
  },
  {
    value: 'ignore',
    title: 'Não baixar',
    description: 'Ignora documentos nativos do Google Docs.',
  },
];

export function OnboardingModal({
  open,
  onClose,
  oauthConfigured,
  settings,
  onConnected,
  onSettingsUpdated,
}: OnboardingModalProps) {
  const [provider, setProvider] = useState<'google' | 'simulator'>('simulator');
  const [localRootPath, setLocalRootPath] = useState('~/TuxDrive/julian');
  const [googleDocsMode, setGoogleDocsMode] = useState<GoogleDocsMode>('shortcut');

  // Simulator fields
  const [simName, setSimName] = useState('Julian Workspace');
  const [simEmail, setSimEmail] = useState('julian@simulador.local');

  // Google BYO Client ID fields
  const [clientId, setClientId] = useState(settings?.oauthClientId || '');
  const [clientSecret, setClientSecret] = useState('');
  const [showSecretField, setShowSecretField] = useState(false);

  // OAuth flow state
  const [pendingSessionId, setPendingSessionId] = useState<string | null>(null);
  const [authUrl, setAuthUrl] = useState('');
  const [copiedUrl, setCopiedUrl] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (settings?.oauthClientId) {
      setClientId(settings.oauthClientId);
    }
  }, [settings]);

  useEffect(() => {
    if (!open) {
      setPendingSessionId(null);
      setAuthUrl('');
      setError('');
      setLoading(false);
    }
  }, [open]);

  // Poll OAuth session when waiting for browser
  useEffect(() => {
    if (!pendingSessionId) return;
    let cancelled = false;
    const timer = window.setInterval(async () => {
      try {
        const res = await api.getAuthSession(pendingSessionId);
        if (cancelled) return;
        if (res.status === 'completed' && res.account) {
          window.clearInterval(timer);
          setPendingSessionId(null);
          setLoading(false);
          await onConnected(res.account);
          onClose();
        } else if (res.status === 'failed') {
          window.clearInterval(timer);
          setPendingSessionId(null);
          setLoading(false);
          setError(res.error || 'Falha na autorização com o Google.');
        }
      } catch (err) {
        if (cancelled) return;
        window.clearInterval(timer);
        setPendingSessionId(null);
        setLoading(false);
        setError(err instanceof Error ? err.message : 'Erro ao consultar sessão de login.');
      }
    }, 1500);

    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [pendingSessionId, onConnected, onClose]);

  const handleSelectProvider = (next: 'google' | 'simulator') => {
    setProvider(next);
    setError('');
    setLocalRootPath(next === 'simulator' ? '~/TuxDrive/julian' : '~/TuxDrive/pessoal');
  };

  const handleSaveClientId = async () => {
    if (!clientId.trim()) {
      setError('Cole o Client ID do Google Cloud para continuar.');
      return;
    }
    setLoading(true);
    setError('');
    try {
      const updated = await api.updateSettings({
        oauthClientId: clientId.trim(),
        ...(clientSecret.trim() ? { oauthClientSecret: clientSecret.trim() } : {}),
      });
      onSettingsUpdated(updated);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Não foi possível salvar o Client ID.');
    } finally {
      setLoading(false);
    }
  };

  const handleConnect = async () => {
    setLoading(true);
    setError('');
    try {
      if (provider === 'google' && !oauthConfigured && clientId.trim()) {
        const updated = await api.updateSettings({
          oauthClientId: clientId.trim(),
          ...(clientSecret.trim() ? { oauthClientSecret: clientSecret.trim() } : {}),
        });
        onSettingsUpdated(updated);
      }

      const res = await api.startAuth({
        provider,
        localRootPath: localRootPath.trim() || '~/TuxDrive/conta',
        googleDocsMode,
        ...(provider === 'simulator'
          ? {
              simulatorEmail: simEmail.trim() || 'julian@simulador.local',
              simulatorDisplayName: simName.trim() || 'Julian Workspace',
            }
          : { openBrowser: true }),
      });

      if (res.status === 'completed' && res.account) {
        setLoading(false);
        await onConnected(res.account);
        onClose();
        return;
      }

      if (res.status === 'pending_browser') {
        setAuthUrl(res.authUrl);
        setPendingSessionId(res.sessionId);
      }
    } catch (err) {
      setLoading(false);
      if (err instanceof ApiError && err.code === 'MISSING_CLIENT_ID') {
        setError(err.message);
      } else {
        setError(err instanceof Error ? err.message : 'Erro ao iniciar conexão da conta.');
      }
    }
  };

  const handleCopyAuthUrl = async () => {
    if (!authUrl || !navigator.clipboard) return;
    await navigator.clipboard.writeText(authUrl);
    setCopiedUrl(true);
    window.setTimeout(() => setCopiedUrl(false), 2000);
  };

  const needsClientIdSetup = provider === 'google' && !oauthConfigured && !settings?.oauthClientId;

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="Conectar nova conta ao TuxDrive"
      description="Escolha entre uma conta real do Google Drive ou o Simulador Local para testes rápidos."
      maxWidthClass="max-w-3xl"
    >
      <div className="space-y-6">
        {/* Provider Selector */}
        <div className="grid gap-3 sm:grid-cols-2">
          <button
            type="button"
            onClick={() => handleSelectProvider('google')}
            className={`flex items-start gap-3 rounded-xl border p-4 text-left transition ${
              provider === 'google'
                ? 'border-blue-600 bg-blue-50/70 ring-1 ring-blue-600 dark:border-blue-500 dark:bg-blue-950/40'
                : 'border-slate-200 hover:border-slate-300 dark:border-slate-700 dark:hover:border-slate-600'
            }`}
          >
            <Cloud className="mt-0.5 h-5 w-5 shrink-0 text-emerald-600 dark:text-emerald-400" />
            <div>
              <div className="font-semibold text-slate-900 dark:text-slate-100">
                Conta Google Real (OAuth2)
              </div>
              <p className="mt-1 text-xs text-slate-600 dark:text-slate-400">
                Sincroniza seu Google Drive pessoal ou Workspace com segurança.
              </p>
            </div>
          </button>

          <button
            type="button"
            onClick={() => handleSelectProvider('simulator')}
            className={`flex items-start gap-3 rounded-xl border p-4 text-left transition ${
              provider === 'simulator'
                ? 'border-blue-600 bg-blue-50/70 ring-1 ring-blue-600 dark:border-blue-500 dark:bg-blue-950/40'
                : 'border-slate-200 hover:border-slate-300 dark:border-slate-700 dark:hover:border-slate-600'
            }`}
          >
            <FlaskConical className="mt-0.5 h-5 w-5 shrink-0 text-indigo-600 dark:text-indigo-400" />
            <div>
              <div className="font-semibold text-slate-900 dark:text-slate-100">
                Simulador Local Drive v3
              </div>
              <p className="mt-1 text-xs text-slate-600 dark:text-slate-400">
                Conecta em 1 clique para testar conflitos, seleções e lixeira sem conta Google.
              </p>
            </div>
          </button>
        </div>

        {/* Google BYO Client ID Guide */}
        {provider === 'google' && (
          <div className="rounded-xl border border-slate-200 bg-slate-50 p-4 dark:border-slate-700 dark:bg-slate-800/50">
            <div className="flex items-center gap-2 text-sm font-semibold text-slate-900 dark:text-slate-100">
              <ShieldCheck className="h-4 w-4 text-blue-600 dark:text-blue-400" />
              Chave gratuita de acesso do Google (evita bloqueio 429)
            </div>
            {needsClientIdSetup && (
              <ol className="mt-2 list-decimal space-y-1 pl-5 text-xs text-slate-700 dark:text-slate-300">
                <li>Acesse o Google Cloud Console e ative a API do Google Drive.</li>
                <li>Crie uma credencial do tipo <strong>App para computador (Desktop app)</strong> e copie o Client ID.</li>
                <li>Cole abaixo para conectar com segurança.</li>
              </ol>
            )}
            <div className="mt-3 space-y-2.5">
              <div>
                <label htmlFor="onboarding-client-id" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                  Client ID do Google Cloud
                </label>
                <div className="mt-1 flex gap-2">
                  <input
                    id="onboarding-client-id"
                    type="text"
                    value={clientId}
                    onChange={(e) => setClientId(e.target.value)}
                    placeholder="123456-abc.apps.googleusercontent.com"
                    className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-900 dark:text-slate-100"
                  />
                  <button
                    type="button"
                    onClick={handleSaveClientId}
                    disabled={loading}
                    className="shrink-0 rounded-lg border border-slate-300 bg-white px-3 py-2 text-xs font-semibold text-slate-700 hover:bg-slate-100 dark:border-slate-600 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700"
                  >
                    Salvar chave
                  </button>
                </div>
              </div>

              <button
                type="button"
                onClick={() => setShowSecretField((v) => !v)}
                className="text-xs font-medium text-blue-600 hover:underline dark:text-blue-400"
              >
                {showSecretField ? 'Ocultar Client Secret opcional' : 'Meu projeto exige Client Secret (opcional)'}
              </button>

              {showSecretField && (
                <div>
                  <label htmlFor="onboarding-client-secret" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                    Client Secret (opcional)
                  </label>
                  <input
                    id="onboarding-client-secret"
                    type="password"
                    value={clientSecret}
                    onChange={(e) => setClientSecret(e.target.value)}
                    placeholder="Opcional"
                    className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-900 dark:text-slate-100"
                  />
                </div>
              )}
            </div>
          </div>
        )}

        {/* Simulator Fields */}
        {provider === 'simulator' && (
          <div className="grid gap-4 sm:grid-cols-2">
            <div>
              <label htmlFor="sim-name" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                Nome de exibição
              </label>
              <input
                id="sim-name"
                type="text"
                value={simName}
                onChange={(e) => setSimName(e.target.value)}
                className="mt-1 w-full rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-900 dark:text-slate-100"
              />
            </div>
            <div>
              <label htmlFor="sim-email" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                E-mail local do simulador
              </label>
              <input
                id="sim-email"
                type="email"
                value={simEmail}
                onChange={(e) => setSimEmail(e.target.value)}
                className="mt-1 w-full rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-900 dark:text-slate-100"
              />
            </div>
          </div>
        )}

        {/* Common Preferences */}
        <div>
          <label htmlFor="local-root-path" className="flex items-center gap-1.5 text-sm font-medium text-slate-700 dark:text-slate-300">
            <FolderOpen className="h-4 w-4 text-slate-500" />
            Pasta no computador
          </label>
          <input
            id="local-root-path"
            type="text"
            value={localRootPath}
            onChange={(e) => setLocalRootPath(e.target.value)}
            className="mt-1 w-full rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-900 dark:text-slate-100"
          />
          <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">
            Seus arquivos do Drive ficarão salvos e acessíveis offline nesta pasta.
          </p>
        </div>

        <div>
          <span className="block text-sm font-medium text-slate-700 dark:text-slate-300">
            Como tratar Documentos do Google (Docs, Planilhas e Apresentações)
          </span>
          <div className="mt-2 grid gap-2.5 sm:grid-cols-2">
            {DOCS_OPTIONS.map((opt) => (
              <button
                key={opt.value}
                type="button"
                onClick={() => setGoogleDocsMode(opt.value)}
                className={`rounded-xl border p-3 text-left transition ${
                  googleDocsMode === opt.value
                    ? 'border-blue-600 bg-blue-50/70 ring-1 ring-blue-600 dark:border-blue-500 dark:bg-blue-950/40'
                    : 'border-slate-200 hover:border-slate-300 dark:border-slate-700 dark:hover:border-slate-600'
                }`}
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                    {opt.title}
                  </span>
                  {opt.badge && (
                    <span className="rounded-md bg-emerald-100 px-1.5 py-0.5 text-[10px] font-bold text-emerald-800 dark:bg-emerald-900/50 dark:text-emerald-300">
                      {opt.badge}
                    </span>
                  )}
                </div>
                <p className="mt-1 text-xs text-slate-600 dark:text-slate-400">{opt.description}</p>
              </button>
            ))}
          </div>
        </div>

        {/* Pending Browser Auth */}
        {pendingSessionId && authUrl && (
          <div className="rounded-xl border border-blue-200 bg-blue-50 p-4 dark:border-blue-800 dark:bg-blue-950/40">
            <div className="flex items-center gap-2 text-sm font-semibold text-blue-900 dark:text-blue-200">
              <Loader2 className="h-4 w-4 animate-spin" />
              Aguardando autorização no navegador...
            </div>
            <p className="mt-1 text-xs text-blue-800 dark:text-blue-300">
              Se a página do Google não abriu automaticamente, copie ou abra o link abaixo:
            </p>
            <div className="mt-2 flex items-center gap-2">
              <input
                type="text"
                readOnly
                value={authUrl}
                aria-label="Link de autorização do Google"
                className="w-full rounded-lg border border-blue-300 bg-white px-2.5 py-1.5 text-xs text-slate-800 dark:border-blue-700 dark:bg-slate-900 dark:text-slate-200"
              />
              <button
                type="button"
                onClick={handleCopyAuthUrl}
                className="inline-flex shrink-0 items-center gap-1 rounded-lg border border-blue-300 bg-white px-2.5 py-1.5 text-xs font-semibold text-blue-800 hover:bg-blue-100 dark:border-blue-700 dark:bg-slate-800 dark:text-blue-200"
              >
                {copiedUrl ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                {copiedUrl ? 'Copiado' : 'Copiar'}
              </button>
              <a
                href={authUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex shrink-0 items-center gap-1 rounded-lg bg-blue-600 px-2.5 py-1.5 text-xs font-semibold text-white hover:bg-blue-700"
              >
                <ExternalLink className="h-3.5 w-3.5" />
                Abrir
              </a>
            </div>
          </div>
        )}

        {error && (
          <div
            role="alert"
            className="rounded-xl border border-rose-300 bg-rose-50 px-4 py-3 text-sm text-rose-900 dark:border-rose-800 dark:bg-rose-950/60 dark:text-rose-200"
          >
            {error}
          </div>
        )}

        <div className="flex justify-end gap-3 border-t border-slate-200 pt-4 dark:border-slate-800">
          <button
            type="button"
            onClick={onClose}
            className="rounded-xl border border-slate-300 bg-white px-4 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
          >
            Cancelar
          </button>
          <button
            type="button"
            disabled={loading || Boolean(pendingSessionId)}
            onClick={handleConnect}
            className="inline-flex items-center gap-2 rounded-xl bg-blue-600 px-5 py-2 text-sm font-semibold text-white shadow-xs transition hover:bg-blue-700 disabled:cursor-not-allowed disabled:opacity-50"
          >
            {loading && <Loader2 className="h-4 w-4 animate-spin" />}
            {provider === 'simulator' ? 'Conectar no Simulador (1 clique)' : 'Conectar com Google'}
          </button>
        </div>
      </div>
    </Modal>
  );
}
