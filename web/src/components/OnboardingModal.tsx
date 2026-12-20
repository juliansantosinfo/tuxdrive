import { useEffect, useRef, useState, type ChangeEvent } from 'react';
import {
  Check,
  Cloud,
  Copy,
  ExternalLink,
  FlaskConical,
  FolderOpen,
  Loader2,
  ShieldCheck,
  Upload,
} from 'lucide-react';
import { api, ApiError } from '../api/client';
import type { Account, DiskCheckResult, GlobalSettings, GoogleDocsMode } from '../types/api';
import { formatBytes } from '../utils/format';
import { parseGoogleCredentialsJson, readFileAsText } from '../utils/googleCredentials';
import { Modal } from './Modal';

interface OnboardingModalProps {
  open: boolean;
  onClose: () => void;
  oauthConfigured: boolean;
  builtinOauthAvailable?: boolean;
  settings: GlobalSettings | null;
  reconnectAccount?: Account | null;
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
  builtinOauthAvailable = false,
  settings,
  reconnectAccount,
  onConnected,
  onSettingsUpdated,
}: OnboardingModalProps) {
  const [provider, setProvider] = useState<'google' | 'simulator'>('simulator');
  const [localRootPath, setLocalRootPath] = useState('~/TuxDrive/julian');
  const [googleDocsMode, setGoogleDocsMode] = useState<GoogleDocsMode>('shortcut');

  // Simulator fields
  const [simName, setSimName] = useState('Julian Workspace');
  const [simEmail, setSimEmail] = useState('julian@simulador.local');

  // Google BYO Client ID + Secret fields
  const [clientId, setClientId] = useState(settings?.oauthClientId || '');
  const [clientSecret, setClientSecret] = useState('');
  const [showCustomByo, setShowCustomByo] = useState(false);
  const [importFeedback, setImportFeedback] = useState('');
  const jsonInputRef = useRef<HTMLInputElement>(null);

  // OAuth flow state
  const [pendingSessionId, setPendingSessionId] = useState<string | null>(null);
  const [authUrl, setAuthUrl] = useState('');
  const [callbackInput, setCallbackInput] = useState('');
  const [completingCallback, setCompletingCallback] = useState(false);
  const [copiedUrl, setCopiedUrl] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [systemDiskCheck, setSystemDiskCheck] = useState<DiskCheckResult | null>(null);

  useEffect(() => {
    if (settings?.oauthClientId) {
      setClientId(settings.oauthClientId);
    }
  }, [settings]);

  useEffect(() => {
    if (!open) {
      setPendingSessionId(null);
      setAuthUrl('');
      setCallbackInput('');
      setCompletingCallback(false);
      setShowCustomByo(false);
      setError('');
      setImportFeedback('');
      setLoading(false);
      setSystemDiskCheck(null);
      return;
    }

    if (reconnectAccount) {
      setProvider(reconnectAccount.provider);
      setLocalRootPath(reconnectAccount.localRootPath);
      setGoogleDocsMode(reconnectAccount.googleDocsMode);
      if (reconnectAccount.provider === 'simulator') {
        setSimEmail(reconnectAccount.email);
        setSimName(reconnectAccount.displayName);
      }
    }
  }, [open, reconnectAccount]);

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

  // Check disk space for selected localRootPath with 400ms debounce
  useEffect(() => {
    if (!open) return;
    const trimmed = localRootPath.trim();
    if (!trimmed) {
      setSystemDiskCheck(null);
      return;
    }
    let cancelled = false;
    const timer = window.setTimeout(() => {
      api
        .checkSystemDiskSpace(trimmed)
        .then((res) => {
          if (!cancelled && res && typeof res.freeBytes === 'number') {
            setSystemDiskCheck(res);
          }
        })
        .catch(() => {
          if (!cancelled) setSystemDiskCheck(null);
        });
    }, 400);

    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [open, localRootPath]);

  const handleSelectProvider = (next: 'google' | 'simulator') => {
    setProvider(next);
    setError('');
    setImportFeedback('');
    setLocalRootPath(next === 'simulator' ? '~/TuxDrive/julian' : '~/TuxDrive/google');
  };

  const handleImportJson = async (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    setError('');
    setImportFeedback('');
    try {
      const text = await readFileAsText(file);
      const creds = parseGoogleCredentialsJson(text);
      setClientId(creds.clientId);
      setClientSecret(creds.clientSecret);
      setImportFeedback('Credenciais importadas do JSON! Clique em Salvar ou Conectar.');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Erro ao ler o arquivo JSON do Google Cloud.');
    } finally {
      e.target.value = '';
    }
  };

  const handleSaveClientId = async () => {
    if (!clientId.trim()) {
      setError('Informe o Client ID do Google Cloud (ou importe o arquivo JSON da credencial).');
      return;
    }
    if (!clientSecret.trim() && !settings?.hasOauthClientSecret) {
      setError(
        'Informe o Client Secret (GOCSPX-...) da sua credencial Desktop App do Google Cloud (ou importe o arquivo JSON baixado do console).',
      );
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
      setImportFeedback('Credenciais salvas no cofre criptografado.');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Não foi possível salvar as credenciais.');
    } finally {
      setLoading(false);
    }
  };

  const useBuiltinOfficial =
    Boolean(builtinOauthAvailable) && !showCustomByo && settings?.oauthSource !== 'custom';

  const handleConnect = async () => {
    setError('');
    const requiresCustomFields = provider === 'google' && !useBuiltinOfficial;
    if (requiresCustomFields) {
      if (!clientId.trim()) {
        setError('Informe o Client ID do Google Cloud (ou importe o arquivo JSON da credencial).');
        return;
      }
      if (!clientSecret.trim() && !settings?.hasOauthClientSecret) {
        setError(
          'Informe o Client Secret (GOCSPX-...) da sua credencial Desktop App do Google Cloud (ou importe o arquivo JSON baixado do console).',
        );
        return;
      }
    }

    setLoading(true);
    try {
      if (requiresCustomFields) {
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
        ...(provider === 'google'
          ? {
              ...(requiresCustomFields
                ? {
                    oauthClientId: clientId.trim(),
                    ...(clientSecret.trim() ? { oauthClientSecret: clientSecret.trim() } : {}),
                  }
                : {}),
              openBrowser: true,
            }
          : {
              simulatorEmail: simEmail.trim() || 'julian@simulador.local',
              simulatorDisplayName: simName.trim() || 'Julian Workspace',
            }),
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
      if (
        err instanceof ApiError &&
        (err.code === 'MISSING_CLIENT_ID' || err.code === 'MISSING_CLIENT_SECRET')
      ) {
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

  const handleCompleteRemoteCallback = async () => {
    if (!pendingSessionId) return;
    if (!callbackInput.trim()) {
      setError('Cole o endereço completo http://127.0.0.1:.../oauth/callback?code=... para concluir.');
      return;
    }
    setCompletingCallback(true);
    setError('');
    try {
      const res = await api.completeAuthSession(pendingSessionId, callbackInput.trim());
      if (res.status === 'completed' && res.account) {
        setPendingSessionId(null);
        setLoading(false);
        await onConnected(res.account);
        onClose();
      } else if (res.status === 'failed') {
        setPendingSessionId(null);
        setLoading(false);
        setError(res.error || 'Falha na autorização com o Google.');
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Não foi possível concluir a autenticação remota.');
    } finally {
      setCompletingCallback(false);
    }
  };

  const needsClientIdSetup = provider === 'google' && !oauthConfigured && !settings?.oauthClientId;

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={reconnectAccount ? `Reconectar ${reconnectAccount.email}` : 'Conectar nova conta ao TuxDrive'}
      description={
        reconnectAccount
          ? 'Atualize a autorização da sua conta mantendo a pasta local e as preferências já configuradas.'
          : 'Escolha entre uma conta real do Google Drive ou o Simulador Local para testes rápidos.'
      }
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

        {/* Google Official Built-in (1-click) OR BYO Client ID + Secret Guide */}
        {provider === 'google' && useBuiltinOfficial ? (
          <div className="space-y-3 rounded-xl border border-emerald-200 bg-emerald-50/70 p-4 dark:border-emerald-800 dark:bg-emerald-950/30">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2 text-sm font-semibold text-emerald-950 dark:text-emerald-100">
                <ShieldCheck className="h-4 w-4 text-emerald-600 dark:text-emerald-400" />
                Credencial oficial do TuxDrive pronta ✓
              </div>
              <button
                type="button"
                onClick={() => setShowCustomByo(true)}
                className="text-xs font-medium text-blue-700 hover:underline dark:text-blue-400"
              >
                Usar credencial própria do Google Cloud (avançado)
              </button>
            </div>
            <p className="text-xs text-emerald-900 dark:text-emerald-200">
              Você pode conectar sua conta Google direto, sem precisar criar projeto no Google Cloud.
            </p>
            <div
              role="note"
              className="rounded-lg border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-950 dark:border-amber-800 dark:bg-amber-950/50 dark:text-amber-100"
            >
              Dica (fase beta): se o Google mostrar a tela &apos;App não verificado&apos;, clique em{' '}
              <strong>Avançado → Ir para TuxDrive</strong> e marque a permissão de acesso aos arquivos do Drive.
            </div>
          </div>
        ) : provider === 'google' ? (
          <div className="rounded-xl border border-slate-200 bg-slate-50 p-4 dark:border-slate-700 dark:bg-slate-800/50">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2 text-sm font-semibold text-slate-900 dark:text-slate-100">
                <ShieldCheck className="h-4 w-4 text-blue-600 dark:text-blue-400" />
                Chave gratuita de acesso do Google (evita bloqueio 429)
              </div>
              <div className="flex flex-wrap items-center gap-2">
                {builtinOauthAvailable && showCustomByo && (
                  <button
                    type="button"
                    onClick={() => setShowCustomByo(false)}
                    className="text-xs font-medium text-emerald-700 hover:underline dark:text-emerald-400"
                  >
                    Usar credencial oficial em 1 clique
                  </button>
                )}
                <input
                  ref={jsonInputRef}
                  type="file"
                  accept=".json,application/json"
                  aria-label="Importar JSON do Google Cloud"
                  onChange={handleImportJson}
                  className="hidden"
                />
                <button
                  type="button"
                  onClick={() => jsonInputRef.current?.click()}
                  className="inline-flex items-center gap-1.5 rounded-lg border border-blue-300 bg-white px-3 py-1.5 text-xs font-semibold text-blue-700 transition hover:bg-blue-50 dark:border-blue-700 dark:bg-slate-900 dark:text-blue-300 dark:hover:bg-blue-950/50"
                >
                  <Upload className="h-3.5 w-3.5" aria-hidden="true" />
                  Importar JSON do Google Cloud
                </button>
              </div>
            </div>

            {needsClientIdSetup && (
              <ol className="mt-2 list-decimal space-y-1 pl-5 text-xs text-slate-700 dark:text-slate-300">
                <li>Acesse o Google Cloud Console e ative a API do Google Drive.</li>
                <li>
                  Crie uma credencial <strong>App para computador (Desktop app)</strong> e importe o JSON baixado (ou cole Client ID + Client Secret <code>GOCSPX-...</code>).
                </li>
                <li>Clique em Conectar com Google para autorizar sua conta com segurança.</li>
              </ol>
            )}

            <div className="mt-3 space-y-3">
              <div>
                <label htmlFor="onboarding-client-id" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                  Client ID do Google Cloud
                </label>
                <input
                  id="onboarding-client-id"
                  type="text"
                  value={clientId}
                  onChange={(e) => setClientId(e.target.value)}
                  placeholder="123456-abc.apps.googleusercontent.com"
                  className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-900 dark:text-slate-100"
                />
              </div>

              <div>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <label htmlFor="onboarding-client-secret" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                    Client Secret do Google Cloud (obrigatório)
                  </label>
                  {settings?.hasOauthClientSecret && !clientSecret && (
                    <span className="rounded-md bg-emerald-100 px-2 py-0.5 text-[11px] font-semibold text-emerald-800 dark:bg-emerald-900/50 dark:text-emerald-300">
                      Salvo no cofre criptografado ✓
                    </span>
                  )}
                </div>
                <div className="mt-1 flex gap-2">
                  <input
                    id="onboarding-client-secret"
                    type="password"
                    value={clientSecret}
                    onChange={(e) => setClientSecret(e.target.value)}
                    placeholder={
                      settings?.hasOauthClientSecret
                        ? 'Já configurado no cofre (digite apenas se quiser substituir)'
                        : 'GOCSPX-...'
                    }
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

              {importFeedback && (
                <div
                  role="status"
                  className="rounded-lg border border-emerald-300 bg-emerald-50 px-3 py-2 text-xs font-medium text-emerald-900 dark:border-emerald-800 dark:bg-emerald-950/50 dark:text-emerald-200"
                >
                  {importFeedback}
                </div>
              )}
            </div>
          </div>
        ) : null}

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
          {systemDiskCheck && (
            <p className="mt-1 text-xs font-medium text-emerald-700 dark:text-emerald-400">
              Espaço livre neste diretório: {formatBytes(systemDiskCheck.freeBytes)} de{' '}
              {formatBytes(systemDiskCheck.totalBytes)}
            </p>
          )}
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
            <p className="mt-1 text-xs font-medium text-amber-900 dark:text-amber-200">
              Atenção na tela do Google: marque a caixinha{' '}
              <code>[✓] Ver, editar, criar e excluir todos os seus arquivos do Google Drive</code>{' '}
              antes de clicar em Continuar.
            </p>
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
                className="inline-flex shrink-0 items-center gap-1 rounded-lg bg-blue-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-blue-700"
              >
                <ExternalLink className="h-3.5 w-3.5" />
                Abrir página de login do Google
              </a>
            </div>

            <div className="mt-4 rounded-xl border border-blue-200 bg-white p-3.5 dark:border-blue-800 dark:bg-slate-900">
              <div className="text-xs font-bold text-slate-900 dark:text-slate-100">
                Acessando o TuxDrive em um servidor remoto?
              </div>
              <p className="mt-1 text-xs text-slate-600 dark:text-slate-400">
                Depois de marcar a permissão do Google Drive e clicar em Continuar, se o seu navegador mostrar &quot;Não é possível acessar 127.0.0.1&quot;, copie o endereço completo <code>http://127.0.0.1:...</code> da barra de endereços e cole abaixo:
              </p>
              <div className="mt-2 flex flex-col gap-2 sm:flex-row">
                <input
                  type="text"
                  value={callbackInput}
                  onChange={(e) => setCallbackInput(e.target.value)}
                  aria-label="URL de retorno do Google OAuth2"
                  placeholder="http://127.0.0.1:.../oauth/callback?code=..."
                  className="w-full rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-xs text-slate-900 dark:border-slate-700 dark:bg-slate-950 dark:text-slate-100"
                />
                <button
                  type="button"
                  disabled={completingCallback}
                  onClick={() => void handleCompleteRemoteCallback()}
                  className="inline-flex shrink-0 items-center justify-center gap-1.5 rounded-lg bg-emerald-600 px-3.5 py-1.5 text-xs font-semibold text-white hover:bg-emerald-700 disabled:opacity-50"
                >
                  {completingCallback && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                  Concluir Conexão
                </button>
              </div>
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

        {provider === 'google' && (
          <div
            role="note"
            className="rounded-xl border border-amber-300 bg-amber-50 px-4 py-3 text-xs font-medium text-amber-950 dark:border-amber-800 dark:bg-amber-950/50 dark:text-amber-100"
          >
            Atenção na tela do Google: marque a caixinha{' '}
            <code>[✓] Ver, editar, criar e excluir todos os seus arquivos do Google Drive</code>{' '}
            antes de clicar em Continuar.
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
