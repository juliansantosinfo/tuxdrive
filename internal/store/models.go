package store

// ScheduleRule defines a time window rule for pausing sync or limiting bandwidth.
type ScheduleRule struct {
	ID                 string `json:"id"`
	Enabled            bool   `json:"enabled"`
	Days               []int  `json:"days"`
	StartTime          string `json:"startTime"`
	EndTime            string `json:"endTime"`
	Action             string `json:"action"`
	BandwidthLimitKbps int    `json:"bandwidthLimitKbps"`
}

// AppSettings represents global TuxDrive configuration stored in app_settings.
type AppSettings struct {
	OAuthClientID          string         `json:"oauthClientId"`
	HasOAuthClientSecret   bool           `json:"hasOauthClientSecret"`
	BuiltinOAuthAvailable  bool           `json:"builtinOauthAvailable"`
	OAuthSource            string         `json:"oauthSource"`
	SyncIntervalSeconds    int            `json:"syncIntervalSeconds"`
	MaxConcurrentTransfers int            `json:"maxConcurrentTransfers"`
	MassDeleteThreshold    int            `json:"massDeleteThreshold"`
	DesktopNotifications   bool           `json:"desktopNotifications"`
	BandwidthLimitKbps     int            `json:"bandwidthLimitKbps"`
	GlobalIgnorePatterns   string         `json:"globalIgnorePatterns"`
	RemoteAccessEnabled    bool           `json:"remoteAccessEnabled"`
	ListenAddr             string         `json:"listenAddr"`
	RemoteAllowedHosts     string         `json:"remoteAllowedHosts"`
	HasRemotePassword      bool           `json:"hasRemotePassword"`
	ScheduleEnabled        bool           `json:"scheduleEnabled"`
	ScheduleRules          []ScheduleRule `json:"scheduleRules"`
}

// Account represents a connected Google Drive or Simulator account.
type Account struct {
	ID                  string `json:"id"`
	Email               string `json:"email"`
	DisplayName         string `json:"displayName"`
	AvatarURL           string `json:"avatarUrl"`
	Provider            string `json:"provider"`
	APIBaseURL          string `json:"-"`
	LocalRootPath       string `json:"localRootPath"`
	Status              string `json:"status"`
	LastError           string `json:"lastError"`
	GoogleDocsMode      string `json:"googleDocsMode"`
	SyncMyDrive         bool   `json:"syncMyDrive"`
	SyncSharedWithMe    bool   `json:"syncSharedWithMe"`
	SyncSharedDrives    bool   `json:"syncSharedDrives"`
	TokenCiphertext     string `json:"-"`
	StartPageToken      string `json:"-"`
	QuotaUsedBytes      int64  `json:"quotaUsedBytes"`
	QuotaTotalBytes     int64  `json:"quotaTotalBytes"`
	TrackedFilesCount   int    `json:"trackedFilesCount"`
	OpenConflictsCount  int    `json:"openConflictsCount"`
	PendingDeletesCount int    `json:"pendingDeletesCount"`
	LastSyncedAt        string `json:"lastSyncedAt"`
	CreatedAt           string `json:"-"`
	UpdatedAt           string `json:"-"`
}

// SelectiveSyncRule controls whether a remote folder/drive subtree is synced.
type SelectiveSyncRule struct {
	ID            int64  `json:"id,omitempty"`
	AccountID     string `json:"accountId,omitempty"`
	Section       string `json:"section"`
	DriveFolderID string `json:"driveFolderId"`
	RemoteName    string `json:"remoteName"`
	RemotePath    string `json:"remotePath"`
	Enabled       bool   `json:"enabled"`
	UpdatedAt     string `json:"updatedAt,omitempty"`
}

// SyncItem represents the 3-way baseline state of a synchronized file or folder.
type SyncItem struct {
	ID                    int64  `json:"id"`
	AccountID             string `json:"accountId"`
	Section               string `json:"section"`
	SharedDriveID         string `json:"sharedDriveId"`
	DriveFileID           string `json:"driveFileId"`
	ParentDriveID         string `json:"parentDriveId"`
	LocalRelPath          string `json:"localRelPath"`
	RemoteName            string `json:"remoteName"`
	MimeType              string `json:"mimeType"`
	WebViewLink           string `json:"webViewLink"`
	IsFolder              bool   `json:"isFolder"`
	IsGoogleDoc           bool   `json:"isGoogleDoc"`
	BaselineMD5           string `json:"baselineMd5"`
	BaselineLocalSize     int64  `json:"baselineLocalSize"`
	BaselineLocalMtimeNs  int64  `json:"baselineLocalMtimeNs"`
	BaselineRemoteVersion int64  `json:"baselineRemoteVersion"`
	BaselineRemoteMtime   string `json:"baselineRemoteMtime"`
	SyncState             string `json:"syncState"`
	ErrorMessage          string `json:"errorMessage"`
	UpdatedAt             string `json:"updatedAt"`
}

// Conflict represents a detected 3-way sync conflict.
type Conflict struct {
	ID               string `json:"id"`
	AccountID        string `json:"accountId"`
	AccountEmail     string `json:"accountEmail"`
	DriveFileID      string `json:"driveFileId"`
	OriginalRelPath  string `json:"originalRelPath"`
	ConflictRelPath  string `json:"conflictRelPath"`
	Reason           string `json:"reason"`
	LocalSizeBytes   int64  `json:"localSizeBytes"`
	RemoteSizeBytes  int64  `json:"remoteSizeBytes"`
	LocalModifiedAt  string `json:"localModifiedAt"`
	RemoteModifiedAt string `json:"remoteModifiedAt"`
	Status           string `json:"status"`
	Resolution       string `json:"resolution"`
	DetectedAt       string `json:"detectedAt"`
	ResolvedAt       string `json:"resolvedAt"`
}

// ActivityEntry represents an audit log entry for sync actions.
type ActivityEntry struct {
	ID               int64  `json:"id"`
	AccountID        string `json:"accountId"`
	AccountEmail     string `json:"accountEmail"`
	Action           string `json:"action"`
	Severity         string `json:"severity"`
	ItemPath         string `json:"itemPath"`
	Message          string `json:"message"`
	BytesTransferred int64  `json:"bytesTransferred"`
	CreatedAt        string `json:"createdAt"`
}

// StatusSummary aggregates daemon-wide counts for GET /api/v1/status.
type StatusSummary struct {
	TotalAccounts          int `json:"totalAccounts"`
	ActiveAccounts         int `json:"activeAccounts"`
	SyncingItems           int `json:"syncingItems"`
	OpenConflicts          int `json:"openConflicts"`
	PendingDeleteApprovals int `json:"pendingDeleteApprovals"`
	TotalTrackedFiles      int `json:"totalTrackedFiles"`
}
