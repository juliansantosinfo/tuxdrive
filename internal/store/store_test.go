package store

import (
	"path/filepath"
	"testing"
)

func TestStoreSettingsAccountsAndSyncItems(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tuxdrive.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	settings, _, err := st.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if settings.ListenAddr != "127.0.0.1:58384" {
		t.Fatalf("ListenAddr = %q, want 127.0.0.1:58384", settings.ListenAddr)
	}
	if settings.ScheduleEnabled || len(settings.ScheduleRules) != 0 {
		t.Fatalf("unexpected default schedule: enabled=%v rules=%v", settings.ScheduleEnabled, settings.ScheduleRules)
	}

	if err := st.SetSetting("schedule_enabled", "true"); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	if err := st.SetSetting("schedule_rules_json", `[{"id":"night","enabled":true,"days":[1,2],"startTime":"22:00","endTime":"06:00","action":"pause","bandwidthLimitKbps":0}]`); err != nil {
		t.Fatalf("SetSetting rules: %v", err)
	}
	settings, _, err = st.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings 2: %v", err)
	}
	if !settings.ScheduleEnabled || len(settings.ScheduleRules) != 1 || settings.ScheduleRules[0].ID != "night" {
		t.Fatalf("unexpected schedule after update: %+v", settings)
	}

	acc := Account{
		ID:             "acc_1",
		Email:          "user@example.com",
		DisplayName:    "User",
		Provider:       "simulator",
		LocalRootPath:  t.TempDir(),
		Status:         "active",
		GoogleDocsMode: "shortcut",
		SyncMyDrive:    true,
	}
	if err := st.CreateAccount(acc); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if err := st.UpdateAccountQuota("acc_1", 1024, 4096); err != nil {
		t.Fatalf("UpdateAccountQuota: %v", err)
	}
	got, err := st.GetAccount("acc_1")
	if err != nil || got.QuotaUsedBytes != 1024 || got.QuotaTotalBytes != 4096 {
		t.Fatalf("GetAccount = %+v, err=%v", got, err)
	}

	item := SyncItem{
		AccountID:    "acc_1",
		Section:      "my_drive",
		DriveFileID:  "df_1",
		LocalRelPath: "Meu Drive/a.txt",
		RemoteName:   "a.txt",
		SyncState:    "synced",
	}
	if err := st.UpsertSyncItem(item); err != nil {
		t.Fatalf("UpsertSyncItem: %v", err)
	}
	items, err := st.ListSyncItems("acc_1")
	if err != nil || len(items) != 1 {
		t.Fatalf("ListSyncItems = %v, err=%v", items, err)
	}
	if err := st.DeleteSyncItem("acc_1", "df_1"); err != nil {
		t.Fatalf("DeleteSyncItem: %v", err)
	}
}

func TestSearchSyncItemsAndPruneActivity(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tuxdrive.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	acc := Account{
		ID:             "acc_s",
		Email:          "search@example.com",
		DisplayName:    "Search",
		Provider:       "simulator",
		LocalRootPath:  t.TempDir(),
		Status:         "active",
		GoogleDocsMode: "shortcut",
		SyncMyDrive:    true,
	}
	if err := st.CreateAccount(acc); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	items := []SyncItem{
		{AccountID: "acc_s", Section: "my_drive", DriveFileID: "f1", LocalRelPath: "Meu Drive/100%_Report.pdf", RemoteName: "100%_Report.pdf", SyncState: "synced"},
		{AccountID: "acc_s", Section: "my_drive", DriveFileID: "f2", LocalRelPath: "Meu Drive/1000_Report.pdf", RemoteName: "1000_Report.pdf", SyncState: "synced"},
		{AccountID: "acc_s", Section: "my_drive", DriveFileID: "d1", LocalRelPath: "Meu Drive/Reports", RemoteName: "Reports", IsFolder: true, SyncState: "synced"},
		{AccountID: "acc_s", Section: "shared_with_me", DriveFileID: "f3", LocalRelPath: "Compartilhados comigo/Report_Shared.docx", RemoteName: "Report_Shared.docx", SyncState: "synced"},
	}
	for _, it := range items {
		if err := st.UpsertSyncItem(it); err != nil {
			t.Fatalf("UpsertSyncItem: %v", err)
		}
	}

	// Escape % and _ properly (should only match 100%_Report.pdf, not 1000_Report.pdf)
	res, err := st.SearchSyncItems("acc_s", "100%_", "", 50)
	if err != nil || len(res) != 1 || res[0].DriveFileID != "f1" {
		t.Fatalf("SearchSyncItems escape failed: got %+v, err=%v", res, err)
	}

	// Case-insensitive + folder first + section filter
	res, err = st.SearchSyncItems("acc_s", "report", "my_drive", 2)
	if err != nil || len(res) != 2 || !res[0].IsFolder {
		t.Fatalf("SearchSyncItems section/order failed: got %+v, err=%v", res, err)
	}

	// PruneActivity: insert old row + 5 recent rows, prune to maxAgeDays=30 and maxRows=3
	if _, err := st.db.Exec(`INSERT INTO activity_log (account_id, action, severity, item_path, message, created_at) VALUES ('acc_s', 'upload', 'info', 'old', 'old', strftime('%Y-%m-%dT%H:%M:%SZ', 'now', '-45 days'))`); err != nil {
		t.Fatalf("insert old activity: %v", err)
	}
	for i := 0; i < 5; i++ {
		if _, err := st.AddActivity(ActivityEntry{AccountID: "acc_s", Action: "upload", Severity: "success", Message: "recent"}); err != nil {
			t.Fatalf("AddActivity: %v", err)
		}
	}
	deleted, err := st.PruneActivity(30, 3)
	if err != nil || deleted != 3 {
		t.Fatalf("PruneActivity = (%d, %v), want (3, nil)", deleted, err)
	}
	remaining, err := st.ListActivity(50, "acc_s")
	if err != nil || len(remaining) != 3 {
		t.Fatalf("ListActivity after prune = %d, want 3 (err=%v)", len(remaining), err)
	}
}
