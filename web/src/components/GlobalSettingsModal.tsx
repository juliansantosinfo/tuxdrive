import { useEffect, useRef, useState, type ChangeEvent } from 'react';
import { Loader2, Save, Upload } from 'lucide-react';
import { api } from '../api/client';
import type { GlobalSettings } from '../types/api';
import { parseGoogleCredentialsJson, readFileAsText } from '../utils/googleCredentials';
import { IgnorePresetsEditor } from './IgnorePresetsEditor';
import { Modal } from './Modal';

interface GlobalSettingsModalProps {
  open: boolean;
  onClose: () => void;
  settings: GlobalSettings | null;
  onSaved: (settings: GlobalSettings) => void;
}

export function GlobalSettingsModal({
  open,
  onClose,
  settings,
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
    setSaving(true);
    setError('');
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
      });
      onSaved(updated);
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Erro ao salvar configurações globais.');
    } finally {
      setSaving(false);
    }
  };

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
            <div className="text-sm font-semibold text-slate-900 dark:text-slate-100">
              Credencial Google OAuth2
            </div>
            <div>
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
