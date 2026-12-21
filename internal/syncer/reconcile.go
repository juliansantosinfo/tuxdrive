package syncer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/tuxdrive/tuxdrive/internal/drive"
	"github.com/tuxdrive/tuxdrive/internal/ignore"
	"github.com/tuxdrive/tuxdrive/internal/store"
)

type remoteNode struct {
	file          drive.DriveFile
	section       string
	sharedDriveID string
	parentID      string
	localRelPath  string
	isFolder      bool
	isGoogleDoc   bool
}

type localFileInfo struct {
	relPath  string
	absPath  string
	isDir    bool
	size     int64
	mtimeNs  int64
	md5Hex   string
}

// SyncAccount runs a complete 3-way bidirectional sync cycle for accountID.
func (e *Engine) SyncAccount(ctx context.Context, accountID string) (retErr error) {
	syncStart := time.Now()
	defer func() {
		e.lastSyncDurationNs.Store(time.Since(syncStart).Nanoseconds())
		if retErr != nil {
			e.syncCyclesError.Add(1)
		} else {
			e.syncCyclesSuccess.Add(1)
		}
	}()

	acc, err := e.Store.GetAccount(accountID)
	if err != nil {
		return err
	}
	if acc.Status == "paused" || acc.Status == "mass_delete_paused" || acc.Status == "needs_reauth" {
		return nil
	}

	m := e.accountMutex(accountID)
	m.Lock()
	defer m.Unlock()

	// Reload account inside lock
	acc, err = e.Store.GetAccount(accountID)
	if err != nil {
		return err
	}
	if acc.Status == "paused" || acc.Status == "mass_delete_paused" || acc.Status == "needs_reauth" {
		return nil
	}

	if err := e.EnsureAccountDirs(acc); err != nil {
		_ = e.Store.UpdateAccountStatus(acc.ID, "error", err.Error())
		return err
	}

	_ = e.Store.UpdateAccountStatus(acc.ID, "syncing", "")
	defer func() {
		if r := recover(); r != nil {
			_ = e.Store.UpdateAccountStatus(acc.ID, "error", fmt.Sprintf("panic na sincronização: %v", r))
			panic(r)
		}
		if latest, gErr := e.Store.GetAccount(acc.ID); gErr == nil && latest.Status == "syncing" {
			_ = e.Store.UpdateAccountStatus(acc.ID, "active", "")
		}
	}()
	e.Events.Publish(Event{
		Type:        "sync_progress",
		AccountID:   acc.ID,
		DaemonState: "syncing",
		Message:     "Iniciando sincronização de " + acc.Email,
	})

	client, err := e.ClientForAccount(acc)
	if err != nil {
		status := "error"
		if drive.IsAuthOrScopeError(err) {
			status = "needs_reauth"
		}
		_ = e.Store.UpdateAccountStatus(acc.ID, status, err.Error())
		return err
	}

	// Fetch real quota immediately (non-fatal) so large accounts show usage before sync finishes.
	if about, aboutErr := client.About(ctx); aboutErr == nil {
		if qErr := e.Store.UpdateAccountQuota(acc.ID, about.QuotaUsedBytes, about.QuotaTotalBytes); qErr == nil {
			if updatedAcc, getErr := e.Store.GetAccount(acc.ID); getErr == nil {
				acc = updatedAcc
				e.Events.Publish(Event{
					Type:        "account_updated",
					AccountID:   updatedAcc.ID,
					DaemonState: e.DaemonState(),
				})
			}
		}
	}

	settings, _, err := e.Store.GetSettings()
	if err != nil {
		_ = e.Store.UpdateAccountStatus(acc.ID, "error", err.Error())
		return err
	}
	e.applyEffectiveBandwidthAndSchedule(settings)
	workers := clampWorkers(settings.MaxConcurrentTransfers)

	matcher := ignore.LoadAccountMatcher(settings.GlobalIgnorePatterns, acc.LocalRootPath)

	// 1. Load baseline items first so we can use incremental Changes API when possible
	baselineItems, err := e.Store.ListSyncItems(acc.ID)
	if err != nil {
		_ = e.Store.UpdateAccountStatus(acc.ID, "error", err.Error())
		return err
	}

	remoteNodes, nextChangeToken, _, err := e.resolveRemoteNodesIncremental(ctx, client, acc, matcher, baselineItems)
	if err != nil {
		status := "error"
		if drive.IsAuthOrScopeError(err) {
			status = "needs_reauth"
		}
		_ = e.Store.UpdateAccountStatus(acc.ID, status, err.Error())
		e.logAndPublish(acc.ID, "sync_error", "error", "", "Erro ao listar Drive: "+err.Error(), 0)
		return err
	}

	// 2. Index baseline items and open conflicts before scanning local filesystem
	baselineByDriveID := make(map[string]store.SyncItem, len(baselineItems))
	baselineByRelPath := make(map[string]store.SyncItem, len(baselineItems))
	for _, it := range baselineItems {
		baselineByDriveID[it.DriveFileID] = it
		baselineByRelPath[it.LocalRelPath] = it
	}

	// 3. Scan local filesystem (reusing baseline MD5 when size+mtimeNs match)
	localMap, err := scanLocalTree(acc.LocalRootPath, matcher, baselineByRelPath)
	if err != nil {
		_ = e.Store.UpdateAccountStatus(acc.ID, "error", err.Error())
		return err
	}

	openConflicts, _ := e.Store.ListConflicts("open", acc.ID)
	openConflictPaths := make(map[string]bool)
	for _, c := range openConflicts {
		openConflictPaths[c.ConflictRelPath] = true
		openConflictPaths[c.OriginalRelPath] = true
	}

	var localDeletions []store.SyncItem
	totalTrackedFiles := 0
	for _, it := range baselineItems {
		if !it.IsFolder {
			totalTrackedFiles++
		}
	}

	// 4. Reconcile existing baseline items (independent file transfers run via worker pool)
	var transferTasks []func()
	for _, it := range baselineItems {
		if it.SyncState == "pending_delete_approval" {
			continue
		}
		rn, remoteExists := remoteNodes[it.DriveFileID]
		lf, localExists := localMap[it.LocalRelPath]

		if remoteExists && !rn.file.Trashed && localExists {
			if it.IsFolder {
				continue
			}
			localChanged := lf.md5Hex != it.BaselineMD5
			remoteChanged := rn.file.Version != it.BaselineRemoteVersion ||
				(rn.file.MD5Checksum != "" && rn.file.MD5Checksum != it.BaselineMD5)

			if !localChanged && !remoteChanged {
				continue
			}
			if localChanged && !remoteChanged {
				if it.IsGoogleDoc {
					// Google Docs shortcuts/exports are read-only locally unless user converts; keep remote authoritative or skip upload
					continue
				}
				itemCopy := it
				lfCopy := lf
				transferTasks = append(transferTasks, func() {
					if err := e.uploadExistingFile(ctx, client, acc, itemCopy, lfCopy); err != nil {
						e.logAndPublish(acc.ID, "sync_error", "error", itemCopy.LocalRelPath, "Erro no upload: "+err.Error(), 0)
					}
				})
				continue
			}
			if !localChanged && remoteChanged {
				itemCopy := it
				fileCopy := rn.file
				transferTasks = append(transferTasks, func() {
					if err := e.downloadItemToLocal(ctx, client, acc, fileCopy, itemCopy.LocalRelPath, itemCopy.Section, itemCopy.SharedDriveID, itemCopy.ParentDriveID); err != nil {
						e.logAndPublish(acc.ID, "sync_error", "error", itemCopy.LocalRelPath, "Erro no download: "+err.Error(), 0)
					}
				})
				continue
			}
			// Both changed: check if content is actually identical
			if rn.file.MD5Checksum != "" && lf.md5Hex == rn.file.MD5Checksum {
				it.BaselineMD5 = lf.md5Hex
				it.BaselineLocalSize = lf.size
				it.BaselineLocalMtimeNs = lf.mtimeNs
				it.BaselineRemoteVersion = rn.file.Version
				it.BaselineRemoteMtime = rn.file.ModifiedTime
				_ = e.Store.UpsertSyncItem(it)
				continue
			}
			// Real conflict! Keep Both policy
			if err := e.handleConcurrentConflict(ctx, client, acc, it, lf, rn.file); err != nil {
				e.logAndPublish(acc.ID, "sync_error", "error", it.LocalRelPath, "Erro ao tratar conflito: "+err.Error(), 0)
			}
			continue
		}

		if (!remoteExists || rn.file.Trashed) && localExists {
			if it.IsFolder {
				// Remove empty synced folder or keep if has local files
				_ = e.Store.DeleteSyncItem(acc.ID, it.DriveFileID)
				continue
			}
			localChanged := lf.md5Hex != it.BaselineMD5
			if localChanged {
				// Remote deleted while local modified -> preserve local and open conflict
				cfl := store.Conflict{
					ID:               "cfl_" + uuid.NewString()[:8],
					AccountID:        acc.ID,
					DriveFileID:      it.DriveFileID,
					OriginalRelPath:  it.LocalRelPath,
					ConflictRelPath:  it.LocalRelPath,
					Reason:           "remote_deleted_local_modified",
					LocalSizeBytes:   lf.size,
					RemoteSizeBytes:  0,
					LocalModifiedAt:  time.Unix(0, lf.mtimeNs).UTC().Format(time.RFC3339),
					RemoteModifiedAt: time.Now().UTC().Format(time.RFC3339),
					Status:           "open",
				}
				_ = e.Store.CreateConflict(cfl)
				_ = e.Store.UpdateSyncItemState(acc.ID, it.DriveFileID, "conflict", "Remoto excluído com edição local")
				e.logAndPublish(acc.ID, "conflict_detected", "warning", it.LocalRelPath, "Arquivo excluído na nuvem mas editado localmente", 0)
				e.notifyIfEnabled("TuxDrive: Conflito detectado", it.LocalRelPath+" foi editado localmente e removido na nuvem.", "normal")
			} else {
				_ = e.moveToLocalTrash(acc, it.LocalRelPath)
				_ = e.Store.DeleteSyncItem(acc.ID, it.DriveFileID)
				e.logAndPublish(acc.ID, "delete_local_trash", "info", it.LocalRelPath, "Movido para lixeira local (.tuxdrive/trash) após exclusão remota", 0)
			}
			continue
		}

		if remoteExists && !rn.file.Trashed && !localExists {
			if it.IsFolder {
				localDeletions = append(localDeletions, it)
			} else {
				localDeletions = append(localDeletions, it)
			}
			continue
		}

		if (!remoteExists || rn.file.Trashed) && !localExists {
			_ = e.Store.DeleteSyncItem(acc.ID, it.DriveFileID)
		}
	}

	runWorkerPool(ctx, workers, transferTasks, func(fn func()) { fn() })

	// 5. Process local deletions with Mass-Delete Circuit Breaker
	if len(localDeletions) > 0 {
		threshold := settings.MassDeleteThreshold
		if threshold <= 0 {
			threshold = 25
		}
		fileDelCount := 0
		for _, d := range localDeletions {
			if !d.IsFolder {
				fileDelCount++
			}
		}
		tripped := fileDelCount >= threshold || (totalTrackedFiles >= 10 && fileDelCount*2 >= totalTrackedFiles)
		if tripped {
			for _, d := range localDeletions {
				_ = e.Store.UpdateSyncItemState(acc.ID, d.DriveFileID, "pending_delete_approval", "Aguardando aprovação de exclusão em massa")
			}
			msg := fmt.Sprintf("Disjuntor acionado: %d exclusões locais bloqueadas para revisão", fileDelCount)
			_ = e.Store.UpdateAccountStatus(acc.ID, "mass_delete_paused", msg)
			e.logAndPublish(acc.ID, "mass_delete_blocked", "warning", "", msg, 0)
			e.notifyIfEnabled("TuxDrive: Exclusão em massa bloqueada", msg, "critical")
			e.Events.Publish(Event{
				Type:        "account_updated",
				AccountID:   acc.ID,
				DaemonState: e.DaemonState(),
				Message:     msg,
			})
			return nil
		}

		for _, d := range localDeletions {
			if err := client.TrashFile(ctx, d.DriveFileID); err != nil {
				e.logAndPublish(acc.ID, "sync_error", "error", d.LocalRelPath, "Erro ao enviar para lixeira remota: "+err.Error(), 0)
				continue
			}
			_ = e.Store.DeleteSyncItem(acc.ID, d.DriveFileID)
			e.logAndPublish(acc.ID, "delete_remote_trash", "info", d.LocalRelPath, "Enviado para a Lixeira do Google Drive", 0)
		}
	}

	// 6. Download new remote items (folders first, then files)
	var newRemotes []*remoteNode
	for id, rn := range remoteNodes {
		if _, exists := baselineByDriveID[id]; !exists {
			newRemotes = append(newRemotes, rn)
		}
	}
	sort.Slice(newRemotes, func(i, j int) bool {
		if newRemotes[i].isFolder != newRemotes[j].isFolder {
			return newRemotes[i].isFolder
		}
		return strings.Count(newRemotes[i].localRelPath, "/") < strings.Count(newRemotes[j].localRelPath, "/")
	})

	var newRemoteFiles []*remoteNode
	for _, rn := range newRemotes {
		if rn.isFolder {
			abs, err := ignore.SafeJoin(acc.LocalRootPath, rn.localRelPath)
			if err != nil {
				continue
			}
			if err := os.MkdirAll(abs, 0o755); err != nil {
				continue
			}
			_ = e.Store.UpsertSyncItem(store.SyncItem{
				AccountID:             acc.ID,
				Section:               rn.section,
				SharedDriveID:         rn.sharedDriveID,
				DriveFileID:           rn.file.ID,
				ParentDriveID:         rn.parentID,
				LocalRelPath:          rn.localRelPath,
				RemoteName:            rn.file.Name,
				MimeType:              rn.file.MimeType,
				WebViewLink:           rn.file.WebViewLink,
				IsFolder:              true,
				BaselineRemoteVersion: rn.file.Version,
				BaselineRemoteMtime:   rn.file.ModifiedTime,
				SyncState:             "synced",
			})
			baselineByRelPath[rn.localRelPath] = store.SyncItem{DriveFileID: rn.file.ID, LocalRelPath: rn.localRelPath}
			continue
		}
		newRemoteFiles = append(newRemoteFiles, rn)
	}

	var baselineMu sync.Mutex
	runWorkerPool(ctx, workers, newRemoteFiles, func(rn *remoteNode) {
		if err := e.downloadItemToLocal(ctx, client, acc, rn.file, rn.localRelPath, rn.section, rn.sharedDriveID, rn.parentID); err != nil {
			e.logAndPublish(acc.ID, "sync_error", "error", rn.localRelPath, "Erro ao baixar arquivo: "+err.Error(), 0)
			return
		}
		baselineMu.Lock()
		baselineByRelPath[rn.localRelPath] = store.SyncItem{DriveFileID: rn.file.ID, LocalRelPath: rn.localRelPath}
		baselineMu.Unlock()
	})

	// 7. Upload new local items (folders first sequentially, then files via worker pool)
	// Refresh baselineByRelPath from SQLite so newly downloaded/updated files also hit the stat cache.
	if latestItems, lErr := e.Store.ListSyncItems(acc.ID); lErr == nil {
		for _, it := range latestItems {
			baselineByRelPath[it.LocalRelPath] = it
		}
	}
	// Refresh localMap so newly downloaded files aren't re-uploaded
	localMap, err = scanLocalTree(acc.LocalRootPath, matcher, baselineByRelPath)
	if err == nil {
		var newLocalDirs []localFileInfo
		var newLocalFiles []localFileInfo
		for rel, lf := range localMap {
			if isSectionRoot(rel) {
				continue
			}
			if _, tracked := baselineByRelPath[rel]; tracked {
				continue
			}
			if openConflictPaths[rel] {
				continue
			}
			if lf.isDir {
				newLocalDirs = append(newLocalDirs, lf)
			} else {
				newLocalFiles = append(newLocalFiles, lf)
			}
		}
		sort.Slice(newLocalDirs, func(i, j int) bool {
			return strings.Count(newLocalDirs[i].relPath, "/") < strings.Count(newLocalDirs[j].relPath, "/")
		})

		for _, lf := range newLocalDirs {
			if err := e.uploadNewLocalItem(ctx, client, acc, lf, baselineByRelPath); err != nil {
				e.logAndPublish(acc.ID, "sync_error", "error", lf.relPath, "Erro ao enviar nova pasta: "+err.Error(), 0)
			}
		}

		// Snapshot baselineByRelPath for concurrent file uploads (all parent folders are already created).
		baselineSnapshot := make(map[string]store.SyncItem, len(baselineByRelPath))
		for k, v := range baselineByRelPath {
			baselineSnapshot[k] = v
		}
		runWorkerPool(ctx, workers, newLocalFiles, func(lf localFileInfo) {
			if err := e.uploadNewLocalItem(ctx, client, acc, lf, baselineSnapshot); err != nil {
				e.logAndPublish(acc.ID, "sync_error", "error", lf.relPath, "Erro ao enviar novo arquivo: "+err.Error(), 0)
			}
		})
	}

	// 8. Update account metadata & status
	about, aboutErr := client.About(ctx)
	startTok := nextChangeToken
	var tokErr error
	if startTok == "" {
		startTok, tokErr = client.GetStartPageToken(ctx)
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	used := acc.QuotaUsedBytes
	total := acc.QuotaTotalBytes
	if aboutErr == nil {
		used = about.QuotaUsedBytes
		total = about.QuotaTotalBytes
	}
	if tokErr != nil {
		startTok = acc.StartPageToken
	}
	_ = e.Store.UpdateAccountSyncMeta(acc.ID, startTok, used, total, nowStr)
	_ = e.Store.UpdateAccountStatus(acc.ID, "active", "")
	e.Events.Publish(Event{
		Type:        "account_updated",
		AccountID:   acc.ID,
		DaemonState: e.DaemonState(),
		Message:     "Sincronização concluída",
	})
	return nil
}

func isSectionRoot(rel string) bool {
	return rel == SectionMyDrive || rel == SectionSharedWithMe || rel == SectionSharedDrives
}

func (e *Engine) buildRemoteSnapshot(ctx context.Context, client drive.Client, acc store.Account, matcher *ignore.Matcher) (map[string]*remoteNode, error) {
	result := make(map[string]*remoteNode)
	rules, _ := e.Store.ListSelectiveSyncRules(acc.ID)
	disabledFolders := make(map[string]bool)
	for _, r := range rules {
		if !r.Enabled {
			disabledFolders[r.DriveFolderID] = true
		}
	}

	// Helper to check if any ancestor in parents is disabled
	isDisabled := func(f drive.DriveFile, byID map[string]drive.DriveFile) bool {
		if disabledFolders[f.ID] {
			return true
		}
		cur := f
		for depth := 0; depth < 32 && len(cur.Parents) > 0; depth++ {
			p := cur.Parents[0]
			if disabledFolders[p] {
				return true
			}
			next, ok := byID[p]
			if !ok {
				break
			}
			cur = next
		}
		return false
	}

	allFiles, err := client.ListFiles(ctx, "trashed = false", 1000)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]drive.DriveFile, len(allFiles))
	for _, f := range allFiles {
		byID[f.ID] = f
	}

	realRootID := ""
	if rootMeta, err := client.GetFileMeta(ctx, "root"); err == nil && rootMeta.ID != "" {
		realRootID = rootMeta.ID
	}
	isRootParent := func(pid string) bool {
		return pid == "root" || (realRootID != "" && pid == realRootID)
	}

	var sharedDrives []drive.SharedDrive
	driveNames := make(map[string]string)
	if acc.SyncSharedDrives {
		sharedDrives, _ = client.ListSharedDrives(ctx)
		for _, sd := range sharedDrives {
			driveNames[sd.ID] = drive.SanitizeName(sd.Name)
		}
	}

	// Resolve path for a file within its section
	var resolveRelPath func(f drive.DriveFile, depth int) (section, sharedDriveID, relPath string, ok bool)
	resolveRelPath = func(f drive.DriveFile, depth int) (string, string, string, bool) {
		if depth > 40 {
			return "", "", "", false
		}
		name := drive.SanitizeName(f.Name)
		if drive.IsGoogleNativeDoc(f.MimeType) {
			switch acc.GoogleDocsMode {
			case "ignore":
				return "", "", "", false
			case "export_office", "export_pdf":
				_, ext := drive.ExportTarget(f.MimeType, acc.GoogleDocsMode)
				if !strings.HasSuffix(strings.ToLower(name), ext) {
					name += ext
				}
			default: // shortcut
				ext := drive.ShortcutExt(f.MimeType)
				if !strings.HasSuffix(strings.ToLower(name), ext) {
					name += ext
				}
			}
		}

		// Shared Drive item
		if f.DriveID != "" {
			if !acc.SyncSharedDrives || disabledFolders[f.DriveID] {
				return "", "", "", false
			}
			drvName, exists := driveNames[f.DriveID]
			if !exists {
				drvName = drive.SanitizeName(f.DriveID)
			}
			if len(f.Parents) == 0 || f.Parents[0] == f.DriveID {
				return "shared_drives", f.DriveID, filepath.ToSlash(filepath.Join(SectionSharedDrives, drvName, name)), true
			}
			if parent, ok := byID[f.Parents[0]]; ok {
				_, _, pRel, pOk := resolveRelPath(parent, depth+1)
				if pOk {
					return "shared_drives", f.DriveID, filepath.ToSlash(filepath.Join(pRel, name)), true
				}
			}
			return "", "", "", false
		}

		// Shared With Me root item (no parents, or parent is external owner's folder not in byID and not root)
		if f.SharedWithMe {
			isTopShared := len(f.Parents) == 0
			if !isTopShared && !isRootParent(f.Parents[0]) {
				if _, parentInTree := byID[f.Parents[0]]; !parentInTree {
					isTopShared = true
				}
			}
			if isTopShared {
				if !acc.SyncSharedWithMe {
					return "", "", "", false
				}
				return "shared_with_me", "", filepath.ToSlash(filepath.Join(SectionSharedWithMe, name)), true
			}
		}

		// My Drive root item
		if len(f.Parents) > 0 && isRootParent(f.Parents[0]) {
			if !acc.SyncMyDrive {
				return "", "", "", false
			}
			return "my_drive", "", filepath.ToSlash(filepath.Join(SectionMyDrive, name)), true
		}

		// Nested item
		if len(f.Parents) > 0 {
			if parent, ok := byID[f.Parents[0]]; ok {
				sec, sdID, pRel, pOk := resolveRelPath(parent, depth+1)
				if pOk {
					return sec, sdID, filepath.ToSlash(filepath.Join(pRel, name)), true
				}
			}
		}
		return "", "", "", false
	}

	for _, f := range allFiles {
		if f.Trashed || isDisabled(f, byID) {
			continue
		}
		sec, sdID, rel, ok := resolveRelPath(f, 0)
		if !ok || rel == "" {
			continue
		}
		if matcher != nil && matcher.ShouldIgnore(rel) {
			continue
		}
		parentID := ""
		if len(f.Parents) > 0 {
			parentID = f.Parents[0]
		}
		result[f.ID] = &remoteNode{
			file:          f,
			section:       sec,
			sharedDriveID: sdID,
			parentID:      parentID,
			localRelPath:  rel,
			isFolder:      f.MimeType == drive.MimeFolder,
			isGoogleDoc:   drive.IsGoogleNativeDoc(f.MimeType),
		}
	}
	return result, nil
}

func scanLocalTree(root string, matcher *ignore.Matcher, baseline map[string]store.SyncItem) (map[string]localFileInfo, error) {
	out := make(map[string]localFileInfo)
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if d.IsDir() && d.Name() == InternalDir {
			return filepath.SkipDir
		}
		if matcher != nil && matcher.ShouldIgnore(relSlash) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			out[relSlash] = localFileInfo{relPath: relSlash, absPath: p, isDir: true}
			return nil
		}
		if info, infoErr := d.Info(); infoErr == nil {
			size := info.Size()
			mtimeNs := info.ModTime().UnixNano()
			if base, ok := baseline[relSlash]; ok &&
				!base.IsFolder &&
				base.BaselineMD5 != "" &&
				base.BaselineLocalSize == size &&
				base.BaselineLocalMtimeNs == mtimeNs {
				out[relSlash] = localFileInfo{
					relPath: relSlash,
					absPath: p,
					isDir:   false,
					size:    size,
					mtimeNs: mtimeNs,
					md5Hex:  base.BaselineMD5,
				}
				return nil
			}
		}
		md5Hex, size, mtimeNs, err := fileDigest(p)
		if err != nil {
			return nil
		}
		out[relSlash] = localFileInfo{
			relPath: relSlash,
			absPath: p,
			isDir:   false,
			size:    size,
			mtimeNs: mtimeNs,
			md5Hex:  md5Hex,
		}
		return nil
	})
	return out, err
}

func (e *Engine) downloadItemToLocal(ctx context.Context, client drive.Client, acc store.Account, f drive.DriveFile, relPath, section, sharedDriveID, parentID string) error {
	abs, err := ignore.SafeJoin(acc.LocalRootPath, relPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}

	tmpPath := filepath.Join(filepath.Dir(abs), ".tuxdrive.tmp."+uuid.NewString()[:8])
	tmpFile, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}

	isGDoc := drive.IsGoogleNativeDoc(f.MimeType)
	action := "download"
	var writeErr error

	if isGDoc {
		switch acc.GoogleDocsMode {
		case "export_office", "export_pdf":
			exportMime, _ := drive.ExportTarget(f.MimeType, acc.GoogleDocsMode)
			writeErr = client.ExportFile(ctx, f.ID, exportMime, NewLimitedWriter(ctx, tmpFile, e.limiter))
			action = "export_doc"
		default: // shortcut
			shortcut := map[string]string{
				"url":    f.WebViewLink,
				"doc_id": f.ID,
				"title":  f.Name,
				"mime":   f.MimeType,
			}
			b, _ := json.MarshalIndent(shortcut, "", "  ")
			_, writeErr = io.Copy(tmpFile, bytes.NewReader(append(b, '\n')))
			action = "shortcut_doc"
		}
	} else {
		writeErr = client.DownloadFile(ctx, f.ID, NewLimitedWriter(ctx, tmpFile, e.limiter))
	}
	_ = tmpFile.Close()
	if writeErr != nil {
		e.transferErrors.Add(1)
		_ = os.Remove(tmpPath)
		return writeErr
	}

	if err := os.Rename(tmpPath, abs); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}

	md5Hex, size, mtimeNs, err := fileDigest(abs)
	if err != nil {
		return err
	}

	err = e.Store.UpsertSyncItem(store.SyncItem{
		AccountID:             acc.ID,
		Section:               section,
		SharedDriveID:         sharedDriveID,
		DriveFileID:           f.ID,
		ParentDriveID:         parentID,
		LocalRelPath:          relPath,
		RemoteName:            f.Name,
		MimeType:              f.MimeType,
		WebViewLink:           f.WebViewLink,
		IsFolder:              false,
		IsGoogleDoc:           isGDoc,
		BaselineMD5:           md5Hex,
		BaselineLocalSize:     size,
		BaselineLocalMtimeNs:  mtimeNs,
		BaselineRemoteVersion: f.Version,
		BaselineRemoteMtime:   f.ModifiedTime,
		SyncState:             "synced",
	})
	if err != nil {
		return err
	}
	e.transferBytesDown.Add(size)
	e.logAndPublish(acc.ID, action, "success", relPath, "Sincronizado da nuvem", size)
	return nil
}

func (e *Engine) uploadExistingFile(ctx context.Context, client drive.Client, acc store.Account, it store.SyncItem, lf localFileInfo) error {
	f, err := os.Open(lf.absPath)
	if err != nil {
		return err
	}
	defer f.Close()

	updated, err := client.UpdateFileContent(ctx, it.DriveFileID, it.MimeType, NewLimitedReader(ctx, f, e.limiter))
	if err != nil {
		e.transferErrors.Add(1)
		return err
	}
	e.transferBytesUp.Add(lf.size)
	it.BaselineMD5 = lf.md5Hex
	it.BaselineLocalSize = lf.size
	it.BaselineLocalMtimeNs = lf.mtimeNs
	it.BaselineRemoteVersion = updated.Version
	it.BaselineRemoteMtime = updated.ModifiedTime
	it.SyncState = "synced"
	it.ErrorMessage = ""
	if err := e.Store.UpsertSyncItem(it); err != nil {
		return err
	}
	e.logAndPublish(acc.ID, "upload", "success", it.LocalRelPath, "Alteração local enviada para o Drive", lf.size)
	return nil
}

func (e *Engine) uploadNewLocalItem(ctx context.Context, client drive.Client, acc store.Account, lf localFileInfo, baselineByRelPath map[string]store.SyncItem) error {
	section, sharedDriveID, parentDriveID := e.resolveUploadTarget(ctx, client, acc, lf.relPath, baselineByRelPath)
	if section == "" {
		return nil
	}
	baseName := filepath.Base(lf.relPath)

	if lf.isDir {
		created, err := client.CreateFolder(ctx, baseName, parentDriveID, sharedDriveID)
		if err != nil {
			return err
		}
		si := store.SyncItem{
			AccountID:             acc.ID,
			Section:               section,
			SharedDriveID:         sharedDriveID,
			DriveFileID:           created.ID,
			ParentDriveID:         parentDriveID,
			LocalRelPath:          lf.relPath,
			RemoteName:            created.Name,
			MimeType:              drive.MimeFolder,
			WebViewLink:           created.WebViewLink,
			IsFolder:              true,
			BaselineRemoteVersion: created.Version,
			BaselineRemoteMtime:   created.ModifiedTime,
			SyncState:             "synced",
		}
		_ = e.Store.UpsertSyncItem(si)
		baselineByRelPath[lf.relPath] = si
		return nil
	}

	f, err := os.Open(lf.absPath)
	if err != nil {
		return err
	}
	defer f.Close()

	mt := mime.TypeByExtension(filepath.Ext(baseName))
	if mt == "" {
		mt = "application/octet-stream"
	}
	created, err := client.UploadNewFile(ctx, baseName, parentDriveID, sharedDriveID, mt, NewLimitedReader(ctx, f, e.limiter))
	if err != nil {
		e.transferErrors.Add(1)
		return err
	}
	e.transferBytesUp.Add(lf.size)
	si := store.SyncItem{
		AccountID:             acc.ID,
		Section:               section,
		SharedDriveID:         sharedDriveID,
		DriveFileID:           created.ID,
		ParentDriveID:         parentDriveID,
		LocalRelPath:          lf.relPath,
		RemoteName:            created.Name,
		MimeType:              created.MimeType,
		WebViewLink:           created.WebViewLink,
		IsFolder:              false,
		BaselineMD5:           lf.md5Hex,
		BaselineLocalSize:     lf.size,
		BaselineLocalMtimeNs:  lf.mtimeNs,
		BaselineRemoteVersion: created.Version,
		BaselineRemoteMtime:   created.ModifiedTime,
		SyncState:             "synced",
	}
	if err := e.Store.UpsertSyncItem(si); err != nil {
		return err
	}
	baselineByRelPath[lf.relPath] = si
	e.logAndPublish(acc.ID, "upload", "success", lf.relPath, "Novo arquivo enviado para o Drive", lf.size)
	return nil
}

func (e *Engine) resolveUploadTarget(ctx context.Context, client drive.Client, acc store.Account, relPath string, baselineByRelPath map[string]store.SyncItem) (section, sharedDriveID, parentDriveID string) {
	parts := strings.Split(relPath, "/")
	if len(parts) < 2 {
		return "", "", ""
	}
	parentRel := strings.Join(parts[:len(parts)-1], "/")
	if pItem, ok := baselineByRelPath[parentRel]; ok {
		return pItem.Section, pItem.SharedDriveID, pItem.DriveFileID
	}

	switch parts[0] {
	case SectionMyDrive:
		if parentRel == SectionMyDrive {
			return "my_drive", "", "root"
		}
		return "my_drive", "", "root"
	case SectionSharedDrives:
		if len(parts) >= 2 {
			drives, _ := client.ListSharedDrives(ctx)
			for _, d := range drives {
				if drive.SanitizeName(d.Name) == parts[1] {
					return "shared_drives", d.ID, d.ID
				}
			}
		}
	}
	return "", "", ""
}

func (e *Engine) handleConcurrentConflict(ctx context.Context, client drive.Client, acc store.Account, it store.SyncItem, lf localFileInfo, remote drive.DriveFile) error {
	origAbs, err := ignore.SafeJoin(acc.LocalRootPath, it.LocalRelPath)
	if err != nil {
		return err
	}
	ext := filepath.Ext(it.LocalRelPath)
	base := strings.TrimSuffix(it.LocalRelPath, ext)
	stamp := time.Now().Format("2006-01-02 15-04-05")
	conflictRel := fmt.Sprintf("%s (Conflito Local %s)%s", base, stamp, ext)
	conflictAbs, err := ignore.SafeJoin(acc.LocalRootPath, conflictRel)
	if err != nil {
		return err
	}

	if err := os.Rename(origAbs, conflictAbs); err != nil {
		return err
	}

	if err := e.downloadItemToLocal(ctx, client, acc, remote, it.LocalRelPath, it.Section, it.SharedDriveID, it.ParentDriveID); err != nil {
		return err
	}

	cfl := store.Conflict{
		ID:               "cfl_" + uuid.NewString()[:8],
		AccountID:        acc.ID,
		DriveFileID:      it.DriveFileID,
		OriginalRelPath:  it.LocalRelPath,
		ConflictRelPath:  conflictRel,
		Reason:           "concurrent_edit",
		LocalSizeBytes:   lf.size,
		RemoteSizeBytes:  remote.Size,
		LocalModifiedAt:  time.Unix(0, lf.mtimeNs).UTC().Format(time.RFC3339),
		RemoteModifiedAt: remote.ModifiedTime,
		Status:           "open",
	}
	if err := e.Store.CreateConflict(cfl); err != nil {
		return err
	}
	_ = e.Store.UpdateSyncItemState(acc.ID, it.DriveFileID, "conflict", "Edição concorrente detectada")

	e.logAndPublish(acc.ID, "conflict_detected", "warning", it.LocalRelPath, "Conflito detectado: cópia local preservada em "+conflictRel, 0)
	e.Events.Publish(Event{
		Type:        "conflict_created",
		AccountID:   acc.ID,
		DaemonState: e.DaemonState(),
		ItemPath:    it.LocalRelPath,
		Message:     "Conflito criado: " + conflictRel,
	})
	e.notifyIfEnabled("TuxDrive: Conflito detectado", "Ambos os lados alteraram "+it.LocalRelPath+". Cópia local preservada.", "normal")
	return nil
}

func clampWorkers(n int) int {
	if n <= 0 {
		return 4
	}
	if n > 16 {
		return 16
	}
	return n
}

func runWorkerPool[T any](ctx context.Context, workers int, items []T, fn func(T)) {
	if len(items) == 0 {
		return
	}
	if workers <= 1 || len(items) == 1 {
		for _, it := range items {
			if ctx.Err() != nil {
				return
			}
			fn(it)
		}
		return
	}
	if workers > len(items) {
		workers = len(items)
	}
	ch := make(chan T, len(items))
	for _, it := range items {
		ch <- it
	}
	close(ch)

	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for it := range ch {
				if ctx.Err() != nil {
					return
				}
				fn(it)
			}
		}()
	}
	wg.Wait()
}

func (e *Engine) fetchAllChanges(ctx context.Context, client drive.Client, startToken string) ([]drive.ChangeItem, string, error) {
	var all []drive.ChangeItem
	tok := startToken
	for pageCount := 0; pageCount < 200; pageCount++ {
		page, err := client.ListChanges(ctx, tok)
		if err != nil {
			return nil, "", err
		}
		all = append(all, page.Changes...)
		if page.NextPageToken == "" {
			newTok := page.NewStartPageToken
			if newTok == "" {
				newTok = tok
			}
			return all, newTok, nil
		}
		tok = page.NextPageToken
	}
	return nil, "", errors.New("changes pagination limit exceeded; fallback to full scan")
}

func (e *Engine) resolveRemoteNodesIncremental(
	ctx context.Context,
	client drive.Client,
	acc store.Account,
	matcher *ignore.Matcher,
	baselineItems []store.SyncItem,
) (map[string]*remoteNode, string, bool, error) {
	if strings.TrimSpace(acc.StartPageToken) == "" || len(baselineItems) == 0 {
		nodes, err := e.buildRemoteSnapshot(ctx, client, acc, matcher)
		return nodes, "", false, err
	}

	changes, newTok, chErr := e.fetchAllChanges(ctx, client, acc.StartPageToken)
	if chErr != nil {
		e.logAndPublish(acc.ID, "sync_info", "warning", "", "Changes API indisponível; executando varredura completa: "+chErr.Error(), 0)
		nodes, err := e.buildRemoteSnapshot(ctx, client, acc, matcher)
		return nodes, "", false, err
	}

	nodes := make(map[string]*remoteNode, len(baselineItems))
	baselineByID := make(map[string]store.SyncItem, len(baselineItems))
	for _, it := range baselineItems {
		baselineByID[it.DriveFileID] = it
		var parents []string
		if it.ParentDriveID != "" {
			parents = []string{it.ParentDriveID}
		}
		nodes[it.DriveFileID] = &remoteNode{
			file: drive.DriveFile{
				ID:           it.DriveFileID,
				Name:         it.RemoteName,
				MimeType:     it.MimeType,
				WebViewLink:  it.WebViewLink,
				Size:         it.BaselineLocalSize,
				MD5Checksum:  it.BaselineMD5,
				Version:      it.BaselineRemoteVersion,
				ModifiedTime: it.BaselineRemoteMtime,
				Parents:      parents,
				DriveID:      it.SharedDriveID,
			},
			section:       it.Section,
			sharedDriveID: it.SharedDriveID,
			parentID:      it.ParentDriveID,
			localRelPath:  it.LocalRelPath,
			isFolder:      it.IsFolder,
			isGoogleDoc:   it.IsGoogleDoc,
		}
	}

	if len(changes) == 0 {
		return nodes, newTok, true, nil
	}

	for _, ch := range changes {
		if ch.Removed || (ch.File != nil && ch.File.Trashed) {
			if existing, ok := baselineByID[ch.FileID]; ok && existing.IsFolder {
				nodes, err := e.buildRemoteSnapshot(ctx, client, acc, matcher)
				return nodes, newTok, false, err
			}
			delete(nodes, ch.FileID)
			continue
		}
		if ch.File == nil {
			continue
		}
		if ch.File.MimeType == drive.MimeFolder {
			nodes, err := e.buildRemoteSnapshot(ctx, client, acc, matcher)
			return nodes, newTok, false, err
		}
		if existing, ok := nodes[ch.File.ID]; ok {
			parentChanged := len(ch.File.Parents) > 0 && ch.File.Parents[0] != existing.parentID
			if ch.File.Name != existing.file.Name || parentChanged {
				nodes, err := e.buildRemoteSnapshot(ctx, client, acc, matcher)
				return nodes, newTok, false, err
			}
			existing.file = *ch.File
			continue
		}

		// New remote file: resolve parent from known baseline/root
		parentID := "root"
		if len(ch.File.Parents) > 0 {
			parentID = ch.File.Parents[0]
		}
		var section, sharedDriveID, parentRel string
		if parentID == "root" && acc.SyncMyDrive {
			section = "my_drive"
			parentRel = SectionMyDrive
		} else if pNode, ok := nodes[parentID]; ok && pNode.isFolder {
			section = pNode.section
			sharedDriveID = pNode.sharedDriveID
			parentRel = pNode.localRelPath
		} else {
			nodes, err := e.buildRemoteSnapshot(ctx, client, acc, matcher)
			return nodes, newTok, false, err
		}

		relPath := filepath.ToSlash(filepath.Join(parentRel, drive.SanitizeName(ch.File.Name)))
		if matcher != nil && matcher.ShouldIgnore(relPath) {
			continue
		}
		nodes[ch.File.ID] = &remoteNode{
			file:          *ch.File,
			section:       section,
			sharedDriveID: sharedDriveID,
			parentID:      parentID,
			localRelPath:  relPath,
			isFolder:      false,
			isGoogleDoc:   drive.IsGoogleNativeDoc(ch.File.MimeType),
		}
	}

	return nodes, newTok, true, nil
}
