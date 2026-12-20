-- TuxDrive Canonical SQLite Schema (WAL Mode)
-- Path padrao: ~/.local/share/tuxdrive/state.db

PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;
PRAGMA busy_timeout = 5000;

-- 1. Configuracoes globais do daemon e OAuth BYO Client ID
CREATE TABLE IF NOT EXISTS app_settings (
    key         TEXT PRIMARY KEY,
    value       TEXT NOT NULL,
    updated_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

-- Chaves esperadas em app_settings:
-- 'oauth_client_id'             -> Client ID Google Cloud configurado pelo usuario (vazio por padrao)
-- 'oauth_client_secret_enc'     -> Client Secret opcional criptografado em AES-256-GCM (hex/base64)
-- 'sync_interval_seconds'       -> Padrao '30'
-- 'max_concurrent_transfers'    -> Padrao '4'
-- 'mass_delete_threshold'       -> Padrao '25'
-- 'desktop_notifications'       -> 'true' | 'false' (padrao 'true')
-- 'bandwidth_limit_kbps'        -> '0' (sem limite) ou inteiro positivo
-- 'global_ignore_patterns'      -> Regras globais .driveignore separadas por quebra de linha

-- 2. Contas conectadas (Multi-Account nativo: Google real ou Simulador Local)
CREATE TABLE IF NOT EXISTS accounts (
    id                  TEXT PRIMARY KEY, -- UUID v4 ou slug unico (ex: acc_...)
    email               TEXT NOT NULL UNIQUE,
    display_name        TEXT NOT NULL,
    avatar_url          TEXT NOT NULL DEFAULT '',
    provider            TEXT NOT NULL CHECK (provider IN ('google', 'simulator')),
    api_base_url        TEXT NOT NULL DEFAULT 'https://www.googleapis.com/drive/v3',
    local_root_path     TEXT NOT NULL UNIQUE,
    status              TEXT NOT NULL DEFAULT 'active'
                        CHECK (status IN ('active', 'paused', 'syncing', 'error', 'needs_reauth', 'mass_delete_paused')),
    last_error          TEXT NOT NULL DEFAULT '',
    google_docs_mode    TEXT NOT NULL DEFAULT 'shortcut'
                        CHECK (google_docs_mode IN ('shortcut', 'export_office', 'export_pdf', 'ignore')),
    sync_my_drive       INTEGER NOT NULL DEFAULT 1,
    sync_shared_with_me INTEGER NOT NULL DEFAULT 1,
    sync_shared_drives  INTEGER NOT NULL DEFAULT 1,
    token_ciphertext    TEXT NOT NULL, -- JSON OAuth2 token criptografado com AES-256-GCM
    start_page_token    TEXT NOT NULL DEFAULT '',
    quota_used_bytes    INTEGER NOT NULL DEFAULT 0,
    quota_total_bytes   INTEGER NOT NULL DEFAULT 0,
    last_synced_at      TEXT NOT NULL DEFAULT '',
    created_at          TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at          TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

-- 3. Regras de Selective Sync (por pasta remota ou Shared Drive)
-- Se uma pasta ancestral tiver enabled = 0, toda sua subarvore remota e ignorada no download/upload.
CREATE TABLE IF NOT EXISTS selective_sync_rules (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id      TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    section         TEXT NOT NULL CHECK (section IN ('my_drive', 'shared_with_me', 'shared_drives')),
    drive_folder_id TEXT NOT NULL,
    remote_name     TEXT NOT NULL,
    remote_path     TEXT NOT NULL,
    enabled         INTEGER NOT NULL DEFAULT 1,
    updated_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE(account_id, drive_folder_id)
);

-- 4. Baseline 3-Vias de Itens Sincronizados
CREATE TABLE IF NOT EXISTS sync_items (
    id                      INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id              TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    section                 TEXT NOT NULL CHECK (section IN ('my_drive', 'shared_with_me', 'shared_drives')),
    shared_drive_id         TEXT NOT NULL DEFAULT '',
    drive_file_id           TEXT NOT NULL,
    parent_drive_id         TEXT NOT NULL DEFAULT '',
    local_rel_path          TEXT NOT NULL, -- Caminho relativo dentro de accounts.local_root_path
    remote_name             TEXT NOT NULL,
    mime_type               TEXT NOT NULL,
    web_view_link           TEXT NOT NULL DEFAULT '',
    is_folder               INTEGER NOT NULL DEFAULT 0,
    is_google_doc           INTEGER NOT NULL DEFAULT 0,
    baseline_md5            TEXT NOT NULL DEFAULT '',
    baseline_local_size     INTEGER NOT NULL DEFAULT 0,
    baseline_local_mtime_ns INTEGER NOT NULL DEFAULT 0,
    baseline_remote_version INTEGER NOT NULL DEFAULT 0,
    baseline_remote_mtime   TEXT NOT NULL DEFAULT '',
    sync_state              TEXT NOT NULL DEFAULT 'synced'
                            CHECK (sync_state IN ('synced', 'pending_upload', 'pending_download', 'syncing', 'conflict', 'error', 'pending_delete_approval')),
    error_message           TEXT NOT NULL DEFAULT '',
    updated_at              TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE(account_id, drive_file_id),
    UNIQUE(account_id, local_rel_path)
);

CREATE INDEX IF NOT EXISTS idx_sync_items_account_state ON sync_items(account_id, sync_state);
CREATE INDEX IF NOT EXISTS idx_sync_items_account_parent ON sync_items(account_id, parent_drive_id);

-- 5. Fila de Conflitos (Politica Padrao: Manter Ambos + Decisao Visual na UI/CLI)
CREATE TABLE IF NOT EXISTS conflicts (
    id                  TEXT PRIMARY KEY, -- ex: cfl_...
    account_id          TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    drive_file_id       TEXT NOT NULL,
    original_rel_path   TEXT NOT NULL, -- Versao remota atualizada no caminho original (ou local se remoto deletado)
    conflict_rel_path   TEXT NOT NULL, -- Copia local preservada ex: "relatorio (Conflito Local 2026-12-20 03-10-00).pdf"
    reason              TEXT NOT NULL CHECK (reason IN ('concurrent_edit', 'remote_deleted_local_modified', 'local_deleted_remote_modified')),
    local_size_bytes    INTEGER NOT NULL DEFAULT 0,
    remote_size_bytes   INTEGER NOT NULL DEFAULT 0,
    local_modified_at   TEXT NOT NULL DEFAULT '',
    remote_modified_at  TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'resolved')),
    resolution          TEXT NOT NULL DEFAULT '' CHECK (resolution IN ('', 'keep_both', 'keep_local', 'keep_remote')),
    detected_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    resolved_at         TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_conflicts_account_status ON conflicts(account_id, status);

-- 6. Historico de Atividades e Auditoria de Sincronizacao
CREATE TABLE IF NOT EXISTS activity_log (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id      TEXT REFERENCES accounts(id) ON DELETE CASCADE,
    action          TEXT NOT NULL CHECK (action IN (
                        'upload', 'download', 'delete_remote_trash', 'delete_local_trash',
                        'export_doc', 'shortcut_doc', 'conflict_detected', 'conflict_resolved',
                        'mass_delete_blocked', 'account_connected', 'account_paused', 'account_resumed', 'sync_error'
                    )),
    severity        TEXT NOT NULL DEFAULT 'info' CHECK (severity IN ('info', 'warning', 'error', 'success')),
    item_path       TEXT NOT NULL DEFAULT '',
    message         TEXT NOT NULL,
    bytes_transferred INTEGER NOT NULL DEFAULT 0,
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

CREATE INDEX IF NOT EXISTS idx_activity_created_at ON activity_log(created_at DESC);
