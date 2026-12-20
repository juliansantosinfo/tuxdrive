import { useEffect, useState } from 'react';
import { Loader2, Save } from 'lucide-react';
import { api } from '../api/client';
import type { GlobalSettings } from '../types/api';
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
  }, [open, settings]);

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
          <div className="text-sm font-semibold text-slate-900 dark:text-slate-100">
            Credencial Google OAuth2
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
                OAuth Client Secret (opcional)
              </label>
              <span className="text-xs font-medium text-slate-600 dark:text-slate-400">
                Status: {settings?.hasOauthClientSecret ? 'Configurado' : 'Não configurado'}
              </span>
            </div>
            <input
              id="gs-client-secret"
              type="password"
              value={oauthClientSecret}
              onChange={(e) => setOauthClientSecret(e.target.value)}
              placeholder={settings?.hasOauthClientSecret ? 'Deixe vazio para manter o atual' : 'Opcional'}
              className="mt-1 w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-600 dark:bg-slate-900 dark:text-slate-100"
            />
          </div>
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
