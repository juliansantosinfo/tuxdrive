package syncer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tuxdrive/tuxdrive/internal/crypto"
	"github.com/tuxdrive/tuxdrive/internal/drive"
	"github.com/tuxdrive/tuxdrive/internal/store"
)

func setupTestEngine(t *testing.T) (*Engine, *drive.Simulator, string) {
	t.Helper()
	tmp := t.TempDir()
	vault, err := crypto.OpenVault(filepath.Join(tmp, "master.key"))
	if err != nil {
		t.Fatalf("vault: %v", err)
	}
	st, err := store.Open(filepath.Join(tmp, "state.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sim := drive.NewSimulator()
	if err := sim.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("sim start: %v", err)
	}
	t.Cleanup(func() { _ = sim.Close() })

	eng := NewEngine(st, vault, sim)
	return eng, sim, tmp
}

func addSimAccount(t *testing.T, eng *Engine, sim *drive.Simulator, id, email, root, docsMode string) store.Account {
	t.Helper()
	sim.EnsureAccount(email, email)
	acc := store.Account{
		ID:               id,
		Email:            email,
		DisplayName:      email,
		Provider:         "simulator",
		APIBaseURL:       sim.BaseURL(),
		LocalRootPath:    root,
		Status:           "active",
		GoogleDocsMode:   docsMode,
		SyncMyDrive:      true,
		SyncSharedWithMe: true,
		SyncSharedDrives: true,
		TokenCiphertext:  "sim",
	}
	if err := eng.Store.CreateAccount(acc); err != nil {
		t.Fatalf("create account: %v", err)
	}
	return acc
}

func TestBidirectionalSyncGoogleDocsAndConflicts(t *testing.T) {
	ctx := context.Background()
	eng, sim, tmp := setupTestEngine(t)

	root1 := filepath.Join(tmp, "acc1")
	acc := addSimAccount(t, eng, sim, "acc_1", "user1@sim.local", root1, "shortcut")

	// 1. Initial sync downloads My Drive, Shared with me, Shared Drives, and .gdoc shortcuts
	if err := eng.SyncAccount(ctx, acc.ID); err != nil {
		t.Fatalf("initial sync: %v", err)
	}

	readmePath := filepath.Join(root1, SectionMyDrive, "Projetos 2026", "README.md")
	if _, err := os.Stat(readmePath); err != nil {
		t.Fatalf("expected downloaded README.md: %v", err)
	}
	sharedManual := filepath.Join(root1, SectionSharedWithMe, "Manual da Equipe.pdf")
	if _, err := os.Stat(sharedManual); err != nil {
		t.Fatalf("expected Shared with me file: %v", err)
	}
	sharedDriveArch := filepath.Join(root1, SectionSharedDrives, "Engenharia", "Arquitetura.md")
	if _, err := os.Stat(sharedDriveArch); err != nil {
		t.Fatalf("expected Shared Drive file: %v", err)
	}
	gdocPath := filepath.Join(root1, SectionMyDrive, "Ata de Reunião.gdoc")
	gdocBytes, err := os.ReadFile(gdocPath)
	if err != nil {
		t.Fatalf("expected .gdoc shortcut: %v", err)
	}
	var shortcut map[string]string
	if err := json.Unmarshal(gdocBytes, &shortcut); err != nil || shortcut["url"] == "" {
		t.Fatalf("invalid .gdoc JSON: %s", string(gdocBytes))
	}

	// 2. Local new file + .driveignore filtering
	if err := os.WriteFile(filepath.Join(root1, ".driveignore"), []byte("*.ignored\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	localNote := filepath.Join(root1, SectionMyDrive, "nota-local.txt")
	if err := os.WriteFile(localNote, []byte("conteudo local"), 0o644); err != nil {
		t.Fatal(err)
	}
	ignoredFile := filepath.Join(root1, SectionMyDrive, "temp.ignored")
	if err := os.WriteFile(ignoredFile, []byte("nao subir"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := eng.SyncAccount(ctx, acc.ID); err != nil {
		t.Fatalf("upload sync: %v", err)
	}
	if _, err := eng.Store.GetSyncItemByRelPath(acc.ID, SectionMyDrive+"/nota-local.txt"); err != nil {
		t.Fatalf("expected nota-local.txt to be tracked: %v", err)
	}
	if _, err := eng.Store.GetSyncItemByRelPath(acc.ID, SectionMyDrive+"/temp.ignored"); err == nil {
		t.Fatalf("ignored file should not be tracked")
	}

	// 3. Concurrent edit conflict -> Keep Both + Resolve Keep Local
	if err := os.WriteFile(localNote, []byte("edicao local conflitante"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := sim.InjectRemoteChange(drive.InjectChangeRequest{
		AccountEmail:  acc.Email,
		Section:       "my_drive",
		RemoteRelPath: "nota-local.txt",
		Operation:     "upsert",
		MimeType:      "text/plain",
		Content:       "edicao remota conflitante",
	}); err != nil {
		t.Fatalf("inject remote change: %v", err)
	}
	if err := eng.SyncAccount(ctx, acc.ID); err != nil {
		t.Fatalf("conflict sync: %v", err)
	}

	conflicts, err := eng.Store.ListConflicts("open", acc.ID)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("expected 1 open conflict, got %d (err=%v)", len(conflicts), err)
	}
	cfl := conflicts[0]
	if !strings.Contains(cfl.ConflictRelPath, "(Conflito Local ") {
		t.Fatalf("unexpected conflict rel path: %s", cfl.ConflictRelPath)
	}
	// Resolve with keep_local
	resolved, err := eng.ResolveConflict(ctx, cfl.ID, "keep_local")
	if err != nil || resolved.Status != "resolved" {
		t.Fatalf("resolve conflict failed: %v", err)
	}
	finalLocal, _ := os.ReadFile(localNote)
	if string(finalLocal) != "edicao local conflitante" {
		t.Fatalf("expected keep_local content, got %q", string(finalLocal))
	}

	// 4. Multi-account with export_office mode
	root2 := filepath.Join(tmp, "acc2")
	acc2 := addSimAccount(t, eng, sim, "acc_2", "user2@sim.local", root2, "export_office")
	if err := eng.SyncAccount(ctx, acc2.ID); err != nil {
		t.Fatalf("acc2 sync: %v", err)
	}
	exportedDocx := filepath.Join(root2, SectionMyDrive, "Ata de Reunião.docx")
	if _, err := os.Stat(exportedDocx); err != nil {
		t.Fatalf("expected exported .docx in export_office mode: %v", err)
	}
}

func TestSelectiveSyncAndMassDeleteCircuitBreaker(t *testing.T) {
	ctx := context.Background()
	eng, sim, tmp := setupTestEngine(t)

	root := filepath.Join(tmp, "acc_cb")
	acc := addSimAccount(t, eng, sim, "acc_cb", "cb@sim.local", root, "shortcut")

	// Inject 10 extra files so mass-delete >= 50% triggers reliably
	for i := 1; i <= 10; i++ {
		_, _, err := sim.InjectRemoteChange(drive.InjectChangeRequest{
			AccountEmail:  acc.Email,
			Section:       "my_drive",
			RemoteRelPath: fmt.Sprintf("Lote/arquivo_%02d.txt", i),
			Operation:     "upsert",
			MimeType:      "text/plain",
			Content:       fmt.Sprintf("conteudo %d", i),
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	if err := eng.SyncAccount(ctx, acc.ID); err != nil {
		t.Fatalf("initial sync: %v", err)
	}

	// Selective Sync: disable Financeiro and remove local copies
	items, _ := eng.Store.ListSyncItems(acc.ID)
	var finFolderID string
	for _, it := range items {
		if it.IsFolder && it.RemoteName == "Financeiro" {
			finFolderID = it.DriveFileID
			break
		}
	}
	if finFolderID == "" {
		t.Fatalf("Financeiro folder not found")
	}
	_, err := eng.ApplySelectiveSync(ctx, acc.ID, []store.SelectiveSyncRule{{
		Section:       "my_drive",
		DriveFolderID: finFolderID,
		RemoteName:    "Financeiro",
		RemotePath:    SectionMyDrive + "/Financeiro",
		Enabled:       false,
	}}, true)
	if err != nil {
		t.Fatalf("ApplySelectiveSync: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, SectionMyDrive, "Financeiro", "orcamento.xlsx")); !os.IsNotExist(err) {
		t.Fatalf("expected Financeiro local copy to be moved to trash")
	}

	// Trigger Mass-Delete Circuit Breaker by removing all 10 files in Lote/
	if err := os.RemoveAll(filepath.Join(root, SectionMyDrive, "Lote")); err != nil {
		t.Fatal(err)
	}
	if err := eng.SyncAccount(ctx, acc.ID); err != nil {
		t.Fatalf("sync after mass delete: %v", err)
	}
	updatedAcc, _ := eng.Store.GetAccount(acc.ID)
	if updatedAcc.Status != "mass_delete_paused" {
		t.Fatalf("expected mass_delete_paused, got %s", updatedAcc.Status)
	}

	// Restore from remote
	restoredAcc, err := eng.ApproveDeletions(ctx, acc.ID, "restore_from_remote")
	if err != nil {
		t.Fatalf("ApproveDeletions restore: %v", err)
	}
	if restoredAcc.Status != "active" {
		t.Fatalf("expected active after restore, got %s", restoredAcc.Status)
	}
	if _, err := os.Stat(filepath.Join(root, SectionMyDrive, "Lote", "arquivo_01.txt")); err != nil {
		t.Fatalf("expected restored file: %v", err)
	}
}

func TestRealRootIDAndSharedWithMeExternalParent(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	vault, err := crypto.OpenVault(filepath.Join(tmp, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(tmp, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	const opaqueRoot = "0AIRealRootXYZ123"
	mockDrive := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/drive/v3/files/root":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       opaqueRoot,
				"name":     "My Drive",
				"mimeType": drive.MimeFolder,
			})
		case "/drive/v3/files":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"files": []map[string]any{
					{
						"id":          "f_mydrive_1",
						"name":        "contrato.txt",
						"mimeType":    "text/plain",
						"parents":     []string{opaqueRoot},
						"md5Checksum": "d41d8cd98f00b204e9800998ecf8427e",
						"size":        "0",
						"version":     "1",
					},
					{
						"id":               "f_shared_1",
						"name":             "compartilhado.txt",
						"mimeType":         "text/plain",
						"parents":          []string{"external_owner_folder_id"},
						"sharedWithMeTime": "2026-12-20T00:00:00Z",
						"md5Checksum":      "d41d8cd98f00b204e9800998ecf8427e",
						"size":             "0",
						"version":          "1",
					},
				},
			})
		case "/drive/v3/drives":
			_ = json.NewEncoder(w).Encode(map[string]any{"drives": []any{}})
		case "/drive/v3/about":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"user":         map[string]any{"emailAddress": "real@gmail.com"},
				"storageQuota": map[string]any{"usage": "0", "limit": "1000"},
			})
		case "/drive/v3/changes/startPageToken":
			_ = json.NewEncoder(w).Encode(map[string]any{"startPageToken": "1"})
		default:
			if strings.HasPrefix(r.URL.Path, "/drive/v3/files/") && r.URL.Query().Get("alt") == "media" {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockDrive.Close()

	eng := NewEngine(st, vault, nil)
	rootDir := filepath.Join(tmp, "real_root")
	acc := store.Account{
		ID:               "acc_real",
		Email:            "real@gmail.com",
		DisplayName:      "Real User",
		Provider:         "google",
		APIBaseURL:       mockDrive.URL + "/drive/v3",
		LocalRootPath:    rootDir,
		Status:           "active",
		GoogleDocsMode:   "shortcut",
		SyncMyDrive:      true,
		SyncSharedWithMe: true,
		SyncSharedDrives: true,
	}
	tokRaw, _ := json.Marshal(map[string]any{"access_token": "tok", "token_type": "Bearer"})
	acc.TokenCiphertext, _ = vault.Encrypt(tokRaw)
	if err := st.CreateAccount(acc); err != nil {
		t.Fatal(err)
	}
	if err := eng.SyncAccount(ctx, acc.ID); err != nil {
		t.Fatalf("SyncAccount with opaque root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootDir, SectionMyDrive, "contrato.txt")); err != nil {
		t.Fatalf("expected contrato.txt under Meu Drive via opaque root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootDir, SectionSharedWithMe, "compartilhado.txt")); err != nil {
		t.Fatalf("expected compartilhado.txt under Compartilhados comigo: %v", err)
	}
}

func TestInsufficientScopeTransitionsToNeedsReauth(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	vault, err := crypto.OpenVault(filepath.Join(tmp, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(tmp, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	mockDrive := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":403,"message":"Request had insufficient authentication scopes.","status":"PERMISSION_DENIED","details":[{"reason":"ACCESS_TOKEN_SCOPE_INSUFFICIENT"}]}}`))
	}))
	defer mockDrive.Close()

	eng := NewEngine(st, vault, nil)
	acc := store.Account{
		ID:               "acc_scope_err",
		Email:            "scope@gmail.com",
		DisplayName:      "Scope User",
		Provider:         "google",
		APIBaseURL:       mockDrive.URL + "/drive/v3",
		LocalRootPath:    filepath.Join(tmp, "scope_root"),
		Status:           "active",
		GoogleDocsMode:   "shortcut",
		SyncMyDrive:      true,
		SyncSharedWithMe: true,
		SyncSharedDrives: true,
	}
	tokRaw, _ := json.Marshal(map[string]any{"access_token": "tok", "token_type": "Bearer"})
	acc.TokenCiphertext, _ = vault.Encrypt(tokRaw)
	if err := st.CreateAccount(acc); err != nil {
		t.Fatal(err)
	}

	err = eng.SyncAccount(ctx, acc.ID)
	if err == nil || !strings.Contains(err.Error(), "Permissão insuficiente no Google Drive") {
		t.Fatalf("expected friendly insufficient scope error, got: %v", err)
	}
	updated, _ := st.GetAccount(acc.ID)
	if updated.Status != "needs_reauth" {
		t.Fatalf("expected account status needs_reauth, got %s", updated.Status)
	}
}

func TestRelocateAccountMoveFreshAndRejections(t *testing.T) {
	ctx := context.Background()
	eng, sim, tmp := setupTestEngine(t)

	root1 := filepath.Join(tmp, "acc1_orig")
	acc1 := addSimAccount(t, eng, sim, "acc_rel_1", "rel1@sim.local", root1, "shortcut")
	root2 := filepath.Join(tmp, "acc2_other")
	_ = addSimAccount(t, eng, sim, "acc_rel_2", "rel2@sim.local", root2, "shortcut")

	if err := eng.SyncAccount(ctx, acc1.ID); err != nil {
		t.Fatalf("initial sync: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root1, ".driveignore"), []byte("*.custom\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Reject PATH_CONFLICT with another account
	if _, _, err := eng.RelocateAccount(ctx, acc1.ID, root2, "move"); err == nil || !strings.Contains(err.Error(), "conflita") {
		t.Fatalf("expected PATH_CONFLICT, got %v", err)
	}

	// 2. Reject DESTINATION_NOT_EMPTY
	nonEmptyDir := filepath.Join(tmp, "non_empty")
	_ = os.MkdirAll(nonEmptyDir, 0o755)
	_ = os.WriteFile(filepath.Join(nonEmptyDir, "existing.txt"), []byte("data"), 0o644)
	if _, _, err := eng.RelocateAccount(ctx, acc1.ID, nonEmptyDir, "move"); err == nil || !strings.Contains(err.Error(), "contém arquivos") {
		t.Fatalf("expected DESTINATION_NOT_EMPTY, got %v", err)
	}

	// 3. Relocate mode "move": preserves synced files, .driveignore, and baseline without deleting remote
	movedDir := filepath.Join(tmp, "acc1_moved")
	updated, prev, err := eng.RelocateAccount(ctx, acc1.ID, movedDir, "move")
	if err != nil {
		t.Fatalf("RelocateAccount move failed: %v", err)
	}
	if prev != root1 || updated.LocalRootPath != movedDir {
		t.Fatalf("unexpected paths: prev=%s new=%s", prev, updated.LocalRootPath)
	}
	if _, err := os.Stat(filepath.Join(movedDir, SectionMyDrive, "Projetos 2026", "README.md")); err != nil {
		t.Fatalf("expected moved README.md: %v", err)
	}
	if _, err := os.Stat(filepath.Join(movedDir, ".driveignore")); err != nil {
		t.Fatalf("expected moved .driveignore: %v", err)
	}
	if _, err := os.Stat(root1); !os.IsNotExist(err) {
		t.Fatalf("expected old root to be removed after move")
	}
	if err := eng.SyncAccount(ctx, acc1.ID); err != nil {
		t.Fatalf("sync after move: %v", err)
	}
	afterMoveAcc, _ := eng.Store.GetAccount(acc1.ID)
	if afterMoveAcc.Status != "active" {
		t.Fatalf("expected active after move sync, got %s", afterMoveAcc.Status)
	}

	// 4. Relocate mode "fresh": keeps old dir intact, resets baseline, downloads cleanly to new dir
	freshDir := filepath.Join(tmp, "acc1_fresh")
	updatedFresh, prevFresh, err := eng.RelocateAccount(ctx, acc1.ID, freshDir, "fresh")
	if err != nil {
		t.Fatalf("RelocateAccount fresh failed: %v", err)
	}
	if prevFresh != movedDir || updatedFresh.LocalRootPath != freshDir {
		t.Fatalf("unexpected fresh paths: prev=%s new=%s", prevFresh, updatedFresh.LocalRootPath)
	}
	if _, err := os.Stat(filepath.Join(movedDir, SectionMyDrive, "Projetos 2026", "README.md")); err != nil {
		t.Fatalf("expected old dir to remain intact in fresh mode: %v", err)
	}
	if _, err := os.Stat(filepath.Join(freshDir, ".driveignore")); err != nil {
		t.Fatalf("expected .driveignore copied to fresh dir: %v", err)
	}
	if err := eng.SyncAccount(ctx, acc1.ID); err != nil {
		t.Fatalf("sync after fresh relocate: %v", err)
	}
	if _, err := os.Stat(filepath.Join(freshDir, SectionMyDrive, "Projetos 2026", "README.md")); err != nil {
		t.Fatalf("expected fresh download of README.md: %v", err)
	}
}

func TestRefreshAccountQuotaAndCheckDiskSpace(t *testing.T) {
	ctx := context.Background()
	eng, sim, tmp := setupTestEngine(t)

	root := filepath.Join(tmp, "quota_drive")
	acc := addSimAccount(t, eng, sim, "acc_quota_1", "quota@sim.local", root, "shortcut")

	// Before RefreshAccountQuota, QuotaUsedBytes is 0
	if acc.QuotaUsedBytes != 0 {
		t.Fatalf("expected initial QuotaUsedBytes=0, got %d", acc.QuotaUsedBytes)
	}

	updated, err := eng.RefreshAccountQuota(ctx, acc.ID)
	if err != nil {
		t.Fatalf("RefreshAccountQuota failed: %v", err)
	}
	if updated.QuotaUsedBytes <= 0 || updated.QuotaTotalBytes <= 0 {
		t.Fatalf("expected positive quota values after RefreshAccountQuota, got used=%d total=%d", updated.QuotaUsedBytes, updated.QuotaTotalBytes)
	}

	// CheckDiskSpace on non-existent nested path walks up to existing parent
	nonExistent := filepath.Join(tmp, "future", "nested", "TuxDrive")
	okRes, err := CheckDiskSpace(nonExistent, 1024)
	if err != nil {
		t.Fatalf("CheckDiskSpace failed: %v", err)
	}
	if okRes.CheckedPath != tmp || okRes.FreeBytes <= 0 || !okRes.Sufficient || okRes.Status != "ok" {
		t.Fatalf("expected ok CheckDiskSpace walking up to %s, got %+v", tmp, okRes)
	}

	// CheckDiskSpace with driveRequiredBytes > freeBytes returns insufficient
	insRes, err := CheckDiskSpace(nonExistent, okRes.FreeBytes+1024*1024*1024)
	if err != nil {
		t.Fatalf("CheckDiskSpace insufficient case failed: %v", err)
	}
	if insRes.Sufficient || insRes.Status != "insufficient" {
		t.Fatalf("expected insufficient status, got %+v", insRes)
	}
}
