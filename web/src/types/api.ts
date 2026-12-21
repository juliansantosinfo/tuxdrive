export type DaemonState = 'idle' | 'syncing' | 'paused' | 'attention_required';

export type AccountStatus =
  | 'active'
  | 'syncing'
  | 'paused'
  | 'mass_delete_paused'
  | 'needs_reauth'
  | 'reauth_required'
  | 'error';

export type GoogleDocsMode = 'shortcut' | 'export_office' | 'export_pdf' | 'ignore';

export type TreeSection = 'my_drive' | 'shared_with_me' | 'shared_drives';

export type ConflictResolution = 'keep_both' | 'keep_local' | 'keep_remote';

export type ScheduleAction = 'pause' | 'limit_bandwidth';

export interface ScheduleRule {
  id: string;
  enabled: boolean;
  days: number[];
  startTime: string;
  endTime: string;
  action: ScheduleAction;
  bandwidthLimitKbps: number;
}

export interface ApiErrorPayload {
  error: {
    code: string;
    message: string;
  };
}

export interface DaemonSummary {
  totalAccounts: number;
  activeAccounts: number;
  syncingItems: number;
  openConflicts: number;
  pendingDeleteApprovals: number;
  totalTrackedFiles: number;
}

export interface DaemonStatus {
  version: string;
  uptimeSeconds: number;
  daemonState: DaemonState;
  simulatorRunning: boolean;
  simulatorUrl: string;
  oauthConfigured: boolean;
  builtinOauthAvailable?: boolean;
  oauthSource?: 'custom' | 'builtin' | 'none';
  summary: DaemonSummary;
}

export interface GlobalSettings {
  oauthClientId: string;
  hasOauthClientSecret: boolean;
  builtinOauthAvailable?: boolean;
  oauthSource?: 'custom' | 'builtin' | 'none';
  syncIntervalSeconds: number;
  maxConcurrentTransfers: number;
  massDeleteThreshold: number;
  desktopNotifications: boolean;
  bandwidthLimitKbps: number;
  globalIgnorePatterns: string;
  remoteAccessEnabled?: boolean;
  listenAddr?: string;
  remoteAllowedHosts?: string;
  hasRemotePassword?: boolean;
  scheduleEnabled?: boolean;
  scheduleRules?: ScheduleRule[];
}

export interface GlobalSettingsUpdate {
  oauthClientId?: string;
  oauthClientSecret?: string;
  clearOauthClientSecret?: boolean;
  syncIntervalSeconds?: number;
  maxConcurrentTransfers?: number;
  massDeleteThreshold?: number;
  desktopNotifications?: boolean;
  bandwidthLimitKbps?: number;
  globalIgnorePatterns?: string;
  remoteAccessEnabled?: boolean;
  listenAddr?: string;
  remoteAllowedHosts?: string;
  remotePassword?: string;
  scheduleEnabled?: boolean;
  scheduleRules?: ScheduleRule[];
}

export interface PanelAuthStatus {
  authRequired: boolean;
  authenticated: boolean;
  remoteAccessEnabled: boolean;
  listenAddr: string;
  activeListenAddr: string;
  restartRequired: boolean;
}

export interface RelocateAccountRequest {
  newLocalRootPath: string;
  mode: 'move' | 'fresh';
}

export interface RelocateAccountResponse {
  account: Account;
  previousPath: string;
  newPath: string;
  mode: 'move' | 'fresh';
}

export interface DiskCheckResult {
  resolvedPath: string;
  checkedPath: string;
  freeBytes: number;
  totalBytes: number;
  usedBytes: number;
  driveRequiredBytes: number;
  sufficient: boolean;
  status: 'ok' | 'tight' | 'insufficient';
  message: string;
}

export interface Account {
  id: string;
  email: string;
  displayName: string;
  avatarUrl: string;
  provider: 'google' | 'simulator';
  localRootPath: string;
  status: AccountStatus;
  lastError: string;
  googleDocsMode: GoogleDocsMode;
  syncMyDrive: boolean;
  syncSharedWithMe: boolean;
  syncSharedDrives: boolean;
  quotaUsedBytes: number;
  quotaTotalBytes: number;
  trackedFilesCount: number;
  openConflictsCount: number;
  pendingDeletesCount: number;
  lastSyncedAt: string;
  accountIgnorePatterns?: string;
}

export interface AccountPatch {
  googleDocsMode?: GoogleDocsMode;
  syncMyDrive?: boolean;
  syncSharedWithMe?: boolean;
  syncSharedDrives?: boolean;
  accountIgnorePatterns?: string;
}

export interface AuthStartRequest {
  provider: 'google' | 'simulator';
  localRootPath: string;
  googleDocsMode: GoogleDocsMode;
  oauthClientId?: string;
  oauthClientSecret?: string;
  simulatorEmail?: string;
  simulatorDisplayName?: string;
  openBrowser?: boolean;
}

export interface AuthStartResponse {
  sessionId: string;
  status: 'pending_browser' | 'completed' | 'failed';
  authUrl: string;
  callbackUrl: string;
  account: Account | null;
}

export interface AuthSessionResponse {
  sessionId: string;
  status: 'pending_browser' | 'completed' | 'failed';
  error: string;
  account: Account | null;
}

export interface TreeItem {
  driveFileId: string;
  parentId: string;
  name: string;
  mimeType: string;
  isFolder: boolean;
  isGoogleDoc: boolean;
  sizeBytes: number;
  modifiedTime: string;
  webViewLink: string;
  selected: boolean;
  syncState: 'synced' | 'pending' | 'conflict' | 'ignored' | string;
  localRelPath: string;
}

export interface TreeResponse {
  accountId: string;
  section: TreeSection;
  parentId: string;
  items: TreeItem[];
}

export type SearchItem = TreeItem & { section: TreeSection };

export interface SearchResponse {
  query: string;
  section: string;
  items: SearchItem[];
  truncated: boolean;
}

export interface CreateFolderRequest {
  section: TreeSection;
  parentId: string;
  name: string;
  driveId?: string;
}

export interface TrashFileResponse {
  trashed: boolean;
  driveFileId: string;
}

export interface SelectiveSyncRule {
  section: TreeSection;
  driveFolderId: string;
  remoteName: string;
  remotePath: string;
  enabled: boolean;
}

export interface SelectiveSyncRequest {
  rules: SelectiveSyncRule[];
  removeUnselectedLocalCopies: boolean;
}

export interface Conflict {
  id: string;
  accountId: string;
  accountEmail: string;
  driveFileId: string;
  originalRelPath: string;
  conflictRelPath: string;
  reason: string;
  localSizeBytes: number;
  remoteSizeBytes: number;
  localModifiedAt: string;
  remoteModifiedAt: string;
  status: 'open' | 'resolved';
  resolution: '' | ConflictResolution;
  detectedAt: string;
  resolvedAt: string;
}

export interface ActivityItem {
  id: number;
  accountId: string;
  accountEmail: string;
  action: string;
  severity: 'info' | 'success' | 'warning' | 'error' | string;
  itemPath: string;
  message: string;
  bytesTransferred: number;
  createdAt: string;
}

export interface SseEventData {
  type:
    | 'daemon_status'
    | 'sync_progress'
    | 'account_updated'
    | 'conflict_created'
    | 'conflict_resolved'
    | 'activity_added'
    | 'heartbeat';
  accountId?: string;
  daemonState?: DaemonState;
  itemPath?: string;
  message?: string;
  timestamp?: string;
  activity?: ActivityItem;
  account?: Account;
  conflict?: Conflict;
}

export interface InjectRemoteChangeRequest {
  accountEmail: string;
  section: TreeSection;
  sharedDriveName?: string;
  remoteRelPath: string;
  operation: 'upsert' | 'trash' | 'create_google_doc';
  mimeType?: string;
  content?: string;
}
