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
