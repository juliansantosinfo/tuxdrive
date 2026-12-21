package store

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

const DefaultGlobalIgnore = ".tuxdrive/**\n*.swp\n*~\n.DS_Store\nThumbs.db\n"

// Store wraps the SQLite WAL database.
type Store struct {
	db *sql.DB
}

// Open opens or initializes the SQLite database at dbPath in WAL mode with 0600 permissions.
func Open(dbPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}

	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)", dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(schemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	_ = os.Chmod(dbPath, 0o600)

	s := &Store{db: db}
	if err := s.ensureDefaultSettings(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("seed default settings: %w", err)
	}
	return s, nil
}

// Close closes the underlying database connection.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) ensureDefaultSettings() error {
	defaults := map[string]string{
		"oauth_client_id":          "",
		"oauth_client_secret_enc":  "",
		"sync_interval_seconds":    "30",
		"max_concurrent_transfers": "4",
		"mass_delete_threshold":    "25",
		"desktop_notifications":    "true",
		"bandwidth_limit_kbps":     "0",
		"global_ignore_patterns":   DefaultGlobalIgnore,
		"remote_access_enabled":    "false",
		"listen_addr":              "127.0.0.1:58384",
		"remote_allowed_hosts":     "",
		"remote_password_enc":      "",
		"schedule_enabled":         "false",
		"schedule_rules_json":      "[]",
	}
	for k, v := range defaults {
		if _, err := s.db.Exec(
			`INSERT OR IGNORE INTO app_settings (key, value) VALUES (?, ?)`,
			k, v,
		); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) GetSetting(key string) (string, error) {
	var val string
	err := s.db.QueryRow(`SELECT value FROM app_settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return val, err
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(
		`INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value,
	)
	return err
}

func (s *Store) GetSettings() (AppSettings, string, error) {
	rows, err := s.db.Query(`SELECT key, value FROM app_settings`)
	if err != nil {
		return AppSettings{}, "", err
	}
	defer rows.Close()

	m := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return AppSettings{}, "", err
		}
		m[k] = v
	}
	if err := rows.Err(); err != nil {
		return AppSettings{}, "", err
	}

	listenAddr := strings.TrimSpace(m["listen_addr"])
	if listenAddr == "" {
		listenAddr = "127.0.0.1:58384"
	}

	rules := []ScheduleRule{}
	if rawRules := strings.TrimSpace(m["schedule_rules_json"]); rawRules != "" {
		var parsed []ScheduleRule
		if err := json.Unmarshal([]byte(rawRules), &parsed); err == nil && parsed != nil {
			rules = parsed
		}
	}

	settings := AppSettings{
		OAuthClientID:          m["oauth_client_id"],
		HasOAuthClientSecret:   strings.TrimSpace(m["oauth_client_secret_enc"]) != "",
		SyncIntervalSeconds:    parseIntDefault(m["sync_interval_seconds"], 30),
		MaxConcurrentTransfers: parseIntDefault(m["max_concurrent_transfers"], 4),
		MassDeleteThreshold:    parseIntDefault(m["mass_delete_threshold"], 25),
		DesktopNotifications:   m["desktop_notifications"] != "false",
		BandwidthLimitKbps:     parseIntDefault(m["bandwidth_limit_kbps"], 0),
		GlobalIgnorePatterns:   m["global_ignore_patterns"],
		RemoteAccessEnabled:    strings.TrimSpace(m["remote_access_enabled"]) == "true",
		ListenAddr:             listenAddr,
		RemoteAllowedHosts:     m["remote_allowed_hosts"],
		HasRemotePassword:      strings.TrimSpace(m["remote_password_enc"]) != "",
		ScheduleEnabled:        strings.TrimSpace(m["schedule_enabled"]) == "true",
		ScheduleRules:          rules,
	}
	return settings, m["oauth_client_secret_enc"], nil
}

func (s *Store) GetRemotePasswordEnc() (string, error) {
	return s.GetSetting("remote_password_enc")
}

func parseIntDefault(raw string, def int) int {
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return def
	}
	return v
}

// CreateAccount inserts a new connected account.
func (s *Store) CreateAccount(acc Account) error {
	_, err := s.db.Exec(`
		INSERT INTO accounts (
			id, email, display_name, avatar_url, provider, api_base_url, local_root_path,
			status, last_error, google_docs_mode, sync_my_drive, sync_shared_with_me, sync_shared_drives,
			token_ciphertext, start_page_token, quota_used_bytes, quota_total_bytes, last_synced_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		acc.ID, acc.Email, acc.DisplayName, acc.AvatarURL, acc.Provider, acc.APIBaseURL, acc.LocalRootPath,
		acc.Status, acc.LastError, acc.GoogleDocsMode, boolToInt(acc.SyncMyDrive), boolToInt(acc.SyncSharedWithMe), boolToInt(acc.SyncSharedDrives),
		acc.TokenCiphertext, acc.StartPageToken, acc.QuotaUsedBytes, acc.QuotaTotalBytes, acc.LastSyncedAt,
	)
	return err
}

// GetAccount fetches a single account by ID with aggregated counters.
func (s *Store) GetAccount(id string) (Account, error) {
	row := s.db.QueryRow(accountSelectQuery+` WHERE a.id = ?`, id)
	return scanAccount(row)
}

// GetAccountByEmail fetches a single account by email.
func (s *Store) GetAccountByEmail(email string) (Account, error) {
	row := s.db.QueryRow(accountSelectQuery+` WHERE a.email = ?`, email)
	return scanAccount(row)
}

// ListAccounts returns all connected accounts ordered by creation time.
func (s *Store) ListAccounts() ([]Account, error) {
	rows, err := s.db.Query(accountSelectQuery + ` ORDER BY a.created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Account
	for rows.Next() {
		acc, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, acc)
	}
	if out == nil {
		out = []Account{}
	}
	return out, rows.Err()
}

const accountSelectQuery = `
SELECT
	a.id, a.email, a.display_name, a.avatar_url, a.provider, a.api_base_url, a.local_root_path,
	a.status, a.last_error, a.google_docs_mode, a.sync_my_drive, a.sync_shared_with_me, a.sync_shared_drives,
	a.token_ciphertext, a.start_page_token, a.quota_used_bytes, a.quota_total_bytes, a.last_synced_at,
	a.created_at, a.updated_at,
	(SELECT COUNT(*) FROM sync_items si WHERE si.account_id = a.id AND si.is_folder = 0) AS tracked_files_count,
	(SELECT COUNT(*) FROM conflicts c WHERE c.account_id = a.id AND c.status = 'open') AS open_conflicts_count,
	(SELECT COUNT(*) FROM sync_items si WHERE si.account_id = a.id AND si.sync_state = 'pending_delete_approval') AS pending_deletes_count
FROM accounts a`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAccount(r rowScanner) (Account, error) {
	var acc Account
	var syncMy, syncShared, syncDrives int
	err := r.Scan(
		&acc.ID, &acc.Email, &acc.DisplayName, &acc.AvatarURL, &acc.Provider, &acc.APIBaseURL, &acc.LocalRootPath,
		&acc.Status, &acc.LastError, &acc.GoogleDocsMode, &syncMy, &syncShared, &syncDrives,
		&acc.TokenCiphertext, &acc.StartPageToken, &acc.QuotaUsedBytes, &acc.QuotaTotalBytes, &acc.LastSyncedAt,
		&acc.CreatedAt, &acc.UpdatedAt,
		&acc.TrackedFilesCount, &acc.OpenConflictsCount, &acc.PendingDeletesCount,
	)
	if err != nil {
		return Account{}, err
	}
	acc.SyncMyDrive = syncMy != 0
	acc.SyncSharedWithMe = syncShared != 0
	acc.SyncSharedDrives = syncDrives != 0
	return acc, nil
}

func (s *Store) UpdateAccountPreferences(id, googleDocsMode string, syncMy, syncShared, syncDrives bool) error {
	_, err := s.db.Exec(`
		UPDATE accounts SET
			google_docs_mode = ?, sync_my_drive = ?, sync_shared_with_me = ?, sync_shared_drives = ?,
			updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		WHERE id = ?`,
		googleDocsMode, boolToInt(syncMy), boolToInt(syncShared), boolToInt(syncDrives), id,
	)
	return err
}

func (s *Store) UpdateAccountStatus(id, status, lastError string) error {
	_, err := s.db.Exec(`
		UPDATE accounts SET status = ?, last_error = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		WHERE id = ?`,
		status, lastError, id,
	)
	return err
}

func (s *Store) UpdateAccountToken(id, tokenCiphertext string) error {
	_, err := s.db.Exec(`
		UPDATE accounts SET token_ciphertext = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		WHERE id = ?`,
		tokenCiphertext, id,
	)
	return err
}

func (s *Store) UpdateAccountReconnect(id, displayName, avatarURL, googleDocsMode, tokenCiphertext string) error {
	_, err := s.db.Exec(`
		UPDATE accounts SET
			display_name = ?, avatar_url = ?, google_docs_mode = ?, token_ciphertext = ?,
			status = 'active', last_error = '',
			updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		WHERE id = ?`,
		displayName, avatarURL, googleDocsMode, tokenCiphertext, id,
	)
	return err
}

func (s *Store) UpdateAccountSyncMeta(id, startPageToken string, quotaUsed, quotaTotal int64, lastSyncedAt string) error {
	_, err := s.db.Exec(`
		UPDATE accounts SET
			start_page_token = ?, quota_used_bytes = ?, quota_total_bytes = ?, last_synced_at = ?,
			updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		WHERE id = ?`,
		startPageToken, quotaUsed, quotaTotal, lastSyncedAt, id,
	)
	return err
}

func (s *Store) UpdateAccountQuota(id string, quotaUsed, quotaTotal int64) error {
	_, err := s.db.Exec(`
		UPDATE accounts SET
			quota_used_bytes = ?, quota_total_bytes = ?,
			updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		WHERE id = ?`,
		quotaUsed, quotaTotal, id,
	)
	return err
}

func (s *Store) DeleteAccount(id string) error {
	_, err := s.db.Exec(`DELETE FROM accounts WHERE id = ?`, id)
	return err
}

func (s *Store) UpdateAccountLocalRootPath(id, newLocalRootPath string) error {
	_, err := s.db.Exec(`
		UPDATE accounts SET local_root_path = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		WHERE id = ?`,
		newLocalRootPath, id,
	)
	return err
}

func (s *Store) ResetAccountBaselineForFreshRelocate(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM sync_items WHERE account_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM conflicts WHERE account_id = ? AND status = 'open'`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE accounts SET start_page_token = '', updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// Selective Sync Rules

func (s *Store) UpsertSelectiveSyncRule(rule SelectiveSyncRule) error {
	_, err := s.db.Exec(`
		INSERT INTO selective_sync_rules (account_id, section, drive_folder_id, remote_name, remote_path, enabled, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
		ON CONFLICT(account_id, drive_folder_id) DO UPDATE SET
			section = excluded.section,
			remote_name = excluded.remote_name,
			remote_path = excluded.remote_path,
			enabled = excluded.enabled,
			updated_at = excluded.updated_at`,
		rule.AccountID, rule.Section, rule.DriveFolderID, rule.RemoteName, rule.RemotePath, boolToInt(rule.Enabled),
	)
	return err
}

func (s *Store) ListSelectiveSyncRules(accountID string) ([]SelectiveSyncRule, error) {
	rows, err := s.db.Query(`
		SELECT id, account_id, section, drive_folder_id, remote_name, remote_path, enabled, updated_at
		FROM selective_sync_rules WHERE account_id = ?`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SelectiveSyncRule
	for rows.Next() {
		var r SelectiveSyncRule
		var en int
		if err := rows.Scan(&r.ID, &r.AccountID, &r.Section, &r.DriveFolderID, &r.RemoteName, &r.RemotePath, &en, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.Enabled = en != 0
		out = append(out, r)
	}
	if out == nil {
		out = []SelectiveSyncRule{}
	}
	return out, rows.Err()
}

// Sync Items

func (s *Store) UpsertSyncItem(item SyncItem) error {
	_, err := s.db.Exec(`
		INSERT INTO sync_items (
			account_id, section, shared_drive_id, drive_file_id, parent_drive_id,
			local_rel_path, remote_name, mime_type, web_view_link, is_folder, is_google_doc,
			baseline_md5, baseline_local_size, baseline_local_mtime_ns,
			baseline_remote_version, baseline_remote_mtime, sync_state, error_message, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
		ON CONFLICT(account_id, drive_file_id) DO UPDATE SET
			section = excluded.section,
			shared_drive_id = excluded.shared_drive_id,
			parent_drive_id = excluded.parent_drive_id,
			local_rel_path = excluded.local_rel_path,
			remote_name = excluded.remote_name,
			mime_type = excluded.mime_type,
			web_view_link = excluded.web_view_link,
			is_folder = excluded.is_folder,
			is_google_doc = excluded.is_google_doc,
			baseline_md5 = excluded.baseline_md5,
			baseline_local_size = excluded.baseline_local_size,
			baseline_local_mtime_ns = excluded.baseline_local_mtime_ns,
			baseline_remote_version = excluded.baseline_remote_version,
			baseline_remote_mtime = excluded.baseline_remote_mtime,
			sync_state = excluded.sync_state,
			error_message = excluded.error_message,
			updated_at = excluded.updated_at`,
		item.AccountID, item.Section, item.SharedDriveID, item.DriveFileID, item.ParentDriveID,
		item.LocalRelPath, item.RemoteName, item.MimeType, item.WebViewLink, boolToInt(item.IsFolder), boolToInt(item.IsGoogleDoc),
		item.BaselineMD5, item.BaselineLocalSize, item.BaselineLocalMtimeNs,
		item.BaselineRemoteVersion, item.BaselineRemoteMtime, item.SyncState, item.ErrorMessage,
	)
	return err
}

func (s *Store) ListSyncItems(accountID string) ([]SyncItem, error) {
	rows, err := s.db.Query(`
		SELECT id, account_id, section, shared_drive_id, drive_file_id, parent_drive_id,
			local_rel_path, remote_name, mime_type, web_view_link, is_folder, is_google_doc,
			baseline_md5, baseline_local_size, baseline_local_mtime_ns,
			baseline_remote_version, baseline_remote_mtime, sync_state, error_message, updated_at
		FROM sync_items WHERE account_id = ?`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SyncItem
	for rows.Next() {
		it, err := scanSyncItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	if out == nil {
		out = []SyncItem{}
	}
	return out, rows.Err()
}

// SearchSyncItems performs a case-insensitive local SQLite search over sync_items.
func (s *Store) SearchSyncItems(accountID, query, section string, limit int) ([]SyncItem, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}

	escaped := strings.ToLower(strings.TrimSpace(query))
	escaped = strings.ReplaceAll(escaped, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `%`, `\%`)
	escaped = strings.ReplaceAll(escaped, `_`, `\_`)
	pattern := "%" + escaped + "%"

	q := `
		SELECT id, account_id, section, shared_drive_id, drive_file_id, parent_drive_id,
			local_rel_path, remote_name, mime_type, web_view_link, is_folder, is_google_doc,
			baseline_md5, baseline_local_size, baseline_local_mtime_ns,
			baseline_remote_version, baseline_remote_mtime, sync_state, error_message, updated_at
		FROM sync_items
		WHERE account_id = ? AND (LOWER(remote_name) LIKE ? ESCAPE '\' OR LOWER(local_rel_path) LIKE ? ESCAPE '\')`
	args := []any{accountID, pattern, pattern}

	if sec := strings.TrimSpace(section); sec != "" {
		q += ` AND section = ?`
		args = append(args, sec)
	}
	q += ` ORDER BY is_folder DESC, remote_name COLLATE NOCASE ASC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SyncItem
	for rows.Next() {
		it, err := scanSyncItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	if out == nil {
		out = []SyncItem{}
	}
	return out, rows.Err()
}

func (s *Store) GetSyncItemByDriveID(accountID, driveFileID string) (SyncItem, error) {
	row := s.db.QueryRow(`
		SELECT id, account_id, section, shared_drive_id, drive_file_id, parent_drive_id,
			local_rel_path, remote_name, mime_type, web_view_link, is_folder, is_google_doc,
			baseline_md5, baseline_local_size, baseline_local_mtime_ns,
			baseline_remote_version, baseline_remote_mtime, sync_state, error_message, updated_at
		FROM sync_items WHERE account_id = ? AND drive_file_id = ?`, accountID, driveFileID)
	return scanSyncItem(row)
}

func (s *Store) GetSyncItemByRelPath(accountID, relPath string) (SyncItem, error) {
	row := s.db.QueryRow(`
		SELECT id, account_id, section, shared_drive_id, drive_file_id, parent_drive_id,
			local_rel_path, remote_name, mime_type, web_view_link, is_folder, is_google_doc,
			baseline_md5, baseline_local_size, baseline_local_mtime_ns,
			baseline_remote_version, baseline_remote_mtime, sync_state, error_message, updated_at
		FROM sync_items WHERE account_id = ? AND local_rel_path = ?`, accountID, relPath)
	return scanSyncItem(row)
}

func (s *Store) UpdateSyncItemState(accountID, driveFileID, state, errMsg string) error {
	_, err := s.db.Exec(`
		UPDATE sync_items SET sync_state = ?, error_message = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		WHERE account_id = ? AND drive_file_id = ?`,
		state, errMsg, accountID, driveFileID,
	)
	return err
}

func (s *Store) DeleteSyncItem(accountID, driveFileID string) error {
	_, err := s.db.Exec(`DELETE FROM sync_items WHERE account_id = ? AND drive_file_id = ?`, accountID, driveFileID)
	return err
}

func scanSyncItem(r rowScanner) (SyncItem, error) {
	var it SyncItem
	var isFolder, isGDoc int
	err := r.Scan(
		&it.ID, &it.AccountID, &it.Section, &it.SharedDriveID, &it.DriveFileID, &it.ParentDriveID,
		&it.LocalRelPath, &it.RemoteName, &it.MimeType, &it.WebViewLink, &isFolder, &isGDoc,
		&it.BaselineMD5, &it.BaselineLocalSize, &it.BaselineLocalMtimeNs,
		&it.BaselineRemoteVersion, &it.BaselineRemoteMtime, &it.SyncState, &it.ErrorMessage, &it.UpdatedAt,
	)
	if err != nil {
		return SyncItem{}, err
	}
	it.IsFolder = isFolder != 0
	it.IsGoogleDoc = isGDoc != 0
	return it, nil
}

// Conflicts

func (s *Store) CreateConflict(c Conflict) error {
	_, err := s.db.Exec(`
		INSERT INTO conflicts (
			id, account_id, drive_file_id, original_rel_path, conflict_rel_path, reason,
			local_size_bytes, remote_size_bytes, local_modified_at, remote_modified_at, status, resolution
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.AccountID, c.DriveFileID, c.OriginalRelPath, c.ConflictRelPath, c.Reason,
		c.LocalSizeBytes, c.RemoteSizeBytes, c.LocalModifiedAt, c.RemoteModifiedAt, c.Status, c.Resolution,
	)
	return err
}

func (s *Store) GetConflict(id string) (Conflict, error) {
	row := s.db.QueryRow(`
		SELECT c.id, c.account_id, COALESCE(a.email, ''), c.drive_file_id, c.original_rel_path, c.conflict_rel_path,
			c.reason, c.local_size_bytes, c.remote_size_bytes, c.local_modified_at, c.remote_modified_at,
			c.status, c.resolution, c.detected_at, c.resolved_at
		FROM conflicts c LEFT JOIN accounts a ON a.id = c.account_id
		WHERE c.id = ?`, id)
	var c Conflict
	err := row.Scan(
		&c.ID, &c.AccountID, &c.AccountEmail, &c.DriveFileID, &c.OriginalRelPath, &c.ConflictRelPath,
		&c.Reason, &c.LocalSizeBytes, &c.RemoteSizeBytes, &c.LocalModifiedAt, &c.RemoteModifiedAt,
		&c.Status, &c.Resolution, &c.DetectedAt, &c.ResolvedAt,
	)
	return c, err
}

func (s *Store) ListConflicts(status, accountID string) ([]Conflict, error) {
	query := `
		SELECT c.id, c.account_id, COALESCE(a.email, ''), c.drive_file_id, c.original_rel_path, c.conflict_rel_path,
			c.reason, c.local_size_bytes, c.remote_size_bytes, c.local_modified_at, c.remote_modified_at,
			c.status, c.resolution, c.detected_at, c.resolved_at
		FROM conflicts c LEFT JOIN accounts a ON a.id = c.account_id WHERE 1=1`
	var args []any
	if status != "" && status != "all" {
		query += ` AND c.status = ?`
		args = append(args, status)
	}
	if accountID != "" {
		query += ` AND c.account_id = ?`
		args = append(args, accountID)
	}
	query += ` ORDER BY c.detected_at DESC`

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Conflict
	for rows.Next() {
		var c Conflict
		if err := rows.Scan(
			&c.ID, &c.AccountID, &c.AccountEmail, &c.DriveFileID, &c.OriginalRelPath, &c.ConflictRelPath,
			&c.Reason, &c.LocalSizeBytes, &c.RemoteSizeBytes, &c.LocalModifiedAt, &c.RemoteModifiedAt,
			&c.Status, &c.Resolution, &c.DetectedAt, &c.ResolvedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if out == nil {
		out = []Conflict{}
	}
	return out, rows.Err()
}

func (s *Store) ResolveConflict(id, resolution string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(`
		UPDATE conflicts SET status = 'resolved', resolution = ?, resolved_at = ? WHERE id = ?`,
		resolution, now, id,
	)
	return err
}

// Activity Log

func (s *Store) AddActivity(entry ActivityEntry) (ActivityEntry, error) {
	var accPtr any
	if entry.AccountID != "" {
		accPtr = entry.AccountID
	}
	res, err := s.db.Exec(`
		INSERT INTO activity_log (account_id, action, severity, item_path, message, bytes_transferred)
		VALUES (?, ?, ?, ?, ?, ?)`,
		accPtr, entry.Action, entry.Severity, entry.ItemPath, entry.Message, entry.BytesTransferred,
	)
	if err != nil {
		return entry, err
	}
	id, _ := res.LastInsertId()
	entry.ID = id
	entry.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	return entry, nil
}

func (s *Store) ListActivity(limit int, accountID string) ([]ActivityEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	query := `
		SELECT l.id, COALESCE(l.account_id, ''), COALESCE(a.email, ''), l.action, l.severity,
			l.item_path, l.message, l.bytes_transferred, l.created_at
		FROM activity_log l LEFT JOIN accounts a ON a.id = l.account_id WHERE 1=1`
	var args []any
	if accountID != "" {
		query += ` AND l.account_id = ?`
		args = append(args, accountID)
	}
	query += ` ORDER BY l.id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ActivityEntry
	for rows.Next() {
		var e ActivityEntry
		if err := rows.Scan(
			&e.ID, &e.AccountID, &e.AccountEmail, &e.Action, &e.Severity,
			&e.ItemPath, &e.Message, &e.BytesTransferred, &e.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if out == nil {
		out = []ActivityEntry{}
	}
	return out, rows.Err()
}

// PruneActivity deletes activity_log rows older than maxAgeDays and trims excess rows above maxRows.
func (s *Store) PruneActivity(maxAgeDays, maxRows int) (int64, error) {
	if maxAgeDays <= 0 {
		maxAgeDays = 30
	}
	if maxRows <= 0 {
		maxRows = 10000
	}

	var total int64
	resAge, err := s.db.Exec(
		`DELETE FROM activity_log WHERE created_at < strftime('%Y-%m-%dT%H:%M:%SZ', 'now', ?)`,
		fmt.Sprintf("-%d days", maxAgeDays),
	)
	if err != nil {
		return 0, err
	}
	if n, err := resAge.RowsAffected(); err == nil {
		total += n
	}

	resRows, err := s.db.Exec(
		`DELETE FROM activity_log WHERE id NOT IN (SELECT id FROM activity_log ORDER BY id DESC LIMIT ?)`,
		maxRows,
	)
	if err != nil {
		return total, err
	}
	if n, err := resRows.RowsAffected(); err == nil {
		total += n
	}
	return total, nil
}

// GetStatusSummary computes daemon-wide counts.
func (s *Store) GetStatusSummary() (StatusSummary, error) {
	var sum StatusSummary
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM accounts`).Scan(&sum.TotalAccounts); err != nil {
		return sum, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM accounts WHERE status IN ('active', 'syncing')`).Scan(&sum.ActiveAccounts); err != nil {
		return sum, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sync_items WHERE sync_state = 'syncing'`).Scan(&sum.SyncingItems); err != nil {
		return sum, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM conflicts WHERE status = 'open'`).Scan(&sum.OpenConflicts); err != nil {
		return sum, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sync_items WHERE sync_state = 'pending_delete_approval'`).Scan(&sum.PendingDeleteApprovals); err != nil {
		return sum, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sync_items WHERE is_folder = 0`).Scan(&sum.TotalTrackedFiles); err != nil {
		return sum, err
	}
	return sum, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
