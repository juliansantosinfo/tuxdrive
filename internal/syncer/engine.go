package syncer

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/google/uuid"
	"github.com/tuxdrive/tuxdrive/internal/auth"
	"github.com/tuxdrive/tuxdrive/internal/config"
	"github.com/tuxdrive/tuxdrive/internal/crypto"
	"github.com/tuxdrive/tuxdrive/internal/desktop"
	"github.com/tuxdrive/tuxdrive/internal/drive"
	"github.com/tuxdrive/tuxdrive/internal/ignore"
	"github.com/tuxdrive/tuxdrive/internal/store"
)

const (
	SectionMyDrive        = "Meu Drive"
	SectionSharedWithMe   = "Compartilhados comigo"
	SectionSharedDrives   = "Drives Compartilhados"
	InternalDir           = ".tuxdrive"
	InternalTrashDir      = "trash"
)

// TreeItem matches GET /api/v1/accounts/{accountId}/tree item schema.
type TreeItem struct {
	DriveFileID  string `json:"driveFileId"`
	ParentID     string `json:"parentId"`
	Section      string `json:"section,omitempty"`
	Name         string `json:"name"`
	MimeType     string `json:"mimeType"`
	IsFolder     bool   `json:"isFolder"`
	IsGoogleDoc  bool   `json:"isGoogleDoc"`
	SizeBytes    int64  `json:"sizeBytes"`
	ModifiedTime string `json:"modifiedTime"`
	WebViewLink  string `json:"webViewLink"`
	Selected     bool   `json:"selected"`
	SyncState    string `json:"syncState"`
	LocalRelPath string `json:"localRelPath"`
}

// EngineMetrics holds a point-in-time snapshot of syncer metrics for Prometheus exposition.
type EngineMetrics struct {
	UptimeSeconds         float64
	SyncCyclesSuccess     int64
	SyncCyclesError       int64
	LastSyncDurationSec   float64
	TransferBytesUp       int64
	TransferBytesDown     int64
	TransferErrors        int64
	BandwidthLimitKbps    int
	SchedulePaused        bool
}

// Engine orchestrates multi-account 3-way synchronization, local watchers, conflicts, and circuit breakers.
type Engine struct {
	Store     *store.Store
	Vault     *crypto.Vault
	Simulator *drive.Simulator
	Events    *EventBus

	startedAt          time.Time
	limiter            *BandwidthLimiter
	syncCyclesSuccess  atomic.Int64
	syncCyclesError    atomic.Int64
	lastSyncDurationNs atomic.Int64
	transferBytesUp    atomic.Int64
	transferBytesDown  atomic.Int64
	transferErrors     atomic.Int64
	schedulePaused     atomic.Bool
	watcherDegraded    atomic.Bool

	mu             sync.Mutex
	accLocks       map[string]*sync.Mutex
	watchers       map[string]context.CancelFunc
	watcherWarning string
	daemonMu       sync.Mutex
	stopCh         chan struct{}
}

func NewEngine(st *store.Store, vault *crypto.Vault, sim *drive.Simulator) *Engine {
	return &Engine{
		Store:     st,
		Vault:     vault,
		Simulator: sim,
		Events:    NewEventBus(),
		startedAt: time.Now(),
		limiter:   NewBandwidthLimiter(0),
		accLocks:  make(map[string]*sync.Mutex),
		watchers:  make(map[string]context.CancelFunc),
	}
}

// MetricsSnapshot returns a thread-safe snapshot of engine metrics.
func (e *Engine) MetricsSnapshot() EngineMetrics {
	return EngineMetrics{
		UptimeSeconds:       time.Since(e.startedAt).Seconds(),
		SyncCyclesSuccess:   e.syncCyclesSuccess.Load(),
		SyncCyclesError:     e.syncCyclesError.Load(),
		LastSyncDurationSec: float64(e.lastSyncDurationNs.Load()) / float64(time.Second),
		TransferBytesUp:     e.transferBytesUp.Load(),
		TransferBytesDown:   e.transferBytesDown.Load(),
		TransferErrors:      e.transferErrors.Load(),
		BandwidthLimitKbps:  e.limiter.LimitKbps(),
		SchedulePaused:      e.schedulePaused.Load(),
	}
}

func (e *Engine) applyEffectiveBandwidthAndSchedule(settings store.AppSettings) ScheduleDecision {
	dec := EvaluateSchedule(time.Now(), settings.ScheduleEnabled, settings.ScheduleRules)
	e.schedulePaused.Store(dec.Paused)
	e.limiter.SetLimitKbps(MinPositiveKbps(settings.BandwidthLimitKbps, dec.BandwidthLimitKbps))
	return dec
}

func (e *Engine) accountMutex(accountID string) *sync.Mutex {
	e.mu.Lock()
	defer e.mu.Unlock()
	m, ok := e.accLocks[accountID]
	if !ok {
		m = &sync.Mutex{}
		e.accLocks[accountID] = m
	}
	return m
}

// WatcherStatus reports whether any fsnotify watcher degraded to periodic polling.
func (e *Engine) WatcherStatus() (bool, string) {
	e.mu.Lock()
	warn := e.watcherWarning
	e.mu.Unlock()
	return e.watcherDegraded.Load(), warn
}

// MoveToLocalTrash safely moves a local file to .tuxdrive/trash without permanent deletion.
func (e *Engine) MoveToLocalTrash(acc store.Account, relPath string) error {
	return e.moveToLocalTrash(acc, relPath)
}

// Start launches the periodic sync loop and local fsnotify watchers for all active accounts.
func (e *Engine) Start(ctx context.Context) {
	accounts, err := e.Store.ListAccounts()
	if err == nil {
		for _, acc := range accounts {
			if acc.Status == "syncing" {
				_ = e.Store.UpdateAccountStatus(acc.ID, "active", "")
				acc.Status = "active"
			}
			if acc.Status == "active" {
				e.StartWatcher(ctx, acc)
			}
		}
	}

	go func() {
		_, _ = e.Store.PruneActivity(30, 10000)
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _ = e.Store.PruneActivity(30, 10000)
			}
		}
	}()

	go func() {
		for {
			settings, _, err := e.Store.GetSettings()
			interval := 30 * time.Second
			paused := false
			if err == nil {
				if settings.SyncIntervalSeconds > 0 {
					interval = time.Duration(settings.SyncIntervalSeconds) * time.Second
				}
				dec := e.applyEffectiveBandwidthAndSchedule(settings)
				paused = dec.Paused
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(interval):
				if !paused {
					e.SyncAllActive(ctx)
				}
			}
		}
	}()
}

// SyncAllActive runs a sync cycle on every active account.
func (e *Engine) SyncAllActive(ctx context.Context) {
	accounts, err := e.Store.ListAccounts()
	if err != nil {
		return
	}
	for _, acc := range accounts {
		if acc.Status == "active" {
			_ = e.SyncAccount(ctx, acc.ID)
		}
	}
}

// EnsureAccountDirs creates the standard local root directory structure for an account.
func (e *Engine) EnsureAccountDirs(acc store.Account) error {
	dirs := []string{
		acc.LocalRootPath,
		filepath.Join(acc.LocalRootPath, SectionMyDrive),
		filepath.Join(acc.LocalRootPath, SectionSharedWithMe),
		filepath.Join(acc.LocalRootPath, SectionSharedDrives),
		filepath.Join(acc.LocalRootPath, InternalDir, InternalTrashDir),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func isInotifyLimitError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EMFILE) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no space left on device") || strings.Contains(msg, "too many open files")
}

func (e *Engine) markWatcherDegraded(accountID string, err error) {
	warnMsg := fmt.Sprintf("Limite de watches do inotify atingido (%v); usando polling periódico como fallback. Para aumentar: sudo sysctl -w fs.inotify.max_user_watches=524288", err)
	e.mu.Lock()
	alreadyDegraded := e.watcherDegraded.Swap(true)
	e.watcherWarning = warnMsg
	e.mu.Unlock()
	if !alreadyDegraded {
		e.logAndPublish(accountID, "sync_error", "warning", "", warnMsg, 0)
	}
}

func addWatcherDirsRecursive(w *fsnotify.Watcher, root string) error {
	return filepath.WalkDir(root, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || !d.IsDir() {
			return nil
		}
		if d.Name() == InternalDir {
			return filepath.SkipDir
		}
		if err := w.Add(p); err != nil {
			if isInotifyLimitError(err) {
				return err
			}
		}
		return nil
	})
}

// StartWatcher starts a recursive fsnotify watcher for an account's local root path.
func (e *Engine) StartWatcher(parentCtx context.Context, acc store.Account) {
	e.StopWatcher(acc.ID)
	if err := e.EnsureAccountDirs(acc); err != nil {
		return
	}

	w, err := fsnotify.NewWatcher()
	if err != nil {
		if isInotifyLimitError(err) {
			e.markWatcherDegraded(acc.ID, err)
		}
		return
	}

	// Add root and existing subdirectories (skipping .tuxdrive)
	if err := addWatcherDirsRecursive(w, acc.LocalRootPath); err != nil && isInotifyLimitError(err) {
		e.markWatcherDegraded(acc.ID, err)
		_ = w.Close()
		return
	}

	wCtx, cancel := context.WithCancel(parentCtx)
	e.mu.Lock()
	e.watchers[acc.ID] = cancel
	e.mu.Unlock()

	go func() {
		defer w.Close()
		var debounce *time.Timer
		trigger := func() {
			if debounce != nil {
				debounce.Stop()
			}
			debounce = time.AfterFunc(1200*time.Millisecond, func() {
				cur, err := e.Store.GetAccount(acc.ID)
				if err == nil && cur.Status == "active" {
					_ = e.SyncAccount(wCtx, acc.ID)
				}
			})
		}

		for {
			select {
			case <-wCtx.Done():
				if debounce != nil {
					debounce.Stop()
				}
				return
			case ev, ok := <-w.Events:
				if !ok {
					return
				}
				if strings.Contains(ev.Name, string(filepath.Separator)+InternalDir) ||
					strings.Contains(filepath.Base(ev.Name), ".tuxdrive.tmp.") {
					continue
				}
				if ev.Has(fsnotify.Create) {
					if info, err := os.Stat(ev.Name); err == nil && info.IsDir() {
						if addErr := addWatcherDirsRecursive(w, ev.Name); addErr != nil && isInotifyLimitError(addErr) {
							e.markWatcherDegraded(acc.ID, addErr)
							return
						}
					}
				}
				if ev.Has(fsnotify.Create) || ev.Has(fsnotify.Write) || ev.Has(fsnotify.Remove) || ev.Has(fsnotify.Rename) {
					trigger()
				}
			case wErr, ok := <-w.Errors:
				if !ok {
					return
				}
				if isInotifyLimitError(wErr) {
					e.markWatcherDegraded(acc.ID, wErr)
					return
				}
			}
		}
	}()
}

// StopWatcher stops the local watcher for accountID.
func (e *Engine) StopWatcher(accountID string) {
	e.mu.Lock()
	cancel, ok := e.watchers[accountID]
	if ok {
		delete(e.watchers, accountID)
	}
	e.mu.Unlock()
	if ok && cancel != nil {
		cancel()
	}
}

// ClientForAccount builds a drive.Client for either Google Drive or Local Simulator.
func (e *Engine) ClientForAccount(acc store.Account) (drive.Client, error) {
	if acc.Provider == "simulator" {
		if e.Simulator != nil {
			e.Simulator.EnsureAccount(acc.Email, acc.DisplayName)
		}
		baseURL := acc.APIBaseURL
		if baseURL == "" && e.Simulator != nil {
			baseURL = e.Simulator.BaseURL()
		}
		email := acc.Email
		return drive.NewHTTPClient(baseURL, func(ctx context.Context) (string, error) {
			return "sim_" + email, nil
		}), nil
	}

	return drive.NewHTTPClient(acc.APIBaseURL, func(ctx context.Context) (string, error) {
		cur, err := e.Store.GetAccount(acc.ID)
		if err != nil {
			return "", err
		}
		plain, err := e.Vault.Decrypt(cur.TokenCiphertext)
		if err != nil {
			return "", fmt.Errorf("decrypt token: %w", err)
		}
		var tok auth.Token
		if err := json.Unmarshal(plain, &tok); err != nil {
			return "", err
		}
		if !tok.IsExpired() {
			return tok.AccessToken, nil
		}
		settings, secretEnc, err := e.Store.GetSettings()
		if err != nil {
			return "", err
		}
		var customSecret string
		if secretEnc != "" {
			if b, err := e.Vault.Decrypt(secretEnc); err == nil {
				customSecret = strings.TrimSpace(string(b))
			}
		}
		clientID, clientSecret, _ := config.ResolveOAuthCredentials(settings.OAuthClientID, customSecret)
		refreshed, err := auth.RefreshToken(ctx, "", clientID, clientSecret, tok.RefreshToken)
		if err != nil {
			_ = e.Store.UpdateAccountStatus(cur.ID, "needs_reauth", err.Error())
			return "", err
		}
		raw, _ := json.Marshal(refreshed)
		enc, err := e.Vault.Encrypt(raw)
		if err == nil {
			_ = e.Store.UpdateAccountToken(cur.ID, enc)
		}
		return refreshed.AccessToken, nil
	}), nil
}

// DaemonState returns "idle" | "syncing" | "paused" | "attention_required".
func (e *Engine) DaemonState() string {
	accounts, err := e.Store.ListAccounts()
	if err != nil || len(accounts) == 0 {
		return "idle"
	}
	hasAttention := false
	hasSyncing := false
	allPaused := true
	for _, a := range accounts {
		if a.Status != "paused" {
			allPaused = false
		}
		if a.Status == "syncing" {
			hasSyncing = true
		}
		if a.Status == "error" || a.Status == "needs_reauth" || a.Status == "mass_delete_paused" || a.OpenConflictsCount > 0 {
			hasAttention = true
		}
	}
	if hasAttention {
		return "attention_required"
	}
	if hasSyncing {
		return "syncing"
	}
	if allPaused {
		return "paused"
	}
	return "idle"
}

func (e *Engine) notifyIfEnabled(title, body, urgency string) {
	settings, _, err := e.Store.GetSettings()
	if err == nil && settings.DesktopNotifications {
		desktop.Notify(title, body, urgency)
	}
}

func (e *Engine) logAndPublish(accID, action, severity, itemPath, msg string, bytesTransferred int64) {
	_, _ = e.Store.AddActivity(store.ActivityEntry{
		AccountID:        accID,
		Action:           action,
		Severity:         severity,
		ItemPath:         itemPath,
		Message:          msg,
		BytesTransferred: bytesTransferred,
	})
	e.Events.Publish(Event{
		Type:        "activity_added",
		AccountID:   accID,
		DaemonState: e.DaemonState(),
		ItemPath:    itemPath,
		Message:     msg,
	})
}

// ListRemoteTree implements GET /api/v1/accounts/{accountId}/tree.
func (e *Engine) ListRemoteTree(ctx context.Context, accountID, section, parentID string) ([]TreeItem, error) {
	acc, err := e.Store.GetAccount(accountID)
	if err != nil {
		return nil, err
	}
	client, err := e.ClientForAccount(acc)
	if err != nil {
		return nil, err
	}

	rules, _ := e.Store.ListSelectiveSyncRules(accountID)
	ruleByFolder := make(map[string]bool)
	for _, r := range rules {
		ruleByFolder[r.DriveFolderID] = r.Enabled
	}

	items, _ := e.Store.ListSyncItems(accountID)
	itemByDriveID := make(map[string]store.SyncItem)
	for _, it := range items {
		itemByDriveID[it.DriveFileID] = it
	}

	if section == "" {
		section = "my_drive"
	}
	if parentID == "" {
		parentID = "root"
	}

	var out []TreeItem
	if section == "shared_drives" && parentID == "root" {
		drives, err := client.ListSharedDrives(ctx)
		if err != nil {
			return nil, err
		}
		for _, d := range drives {
			sel := true
			if v, ok := ruleByFolder[d.ID]; ok {
				sel = v
			}
			state := "untracked"
			localRel := filepath.ToSlash(filepath.Join(SectionSharedDrives, drive.SanitizeName(d.Name)))
			if si, ok := itemByDriveID[d.ID]; ok {
				state = si.SyncState
				localRel = si.LocalRelPath
			}
			out = append(out, TreeItem{
				DriveFileID:  d.ID,
				ParentID:     "root",
				Name:         d.Name,
				MimeType:     drive.MimeFolder,
				IsFolder:     true,
				Selected:     sel,
				SyncState:    state,
				LocalRelPath: localRel,
			})
		}
		return out, nil
	}

	var query string
	switch section {
	case "shared_with_me":
		if parentID == "root" {
			query = "sharedWithMe = true and trashed = false"
		} else {
			query = fmt.Sprintf("'%s' in parents and trashed = false", parentID)
		}
	default:
		query = fmt.Sprintf("'%s' in parents and trashed = false", parentID)
	}

	files, err := client.ListFiles(ctx, query, 200)
	if err != nil {
		return nil, err
	}

	for _, f := range files {
		sel := true
		if v, ok := ruleByFolder[f.ID]; ok {
			sel = v
		}
		state := "untracked"
		localRel := ""
		if si, ok := itemByDriveID[f.ID]; ok {
			state = si.SyncState
			localRel = si.LocalRelPath
		}
		pID := parentID
		if len(f.Parents) > 0 {
			pID = f.Parents[0]
		}
		out = append(out, TreeItem{
			DriveFileID:  f.ID,
			ParentID:     pID,
			Name:         f.Name,
			MimeType:     f.MimeType,
			IsFolder:     f.MimeType == drive.MimeFolder,
			IsGoogleDoc:  drive.IsGoogleNativeDoc(f.MimeType),
			SizeBytes:    f.Size,
			ModifiedTime: f.ModifiedTime,
			WebViewLink:  f.WebViewLink,
			Selected:     sel,
			SyncState:    state,
			LocalRelPath: localRel,
		})
	}
	if out == nil {
		out = []TreeItem{}
	}
	return out, nil
}

// ApplySelectiveSync updates selective_sync_rules and optionally moves unselected local copies to .tuxdrive/trash/.
func (e *Engine) ApplySelectiveSync(ctx context.Context, accountID string, rules []store.SelectiveSyncRule, removeUnselectedLocalCopies bool) ([]store.SelectiveSyncRule, error) {
	acc, err := e.Store.GetAccount(accountID)
	if err != nil {
		return nil, err
	}
	for i := range rules {
		rules[i].AccountID = accountID
		if err := e.Store.UpsertSelectiveSyncRule(rules[i]); err != nil {
			return nil, err
		}
		if !rules[i].Enabled && removeUnselectedLocalCopies {
			items, _ := e.Store.ListSyncItems(accountID)
			prefix := strings.Trim(filepath.ToSlash(rules[i].RemotePath), "/")
			for _, it := range items {
				if it.DriveFileID == rules[i].DriveFolderID || (prefix != "" && (it.LocalRelPath == prefix || strings.HasPrefix(it.LocalRelPath, prefix+"/"))) {
					if !it.IsFolder {
						_ = e.moveToLocalTrash(acc, it.LocalRelPath)
					}
					_ = e.Store.DeleteSyncItem(accountID, it.DriveFileID)
				}
			}
			if prefix != "" {
				if abs, err := ignore.SafeJoin(acc.LocalRootPath, prefix); err == nil {
					_ = os.RemoveAll(abs)
				}
			}
		}
	}
	return e.Store.ListSelectiveSyncRules(accountID)
}

// ResolveConflict resolves an open conflict with "keep_both", "keep_local", or "keep_remote".
func (e *Engine) ResolveConflict(ctx context.Context, conflictID, resolution string) (store.Conflict, error) {
	c, err := e.Store.GetConflict(conflictID)
	if err != nil {
		return store.Conflict{}, err
	}
	if c.Status == "resolved" {
		return c, nil
	}
	acc, err := e.Store.GetAccount(c.AccountID)
	if err != nil {
		return store.Conflict{}, err
	}

	m := e.accountMutex(acc.ID)
	m.Lock()
	defer m.Unlock()

	switch resolution {
	case "keep_both":
		// Mark resolved; conflictRelPath will be uploaded as an independent file on next sync.
		if err := e.Store.UpdateSyncItemState(acc.ID, c.DriveFileID, "synced", ""); err != nil {
			_ = err
		}
	case "keep_remote":
		// Keep original_rel_path (remote), trash conflict_rel_path.
		if c.ConflictRelPath != "" && c.ConflictRelPath != c.OriginalRelPath {
			_ = e.moveToLocalTrash(acc, c.ConflictRelPath)
		}
		_ = e.Store.UpdateSyncItemState(acc.ID, c.DriveFileID, "synced", "")
	case "keep_local":
		// Promote conflictRelPath over originalRelPath and upload to Drive.
		origAbs, err1 := ignore.SafeJoin(acc.LocalRootPath, c.OriginalRelPath)
		confAbs, err2 := ignore.SafeJoin(acc.LocalRootPath, c.ConflictRelPath)
		if err1 != nil || err2 != nil {
			return store.Conflict{}, errors.New("invalid conflict path")
		}
		if _, err := os.Stat(origAbs); err == nil && confAbs != origAbs {
			_ = e.moveToLocalTrash(acc, c.OriginalRelPath)
		}
		if confAbs != origAbs {
			if err := os.Rename(confAbs, origAbs); err != nil {
				return store.Conflict{}, fmt.Errorf("promote local conflict copy: %w", err)
			}
		}
		client, err := e.ClientForAccount(acc)
		if err != nil {
			return store.Conflict{}, err
		}
		f, err := os.Open(origAbs)
		if err != nil {
			return store.Conflict{}, err
		}
		md5Hex, size, mtimeNs, _ := fileDigest(origAbs)
		updated, upErr := client.UpdateFileContent(ctx, c.DriveFileID, "", f)
		_ = f.Close()
		if upErr != nil {
			return store.Conflict{}, upErr
		}
		if si, err := e.Store.GetSyncItemByDriveID(acc.ID, c.DriveFileID); err == nil {
			si.BaselineMD5 = md5Hex
			si.BaselineLocalSize = size
			si.BaselineLocalMtimeNs = mtimeNs
			si.BaselineRemoteVersion = updated.Version
			si.BaselineRemoteMtime = updated.ModifiedTime
			si.SyncState = "synced"
			si.ErrorMessage = ""
			_ = e.Store.UpsertSyncItem(si)
		}
	default:
		return store.Conflict{}, fmt.Errorf("invalid resolution %q", resolution)
	}

	if err := e.Store.ResolveConflict(c.ID, resolution); err != nil {
		return store.Conflict{}, err
	}
	e.logAndPublish(acc.ID, "conflict_resolved", "success", c.OriginalRelPath, fmt.Sprintf("Conflito resolvido (%s)", resolution), 0)
	e.Events.Publish(Event{
		Type:        "conflict_resolved",
		AccountID:   acc.ID,
		DaemonState: e.DaemonState(),
		ItemPath:    c.OriginalRelPath,
		Message:     "Conflito resolvido",
	})
	return e.Store.GetConflict(c.ID)
}

// ResolveAllConflicts resolves all open conflicts (optionally filtered by accountID).
func (e *Engine) ResolveAllConflicts(ctx context.Context, accountID, resolution string) (int, error) {
	open, err := e.Store.ListConflicts("open", accountID)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, c := range open {
		if _, err := e.ResolveConflict(ctx, c.ID, resolution); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// ApproveDeletions handles mass_delete_paused recovery: approve_remote_trash or restore_from_remote.
func (e *Engine) ApproveDeletions(ctx context.Context, accountID, action string) (store.Account, error) {
	acc, err := e.Store.GetAccount(accountID)
	if err != nil {
		return store.Account{}, err
	}
	m := e.accountMutex(acc.ID)
	m.Lock()
	defer m.Unlock()

	client, err := e.ClientForAccount(acc)
	if err != nil {
		return store.Account{}, err
	}

	items, err := e.Store.ListSyncItems(accountID)
	if err != nil {
		return store.Account{}, err
	}

	for _, it := range items {
		if it.SyncState != "pending_delete_approval" {
			continue
		}
		switch action {
		case "approve_remote_trash":
			if err := client.TrashFile(ctx, it.DriveFileID); err != nil {
				return store.Account{}, err
			}
			_ = e.Store.DeleteSyncItem(accountID, it.DriveFileID)
			e.logAndPublish(accountID, "delete_remote_trash", "warning", it.LocalRelPath, "Exclusão em massa aprovada: movido para Lixeira do Drive", 0)
		case "restore_from_remote":
			if it.IsFolder {
				if abs, err := ignore.SafeJoin(acc.LocalRootPath, it.LocalRelPath); err == nil {
					_ = os.MkdirAll(abs, 0o755)
				}
				_ = e.Store.UpdateSyncItemState(accountID, it.DriveFileID, "synced", "")
			} else {
				meta, err := client.GetFileMeta(ctx, it.DriveFileID)
				if err != nil {
					return store.Account{}, err
				}
				if err := e.downloadItemToLocal(ctx, client, acc, meta, it.LocalRelPath, it.Section, it.SharedDriveID, it.ParentDriveID); err != nil {
					return store.Account{}, err
				}
			}
		default:
			return store.Account{}, fmt.Errorf("invalid action %q", action)
		}
	}

	_ = e.Store.UpdateAccountStatus(accountID, "active", "")
	e.StartWatcher(context.Background(), acc)
	e.Events.Publish(Event{
		Type:        "account_updated",
		AccountID:   accountID,
		DaemonState: e.DaemonState(),
		Message:     "Conta retomada após aprovação de exclusões",
	})
	return e.Store.GetAccount(accountID)
}

// DisconnectAccount removes the account from DB and optionally deletes local files.
func (e *Engine) DisconnectAccount(accountID string, deleteLocalFiles bool) error {
	acc, err := e.Store.GetAccount(accountID)
	if err != nil {
		return err
	}
	e.StopWatcher(accountID)
	if err := e.Store.DeleteAccount(accountID); err != nil {
		return err
	}
	if deleteLocalFiles && acc.LocalRootPath != "" {
		_ = os.RemoveAll(acc.LocalRootPath)
	}
	e.Events.Publish(Event{
		Type:        "account_updated",
		AccountID:   accountID,
		DaemonState: e.DaemonState(),
		Message:     "Conta desconectada",
	})
	return nil
}

// RelocateError carries a structured API error code for RelocateAccount.
type RelocateError struct {
	Code    string
	Message string
}

func (e *RelocateError) Error() string {
	return e.Message
}

var criticalSystemDirs = map[string]bool{
	"/": true, "/home": true, "/root": true, "/etc": true, "/usr": true,
	"/var": true, "/bin": true, "/sbin": true, "/lib": true, "/lib64": true,
	"/opt": true, "/proc": true, "/sys": true, "/dev": true, "/run": true, "/tmp": true,
}

func pathsOverlap(a, b string) bool {
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if ca == cb {
		return true
	}
	sep := string(filepath.Separator)
	return strings.HasPrefix(ca+sep, cb+sep) || strings.HasPrefix(cb+sep, ca+sep)
}

// RelocateAccount safely changes an account's local_root_path using "move" or "fresh" mode.
func (e *Engine) RelocateAccount(ctx context.Context, accountID, rawNewPath, mode string, forbiddenDirs ...string) (store.Account, string, error) {
	if mode == "" {
		mode = "move"
	}
	if mode != "move" && mode != "fresh" {
		return store.Account{}, "", &RelocateError{Code: "INVALID_MODE", Message: "Modo inválido: use 'move' ou 'fresh'."}
	}

	newRoot := config.ExpandPath(rawNewPath)
	if newRoot == "" || criticalSystemDirs[newRoot] {
		return store.Account{}, "", &RelocateError{Code: "INVALID_PATH", Message: "Caminho inválido ou diretório crítico do sistema."}
	}
	for _, fd := range forbiddenDirs {
		fdClean := config.ExpandPath(fd)
		if fdClean != "" && pathsOverlap(newRoot, fdClean) {
			return store.Account{}, "", &RelocateError{Code: "INVALID_PATH", Message: "O caminho não pode coincidir com o diretório de configuração/dados do TuxDrive."}
		}
	}

	e.StopWatcher(accountID)
	m := e.accountMutex(accountID)
	m.Lock()
	defer m.Unlock()

	acc, err := e.Store.GetAccount(accountID)
	if err != nil {
		return store.Account{}, "", err
	}
	oldRoot := filepath.Clean(acc.LocalRootPath)

	if newRoot == oldRoot {
		if acc.Status == "active" {
			e.StartWatcher(context.Background(), acc)
		}
		return store.Account{}, "", &RelocateError{Code: "SAME_PATH", Message: "A conta já utiliza este diretório local."}
	}
	if pathsOverlap(newRoot, oldRoot) {
		if acc.Status == "active" {
			e.StartWatcher(context.Background(), acc)
		}
		return store.Account{}, "", &RelocateError{Code: "INVALID_PATH", Message: "A nova pasta não pode ficar dentro da pasta atual nem conter a pasta atual."}
	}

	allAccs, err := e.Store.ListAccounts()
	if err != nil {
		return store.Account{}, "", err
	}
	for _, other := range allAccs {
		if other.ID == acc.ID {
			continue
		}
		if pathsOverlap(newRoot, other.LocalRootPath) {
			if acc.Status == "active" {
				e.StartWatcher(context.Background(), acc)
			}
			return store.Account{}, "", &RelocateError{Code: "PATH_CONFLICT", Message: "Este diretório conflita com a pasta local de outra conta conectada."}
		}
	}

	if info, statErr := os.Stat(newRoot); statErr == nil {
		if !info.IsDir() {
			return store.Account{}, "", &RelocateError{Code: "INVALID_PATH", Message: "O destino existe e não é um diretório."}
		}
		entries, readErr := os.ReadDir(newRoot)
		if readErr != nil {
			return store.Account{}, "", readErr
		}
		if len(entries) > 0 {
			if acc.Status == "active" {
				e.StartWatcher(context.Background(), acc)
			}
			return store.Account{}, "", &RelocateError{Code: "DESTINATION_NOT_EMPTY", Message: "A nova pasta já existe e contém arquivos. Escolha um caminho novo ou uma pasta vazia."}
		}
	}

	switch mode {
	case "move":
		if err := os.MkdirAll(filepath.Dir(newRoot), 0o755); err != nil {
			return store.Account{}, "", err
		}
		removedOld := false
		if _, err := os.Stat(oldRoot); err == nil {
			_ = os.Remove(newRoot) // remove empty destination dir if present before Rename
			if renErr := os.Rename(oldRoot, newRoot); renErr != nil {
				if copyErr := copyDirPreserving(oldRoot, newRoot); copyErr != nil {
					_ = os.RemoveAll(newRoot)
					if acc.Status == "active" {
						e.StartWatcher(context.Background(), acc)
					}
					return store.Account{}, "", fmt.Errorf("falha ao mover pasta local: %w", copyErr)
				}
				removedOld = false
			} else {
				removedOld = true
			}
		}
		if err := e.Store.UpdateAccountLocalRootPath(acc.ID, newRoot); err != nil {
			return store.Account{}, "", err
		}
		if !removedOld {
			if _, err := os.Stat(oldRoot); err == nil {
				_ = os.RemoveAll(oldRoot)
			}
		}
		updated, err := e.Store.GetAccount(acc.ID)
		if err != nil {
			return store.Account{}, "", err
		}
		if err := e.EnsureAccountDirs(updated); err != nil {
			return store.Account{}, "", err
		}

	case "fresh":
		if err := os.MkdirAll(newRoot, 0o755); err != nil {
			return store.Account{}, "", err
		}
		oldIgnore := filepath.Join(oldRoot, ".driveignore")
		if b, err := os.ReadFile(oldIgnore); err == nil {
			_ = os.WriteFile(filepath.Join(newRoot, ".driveignore"), b, 0o644)
		}
		if err := e.Store.ResetAccountBaselineForFreshRelocate(acc.ID); err != nil {
			return store.Account{}, "", err
		}
		if err := e.Store.UpdateAccountLocalRootPath(acc.ID, newRoot); err != nil {
			return store.Account{}, "", err
		}
		updated, err := e.Store.GetAccount(acc.ID)
		if err != nil {
			return store.Account{}, "", err
		}
		if err := e.EnsureAccountDirs(updated); err != nil {
			return store.Account{}, "", err
		}
	}

	updated, err := e.Store.GetAccount(acc.ID)
	if err != nil {
		return store.Account{}, "", err
	}
	e.logAndPublish(acc.ID, "account_resumed", "success", newRoot, fmt.Sprintf("Diretório local alterado de %s para %s (%s)", oldRoot, newRoot, mode), 0)
	if updated.Status == "active" {
		e.StartWatcher(context.Background(), updated)
		if mode == "fresh" {
			go func() {
				_ = e.SyncAccount(context.Background(), updated.ID)
			}()
		}
	}
	e.Events.Publish(Event{
		Type:        "account_updated",
		AccountID:   updated.ID,
		DaemonState: e.DaemonState(),
		ItemPath:    newRoot,
		Message:     "Diretório local atualizado",
	})
	return updated, oldRoot, nil
}

func copyDirPreserving(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		if d.Type()&os.ModeSymlink != 0 {
			linkTarget, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(linkTarget, target)
		}
		return copyFilePreserving(p, target, info.Mode().Perm(), info.ModTime())
	})
}

func copyFilePreserving(src, dst string, mode os.FileMode, mtime time.Time) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(dst, mtime, mtime)
}

func (e *Engine) moveToLocalTrash(acc store.Account, relPath string) error {
	abs, err := ignore.SafeJoin(acc.LocalRootPath, relPath)
	if err != nil {
		return err
	}
	if _, err := os.Stat(abs); os.IsNotExist(err) {
		return nil
	}
	trashDir := filepath.Join(acc.LocalRootPath, InternalDir, InternalTrashDir)
	_ = os.MkdirAll(trashDir, 0o755)
	ts := time.Now().Format("20060102-150405")
	dst := filepath.Join(trashDir, fmt.Sprintf("%s_%s_%s", ts, uuid.NewString()[:6], filepath.Base(abs)))
	return os.Rename(abs, dst)
}

func fileDigest(absPath string) (md5Hex string, size int64, mtimeNs int64, err error) {
	info, err := os.Stat(absPath)
	if err != nil {
		return "", 0, 0, err
	}
	f, err := os.Open(absPath)
	if err != nil {
		return "", 0, 0, err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", 0, 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), info.Size(), info.ModTime().UnixNano(), nil
}

// DiskCheckResult describes available disk space at a target directory compared to Drive usage.
type DiskCheckResult struct {
	ResolvedPath       string `json:"resolvedPath"`
	CheckedPath        string `json:"checkedPath"`
	FreeBytes          int64  `json:"freeBytes"`
	TotalBytes         int64  `json:"totalBytes"`
	UsedBytes          int64  `json:"usedBytes"`
	DriveRequiredBytes int64  `json:"driveRequiredBytes"`
	Sufficient         bool   `json:"sufficient"`
	Status             string `json:"status"`
	Message            string `json:"message"`
}

// RefreshAccountQuota fetches the latest storage quota from Google Drive (or Simulator) and persists it.
func (e *Engine) RefreshAccountQuota(ctx context.Context, accountID string) (store.Account, error) {
	acc, err := e.Store.GetAccount(accountID)
	if err != nil {
		return store.Account{}, err
	}
	client, err := e.ClientForAccount(acc)
	if err != nil {
		return store.Account{}, err
	}
	about, err := client.About(ctx)
	if err != nil {
		return store.Account{}, err
	}
	if err := e.Store.UpdateAccountQuota(acc.ID, about.QuotaUsedBytes, about.QuotaTotalBytes); err != nil {
		return store.Account{}, err
	}
	updated, err := e.Store.GetAccount(acc.ID)
	if err != nil {
		return store.Account{}, err
	}
	e.Events.Publish(Event{
		Type:        "account_updated",
		AccountID:   updated.ID,
		DaemonState: e.DaemonState(),
	})
	return updated, nil
}

// CheckDiskSpace checks available filesystem space for rawPath (walking up to the nearest existing parent).
func CheckDiskSpace(rawPath string, driveRequiredBytes int64) (DiskCheckResult, error) {
	resolved := config.ExpandPath(rawPath)
	if resolved == "" {
		return DiskCheckResult{}, fmt.Errorf("caminho vazio")
	}
	if driveRequiredBytes < 0 {
		driveRequiredBytes = 0
	}

	checked := resolved
	for {
		info, err := os.Stat(checked)
		if err == nil && info.IsDir() {
			break
		}
		if err == nil && !info.IsDir() {
			checked = filepath.Dir(checked)
			break
		}
		parent := filepath.Dir(checked)
		if parent == checked {
			break
		}
		checked = parent
	}

	var st syscall.Statfs_t
	if err := syscall.Statfs(checked, &st); err != nil {
		return DiskCheckResult{}, err
	}
	bsize := int64(st.Bsize)
	if bsize <= 0 {
		bsize = 4096
	}
	freeBytes := int64(st.Bavail) * bsize
	totalBytes := int64(st.Blocks) * bsize
	if freeBytes < 0 {
		freeBytes = 0
	}
	if totalBytes < 0 {
		totalBytes = 0
	}
	usedBytes := totalBytes - freeBytes
	if usedBytes < 0 {
		usedBytes = 0
	}

	sufficient := true
	status := "ok"
	message := "Espaço disponível suficiente no disco selecionado."

	if driveRequiredBytes > 0 {
		if freeBytes < driveRequiredBytes {
			sufficient = false
			status = "insufficient"
			message = fmt.Sprintf("Espaço livre insuficiente no disco (%s livres para cerca de %s no Google Drive).",
				formatBytesHuman(freeBytes), formatBytesHuman(driveRequiredBytes))
		} else if freeBytes-driveRequiredBytes < 5*1024*1024*1024 && freeBytes < driveRequiredBytes*11/10 {
			sufficient = true
			status = "tight"
			message = "Espaço suficiente, mas a margem livre ficará apertada após o download."
		}
	} else {
		if freeBytes < 1024*1024*1024 {
			sufficient = true
			status = "tight"
			message = "Menos de 1 GB livre neste diretório."
		} else {
			message = "Espaço local verificado."
		}
	}

	return DiskCheckResult{
		ResolvedPath:       resolved,
		CheckedPath:        checked,
		FreeBytes:          freeBytes,
		TotalBytes:         totalBytes,
		UsedBytes:          usedBytes,
		DriveRequiredBytes: driveRequiredBytes,
		Sufficient:         sufficient,
		Status:             status,
		Message:            message,
	}, nil
}

func formatBytesHuman(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	suffixes := []string{"KB", "MB", "GB", "TB", "PB"}
	if exp >= len(suffixes) {
		exp = len(suffixes) - 1
	}
	return fmt.Sprintf("%.1f %s", float64(b)/float64(div), suffixes[exp])
}
