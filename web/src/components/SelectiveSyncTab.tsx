import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ChangeEvent,
  type KeyboardEvent,
} from 'react';
import {
  ArrowDown,
  ArrowLeft,
  ArrowUp,
  CheckSquare,
  ChevronRight,
  ExternalLink,
  File,
  FileText,
  Folder,
  FolderOpen,
  FolderPlus,
  LayoutGrid,
  LayoutList,
  Loader2,
  Search,
  Square,
  Trash2,
  Upload,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  Account,
  SearchItem,
  SelectiveSyncRule,
  TreeItem,
  TreeSection,
} from '../types/api';
import { formatBytes, formatDateTime, humanizeSyncError } from '../utils/format';
import { Modal } from './Modal';

type ViewMode = 'list' | 'grid';
type SortBy = 'name' | 'modifiedAt' | 'sizeBytes';
type SortDir = 'asc' | 'desc';

const VIEW_MODE_STORAGE_KEY = 'tuxdrive_explorer_view_mode';

function readInitialViewMode(): ViewMode {
  try {
    return window.localStorage.getItem(VIEW_MODE_STORAGE_KEY) === 'grid' ? 'grid' : 'list';
  } catch {
    return 'list';
  }
}

function isSafeHttpUrl(url: string | undefined): url is string {
  return Boolean(url && /^https?:\/\//i.test(url));
}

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
  const [viewMode, setViewMode] = useState<ViewMode>(readInitialViewMode);
  const [sortBy, setSortBy] = useState<SortBy>('name');
  const [sortDir, setSortDir] = useState<SortDir>('asc');

  // Global search state
  const [searchScope, setSearchScope] = useState<'local' | 'global'>('local');
  const [searchResults, setSearchResults] = useState<SearchItem[]>([]);
  const [searchTruncated, setSearchTruncated] = useState(false);
  const [searchingGlobal, setSearchingGlobal] = useState(false);
  const skipNextSectionResetRef = useRef(false);

  // File/folder action states
  const [newFolderOpen, setNewFolderOpen] = useState(false);
  const [newFolderName, setNewFolderName] = useState('');
  const [newFolderError, setNewFolderError] = useState('');
  const [creatingFolder, setCreatingFolder] = useState(false);
  const uploadInputRef = useRef<HTMLInputElement>(null);
  const [uploading, setUploading] = useState(false);
  const [trashTarget, setTrashTarget] = useState<TreeItem | null>(null);
  const [trashing, setTrashing] = useState(false);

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
    if (skipNextSectionResetRef.current) {
      skipNextSectionResetRef.current = false;
      return;
    }
    const label = SECTIONS.find((s) => s.id === section)?.label ?? 'Meu Drive';
    setBreadcrumbs([{ id: 'root', name: label }]);
    setItemsByParent({});
    setExpandedIds({});
    setPendingChanges({});
    setFilter('');
    void loadParent(section, 'root');
  }, [account.id, section, loadParent]);

  useEffect(() => {
    if (searchScope !== 'global') return;
    const q = filter.trim();
    if (q.length < 2) {
      setSearchResults([]);
      setSearchTruncated(false);
      setSearchingGlobal(false);
      return;
    }

    let cancelled = false;
    const timer = window.setTimeout(async () => {
      setSearchingGlobal(true);
      setError('');
      try {
        const res = await api.searchDrive(account.id, q);
        if (cancelled) return;
        setSearchResults(res.items ?? []);
        setSearchTruncated(Boolean(res.truncated));
      } catch (err) {
        if (cancelled) return;
        setError(
          err instanceof Error
            ? humanizeSyncError(err.message)
            : 'Erro ao pesquisar no Google Drive.',
        );
      } finally {
        if (!cancelled) setSearchingGlobal(false);
      }
    }, 250);

    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [account.id, filter, searchScope]);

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

  const handleGoBack = () => {
    if (breadcrumbs.length <= 1) return;
    const nextBreadcrumbs = breadcrumbs.slice(0, -1);
    const parentCrumb = nextBreadcrumbs[nextBreadcrumbs.length - 1];
    setBreadcrumbs(nextBreadcrumbs);
    if (parentCrumb) {
      void loadParent(section, parentCrumb.id);
    }
  };

  const handleChangeViewMode = (mode: ViewMode) => {
    setViewMode(mode);
    try {
      window.localStorage.setItem(VIEW_MODE_STORAGE_KEY, mode);
    } catch {
      // Ignore storage errors (e.g., private browsing / quota)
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

  const getVisibleItems = useCallback(
    (parentId: string): TreeItem[] => {
      const rawItems = itemsByParent[parentId] ?? [];
      const normalizedFilter = filter.trim().toLowerCase();
      const filtered = normalizedFilter
        ? rawItems.filter((it) => it.name.toLowerCase().includes(normalizedFilter))
        : rawItems;

      const factor = sortDir === 'asc' ? 1 : -1;
      return [...filtered].sort((a, b) => {
        if (a.isFolder !== b.isFolder) {
          return a.isFolder ? -1 : 1;
        }
        let cmp = 0;
        if (sortBy === 'modifiedAt') {
          const tA = Date.parse(a.modifiedTime || '');
          const tB = Date.parse(b.modifiedTime || '');
          cmp = (Number.isNaN(tA) ? 0 : tA) - (Number.isNaN(tB) ? 0 : tB);
        } else if (sortBy === 'sizeBytes') {
          cmp = (a.sizeBytes || 0) - (b.sizeBytes || 0);
        } else {
          cmp = a.name.localeCompare(b.name, 'pt-BR', { sensitivity: 'base' });
        }
        if (cmp !== 0) return cmp * factor;
        return a.name.localeCompare(b.name, 'pt-BR', { sensitivity: 'base' });
      });
    },
    [itemsByParent, filter, sortBy, sortDir],
  );

  const visibleCurrentItems = useMemo(
    () => getVisibleItems(currentRootId),
    [getVisibleItems, currentRootId],
  );

  const visibleCurrentFolders = useMemo(
    () => visibleCurrentItems.filter((it) => it.isFolder),
    [visibleCurrentItems],
  );

  const batchSelectVisibleFolders = (targetEnabled: boolean) => {
    if (visibleCurrentFolders.length === 0) return;
    setPendingChanges((prev) => {
      const next = { ...prev };
      for (const item of visibleCurrentFolders) {
        if (targetEnabled === item.selected) {
          delete next[item.driveFileId];
        } else {
          next[item.driveFileId] = {
            section,
            driveFolderId: item.driveFileId,
            remoteName: item.name,
            remotePath: item.localRelPath || `${activeSectionMeta.label}/${item.name}`,
            enabled: targetEnabled,
          };
        }
      }
      return next;
    });
  };

  const handleGoToSearchResult = (item: SearchItem) => {
    const targetSection = item.section || 'my_drive';
    const secLabel = SECTIONS.find((s) => s.id === targetSection)?.label ?? 'Meu Drive';
    const targetId = item.isFolder ? item.driveFileId : item.parentId || 'root';
    const targetCrumbs: Crumb[] =
      targetId === 'root'
        ? [{ id: 'root', name: secLabel }]
        : [
            { id: 'root', name: secLabel },
            {
              id: targetId,
              name: item.isFolder
                ? item.name
                : item.localRelPath?.split('/').slice(-2, -1)[0] || 'Pasta',
            },
          ];

    setSearchScope('local');
    setFilter('');
    setBreadcrumbs(targetCrumbs);
    if (targetSection !== section) {
      skipNextSectionResetRef.current = true;
      setItemsByParent({});
      setExpandedIds({});
      setPendingChanges({});
      setSection(targetSection);
    }
    void loadParent(targetSection, targetId);
  };

  const handleCreateFolder = async () => {
    const trimmed = newFolderName.trim();
    if (!trimmed) {
      setNewFolderError('Informe o nome da pasta.');
      return;
    }
    if (trimmed === '.' || trimmed === '..' || trimmed.includes('/') || trimmed.includes('\\')) {
      setNewFolderError('O nome da pasta não pode conter /, \\ ou ..');
      return;
    }

    setCreatingFolder(true);
    setNewFolderError('');
    try {
      await api.createFolder(account.id, {
        section,
        parentId: currentRootId,
        name: trimmed,
      });
      setNewFolderOpen(false);
      setNewFolderName('');
      await loadParent(section, currentRootId);
    } catch (err) {
      setNewFolderError(
        err instanceof Error ? humanizeSyncError(err.message) : 'Erro ao criar pasta.',
      );
    } finally {
      setCreatingFolder(false);
    }
  };

  const handleFileUpload = async (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;

    setUploading(true);
    setError('');
    try {
      await api.uploadFile(account.id, {
        section,
        parentId: currentRootId,
        file,
      });
      await loadParent(section, currentRootId);
    } catch (err) {
      setError(
        err instanceof Error ? humanizeSyncError(err.message) : 'Erro ao enviar arquivo.',
      );
    } finally {
      setUploading(false);
    }
  };

  const handleConfirmTrash = async () => {
    if (!trashTarget) return;
    const targetId = trashTarget.driveFileId;
    setTrashing(true);
    setError('');
    try {
      await api.trashFile(account.id, targetId);
      setTrashTarget(null);
      if (searchScope === 'global') {
        setSearchResults((prev) => prev.filter((it) => it.driveFileId !== targetId));
      }
      await loadParent(section, currentRootId);
    } catch (err) {
      setError(
        err instanceof Error
          ? humanizeSyncError(err.message)
          : 'Erro ao mover item para a lixeira.',
      );
      setTrashTarget(null);
    } finally {
      setTrashing(false);
    }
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
    const items = getVisibleItems(parentId);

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
              {isSafeHttpUrl(item.webViewLink) && (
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
              <button
                type="button"
                aria-label={`Mover ${item.name} para lixeira`}
                title="Mover para lixeira"
                onClick={() => setTrashTarget(item)}
                className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-rose-600 hover:bg-rose-50 dark:text-rose-400 dark:hover:bg-rose-950/50"
              >
                <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                <span className="hidden md:inline">Lixeira</span>
              </button>
            </div>
          </div>

          {item.isFolder && isExpanded && (
            <div role="group">{renderItems(item.driveFileId, depth + 1)}</div>
          )}
        </div>
      );
    });
  };

  const renderGridItems = () => {
    const rawItems = itemsByParent[currentRootId] ?? [];
    const normalizedFilter = filter.trim().toLowerCase();

    if (loadingParents[currentRootId] && rawItems.length === 0) {
      return (
        <div className="grid grid-cols-1 gap-3 p-4 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
          <div className="h-36 animate-pulse rounded-xl bg-slate-100 dark:bg-slate-800" />
          <div className="h-36 animate-pulse rounded-xl bg-slate-100 dark:bg-slate-800" />
        </div>
      );
    }

    if (visibleCurrentItems.length === 0) {
      return (
        <div className="py-12 text-center text-sm text-slate-500 dark:text-slate-400">
          {normalizedFilter
            ? 'Nenhum item encontrado com esse filtro.'
            : 'Esta pasta está vazia no Google Drive.'}
        </div>
      );
    }

    return (
      <div className="grid grid-cols-1 gap-3 p-4 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
        {visibleCurrentItems.map((item) => {
          const isSelected = getEffectiveSelected(item);
          return (
            <div
              key={item.driveFileId}
              data-testid={`explorer-card-${item.driveFileId}`}
              role={item.isFolder ? 'button' : undefined}
              tabIndex={item.isFolder ? 0 : undefined}
              onClick={item.isFolder ? () => openIntoFolder(item) : undefined}
              onDoubleClick={item.isFolder ? () => openIntoFolder(item) : undefined}
              onKeyDown={
                item.isFolder
                  ? (e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault();
                        openIntoFolder(item);
                      }
                    }
                  : undefined
              }
              className={`flex flex-col justify-between gap-3 rounded-xl border border-slate-200 bg-white p-3.5 transition dark:border-slate-800 dark:bg-slate-900 ${
                item.isFolder
                  ? 'cursor-pointer hover:border-blue-300 hover:bg-slate-50 dark:hover:border-blue-700 dark:hover:bg-slate-800/60'
                  : ''
              }`}
            >
              <div className="flex items-start justify-between gap-2">
                <div className="flex min-w-0 items-center gap-2.5">
                  {item.isFolder ? (
                    <Folder className="h-6 w-6 shrink-0 text-amber-500" aria-hidden="true" />
                  ) : item.isGoogleDoc ? (
                    <FileText className="h-6 w-6 shrink-0 text-indigo-500" aria-hidden="true" />
                  ) : (
                    <File className="h-6 w-6 shrink-0 text-slate-400" aria-hidden="true" />
                  )}
                  <span className="truncate text-sm font-semibold text-slate-900 dark:text-slate-100">
                    {item.name}
                  </span>
                </div>

                {item.isFolder && (
                  <input
                    type="checkbox"
                    checked={isSelected}
                    onClick={(e) => e.stopPropagation()}
                    onChange={() => toggleSelectFolder(item)}
                    aria-label={`Sincronizar pasta ${item.name}`}
                    className="mt-0.5 h-4 w-4 shrink-0 rounded border-slate-300 text-blue-600 focus:ring-blue-500"
                  />
                )}
              </div>

              <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-slate-500 dark:text-slate-400">
                <span>
                  {item.isFolder ? 'Pasta' : formatBytes(item.sizeBytes)}
                </span>
                <span>{formatDateTime(item.modifiedTime)}</span>
              </div>

              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-slate-100 pt-2.5 dark:border-slate-800">
                <SyncStateBadge state={item.syncState} isGoogleDoc={item.isGoogleDoc} />
                <div className="flex items-center gap-1">
                  {isSafeHttpUrl(item.webViewLink) && (
                    <a
                      href={item.webViewLink}
                      target="_blank"
                      rel="noopener noreferrer"
                      onClick={(e) => e.stopPropagation()}
                      className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-blue-700 hover:bg-blue-50 dark:text-blue-400 dark:hover:bg-blue-950/50"
                    >
                      Abrir na web
                      <ExternalLink className="h-3 w-3" aria-hidden="true" />
                    </a>
                  )}
                  <button
                    type="button"
                    aria-label={`Mover ${item.name} para lixeira`}
                    title="Mover para lixeira"
                    onClick={(e) => {
                      e.stopPropagation();
                      setTrashTarget(item);
                    }}
                    className="inline-flex items-center rounded-md p-1 text-rose-600 hover:bg-rose-50 dark:text-rose-400 dark:hover:bg-rose-950/50"
                  >
                    <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                  </button>
                </div>
              </div>
            </div>
          );
        })}
      </div>
    );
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

        <div className="flex flex-wrap items-center gap-2">
          <div
            role="group"
            aria-label="Modo de visualização"
            className="flex items-center gap-1 rounded-xl bg-slate-100 p-1 dark:bg-slate-800"
          >
            <button
              type="button"
              aria-pressed={viewMode === 'list'}
              onClick={() => handleChangeViewMode('list')}
              className={`inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1 text-xs font-medium transition ${
                viewMode === 'list'
                  ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-900 dark:text-white'
                  : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-100'
              }`}
            >
              <LayoutList className="h-3.5 w-3.5" aria-hidden="true" />
              Lista
            </button>
            <button
              type="button"
              aria-pressed={viewMode === 'grid'}
              onClick={() => handleChangeViewMode('grid')}
              className={`inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1 text-xs font-medium transition ${
                viewMode === 'grid'
                  ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-900 dark:text-white'
                  : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-100'
              }`}
            >
              <LayoutGrid className="h-3.5 w-3.5" aria-hidden="true" />
              Cartões
            </button>
          </div>

          <div
            role="group"
            aria-label="Escopo da busca"
            className="flex items-center gap-1 rounded-xl bg-slate-100 p-1 dark:bg-slate-800"
          >
            <button
              type="button"
              aria-pressed={searchScope === 'local'}
              onClick={() => setSearchScope('local')}
              className={`rounded-lg px-2.5 py-1 text-xs font-medium transition ${
                searchScope === 'local'
                  ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-900 dark:text-white'
                  : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-100'
              }`}
            >
              Pasta atual
            </button>
            <button
              type="button"
              aria-pressed={searchScope === 'global'}
              onClick={() => setSearchScope('global')}
              className={`rounded-lg px-2.5 py-1 text-xs font-medium transition ${
                searchScope === 'global'
                  ? 'bg-white text-slate-900 shadow-xs dark:bg-slate-900 dark:text-white'
                  : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-100'
              }`}
            >
              Todo o Drive
            </button>
          </div>

          <div className="relative w-full sm:w-64">
            <Search className="pointer-events-none absolute top-2.5 left-3 h-4 w-4 text-slate-400" aria-hidden="true" />
            <input
              type="search"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              placeholder={
                searchScope === 'global'
                  ? 'Buscar em todo o Drive...'
                  : 'Filtrar por nome...'
              }
              aria-label="Filtrar pastas e arquivos por nome"
              className="w-full rounded-xl border border-slate-300 bg-white py-2 pr-3 pl-9 text-sm text-slate-900 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
            />
          </div>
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

      {/* Breadcrumbs + Back + Sort + Batch Actions */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          {breadcrumbs.length > 1 && (
            <button
              type="button"
              onClick={handleGoBack}
              className="inline-flex items-center gap-1 rounded-lg border border-slate-300 bg-white px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800"
            >
              <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
              Voltar
            </button>
          )}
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
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <div className="flex items-center gap-1.5">
            <select
              aria-label="Ordenar por"
              value={sortBy}
              onChange={(e) => setSortBy(e.target.value as SortBy)}
              className="rounded-lg border border-slate-300 bg-white px-2.5 py-1 text-xs font-medium text-slate-700 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200"
            >
              <option value="name">Nome</option>
              <option value="modifiedAt">Data</option>
              <option value="sizeBytes">Tamanho</option>
            </select>
            <button
              type="button"
              onClick={() => setSortDir((prev) => (prev === 'asc' ? 'desc' : 'asc'))}
              aria-label={sortDir === 'asc' ? 'Ordem crescente' : 'Ordem decrescente'}
              className="inline-flex items-center gap-1 rounded-lg border border-slate-300 bg-white px-2 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800"
            >
              {sortDir === 'asc' ? (
                <ArrowUp className="h-3.5 w-3.5" aria-hidden="true" />
              ) : (
                <ArrowDown className="h-3.5 w-3.5" aria-hidden="true" />
              )}
              {sortDir === 'asc' ? 'Crescente' : 'Decrescente'}
            </button>
          </div>

          <div className="flex items-center gap-1.5">
            <button
              type="button"
              onClick={() => {
                setNewFolderName('');
                setNewFolderError('');
                setNewFolderOpen(true);
              }}
              className="inline-flex items-center gap-1 rounded-lg border border-blue-300 bg-white px-2.5 py-1 text-xs font-semibold text-blue-700 hover:bg-blue-50 dark:border-blue-700 dark:bg-slate-900 dark:text-blue-300 dark:hover:bg-blue-950/50"
            >
              <FolderPlus className="h-3.5 w-3.5" aria-hidden="true" />
              Nova Pasta
            </button>
            <input
              ref={uploadInputRef}
              type="file"
              hidden
              aria-label="Selecionar arquivo para enviar"
              onChange={(e) => void handleFileUpload(e)}
            />
            <button
              type="button"
              disabled={uploading}
              onClick={() => uploadInputRef.current?.click()}
              className="inline-flex items-center gap-1 rounded-lg border border-emerald-300 bg-white px-2.5 py-1 text-xs font-semibold text-emerald-700 hover:bg-emerald-50 disabled:opacity-50 dark:border-emerald-700 dark:bg-slate-900 dark:text-emerald-300 dark:hover:bg-emerald-950/50"
            >
              {uploading ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
              ) : (
                <Upload className="h-3.5 w-3.5" aria-hidden="true" />
              )}
              {uploading ? 'Enviando...' : 'Enviar Arquivo'}
            </button>
          </div>

          <div className="flex items-center gap-1.5">
            <button
              type="button"
              disabled={visibleCurrentFolders.length === 0}
              onClick={() => batchSelectVisibleFolders(true)}
              className="inline-flex items-center gap-1 rounded-lg border border-slate-300 bg-white px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800"
            >
              <CheckSquare className="h-3.5 w-3.5" aria-hidden="true" />
              Marcar pastas
            </button>
            <button
              type="button"
              disabled={visibleCurrentFolders.length === 0}
              onClick={() => batchSelectVisibleFolders(false)}
              className="inline-flex items-center gap-1 rounded-lg border border-slate-300 bg-white px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800"
            >
              <Square className="h-3.5 w-3.5" aria-hidden="true" />
              Desmarcar pastas
            </button>
          </div>
        </div>
      </div>

      {error && (
        <div role="alert" className="rounded-xl border border-rose-300 bg-rose-50 px-4 py-3 text-sm text-rose-900 dark:border-rose-800 dark:bg-rose-950/60 dark:text-rose-200">
          {error}
        </div>
      )}

      {/* Global Search Results OR Tree / Grid Container */}
      {searchScope === 'global' ? (
        <div
          aria-label="Resultados da busca global no Drive"
          className="overflow-hidden rounded-2xl border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900"
        >
          {filter.trim().length < 2 ? (
            <div className="py-12 text-center text-sm text-slate-500 dark:text-slate-400">
              Digite pelo menos 2 caracteres para buscar em todo o Drive.
            </div>
          ) : searchingGlobal ? (
            <div className="flex items-center justify-center gap-2 py-12 text-sm text-slate-500 dark:text-slate-400">
              <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />
              Buscando em todo o Google Drive...
            </div>
          ) : searchResults.length === 0 ? (
            <div className="py-12 text-center text-sm text-slate-500 dark:text-slate-400">
              Nenhum arquivo ou pasta encontrado para &ldquo;{filter.trim()}&rdquo;.
            </div>
          ) : (
            <div>
              {searchTruncated && (
                <div className="border-b border-amber-200 bg-amber-50 px-4 py-2 text-xs text-amber-900 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-200">
                  Mostrando os primeiros resultados. Refine o termo de busca para ver mais.
                </div>
              )}
              {searchResults.map((item) => {
                const secLabel =
                  SECTIONS.find((s) => s.id === item.section)?.label ?? item.section;
                return (
                  <div
                    key={`${item.section}-${item.driveFileId}`}
                    className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-100 px-4 py-3 last:border-b-0 hover:bg-slate-50 dark:border-slate-800/80 dark:hover:bg-slate-800/40"
                  >
                    <div className="flex min-w-0 flex-1 items-start gap-2.5">
                      {item.isFolder ? (
                        <Folder className="mt-0.5 h-4 w-4 shrink-0 text-amber-500" aria-hidden="true" />
                      ) : item.isGoogleDoc ? (
                        <FileText className="mt-0.5 h-4 w-4 shrink-0 text-indigo-500" aria-hidden="true" />
                      ) : (
                        <File className="mt-0.5 h-4 w-4 shrink-0 text-slate-400" aria-hidden="true" />
                      )}
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="truncate text-sm font-medium text-slate-900 dark:text-slate-100">
                            {item.name}
                          </span>
                          <span className="rounded-md bg-slate-100 px-2 py-0.5 text-[11px] font-medium text-slate-700 dark:bg-slate-800 dark:text-slate-300">
                            {secLabel}
                          </span>
                        </div>
                        {item.localRelPath && (
                          <div className="truncate text-xs text-slate-500 dark:text-slate-400">
                            {item.localRelPath}
                          </div>
                        )}
                      </div>
                    </div>

                    <div className="flex flex-wrap items-center gap-2">
                      <SyncStateBadge state={item.syncState} isGoogleDoc={item.isGoogleDoc} />
                      <button
                        type="button"
                        onClick={() => handleGoToSearchResult(item)}
                        className="rounded-lg border border-blue-300 bg-white px-2.5 py-1 text-xs font-semibold text-blue-700 hover:bg-blue-50 dark:border-blue-700 dark:bg-slate-900 dark:text-blue-300 dark:hover:bg-blue-950/50"
                      >
                        Ir para pasta
                      </button>
                      {isSafeHttpUrl(item.webViewLink) && (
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
                      <button
                        type="button"
                        aria-label={`Mover ${item.name} para lixeira`}
                        onClick={() => setTrashTarget(item)}
                        className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-rose-600 hover:bg-rose-50 dark:text-rose-400 dark:hover:bg-rose-950/50"
                      >
                        <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      ) : viewMode === 'list' ? (
        <div
          role="tree"
          aria-label={`Arquivos e pastas em ${activeSectionMeta.label}`}
          className="overflow-hidden rounded-2xl border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900"
        >
          {renderItems(currentRootId, 0)}
        </div>
      ) : (
        <div
          aria-label={`Cartões de arquivos e pastas em ${activeSectionMeta.label}`}
          className="overflow-hidden rounded-2xl border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900"
        >
          {renderGridItems()}
        </div>
      )}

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

      {/* New Folder Modal */}
      <Modal
        open={newFolderOpen}
        onClose={() => setNewFolderOpen(false)}
        title={`Nova pasta em ${breadcrumbs[breadcrumbs.length - 1]?.name ?? 'Meu Drive'}`}
        description="A pasta será criada diretamente no Google Drive na localização atual."
        maxWidthClass="max-w-md"
      >
        <div className="space-y-4">
          <div>
            <label
              htmlFor="new-folder-name"
              className="block text-sm font-medium text-slate-700 dark:text-slate-300"
            >
              Nome da pasta
            </label>
            <input
              id="new-folder-name"
              type="text"
              value={newFolderName}
              onChange={(e) => setNewFolderName(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  void handleCreateFolder();
                }
              }}
              placeholder="Ex.: Relatórios 2026"
              className="mt-1 w-full rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
            />
          </div>

          {newFolderError && (
            <div
              role="alert"
              className="rounded-xl border border-rose-300 bg-rose-50 px-3 py-2 text-xs text-rose-900 dark:border-rose-800 dark:bg-rose-950/60 dark:text-rose-200"
            >
              {newFolderError}
            </div>
          )}

          <div className="flex justify-end gap-2">
            <button
              type="button"
              onClick={() => setNewFolderOpen(false)}
              className="rounded-xl border border-slate-300 px-4 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200"
            >
              Cancelar
            </button>
            <button
              type="button"
              disabled={creatingFolder}
              onClick={() => void handleCreateFolder()}
              className="inline-flex items-center gap-2 rounded-xl bg-blue-600 px-4 py-2 text-sm font-semibold text-white hover:bg-blue-700 disabled:opacity-50"
            >
              {creatingFolder && <Loader2 className="h-4 w-4 animate-spin" />}
              Criar Pasta
            </button>
          </div>
        </div>
      </Modal>

      {/* Confirm Trash Modal */}
      <Modal
        open={Boolean(trashTarget)}
        onClose={() => setTrashTarget(null)}
        title="Mover para a lixeira?"
        description="O item será movido para a lixeira do Google Drive e poderá ser restaurado por lá."
        maxWidthClass="max-w-md"
      >
        <div className="space-y-4">
          <p className="text-sm text-slate-700 dark:text-slate-300">
            Tem certeza que deseja mover{' '}
            <strong className="text-slate-900 dark:text-slate-100">
              {trashTarget?.name}
            </strong>{' '}
            para a lixeira?
          </p>

          <div className="flex justify-end gap-2">
            <button
              type="button"
              onClick={() => setTrashTarget(null)}
              className="rounded-xl border border-slate-300 px-4 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200"
            >
              Cancelar
            </button>
            <button
              type="button"
              disabled={trashing}
              onClick={() => void handleConfirmTrash()}
              className="inline-flex items-center gap-2 rounded-xl bg-rose-600 px-4 py-2 text-sm font-semibold text-white hover:bg-rose-700 disabled:opacity-50"
            >
              {trashing && <Loader2 className="h-4 w-4 animate-spin" />}
              Mover para Lixeira
            </button>
          </div>
        </div>
      </Modal>
    </div>
  );
}
