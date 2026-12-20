import { Plus } from 'lucide-react';

const IGNORE_PRESETS = [
  'node_modules/**',
  '.git/**',
  'target/**',
  'dist/**',
  '*.tmp',
  '.venv/**',
];

interface IgnorePresetsEditorProps {
  id: string;
  label: string;
  value: string;
  onChange: (next: string) => void;
}

export function IgnorePresetsEditor({ id, label, value, onChange }: IgnorePresetsEditorProps) {
  const lines = value.split('\n').map((l) => l.trim());

  const addPreset = (pattern: string) => {
    if (lines.includes(pattern)) return;
    const trimmed = value.trimEnd();
    onChange(trimmed ? `${trimmed}\n${pattern}` : pattern);
  };

  return (
    <div className="space-y-2">
      <label htmlFor={id} className="block text-sm font-medium text-slate-700 dark:text-slate-300">
        {label}
      </label>
      <p className="text-xs text-slate-500 dark:text-slate-400">
        Arquivos que combinam com estas regras ficam só no seu computador e não sobem para a nuvem.
      </p>

      <div className="flex flex-wrap gap-1.5" aria-label="Atalhos de regras .driveignore">
        {IGNORE_PRESETS.map((preset) => {
          const alreadyAdded = lines.includes(preset);
          return (
            <button
              key={preset}
              type="button"
              disabled={alreadyAdded}
              onClick={() => addPreset(preset)}
              className={`inline-flex items-center gap-1 rounded-lg border px-2.5 py-1 text-xs font-medium transition ${
                alreadyAdded
                  ? 'border-emerald-300 bg-emerald-50 text-emerald-800 dark:border-emerald-800 dark:bg-emerald-950/50 dark:text-emerald-300'
                  : 'border-slate-300 bg-white text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-slate-700'
              }`}
            >
              {!alreadyAdded && <Plus className="h-3 w-3" aria-hidden="true" />}
              <code>{preset}</code>
            </button>
          );
        })}
      </div>

      <textarea
        id={id}
        rows={5}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder=".tuxdrive/**&#10;node_modules/**&#10;*.tmp"
        className="w-full rounded-xl border border-slate-300 bg-white px-3 py-2 font-mono text-xs text-slate-900 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
      />
    </div>
  );
}
