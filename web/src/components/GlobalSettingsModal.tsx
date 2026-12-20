import { useEffect, useRef, useState, type ChangeEvent } from 'react';
import { Clock, Loader2, Plus, Save, Trash2, Upload } from 'lucide-react';
import { api, ApiError } from '../api/client';
import type { GlobalSettings, ScheduleAction, ScheduleRule } from '../types/api';
import { parseGoogleCredentialsJson, readFileAsText } from '../utils/googleCredentials';
import { IgnorePresetsEditor } from './IgnorePresetsEditor';
import { Modal } from './Modal';

const WEEK_DAYS = [
  { value: 0, label: 'Dom' },
  { value: 1, label: 'Seg' },
  { value: 2, label: 'Ter' },
  { value: 3, label: 'Qua' },
  { value: 4, label: 'Qui' },
  { value: 5, label: 'Sex' },
  { value: 6, label: 'Sáb' },
] as const;

interface GlobalSettingsModalProps {
  open: boolean;
  onClose: () => void;
  settings: GlobalSettings | null;
  restartRequired?: boolean;
  onSaved: (settings: GlobalSettings) => void;
}

export function GlobalSettingsModal({
  open,
  onClose,
  settings,
  restartRequired = false,
  onSaved,
}: GlobalSettingsModalProps) {
  const [oauthClientId, setOauthClientId] = useState('');
  const [oauthClientSecret, setOauthClientSecret] = useState('');
  const [syncIntervalSeconds, setSyncIntervalSeconds] = useState(30);
  const [maxConcurrentTransfers, setMaxConcurrentTransfers] = useState(4);
  const [bandwidthLimitKbps, setBandwidthLimitKbps] = useState(0);
  const [massDeleteThreshold, setMassDeleteThreshold] = useState(25);
  const [desktopNotifications, setDesktopNotifications] = useState(true);
  const [globalIgnorePatterns, setGlobalIgnorePatterns] = useState('');
  const [remoteAccessEnabled, setRemoteAccessEnabled] = useState(false);
  const [listenAddr, setListenAddr] = useState('127.0.0.1:58384');
  const [remotePassword, setRemotePassword] = useState('');
  const [remoteAllowedHosts, setRemoteAllowedHosts] = useState('');
  const [scheduleEnabled, setScheduleEnabled] = useState(false);
  const [scheduleRules, setScheduleRules] = useState<ScheduleRule[]>([]);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [importFeedback, setImportFeedback] = useState('');
  const jsonInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!open || !settings) return;
    setOauthClientId(settings.oauthClientId);
    setOauthClientSecret('');
    setSyncIntervalSeconds(settings.syncIntervalSeconds);
    setMaxConcurrentTransfers(settings.maxConcurrentTransfers);
    setBandwidthLimitKbps(settings.bandwidthLimitKbps);
    setMassDeleteThreshold(settings.massDeleteThreshold);
    setDesktopNotifications(settings.desktopNotifications);
    setGlobalIgnorePatterns(settings.globalIgnorePatterns);
    setRemoteAccessEnabled(Boolean(settings.remoteAccessEnabled));
    setListenAddr(settings.listenAddr || '127.0.0.1:58384');
    setRemotePassword('');
    setRemoteAllowedHosts(settings.remoteAllowedHosts || '');
    setScheduleEnabled(Boolean(settings.scheduleEnabled));
    setScheduleRules(
      (settings.scheduleRules ?? []).map((rule) => ({
        ...rule,
        days: [...rule.days],
      })),
    );
    setError('');
    setImportFeedback('');
  }, [open, settings]);

  const handleImportJson = async (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    setError('');
    setImportFeedback('');
    try {
      const text = await readFileAsText(file);
      const creds = parseGoogleCredentialsJson(text);
      setOauthClientId(creds.clientId);
      setOauthClientSecret(creds.clientSecret);
      setImportFeedback('Credenciais importadas do JSON! Clique em Salvar Configurações.');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Erro ao ler o arquivo JSON do Google Cloud.');
    } finally {
      e.target.value = '';
    }
  };

  const handleSave = async () => {
    setError('');
    if (remoteAccessEnabled && !remotePassword.trim() && !settings?.hasRemotePassword) {
      setError('Defina uma senha de pelo menos 6 caracteres para habilitar o acesso remoto.');
      return;
    }
    if (remotePassword.trim() && remotePassword.trim().length < 6) {
      setError('A senha de acesso remoto deve ter no mínimo 6 caracteres.');
      return;
    }

    setSaving(true);
    try {
      const updated = await api.updateSettings({
        oauthClientId: oauthClientId.trim(),
        ...(oauthClientSecret.trim() ? { oauthClientSecret: oauthClientSecret.trim() } : {}),
        syncIntervalSeconds: Number(syncIntervalSeconds) || 30,
        maxConcurrentTransfers: Number(maxConcurrentTransfers) || 4,
        bandwidthLimitKbps: Math.max(0, Number(bandwidthLimitKbps) || 0),
        massDeleteThreshold: Math.max(1, Number(massDeleteThreshold) || 25),
        desktopNotifications,
        globalIgnorePatterns,
        remoteAccessEnabled,
        listenAddr: listenAddr.trim() || '127.0.0.1:58384',
        remoteAllowedHosts: remoteAllowedHosts.trim(),
        ...(remotePassword.trim() ? { remotePassword: remotePassword.trim() } : {}),
        scheduleEnabled,
        scheduleRules,
      });
      onSaved(updated);
      onClose();
    } catch (err) {
      if (err instanceof ApiError && err.code === 'INVALID_SCHEDULE') {
        setError(
          'Configuração de agendamento inválida. Verifique os dias da semana, horários e limite de banda.',
        );
      } else {
        setError(err instanceof Error ? err.message : 'Erro ao salvar configurações globais.');
      }
    } finally {
      setSaving(false);
    }
  };

  const handleAddScheduleRule = () => {
    if (scheduleRules.length >= 20) return;
    setScheduleRules((prev) => [
      ...prev,
      {
        id: `rule-${Date.now()}-${prev.length + 1}`,
        enabled: true,
        days: [1, 2, 3, 4, 5],
        startTime: '09:00',
        endTime: '18:00',
        action: 'pause',
        bandwidthLimitKbps: 512,
      },
    ]);
  };

  const handleRemoveScheduleRule = (id: string) => {
    setScheduleRules((prev) => prev.filter((rule) => rule.id !== id));
  };

  const handleUpdateScheduleRule = (id: string, patch: Partial<ScheduleRule>) => {
    setScheduleRules((prev) =>
      prev.map((rule) => (rule.id === id ? { ...rule, ...patch } : rule)),
    );
  };

  const handleToggleScheduleDay = (id: string, day: number) => {
    setScheduleRules((prev) =>
      prev.map((rule) => {
        if (rule.id !== id) return rule;
        const exists = rule.days.includes(day);
        const nextDays = exists
          ? rule.days.filter((d) => d !== day)
          : [...rule.days, day].sort((a, b) => a - b);
        return { ...rule, days: nextDays };
      }),
    );
  };

  const handleRevertToBuiltin = async () => {
    setSaving(true);
    setError('');
    try {
      const updated = await api.updateSettings({
        oauthClientId: '',
        clearOauthClientSecret: true,
      });
      setOauthClientId('');
      setOauthClientSecret('');
      onSaved(updated);
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Erro ao restaurar credencial oficial.');
    } finally {
      setSaving(false);
    }
  };

  const oauthSource =
    settings?.oauthSource ??
    (settings?.oauthClientId && settings?.hasOauthClientSecret
      ? 'custom'
      : settings?.builtinOauthAvailable
        ? 'builtin'
        : 'none');

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="Configurações Globais do TuxDrive"
      description="Ajustes de desempenho, proteção anti-deleção, credencial Google OAuth2 e regras globais de exclusão."
      maxWidthClass="max-w-2xl"
    >
      <div className="space-y-5">
        <div className="grid gap-4 sm:grid-cols-2">
          <div>
            <label htmlFor="gs-interval" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              Intervalo de verificação (segundos)
            </label>
            <input
              id="gs-interval"
              type="number"
              min={5}
              value={syncIntervalSeconds}
              onChange={(e) => setSyncIntervalSeconds(Number(e.target.value))}
              className="mt-1 w-full rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
            />
          </div>

          <div>
            <label htmlFor="gs-concurrent" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              Transferências simultâneas
            </label>
            <input
              id="gs-concurrent"
              type="number"
              min={1}
              max={16}
              value={maxConcurrentTransfers}
              onChange={(e) => setMaxConcurrentTransfers(Number(e.target.value))}
              className="mt-1 w-full rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
            />
          </div>

          <div>
            <label htmlFor="gs-bandwidth" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              Limite de velocidade (KB/s, 0 = ilimitado)
            </label>
            <input
              id="gs-bandwidth"
              type="number"
              min={0}
              value={bandwidthLimitKbps}
              onChange={(e) => setBandwidthLimitKbps(Number(e.target.value))}
              className="mt-1 w-full rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
            />
          </div>

          <div>
            <label htmlFor="gs-mass-delete" className="block text-sm font-medium text-slate-700 dark:text-slate-300">
              Limite do disjuntor anti-deleção (arquivos)
            </label>
            <input
              id="gs-mass-delete"
              type="number"
              min={1}
              value={massDeleteThreshold}
              onChange={(e) => setMassDeleteThreshold(Number(e.target.value))}
              className="mt-1 w-full rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
            />
          </div>
        </div>

        <label className="flex items-center gap-2.5 text-sm font-medium text-slate-800 dark:text-slate-200">
          <input
            type="checkbox"
            checked={desktopNotifications}
            onChange={(e) => setDesktopNotifications(e.target.checked)}
          />
          Ativar notificações na área de trabalho
        </label>

        <div className="space-y-3 rounded-xl border border-slate-200 bg-slate-50 p-4 dark:border-slate-700 dark:bg-slate-800/40">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <div className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                Credencial Google OAuth2
              </div>
              <span
                className={`rounded-md px-2 py-0.5 text-[11px] font-semibold ${
                  oauthSource === 'builtin'
                    ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/50 dark:text-emerald-300'
                    : oauthSource === 'custom'
                      ? 'bg-blue-100 text-blue-800 dark:bg-blue-900/50 dark:text-blue-300'
                      : 'bg-slate-200 text-slate-700 dark:bg-slate-700 dark:text-slate-300'
                }`}
              >
                {oauthSource === 'builtin'
                  ? 'Credencial oficial do TuxDrive ativa'
                  : oauthSource === 'custom'
                    ? 'Credencial própria (BYO) ativa'
                    : 'Credencial não configurada'}
              </span>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              {settings?.builtinOauthAvailable && oauthSource === 'custom' && (
                <button
                  type="button"
                  disabled={saving}
                  onClick={() => void handleRevertToBuiltin()}
                  className="rounded-lg border border-emerald-300 bg-white px-2.5 py-1.5 text-xs font-semibold text-emerald-800 transition hover:bg-emerald-50 disabled:opacity-50 dark:border-emerald-700 dark:bg-slate-900 dark:text-emerald-300 dark:hover:bg-emerald-950/50"
                >
                  Voltar a usar credencial oficial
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
          <div>
            <label htmlFor="gs-client-id" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
              OAuth Client ID
            </label>
            <input
              id="gs-client-id"
              type="text"
              value={oauthClientId}
              onChange={(e) => setOauthClientId(e.target.value)}
              placeholder="123456-abc.apps.googleusercontent.com"
              className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-900 dark:text-slate-100"
            />
          </div>
          <div>
            <div className="flex items-center justify-between">
              <label htmlFor="gs-client-secret" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                OAuth Client Secret (GOCSPX-... - obrigatório para Google Cloud)
              </label>
              <span className="text-xs font-medium text-slate-600 dark:text-slate-400">
                Status: {settings?.hasOauthClientSecret ? 'Salvo no cofre criptografado ✓' : 'Não configurado'}
              </span>
            </div>
            <input
              id="gs-client-secret"
              type="password"
              value={oauthClientSecret}
              onChange={(e) => setOauthClientSecret(e.target.value)}
              placeholder={
                settings?.hasOauthClientSecret
                  ? 'Já configurado no cofre (digite apenas se quiser substituir)'
                  : 'GOCSPX-...'
              }
              className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-900 dark:text-slate-100"
            />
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

        <div className="space-y-3 rounded-xl border border-slate-200 bg-slate-50 p-4 dark:border-slate-700 dark:bg-slate-800/40">
          <div className="text-sm font-semibold text-slate-900 dark:text-slate-100">
            Acesso Remoto ao Painel (Servidor / Rede)
          </div>

          <label className="flex items-center gap-2.5 text-sm font-medium text-slate-800 dark:text-slate-200">
            <input
              type="checkbox"
              checked={remoteAccessEnabled}
              onChange={(e) => {
                const checked = e.target.checked;
                setRemoteAccessEnabled(checked);
                if (checked && listenAddr.trim() === '127.0.0.1:58384') {
                  setListenAddr('0.0.0.0:58384');
                }
              }}
            />
            Habilitar acesso remoto pela rede
          </label>

          <div>
            <label htmlFor="gs-listen-addr" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
              Endereço de escuta (listenAddr)
            </label>
            <input
              id="gs-listen-addr"
              type="text"
              value={listenAddr}
              onChange={(e) => setListenAddr(e.target.value)}
              placeholder="127.0.0.1:58384"
              className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-900 dark:text-slate-100"
            />
            <div className="mt-1.5 flex flex-wrap gap-2">
              <button
                type="button"
                onClick={() => setListenAddr('127.0.0.1:58384')}
                className="rounded-lg border border-slate-300 bg-white px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-100 dark:border-slate-600 dark:bg-slate-800 dark:text-slate-200"
              >
                Somente Local (127.0.0.1:58384)
              </button>
              <button
                type="button"
                onClick={() => setListenAddr('0.0.0.0:58384')}
                className="rounded-lg border border-slate-300 bg-white px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-100 dark:border-slate-600 dark:bg-slate-800 dark:text-slate-200"
              >
                Servidor / Rede (0.0.0.0:58384)
              </button>
            </div>
          </div>

          <div>
            <div className="flex items-center justify-between gap-2">
              <label htmlFor="gs-remote-password" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
                Senha de acesso ao painel
              </label>
              {settings?.hasRemotePassword && (
                <span className="rounded-md bg-emerald-100 px-2 py-0.5 text-[11px] font-semibold text-emerald-800 dark:bg-emerald-900/50 dark:text-emerald-300">
                  Senha configurada ✓
                </span>
              )}
            </div>
            <input
              id="gs-remote-password"
              type="password"
              value={remotePassword}
              onChange={(e) => setRemotePassword(e.target.value)}
              placeholder={
                settings?.hasRemotePassword
                  ? '•••••••• (mantém senha atual)'
                  : 'Mínimo de 6 caracteres'
              }
              className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-900 dark:text-slate-100"
            />
          </div>

          <div>
            <label htmlFor="gs-allowed-hosts" className="block text-xs font-medium text-slate-700 dark:text-slate-300">
              Hosts/Domínios permitidos (opcional)
            </label>
            <input
              id="gs-allowed-hosts"
              type="text"
              value={remoteAllowedHosts}
              onChange={(e) => setRemoteAllowedHosts(e.target.value)}
              placeholder="Opcional: 192.168.1.50, drive.seudominio.com"
              className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-900 dark:text-slate-100"
            />
          </div>

          {(restartRequired || (settings?.listenAddr && listenAddr.trim() !== settings.listenAddr)) && (
            <div
              role="note"
              className="rounded-lg border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-950 dark:border-amber-800 dark:bg-amber-950/50 dark:text-amber-100"
            >
              Para aplicar um novo endereço de rede, reinicie o serviço no servidor:{' '}
              <code>systemctl --user restart tuxdrive.service</code>
            </div>
          )}
        </div>

        <div className="space-y-3 rounded-xl border border-slate-200 bg-slate-50 p-4 dark:border-slate-700 dark:bg-slate-800/40">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2 text-sm font-semibold text-slate-900 dark:text-slate-100">
              <Clock className="h-4 w-4 text-blue-600 dark:text-blue-400" aria-hidden="true" />
              Agendamento e Janelas de Horário
            </div>
            <button
              type="button"
              disabled={scheduleRules.length >= 20}
              onClick={handleAddScheduleRule}
              className="inline-flex items-center gap-1.5 rounded-lg border border-blue-300 bg-white px-2.5 py-1.5 text-xs font-semibold text-blue-700 transition hover:bg-blue-50 disabled:opacity-50 dark:border-blue-700 dark:bg-slate-900 dark:text-blue-300 dark:hover:bg-blue-950/50"
            >
              <Plus className="h-3.5 w-3.5" aria-hidden="true" />
              Adicionar regra
            </button>
          </div>

          <label className="flex items-center gap-2.5 text-sm font-medium text-slate-800 dark:text-slate-200">
            <input
              type="checkbox"
              checked={scheduleEnabled}
              onChange={(e) => setScheduleEnabled(e.target.checked)}
            />
            Ativar agendamento de horários
          </label>

          {scheduleRules.length === 0 ? (
            <p className="text-xs text-slate-600 dark:text-slate-400">
              Nenhuma janela configurada. Adicione uma regra para pausar a sincronização ou limitar a banda em horários específicos.
            </p>
          ) : (
            <div className="space-y-3">
              {scheduleRules.map((rule, idx) => (
                <div
                  key={rule.id}
                  className="space-y-3 rounded-lg border border-slate-200 bg-white p-3 dark:border-slate-700 dark:bg-slate-900"
                >
                  <div className="flex items-center justify-between gap-2">
                    <label className="flex items-center gap-2 text-xs font-semibold text-slate-800 dark:text-slate-200">
                      <input
                        type="checkbox"
                        checked={rule.enabled}
                        onChange={(e) =>
                          handleUpdateScheduleRule(rule.id, { enabled: e.target.checked })
                        }
                      />
                      Regra {idx + 1}
                    </label>
                    <button
                      type="button"
                      aria-label={`Remover regra ${idx + 1}`}
                      onClick={() => handleRemoveScheduleRule(rule.id)}
                      className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-rose-600 hover:bg-rose-50 dark:text-rose-400 dark:hover:bg-rose-950/50"
                    >
                      <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                      Remover
                    </button>
                  </div>

                  <div>
                    <span className="block text-[11px] font-medium text-slate-600 dark:text-slate-400">
                      Dias da semana
                    </span>
                    <div className="mt-1 flex flex-wrap gap-1.5">
                      {WEEK_DAYS.map((day) => {
                        const active = rule.days.includes(day.value);
                        return (
                          <button
                            key={day.value}
                            type="button"
                            aria-pressed={active}
                            onClick={() => handleToggleScheduleDay(rule.id, day.value)}
                            className={`rounded-md border px-2 py-1 text-xs font-medium transition ${
                              active
                                ? 'border-blue-600 bg-blue-600 text-white'
                                : 'border-slate-300 bg-slate-50 text-slate-700 hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300'
                            }`}
                          >
                            {day.label}
                          </button>
                        );
                      })}
                    </div>
                  </div>

                  <div className="grid gap-3 sm:grid-cols-2">
                    <div>
                      <label
                        htmlFor={`gs-rule-start-${rule.id}`}
                        className="block text-xs font-medium text-slate-700 dark:text-slate-300"
                      >
                        Início
                      </label>
                      <input
                        id={`gs-rule-start-${rule.id}`}
                        type="time"
                        value={rule.startTime}
                        onChange={(e) =>
                          handleUpdateScheduleRule(rule.id, { startTime: e.target.value })
                        }
                        className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-950 dark:text-slate-100"
                      />
                    </div>
                    <div>
                      <label
                        htmlFor={`gs-rule-end-${rule.id}`}
                        className="block text-xs font-medium text-slate-700 dark:text-slate-300"
                      >
                        Fim
                      </label>
                      <input
                        id={`gs-rule-end-${rule.id}`}
                        type="time"
                        value={rule.endTime}
                        onChange={(e) =>
                          handleUpdateScheduleRule(rule.id, { endTime: e.target.value })
                        }
                        className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-950 dark:text-slate-100"
                      />
                    </div>
                  </div>

                  <div className="grid gap-3 sm:grid-cols-2">
                    <div>
                      <label
                        htmlFor={`gs-rule-action-${rule.id}`}
                        className="block text-xs font-medium text-slate-700 dark:text-slate-300"
                      >
                        Ação na janela
                      </label>
                      <select
                        id={`gs-rule-action-${rule.id}`}
                        value={rule.action}
                        onChange={(e) =>
                          handleUpdateScheduleRule(rule.id, {
                            action: e.target.value as ScheduleAction,
                          })
                        }
                        className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-950 dark:text-slate-100"
                      >
                        <option value="pause">Pausar sincronização</option>
                        <option value="limit_bandwidth">Limitar banda (KB/s)</option>
                      </select>
                    </div>

                    {rule.action === 'limit_bandwidth' && (
                      <div>
                        <label
                          htmlFor={`gs-rule-bw-${rule.id}`}
                          className="block text-xs font-medium text-slate-700 dark:text-slate-300"
                        >
                          Limite de banda (KB/s)
                        </label>
                        <input
                          id={`gs-rule-bw-${rule.id}`}
                          type="number"
                          min={0}
                          value={rule.bandwidthLimitKbps}
                          onChange={(e) =>
                            handleUpdateScheduleRule(rule.id, {
                              bandwidthLimitKbps: Math.max(0, Number(e.target.value) || 0),
                            })
                          }
                          className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-2.5 py-1.5 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-950 dark:text-slate-100"
                        />
                      </div>
                    )}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>

        <IgnorePresetsEditor
          id="global-driveignore"
          label="Regras .driveignore globais"
          value={globalIgnorePatterns}
          onChange={setGlobalIgnorePatterns}
        />

        {error && (
          <div role="alert" className="rounded-xl border border-rose-300 bg-rose-50 px-4 py-3 text-sm text-rose-900 dark:border-rose-800 dark:bg-rose-950/60 dark:text-rose-200">
            {error}
          </div>
        )}

        <div className="flex justify-end gap-2 border-t border-slate-200 pt-4 dark:border-slate-800">
          <button
            type="button"
            onClick={onClose}
            className="rounded-xl border border-slate-300 px-4 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200"
          >
            Cancelar
          </button>
          <button
            type="button"
            disabled={saving}
            onClick={handleSave}
            className="inline-flex items-center gap-2 rounded-xl bg-blue-600 px-4 py-2 text-sm font-semibold text-white hover:bg-blue-700 disabled:opacity-50"
          >
            {saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}
            Salvar Configurações
          </button>
        </div>
      </div>
    </Modal>
  );
}
