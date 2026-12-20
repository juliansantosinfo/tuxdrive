import { useCallback, useEffect, useMemo, useState, type KeyboardEvent } from 'react';
import {
  ChevronRight,
  ExternalLink,
  File,
  FileText,
  Folder,
  FolderOpen,
  Loader2,
  Search,
} from 'lucide-react';
import { api } from '../api/client';
import type { Account, SelectiveSyncRule, TreeItem, TreeSection } from '../types/api';
import { formatBytes, formatDateTime, humanizeSyncError } from '../utils/format';
import { Modal } from './Modal';

interface SelectiveSyncTabProps {
  account: Account;
  onAccountUpdated: (account: Account) => void;
}

const SECTIONS: { id: TreeSection; label: string; enabledKey: keyof Account }[] = [
  { id: 'my_drive', label: 'Meu Drive', enabledKey: 'syncMyDrive' },
  { id: 'shared_with_me', label: 'Compartilhados comigo', enabledKey: 'syncSharedWithMe' },
  { id: 'shared_drives', label: 'Drives Compartilhados', enabledKey: 'syncSharedDrives' },
];

function SyncStateBadge({ state, isGoogleDoc }: { state: string; isGoogleDoc: boolean }) {
  const map: Record<string, { label: string; cls: string }> = {
    synced: {
      label: 'Sincronizado',
      cls: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/50 dark:text-emerald-300',
    },
    pending: {
      label: 'Pendente',
      cls: 'bg-blue-100 text-blue-800 dark:bg-blue-900/50 dark:text-blue-300',
    },
    conflict: {
      label: 'Conflito',
      cls: 'bg-amber-100 text-amber-900 dark:bg-amber-900/60 dark:text-amber-200',
    },
    ignored: {
      label: 'Ignorado',
      cls: 'bg-slate-200 text-slate-700 dark:bg-slate-800 dark:text-slate-300',
    },
  };
  const info = map[state] ?? map.pending;

  return (
    <span className="inline-flex items-center gap-1.5">
      {isGoogleDoc && (
        <span className="rounded-md bg-indigo-100 px-1.5 py-0.5 text-[11px] font-semibold text-indigo-800 dark:bg-indigo-900/50 dark:text-indigo-200">
          Google Doc
        </span>
      )}
      <span className={`rounded-md px-2 py-0.5 text-[11px] font-semibold ${info.cls}`}>
        {info.label}
      </span>
    </span>
  );
}

interface Crumb {
  id: string;
  name: string;
}

export function SelectiveSyncTab({ account, onAccountUpdated }: SelectiveSyncTabProps) {
  const [section, setSection] = useState<TreeSection>('my_drive');
  const [breadcrumbs, setBreadcrumbs] = useState<Crumb[]>([{ id: 'root', name: 'Meu Drive' }]);
  const [itemsByParent, setItemsByParent] = useState<Record<string, TreeItem[]>>({});
  const [expandedIds, setExpandedIds] = useState<Record<string, boolean>>({});
  const [loadingParents, setLoadingParents] = useState<Record<string, boolean>>({});
  const [error, setError] = useState('');
  const [filter, setFilter] = useState('');

  // Pending selection changes keyed by driveFolderId
  const [pendingChanges, setPendingChanges] = useState<Record<string, SelectiveSyncRule>>({});
  const [uncheckModalOpen, setUncheckModalOpen] = useState(false);
  const [removeLocalCopies, setRemoveLocalCopies] = useState(false);
  const [saving, setSaving] = useState(false);

  const activeSectionMeta = SECTIONS.find((s) => s.id === section)!;
  const isSectionEnabled = Boolean(account[activeSectionMeta.enabledKey]);
  const currentRootId = breadcrumbs[breadcrumbs.length - 1]?.id || 'root';

  const loadParent = useCallback(
    async (sec: TreeSection, parentId: string) => {
      setLoadingParents((prev) => ({ ...prev, [parentId]: true }));
      setError('');
      try {
        const res = await api.getTree(account.id, sec, parentId);
        setItemsByParent((prev) => ({ ...prev, [parentId]: res.items }));
      } catch (err) {
        setError(
          err instanceof Error
            ? humanizeSyncError(err.message)
            : 'Erro ao carregar pastas da nuvem.',
        );
      } finally {
        setLoadingParents((prev) => ({ ...prev, [parentId]: false }));
      }
    },
    [account.id],
  );

  useEffect(() => {
    const label = SECTIONS.find((s) => s.id === section)?.label ?? 'Meu Drive';
    setBreadcrumbs([{ id: 'root', name: label }]);
    setItemsByParent({});
    setExpandedIds({});
    setPendingChanges({});
    setFilter('');
    void loadParent(section, 'root');
  }, [account.id, section, loadParent]);

  const handleEnableSection = async () => {
    try {
      const patchKey = activeSectionMeta.enabledKey as 'syncMyDrive' | 'syncSharedWithMe' | 'syncSharedDrives';
      const updated = await api.patchAccount(account.id, { [patchKey]: true });
      onAccountUpdated(updated);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Não foi possível ativar esta seção.');
    }
  };

  const toggleExpand = (item: TreeItem) => {
    if (!item.isFolder) return;
    const next = !expandedIds[item.driveFileId];
    setExpandedIds((prev) => ({ ...prev, [item.driveFileId]: next }));
    if (next && !itemsByParent[item.driveFileId]) {
      void loadParent(section, item.driveFileId);
    }
  };

  const openIntoFolder = (item: TreeItem) => {
    if (!item.isFolder) return;
    setBreadcrumbs((prev) => [...prev, { id: item.driveFileId, name: item.name }]);
    if (!itemsByParent[item.driveFileId]) {
      void loadParent(section, item.driveFileId);
    }
  };

  const getEffectiveSelected = (item: TreeItem): boolean => {
    const pending = pendingChanges[item.driveFileId];
    return pending ? pending.enabled : item.selected;
  };

  const toggleSelectFolder = (item: TreeItem) => {
    if (!item.isFolder) return;
    const current = getEffectiveSelected(item);
    const nextEnabled = !current;
    setPendingChanges((prev) => {
      if (nextEnabled === item.selected) {
        const copy = { ...prev };
        delete copy[item.driveFileId];
        return copy;
      }
      return {
        ...prev,
        [item.driveFileId]: {
          section,
          driveFolderId: item.driveFileId,
          remoteName: item.name,
          remotePath: item.localRelPath || `${activeSectionMeta.label}/${item.name}`,
          enabled: nextEnabled,
        },
      };
    });
  };

  const pendingList = useMemo(() => Object.values(pendingChanges), [pendingChanges]);
  const hasUncheckedRules = useMemo(() => pendingList.some((r) => !r.enabled), [pendingList]);

  const submitSelectiveSync = async (removeCopies: boolean) => {
    setSaving(true);
    setError('');
    try {
      await api.updateSelectiveSync(account.id, {
        rules: pendingList,
        removeUnselectedLocalCopies: removeCopies,
      });
      setPendingChanges({});
      setUncheckModalOpen(false);
      await loadParent(section, currentRootId);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Erro ao aplicar seleção de pastas.');
    } finally {
      setSaving(false);
    }
  };

  const handleApplyClick = () => {
    if (hasUncheckedRules) {
      setRemoveLocalCopies(false);
      setUncheckModalOpen(true);
    } else {
      void submitSelectiveSync(false);
    }
  };

  const handleTreeKeyDown = (e: KeyboardEvent<HTMLDivElement>, item: TreeItem) => {
    if (e.key === 'ArrowRight' && item.isFolder && !expandedIds[item.driveFileId]) {
      e.preventDefault();
      toggleExpand(item);
    } else if (e.key === 'ArrowLeft' && item.isFolder && expandedIds[item.driveFileId]) {
      e.preventDefault();
      toggleExpand(item);
    } else if (e.key === ' ' && item.isFolder) {
      e.preventDefault();
      toggleSelectFolder(item);
    }
  };

  const renderItems = (parentId: string, depth = 0) => {
    const rawItems = itemsByParent[parentId] ?? [];
    const normalizedFilter = filter.trim().toLowerCase();
    const items = normalizedFilter
      ? rawItems.filter((it) => it.name.toLowerCase().includes(normalizedFilter))
      : rawItems;

    if (loadingParents[parentId] && rawItems.length === 0) {
      return (
        <div className="space-y-2 p-3">
          <div className="h-9 animate-pulse rounded-lg bg-slate-100 dark:bg-slate-800" />
          <div className="h-9 animate-pulse rounded-lg bg-slate-100 dark:bg-slate-800" />
        </div>
      );
    }

    if (items.length === 0 && depth === 0) {
      return (
        <div className="py-12 text-center text-sm text-slate-500 dark:text-slate-400">
          {normalizedFilter
            ? 'Nenhum item encontrado com esse filtro.'
            : 'Esta pasta está vazia no Google Drive.'}
        </div>
      );
    }

    return items.map((item) => {
      const isExpanded = Boolean(expandedIds[item.driveFileId]);
      const isSelected = getEffectiveSelected(item);

      return (
        <div key={item.driveFileId}>
          <div
            role="treeitem"
            aria-expanded={item.isFolder ? isExpanded : undefined}
            aria-selected={isSelected}
            tabIndex={0}
            onKeyDown={(e) => handleTreeKeyDown(e, item)}
            style={{ paddingLeft: `${depth * 20 + 12}px` }}
            className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-100 py-2.5 pr-3 transition hover:bg-slate-50 dark:border-slate-800/80 dark:hover:bg-slate-800/40"
          >
            <div className="flex min-w-0 flex-1 items-center gap-2">
              {item.isFolder ? (
                <button
                  type="button"
                  onClick={() => toggleExpand(item)}
                  aria-label={isExpanded ? `Recolher ${item.name}` : `Expandir ${item.name}`}
                  className="rounded p-0.5 text-slate-500 hover:bg-slate-200 dark:text-slate-400 dark:hover:bg-slate-700"
                >
                  <ChevronRight
                    className={`h-4 w-4 transition-transform ${isExpanded ? 'rotate-90' : ''}`}
                  />
                </button>
              ) : (
                <span className="w-5" />
              )}

              {item.isFolder && (
                <input
                  type="checkbox"
                  checked={isSelected}
                  onChange={() => toggleSelectFolder(item)}
                  aria-label={`Sincronizar pasta ${item.name}`}
                  className="h-4 w-4 rounded border-slate-300 text-blue-600 focus:ring-blue-500"
                />
              )}

              {item.isFolder ? (
                isExpanded ? (
                  <FolderOpen className="h-4 w-4 shrink-0 text-amber-500" aria-hidden="true" />
                ) : (
                  <Folder className="h-4 w-4 shrink-0 text-amber-500" aria-hidden="true" />
                )
              ) : item.isGoogleDoc ? (
                <FileText className="h-4 w-4 shrink-0 text-indigo-500" aria-hidden="true" />
              ) : (
                <File className="h-4 w-4 shrink-0 text-slate-400" aria-hidden="true" />
              )}

              {item.isFolder ? (
                <button
                  type="button"
                  onClick={() => openIntoFolder(item)}
                  className="truncate text-left text-sm font-medium text-slate-900 hover:text-blue-600 hover:underline dark:text-slate-100 dark:hover:text-blue-400"
                >
                  {item.name}
                </button>
              ) : (
                <span className="truncate text-sm text-slate-800 dark:text-slate-200">
                  {item.name}
                </span>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-3 text-xs text-slate-500 dark:text-slate-400">
              {!item.isFolder && <span>{formatBytes(item.sizeBytes)}</span>}
              <span className="hidden sm:inline">{formatDateTime(item.modifiedTime)}</span>
              <SyncStateBadge state={item.syncState} isGoogleDoc={item.isGoogleDoc} />
              {item.webViewLink && (
                <a
                  href={item.webViewLink}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-blue-700 hover:bg-blue-50 dark:text-blue-400 dark:hover:bg-blue-950/50"
                >
                  Abrir na web
                  <ExternalLink className="h-3 w-3" aria-hidden="true" />
                </a>
              )}
            </div>
          </div>

          {item.isFolder && isExpanded && (
            <div role="group">{renderItems(item.driveFileId, depth + 1)}</div>
          )}
        </div>
      );
    });
  };

  return (
    <div className="space-y-4">
      {/* Section Sub-tabs */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div role="tablist" aria-label="Seções do Google Drive" className="flex flex-wrap gap-1.5 rounded-xl bg-slate-100 p-1 dark:bg-slate-800">
          {SECTIONS.map((sec) => {
            const active = section === sec.id;
            return (
              <button
                key={sec.id}
                type="button"
                role="tab"
                aria-selected={active}
                onClick={() => setSection(sec.id)}
                className={`rounded-lg px-3 py-1.5 text-sm font-medium transition ${
                  active
                    ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-900 dark:text-white'
                    : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-100'
                }`}
              >
                {sec.label}
              </button>
            );
          })}
        </div>

        <div className="relative w-full sm:w-64">
          <Search className="pointer-events-none absolute top-2.5 left-3 h-4 w-4 text-slate-400" aria-hidden="true" />
          <input
            type="search"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            placeholder="Filtrar por nome..."
            aria-label="Filtrar pastas e arquivos por nome"
            className="w-full rounded-xl border border-slate-300 bg-white py-2 pr-3 pl-9 text-sm text-slate-900 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
          />
        </div>
      </div>

      {!isSectionEnabled && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-950 dark:border-amber-800 dark:bg-amber-950/50 dark:text-amber-100">
          <span>
            A sincronização de <strong>{activeSectionMeta.label}</strong> está desativada nesta conta.
          </span>
          <button
            type="button"
            onClick={handleEnableSection}
            className="rounded-lg bg-amber-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-amber-700"
          >
            Ativar sincronização desta seção
          </button>
        </div>
      )}

      {/* Breadcrumbs */}
      <nav aria-label="Caminho na nuvem" className="flex flex-wrap items-center gap-1 text-sm text-slate-600 dark:text-slate-400">
        {breadcrumbs.map((crumb, idx) => (
          <div key={crumb.id} className="flex items-center gap-1">
            {idx > 0 && <ChevronRight className="h-4 w-4 text-slate-400" aria-hidden="true" />}
            <button
              type="button"
              onClick={() => {
                setBreadcrumbs((prev) => prev.slice(0, idx + 1));
                void loadParent(section, crumb.id);
              }}
              className={`rounded px-1.5 py-0.5 hover:bg-slate-100 dark:hover:bg-slate-800 ${
                idx === breadcrumbs.length - 1 ? 'font-semibold text-slate-900 dark:text-slate-100' : ''
              }`}
            >
              {crumb.name}
            </button>
          </div>
        ))}
      </nav>

      {error && (
        <div role="alert" className="rounded-xl border border-rose-300 bg-rose-50 px-4 py-3 text-sm text-rose-900 dark:border-rose-800 dark:bg-rose-950/60 dark:text-rose-200">
          {error}
        </div>
      )}

      {/* Tree Container */}
      <div
        role="tree"
        aria-label={`Arquivos e pastas em ${activeSectionMeta.label}`}
        className="overflow-hidden rounded-2xl border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900"
      >
        {renderItems(currentRootId, 0)}
      </div>

      {/* Floating Pending Changes Bar */}
      {pendingList.length > 0 && (
        <div className="sticky bottom-4 z-20 flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-blue-300 bg-blue-50 px-4 py-3 shadow-lg dark:border-blue-700 dark:bg-blue-950">
          <span className="text-sm font-semibold text-blue-950 dark:text-blue-100">
            {pendingList.length}{' '}
            {pendingList.length === 1 ? 'alteração pendente' : 'alterações pendentes'}
          </span>
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => setPendingChanges({})}
              className="rounded-xl border border-blue-300 bg-white px-3.5 py-1.5 text-sm font-medium text-blue-900 hover:bg-blue-100 dark:border-blue-700 dark:bg-slate-900 dark:text-blue-200"
            >
              Descartar
            </button>
            <button
              type="button"
              disabled={saving}
              onClick={handleApplyClick}
              className="inline-flex items-center gap-2 rounded-xl bg-blue-600 px-4 py-1.5 text-sm font-semibold text-white hover:bg-blue-700 disabled:opacity-50"
            >
              {saving && <Loader2 className="h-4 w-4 animate-spin" />}
              Aplicar Seleção
            </button>
          </div>
        </div>
      )}

      {/* Protection Modal on Uncheck */}
      <Modal
        open={uncheckModalOpen}
        onClose={() => setUncheckModalOpen(false)}
        title="O que fazer com as cópias locais das pastas desmarcadas?"
        description="Seus arquivos no Google Drive na nuvem nunca serão apagados por esta ação."
        maxWidthClass="max-w-lg"
      >
        <div className="space-y-4">
          <label className="flex cursor-pointer items-start gap-3 rounded-xl border border-slate-200 p-3.5 hover:bg-slate-50 dark:border-slate-700 dark:hover:bg-slate-800/60">
            <input
              type="radio"
              name="uncheck-policy"
              checked={!removeLocalCopies}
              onChange={() => setRemoveLocalCopies(false)}
              className="mt-1"
            />
            <div>
              <div className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                Manter arquivos já baixados no computador (Padrão)
              </div>
              <p className="mt-0.5 text-xs text-slate-600 dark:text-slate-400">
                Apenas interrompe futuras sincronizações dessas pastas.
              </p>
            </div>
          </label>

          <label className="flex cursor-pointer items-start gap-3 rounded-xl border border-slate-200 p-3.5 hover:bg-slate-50 dark:border-slate-700 dark:hover:bg-slate-800/60">
            <input
              type="radio"
              name="uncheck-policy"
              checked={removeLocalCopies}
              onChange={() => setRemoveLocalCopies(true)}
              className="mt-1"
            />
            <div>
              <div className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                Mover cópia local para a lixeira do TuxDrive (.tuxdrive/trash)
              </div>
              <p className="mt-0.5 text-xs text-slate-600 dark:text-slate-400">
                Libera espaço no disco com segurança, sem apagar nada na nuvem.
              </p>
            </div>
          </label>

          <div className="flex justify-end gap-2 pt-2">
            <button
              type="button"
              onClick={() => setUncheckModalOpen(false)}
              className="rounded-xl border border-slate-300 px-4 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200"
            >
              Cancelar
            </button>
            <button
              type="button"
              disabled={saving}
              onClick={() => void submitSelectiveSync(removeLocalCopies)}
              className="inline-flex items-center gap-2 rounded-xl bg-blue-600 px-4 py-2 text-sm font-semibold text-white hover:bg-blue-700 disabled:opacity-50"
            >
              {saving && <Loader2 className="h-4 w-4 animate-spin" />}
              Confirmar Seleção
            </button>
          </div>
        </div>
      </Modal>
    </div>
  );
}
