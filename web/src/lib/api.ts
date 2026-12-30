export interface TagItem {
  id: string;
  name: string;
  color?: string;
  created_at: string;
  file_count?: number;
}

export interface FolderItem {
  id: string;
  name: string;
  parent_id?: string;
  created_at: string;
  updated_at: string;
  deleted_at?: string;
  trash_purge_at?: string;
  file_count: number;
  subfolder_count: number;
  visibility?: 'public' | 'private';
}

export interface ShareLinkItem {
  id: string;
  token: string;
  slug?: string;
  target_type: 'file' | 'folder';
  target_id: string;
  label?: string;
  has_password: boolean;
  expires_at?: string;
  max_downloads: number;
  download_count: number;
  view_count: number;
  revoked_at?: string;
  created_at: string;
  updated_at: string;
  last_accessed_at?: string;
  url: string;
  short_url?: string;
  target_name?: string;
  status: 'active' | 'expired' | 'exhausted' | 'revoked';
}

export interface PublicShareResponse {
  locked: boolean;
  target_type: 'file' | 'folder';
  label?: string;
  expires_at?: string;
  max_downloads?: number;
  download_count?: number;
  file?: FileItem;
  download_url?: string;
  text_url?: string;
  root_folder?: FolderItem;
  folder?: FolderItem;
  breadcrumbs?: FolderItem[];
  folders?: FolderItem[];
  files?: FileItem[];
  total?: number;
}

export interface TrashSettings {
  enabled: boolean;
  retention_days: number;
  max_retention_days: number;
  trash_bytes: number;
  trash_count: number;
}

export interface AccountTrashPref {
  global_enabled: boolean;
  default_retention_days: number;
  max_retention_days: number;
  enabled: boolean;
  retention_days: number;
  custom_enabled: boolean | null;
  custom_retention_days: number | null;
}

export interface UsersAnalyticsSummary {
  total_accounts: number;
  enabled_accounts: number;
  disabled_accounts: number;
  total_user_files: number;
  total_logical_bytes: number;
  total_reserved_bytes?: number;
  limited_quota_count: number;
  near_quota_count: number;
}

export interface UserAnalyticsRow {
  id: string;
  username: string;
  role: 'admin' | 'user';
  disabled: boolean;
  file_count: number;
  storage_used_bytes: number;
  reserved_bytes?: number;
  quota_bytes: number;
  quota_usage_pct: number;
  views: number;
  downloads: number;
}

export interface DetailedUserAnalytics {
  user_id: string;
  username: string;
  role: 'admin' | 'user';
  disabled: boolean;
  storage_used_bytes: number;
  reserved_bytes?: number;
  quota_bytes: number;
  quota_remaining_bytes: number;
  active_files: number;
  folder_count: number;
  local_count: number;
  local_logical_bytes: number;
  oci_count: number;
  oci_logical_bytes: number;
  trash_count: number;
  trash_bytes: number;
  favorites_count: number;
  pinned_count: number;
  expiring_soon_count: number;
  total_views: number;
  total_downloads: number;
  by_kind: Array<{ kind: string; count: number; bytes: number }>;
  top_files: FileItem[];
}

export interface AdminAuditEntry {
  id: number;
  admin_id: string;
  admin_username: string;
  target_user_id: string;
  target_username: string;
  action: string;
  object_type: string;
  object_id: string;
  result: string;
  created_at: string;
}

export interface FileItem {
  id: string;
  bucket: string;
  filename: string;
  ext: string;
  kind: 'image' | 'video' | 'audio' | 'text' | 'code' | 'pdf' | 'archive' | 'file';
  original_name: string;
  mime_type: string;
  size: number;
  uploaded_at: string;
  expires_at?: string;
  storage_type: 'local' | 'oci';
  storage_path: string;
  pinned: boolean;
  favorite?: boolean;
  folder_id?: string;
  visibility?: 'public' | 'private';
  effective_private?: boolean;
  deleted_at?: string;
  trash_purge_at?: string;
  tags?: TagItem[];
  sha256?: string;
  width?: number;
  height?: number;
  duration_ms?: number;
  media_format?: string;
  video_codec?: string;
  audio_codec?: string;
  fps?: number;
  bitrate?: number;
  sample_rate?: number;
  archive_entries?: number;
  archive_uncompressed_bytes?: number;
  thumb_url?: string;
  language?: string;
  is_note: boolean;
  views: number;
  downloads: number;
  url: string;
  raw_url: string;
  view_url: string;
}

export interface StorageAlert {
  level: 'info' | 'warning' | 'critical';
  percent: number;
  message: string;
}

export interface PersonalStats {
  local_bytes: number;
  local_count: number;
  oci_bytes: number;
  oci_count: number;
  total_bytes: number;
  total_count: number;
  thumb_bytes: number;
  pinned_bytes: number;
  pinned_count: number;
  expiring_soon_bytes: number;
  expiring_soon_count: number;
  trash_bytes: number;
  trash_count: number;
  favorites_count: number;
  temp_upload_bytes: number;
  by_kind: Record<string, number>;
  by_kind_bytes: Record<string, number>;
  quota_bytes: number;
  quota_used_bytes: number;
  quota_remaining_bytes: number;
}

export interface AdminStats {
  scope?: 'global' | 'personal';
  personal?: PersonalStats;
  storage: {
    local_bytes: number;
    local_physical_bytes: number;
    local_count: number;
    local_limit_bytes: number;
    min_free_disk: number;
    oci_bytes: number;
    oci_physical_bytes: number;
    oci_count: number;
    oci_enabled: boolean;
    oci_lifecycle_warn: boolean;
    total_bytes: number;
    total_physical_bytes: number;
    total_count: number;
    thumb_bytes: number;
    pinned_bytes: number;
    pinned_count: number;
    expiring_soon_bytes: number;
    expiring_soon_count: number;
    trash_bytes?: number;
    trash_count?: number;
    trash_enabled?: boolean;
    favorites_count?: number;
    temp_upload_bytes: number;
    pending_delete_count?: number;
    pending_delete_bytes?: number;
    dedup_saved_bytes?: number;
    local_free_bytes?: number;
    by_kind: Record<string, number>;
    by_kind_bytes: Record<string, number>;
    retention_days: number;
    max_image_bytes: number;
    max_video_bytes: number;
    max_file_bytes: number;
    chunk_size_bytes: number;
    quota_bytes?: number;
    quota_used_bytes?: number;
  };
  system: {
    cpu_percent: number;
    cpu_available?: boolean;
    cpu_cores: number;
    mem_total_bytes: number;
    mem_used_bytes: number;
    mem_avail_bytes: number;
    mem_percent: number;
    mem_available?: boolean;
    process_rss_bytes?: number;
    process_rss_available?: boolean;
    go_alloc_bytes: number;
    disk_total_bytes: number;
    disk_free_bytes: number;
    disk_used_bytes: number;
    uptime_seconds: number;
  } | null;
  alert?: StorageAlert | null;
  active_uploads: number;
}

export interface TrafficBucket {
  bucket_ts: number;
  bytes_in: number;
  bytes_out: number;
  uploads: number;
  downloads: number;
  views: number;
  errors: number;
  local_bytes: number;
  oci_bytes: number;
}

export interface UserProfile {
  id: string;
  username: string;
  role: 'admin' | 'user';
  quota_bytes: number;
}

export interface MultiUserInfo {
  enabled: boolean;
  registration_mode: 'closed' | 'invite' | 'open';
}

export interface MultiUserSettings extends MultiUserInfo {
  default_user_quota_bytes: number;
}

export interface UserItem extends UserProfile {
  disabled: boolean;
  created_at: string;
  updated_at: string;
  used_bytes?: number;
  file_count?: number;
}

export interface InviteItem {
  id: string;
  code: string;
  role: 'admin' | 'user';
  quota_bytes: number;
  created_by: string;
  used_by?: string;
  expires_at?: string;
  used_at?: string;
  created_at: string;
}

export interface FolderShareItem {
  folder_id: string;
  folder_name?: string;
  user_id: string;
  username?: string;
  owner_id?: string;
  owner_name?: string;
  permission: 'view' | 'edit';
  granted_by: string;
  created_at: string;
  file_count?: number;
}

export interface AnalyticsResponse {
  scope?: 'global' | 'personal';
  range: string;
  series: TrafficBucket[];
  top: FileItem[];
  storage: AdminStats['storage'];
  system?: AdminStats['system'];
  personal?: DetailedUserAnalytics;
  totals?: { views: number; downloads: number; uploads: number };
  note: string;
}

export interface APIToken {
  id: string;
  name: string;
  prefix: string;
  scopes: string;
  created_at: string;
  expires_at?: string;
  last_used_at?: string;
  revoked: boolean;
}

export interface BackupInfo {
  name: string;
  size: number;
  created_at: string;
}

export type UpdateMode = 'manual' | 'notify' | 'auto_patch' | 'auto_all';

export interface UploadPolicy {
  blocked_extensions: string[];
  strip_exif: boolean;
  optimize_images: boolean;
  webdav_enabled: boolean;
  dangerous_preset: string[];
}

export interface PasskeyItem {
  id: string;
  user_id: string;
  credential_id: string;
  alg: number;
  sign_count: number;
  name: string;
  transports?: string;
  created_at: string;
  last_used_at?: string;
}

export interface PasskeyRegisterBeginResponse {
  challenge_token: string;
  publicKey: {
    challenge: string;
    rp: { name: string; id: string };
    user: { id: string; name: string; displayName: string };
    pubKeyCredParams: Array<{ type: 'public-key'; alg: number }>;
    timeout: number;
    attestation: string;
    authenticatorSelection: { residentKey: string; userVerification: string };
    excludeCredentials?: Array<{ type: 'public-key'; id: string }>;
  };
}

export interface PasskeyLoginBeginResponse {
  challenge_token: string;
  publicKey: {
    challenge: string;
    rpId: string;
    timeout: number;
    userVerification: string;
    allowCredentials?: Array<{ type: 'public-key'; id: string }>;
  };
}

export interface UpdateStatus {
  current_version: string;
  available_version?: string;
  update_available: boolean;
  mode: UpdateMode;
  last_check?: string;
  last_result?: string;
  last_error?: string;
  release_notes?: string;
  release_url?: string;
  published_at?: string;
  checking?: boolean;
  state: string;
  progress: number;
  message?: string;
  os: string;
  arch: string;
  supported: boolean;
  helper_ready: boolean;
  signing_key_configured: boolean;
}

export interface ServerInfo {
  app: string;
  version: string;
  commit?: string;
  api_version: string;
  license?: string;
  source_url?: string;
  max_file_size: number;
  features: string[];
}

export interface StorageSettings {
  mode: 'local' | 'object' | 'hybrid';
  object_provider?: 'oci' | 's3';
  oci_connected: boolean;
  oci_auth_mode: string;
  oci_namespace: string;
  oci_region: string;
  oci_compartment_ocid: string;
  oci_screenshots_bucket: string;
  oci_videos_bucket: string;
  oci_files_bucket: string;
  oci_lifecycle_warn: boolean;
  s3_provider_preset?: string;
  s3_endpoint?: string;
  s3_region?: string;
  s3_force_path_style?: boolean;
  s3_screenshots_bucket?: string;
  s3_videos_bucket?: string;
  s3_files_bucket?: string;
  local_dir: string;
  local_limit_bytes: number;
  min_free_disk: number;
  routing: {
    images: string;
    videos: string;
    files: string;
  };
  storage_rules?: StorageRules;
  usage: AdminStats['storage'];
}

export interface StorageRules {
  categories: Record<string, string>;
  size_threshold_mb: number;
  size_target: string;
  fallback_enabled: boolean;
}

export interface MoveJobItem {
  file_id: string;
  status: 'pending' | 'running' | 'completed' | 'failed' | 'cancelled';
  error?: string;
  code?: string;
  filename?: string;
}

export interface MoveJobState {
  id: string;
  target: 'local' | 'oci';
  status: 'running' | 'completed' | 'cancelled';
  total: number;
  completed: number;
  pending: number;
  failed: number;
  cancelled: number;
  items: MoveJobItem[];
  created_at: string;
  finished_at?: string;
}

export interface IntegrityJobItem {
  file_id: string;
  filename?: string;
  status: 'pending' | 'running' | 'ok' | 'mismatch' | 'missing' | 'skipped_no_hash' | 'error';
  error?: string;
}

export interface IntegrityJobState {
  id: string;
  status: 'running' | 'completed' | 'cancelled';
  total: number;
  checked: number;
  ok_count: number;
  mismatch_count: number;
  missing_count: number;
  error_count: number;
  items: IntegrityJobItem[];
  created_at: string;
  finished_at?: string;
}

export interface OrphanObject {
  storage_type: 'local' | 'oci';
  bucket: string;
  name: string;
  size: number;
  modified_at?: string;
}

export interface ArchiveEntry {
  name: string;
  size: number;
  compressed_size: number;
  is_dir: boolean;
  encrypted?: boolean;
}

export interface ArchiveListing {
  format: string;
  entry_count: number;
  total_uncompressed_bytes: number;
  total_compressed_bytes: number;
  truncated: boolean;
  encrypted: boolean;
  entries: ArchiveEntry[];
}

export interface FileNeighbors {
  prev_id?: string;
  next_id?: string;
  index: number;
  total: number;
  folder_id?: string;
}

export interface OCIDiscoverResult {
  ok: boolean;
  namespace?: string;
  region?: string;
  compartments: Array<{ id: string; name: string }>;
  buckets: Array<{ name: string; namespace: string; compartment_id: string }>;
  warnings?: string[];
  error?: string;
}

export interface OCITestResult {
  ok: boolean;
  namespace?: string;
  region?: string;
  can_read: boolean;
  can_write: boolean;
  error?: string;
}

let csrfToken = '';

function readCSRFCookie(): string {
  const match = document.cookie.match(/(?:^|;\s*)claudy_csrf=([^;]+)/);
  return match ? decodeURIComponent(match[1]) : '';
}

export function getCSRFToken(): string {
  return csrfToken || readCSRFCookie();
}

let managedUserId = '';

export function setManagedUser(id: string | null) {
  managedUserId = id ? id.trim() : '';
}

export function getManagedUser(): string {
  return managedUserId;
}

export function withManagedParam(url: string): string {
  if (!managedUserId) return url;
  const sep = url.includes('?') ? '&' : '?';
  return `${url}${sep}as_user=${encodeURIComponent(managedUserId)}`;
}

function isManagedLibraryRoute(url: string): boolean {
  return (
    url.startsWith('/api/admin/files') ||
    url.startsWith('/api/admin/folders') ||
    url.startsWith('/api/admin/tags') ||
    url.startsWith('/api/admin/shares') ||
    url.startsWith('/api/admin/trash/empty') ||
    url.startsWith('/api/admin/stats')
  );
}

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const method = (init?.method || 'GET').toUpperCase();
  const headers = new Headers(init?.headers);
  if (method !== 'GET' && method !== 'HEAD') {
    const token = getCSRFToken();
    if (token) headers.set('X-CSRF-Token', token);
  }
  if (managedUserId && isManagedLibraryRoute(url)) {
    headers.set('X-Manage-User', managedUserId);
  }
  const res = await fetch(url, { credentials: 'same-origin', ...init, headers });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw Object.assign(new Error(data.error || `Request failed (${res.status})`), {
      status: res.status,
      code: typeof data.code === 'string' ? data.code : undefined,
    });
  }
  return data as T;
}

export interface UploadProgress {
  loaded: number;
  total: number;
  percent: number;
  speedBps: number;
  etaSeconds: number;
}

export interface ResumableHandle {
  promise: Promise<FileItem>;
  cancel: () => void;
}

export const api = {
  getPublicFile(id: string) {
    return request<FileItem>(`/api/files/${encodeURIComponent(id)}`);
  },
  async getPublicText(id: string): Promise<string> {
    const res = await fetch(`/api/files/${encodeURIComponent(id)}/text`, { credentials: 'same-origin' });
    if (!res.ok) throw new Error('Failed to load text content');
    return res.text();
  },
  async me() {
    const res = await request<{
      authenticated: boolean;
      csrf_token?: string;
      user?: UserProfile;
      multi_user?: MultiUserInfo;
    }>('/api/auth/me');
    if (res.csrf_token) csrfToken = res.csrf_token;
    return res;
  },
  async login(password: string, username = '') {
    const res = await request<{
      authenticated: boolean;
      csrf_token?: string;
      user?: UserProfile;
      multi_user?: MultiUserInfo;
    }>('/api/auth/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(username ? { username, password } : { password }),
    });
    if (res.csrf_token) csrfToken = res.csrf_token;
    return res;
  },
  async register(username: string, password: string, inviteCode = '') {
    const res = await request<{
      authenticated: boolean;
      csrf_token?: string;
      user?: UserProfile;
    }>('/api/auth/register', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username, password, invite_code: inviteCode }),
    });
    if (res.csrf_token) csrfToken = res.csrf_token;
    return res;
  },
  async changePassword(current_password: string, new_password: string) {
    const res = await request<{ updated: boolean; csrf_token?: string }>('/api/account/password', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ current_password, new_password }),
    });
    if (res.csrf_token) csrfToken = res.csrf_token;
    return res;
  },
  getMultiUserSettings() {
    return request<MultiUserSettings>('/api/admin/multiuser');
  },
  updateMultiUserSettings(body: MultiUserSettings) {
    return request<MultiUserSettings>('/api/admin/multiuser', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
  },
  listUsers(params?: { q?: string; limit?: number; offset?: number }) {
    const sp = new URLSearchParams();
    if (params?.q) sp.set('q', params.q);
    if (params?.limit) sp.set('limit', String(params.limit));
    if (params?.offset) sp.set('offset', String(params.offset));
    const qs = sp.toString();
    return request<{ users: UserItem[]; total?: number }>(`/api/admin/users${qs ? `?${qs}` : ''}`);
  },
  createUser(body: { username: string; password: string; role: 'admin' | 'user'; quota_bytes: number }) {
    return request<UserItem>('/api/admin/users', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
  },
  updateUser(id: string, body: { role?: 'admin' | 'user'; quota_bytes?: number; disabled?: boolean; password?: string }) {
    return request<UserItem>(`/api/admin/users/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
  },
  deleteUser(id: string) {
    return request<{ deleted: boolean; files_purged: number }>(`/api/admin/users/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },
  listInvites() {
    return request<{ invites: InviteItem[] }>('/api/admin/invites');
  },
  createInvite(body: { role?: 'admin' | 'user'; quota_bytes?: number; expires_hours?: number }) {
    return request<InviteItem>('/api/admin/invites', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
  },
  deleteInvite(id: string) {
    return request<{ deleted: boolean }>(`/api/admin/invites/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },
  listFolderShares(folderId: string) {
    return request<{ shares: FolderShareItem[] }>(`/api/admin/folders/${encodeURIComponent(folderId)}/shares`);
  },
  upsertFolderShare(folderId: string, username: string, permission: 'view' | 'edit') {
    return request<{ shares: FolderShareItem[] }>(`/api/admin/folders/${encodeURIComponent(folderId)}/shares`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username, permission }),
    });
  },
  deleteFolderShare(folderId: string, userId: string) {
    return request<{ revoked: boolean }>(`/api/admin/folders/${encodeURIComponent(folderId)}/shares/${encodeURIComponent(userId)}`, {
      method: 'DELETE',
    });
  },
  listSharedFolders() {
    return request<{ folders: FolderShareItem[] }>('/api/admin/shared-folders');
  },
  async logout(everywhere = false) {
    const res = await request<{ authenticated: boolean }>('/api/auth/logout' + (everywhere ? '?everywhere=1' : ''), { method: 'POST' });
    csrfToken = '';
    return res;
  },
  listFiles(
    params: {
      q?: string;
      kind?: string;
      storage?: string;
      folder_id?: string;
      tag?: string;
      favorite?: boolean;
      pinned?: boolean;
      trashed?: boolean;
      date_from?: string;
      date_to?: string;
      min_size?: number;
      max_size?: number;
      sort?: string;
      dir?: string;
      limit?: number;
      offset?: number;
    },
    signal?: AbortSignal
  ) {
    const sp = new URLSearchParams();
    if (params.q) sp.set('q', params.q);
    if (params.kind && params.kind !== 'all') sp.set('kind', params.kind);
    if (params.storage && params.storage !== 'all') sp.set('storage', params.storage);
    if (params.folder_id) sp.set('folder_id', params.folder_id);
    if (params.tag) sp.set('tag', params.tag);
    if (params.favorite) sp.set('favorite', '1');
    if (params.pinned) sp.set('pinned', '1');
    if (params.trashed) sp.set('trashed', '1');
    if (params.date_from) sp.set('date_from', params.date_from);
    if (params.date_to) sp.set('date_to', params.date_to);
    if (params.min_size && params.min_size > 0) sp.set('min_size', String(params.min_size));
    if (params.max_size && params.max_size > 0) sp.set('max_size', String(params.max_size));
    if (params.sort) sp.set('sort', params.sort);
    if (params.dir) sp.set('dir', params.dir);
    if (params.limit) sp.set('limit', String(params.limit));
    if (params.offset !== undefined && params.offset > 0) sp.set('offset', String(params.offset));
    return request<{ files: FileItem[]; total: number; limit?: number; offset?: number }>(`/api/admin/files?${sp.toString()}`, { signal });
  },
  updateFile(
    id: string,
    payload: {
      original_name?: string;
      pinned?: boolean;
      favorite?: boolean;
      folder_id?: string;
      visibility?: 'public' | 'private';
      tag_ids?: string[];
      retention_days?: number;
      expires_at?: string;
    }
  ) {
    return request<FileItem>(`/api/admin/files/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
  },
  deleteFile(id: string, permanent = false, mode?: 'trash' | 'permanent') {
    const params = new URLSearchParams();
    if (permanent) params.set('permanent', '1');
    if (mode) params.set('mode', mode);
    const qs = params.toString() ? `?${params.toString()}` : '';
    return request<{ deleted: boolean; trashed?: boolean; status?: string; pending_cleanup?: boolean; id: string }>(`/api/admin/files/${encodeURIComponent(id)}${qs}`, {
      method: 'DELETE',
    });
  },
  restoreFile(id: string) {
    return request<FileItem>(`/api/admin/files/${encodeURIComponent(id)}/restore`, {
      method: 'POST',
    });
  },
  moveFile(id: string, target: 'local' | 'oci') {
    return request<FileItem>(`/api/admin/files/${encodeURIComponent(id)}/move`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ target }),
    });
  },
  bulkFiles(
    action: 'delete' | 'permanent_delete' | 'restore' | 'move_folder' | 'favorite' | 'unfavorite' | 'add_tag' | 'remove_tag' | 'pin' | 'unpin' | 'retention' | 'set_visibility',
    ids: string[],
    opts?: { retentionDays?: number; folderId?: string; tagId?: string; visibility?: 'public' | 'private' }
  ) {
    return request<{ affected: number }>('/api/admin/files/bulk', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        action,
        ids,
        retention_days: opts?.retentionDays,
        folder_id: opts?.folderId,
        tag_id: opts?.tagId,
        visibility: opts?.visibility,
      }),
    });
  },
  listFolders(params?: { parent_id?: string; all?: boolean; trashed?: boolean }) {
    const sp = new URLSearchParams();
    if (params?.parent_id) sp.set('parent_id', params.parent_id);
    if (params?.all) sp.set('all', '1');
    if (params?.trashed) sp.set('trashed', '1');
    const qs = sp.toString();
    return request<{ folders: FolderItem[]; breadcrumbs: FolderItem[]; shared_permission?: 'view' | 'edit' }>(`/api/admin/folders${qs ? '?' + qs : ''}`);
  },
  createFolder(name: string, parent_id = '') {
    return request<FolderItem>('/api/admin/folders', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name, parent_id }),
    });
  },
  updateFolder(id: string, payload: { name?: string; parent_id?: string; visibility?: 'public' | 'private' }) {
    return request<FolderItem>(`/api/admin/folders/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
  },
  listShares(params?: { target_type?: 'file' | 'folder'; target_id?: string }) {
    const sp = new URLSearchParams();
    if (params?.target_type) sp.set('target_type', params.target_type);
    if (params?.target_id) sp.set('target_id', params.target_id);
    const qs = sp.toString();
    return request<{ shares: ShareLinkItem[] }>(`/api/admin/shares${qs ? '?' + qs : ''}`);
  },
  createShare(payload: {
    target_type: 'file' | 'folder';
    target_id: string;
    slug?: string;
    label?: string;
    password?: string;
    expires_in_hours?: number;
    expires_at?: string;
    max_downloads?: number;
  }) {
    return request<ShareLinkItem>('/api/admin/shares', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
  },
  updateShare(
    id: string,
    payload: {
      slug?: string;
      label?: string;
      password?: string;
      clear_password?: boolean;
      expires_in_hours?: number;
      expires_at?: string;
      clear_expiry?: boolean;
      max_downloads?: number;
      revoke?: boolean;
    }
  ) {
    return request<ShareLinkItem>(`/api/admin/shares/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
  },
  deleteShare(id: string) {
    return request<{ deleted: boolean }>(`/api/admin/shares/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },
  getPublicShare(key: string, folderId = '') {
    const qs = folderId ? `?folder_id=${encodeURIComponent(folderId)}` : '';
    return request<PublicShareResponse>(`/api/shares/${encodeURIComponent(key)}${qs}`);
  },
  unlockPublicShare(key: string, password: string) {
    return request<{ unlocked: boolean }>(`/api/shares/${encodeURIComponent(key)}/unlock`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ password }),
    });
  },
  deleteFolder(id: string, permanent = false, mode?: 'trash' | 'permanent') {
    const params = new URLSearchParams();
    if (permanent) params.set('permanent', '1');
    if (mode) params.set('mode', mode);
    const qs = params.toString() ? `?${params.toString()}` : '';
    return request<{ deleted?: boolean; trashed?: boolean; status?: string; pending_cleanup?: boolean; pending_cleanup_files?: number; deleted_files?: number; id: string }>(`/api/admin/folders/${encodeURIComponent(id)}${qs}`, {
      method: 'DELETE',
    });
  },
  restoreFolder(id: string) {
    return request<{ restored: boolean; id: string }>(`/api/admin/folders/${encodeURIComponent(id)}/restore`, {
      method: 'POST',
    });
  },
  listTags(q = '') {
    const qs = q ? `?q=${encodeURIComponent(q)}` : '';
    return request<{ tags: TagItem[] }>(`/api/admin/tags${qs}`);
  },
  createTag(name: string, color = '') {
    return request<TagItem>('/api/admin/tags', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name, color }),
    });
  },
  updateTag(id: string, payload: { name?: string; color?: string }) {
    return request<TagItem>(`/api/admin/tags/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
  },
  deleteTag(id: string) {
    return request<{ deleted: boolean; id: string }>(`/api/admin/tags/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },
  getTrashSettings() {
    return request<TrashSettings>('/api/admin/trash/settings');
  },
  updateTrashSettings(payload: { enabled?: boolean; retention_days?: number; max_retention_days?: number }) {
    return request<TrashSettings>('/api/admin/trash/settings', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
  },
  emptyTrash() {
    return request<{ purged: number }>('/api/admin/trash/empty', { method: 'POST' });
  },
  downloadZip(ids: string[]) {
    return api._streamZip({ ids }, 'claudy.zip');
  },
  downloadFolderZip(folderId: string, folderName?: string) {
    const safe = (folderName || 'folder').replace(/[^a-zA-Z0-9._-]+/g, '_') || 'folder';
    return api._streamZip({ folder_id: folderId }, `${safe}.zip`);
  },
  async _streamZip(payload: { ids?: string[]; folder_id?: string }, suggestedName: string) {
    const picker = (window as Window & {
      showSaveFilePicker?: (options: { suggestedName: string }) => Promise<FileSystemFileHandle>;
    }).showSaveFilePicker;
    if (picker) {
      let handle: FileSystemFileHandle;
      try {
        handle = await picker.call(window, { suggestedName });
      } catch (error) {
        if (error instanceof Error && error.name === 'AbortError') return;
        throw error;
      }
      const zipHeaders: Record<string, string> = { 'Content-Type': 'application/json', 'X-CSRF-Token': getCSRFToken() };
      if (managedUserId) zipHeaders['X-Manage-User'] = managedUserId;
      const res = await fetch('/api/admin/files/zip', {
        method: 'POST',
        headers: zipHeaders,
        body: JSON.stringify(payload),
      });
      if (!res.ok || !res.body || !res.headers.get('Content-Type')?.startsWith('application/zip')) {
        const data = res.headers.get('Content-Type')?.includes('application/json')
          ? await res.json().catch(() => null) : null;
        await res.body?.cancel().catch(() => {});
        throw new Error(data?.error || 'ZIP download failed');
      }
      const writer = await handle.createWritable().catch(async error => {
        await res.body?.cancel().catch(() => {});
        throw error;
      });
      await res.body.pipeTo(writer);
      return;
    }

    // Native attachments stay with the browser download manager. Error
    // documents load in the frame and never replace the admin page.
    const token = Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, '0')).join('');
    const key = 'claudy_zip_' + token;
    const frame = document.createElement('iframe');
    frame.hidden = true;
    frame.name = key;
    const form = document.createElement('form');
    form.target = key;
    form.method = 'POST';
    form.action = withManagedParam('/api/admin/files/zip');
    const add = (name: string, value: string) => {
      const field = document.createElement('input');
      field.type = 'hidden';
      field.name = name;
      field.value = value;
      form.append(field);
    };
    add('csrf', getCSRFToken());
    if (payload.folder_id) {
      add('folder_id', payload.folder_id);
    } else if (payload.ids) {
      for (const id of payload.ids) add('id', id);
    }
    add('download', token);
    document.body.append(frame, form);
    await new Promise<void>((resolve, reject) => {
      const finish = (error?: Error) => {
        clearInterval(poll);
        clearTimeout(timeout);
        frame.remove();
        form.remove();
        if (error) reject(error);
        else resolve();
      };
      const poll = setInterval(() => {
        if (document.cookie.split('; ').includes(key + '=1')) {
          document.cookie = key + '=; Path=/; Max-Age=0; Expires=Thu, 01 Jan 1970 00:00:00 GMT';
          finish();
        }
      }, 250);
      const timeout = setTimeout(() => finish(new Error('ZIP download timed out')), 120000);
      frame.onload = () => {
        const doc = frame.contentDocument;
        const text = doc?.body?.textContent;
        if (doc?.URL === 'about:blank' && !text) return;
        let message = 'ZIP download failed';
        try {
          const data = JSON.parse(text || '{}');
          if (typeof data.error === 'string') message = data.error;
        } catch { /* Proxy error pages may contain HTML. */ }
        finish(new Error(message));
      };
      frame.onerror = () => finish(new Error('ZIP download failed'));
      try { form.submit(); }
      catch { finish(new Error('Cannot start ZIP download')); }
    });
  },
  createNote(payload: {
    title: string;
    content: string;
    language: string;
    retention_days?: number;
    pinned?: boolean;
  }) {
    return request<FileItem>('/api/admin/notes', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
  },
  stats() {
    return request<AdminStats>('/api/admin/stats');
  },
  analytics(range: '24h' | '7d' | '30d', scope?: 'server' | 'personal') {
    const sp = new URLSearchParams({ range });
    if (scope) sp.set('scope', scope);
    return request<AnalyticsResponse>(`/api/admin/analytics?${sp.toString()}`);
  },
  analyticsUsers(params?: { q?: string; sort?: string; dir?: string; limit?: number; offset?: number }) {
    const sp = new URLSearchParams();
    if (params?.q) sp.set('q', params.q);
    if (params?.sort) sp.set('sort', params.sort);
    if (params?.dir) sp.set('dir', params.dir);
    if (params?.limit) sp.set('limit', String(params.limit));
    if (params?.offset) sp.set('offset', String(params.offset));
    const qs = sp.toString();
    return request<{ summary: UsersAnalyticsSummary; users: UserAnalyticsRow[]; total: number; limit: number; offset: number }>(
      `/api/admin/analytics/users${qs ? `?${qs}` : ''}`
    );
  },
  analyticsUserDetail(id: string) {
    return request<DetailedUserAnalytics>(`/api/admin/analytics/users/${encodeURIComponent(id)}`);
  },
  listAuditLog(params?: { target_user_id?: string; limit?: number; offset?: number }) {
    const sp = new URLSearchParams();
    if (params?.target_user_id) sp.set('target_user_id', params.target_user_id);
    if (params?.limit) sp.set('limit', String(params.limit));
    if (params?.offset) sp.set('offset', String(params.offset));
    const qs = sp.toString();
    return request<{ entries: AdminAuditEntry[]; total: number }>(`/api/admin/audit-log${qs ? `?${qs}` : ''}`);
  },
  getAccountTrash() {
    return request<AccountTrashPref>('/api/account/trash');
  },
  updateAccountTrash(payload: { enabled?: boolean; retention_days?: number }) {
    return request<AccountTrashPref>('/api/account/trash', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
  },
  sync() {
    return request<{ added: number }>('/api/admin/sync', { method: 'POST' });
  },
  listTokens() {
    return request<{ tokens: APIToken[] }>('/api/admin/tokens');
  },
  createToken(payload: { name: string; scopes: string; expire_days?: number }) {
    return request<{ token: APIToken; secret: string }>('/api/admin/tokens', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
  },
  renameToken(id: string, name: string) {
    return request<{ updated: boolean }>(`/api/admin/tokens/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name }),
    });
  },
  revokeToken(id: string) {
    return request<{ revoked: boolean }>(`/api/admin/tokens/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },
  listBackups() {
    return request<{ backups: BackupInfo[]; last_local_at?: string; last_cloud_at?: string }>('/api/admin/backups');
  },
  createBackup() {
    return request<BackupInfo>('/api/admin/backups', { method: 'POST' });
  },
  setupStatus() {
    return request<{ needed: boolean }>('/api/setup/status');
  },
  info() {
    return request<ServerInfo>('/api/info');
  },
  setupDiscoverOCI(setupToken: string, payload: Record<string, unknown>) {
    return request<OCIDiscoverResult>('/api/setup/oci/discover', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Setup-Token': setupToken },
      body: JSON.stringify(payload),
    });
  },
  setupTestOCI(setupToken: string, payload: Record<string, unknown>) {
    return request<OCITestResult>('/api/setup/oci/test', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Setup-Token': setupToken },
      body: JSON.stringify(payload),
    });
  },
  setupDiscoverS3(setupToken: string, payload: Record<string, unknown>) {
    return request<OCIDiscoverResult>('/api/setup/s3/discover', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Setup-Token': setupToken },
      body: JSON.stringify(payload),
    });
  },
  setupTestS3(setupToken: string, payload: Record<string, unknown>) {
    return request<OCITestResult>('/api/setup/s3/test', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Setup-Token': setupToken },
      body: JSON.stringify(payload),
    });
  },
  async setupComplete(setupToken: string, payload: Record<string, unknown>) {
    const res = await request<{
      completed: boolean;
      authenticated: boolean;
      csrf_token?: string;
      upload_token?: string;
    }>('/api/setup/complete', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Setup-Token': setupToken },
      body: JSON.stringify(payload),
    });
    if (res.csrf_token) csrfToken = res.csrf_token;
    return res;
  },
  getStorageSettings() {
    return request<StorageSettings>('/api/admin/storage');
  },
  adminDiscoverS3(payload: Record<string, unknown>) {
    return request<OCIDiscoverResult>('/api/admin/storage/s3/discover', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
  },
  adminTestS3(payload: Record<string, unknown>) {
    return request<OCITestResult>('/api/admin/storage/s3/test', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
  },
  updateStorageSettings(payload: {
    mode?: string;
    object_provider?: string;
    routing_images?: string;
    routing_videos?: string;
    routing_files?: string;
    storage_rules?: StorageRules;
    s3?: Record<string, unknown>;
  }) {
    return request<{ mode: string; routing: StorageSettings['routing']; storage_rules?: StorageRules }>('/api/admin/storage', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
  },
  startBulkMove(fileIds: string[], target: 'local' | 'oci') {
    return request<MoveJobState>('/api/admin/storage/moves', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ file_ids: fileIds, target }),
    });
  },
  getMoveJob() {
    return request<{ job: MoveJobState | null }>('/api/admin/storage/moves');
  },
  cancelMoveJob(id: string) {
    return request<MoveJobState>(`/api/admin/storage/moves/${encodeURIComponent(id)}/cancel`, { method: 'POST' });
  },
  retryMoveJob(id: string) {
    return request<MoveJobState>(`/api/admin/storage/moves/${encodeURIComponent(id)}/retry`, { method: 'POST' });
  },
  startIntegrityCheck(fileIds: string[]) {
    return request<IntegrityJobState>('/api/admin/storage/integrity', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ file_ids: fileIds }),
    });
  },
  getIntegrityJob() {
    return request<{ job: IntegrityJobState | null }>('/api/admin/storage/integrity');
  },
  cancelIntegrityJob(id: string) {
    return request<IntegrityJobState>(`/api/admin/storage/integrity/${encodeURIComponent(id)}/cancel`, { method: 'POST' });
  },
  scanOrphans(scope: 'local' | 'cloud') {
    return request<{ scope: string; orphans: OrphanObject[]; truncated: boolean }>('/api/admin/storage/orphans/scan', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ scope }),
    });
  },
  deleteOrphan(obj: { storage_type: 'local' | 'oci'; bucket: string; name: string }) {
    return request<{ deleted: boolean }>('/api/admin/storage/orphans', {
      method: 'DELETE',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ...obj, confirm: true }),
    });
  },
  getFileArchive(id: string) {
    return request<ArchiveListing>(`/api/files/${encodeURIComponent(id)}/archive`);
  },
  getFileNeighbors(id: string) {
    return request<FileNeighbors>(`/api/admin/files/${encodeURIComponent(id)}/neighbors`);
  },
  getUpdateStatus() {
    return request<UpdateStatus>('/api/admin/update');
  },
  setUpdateMode(mode: UpdateMode) {
    return request<UpdateStatus>('/api/admin/update/settings', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ mode }),
    });
  },
  checkForUpdates() {
    return request<UpdateStatus>('/api/admin/update/check', {
      method: 'POST',
    });
  },
  installUpdate() {
    return request<UpdateStatus>('/api/admin/update/install', {
      method: 'POST',
    });
  },
  getUploadPolicy() {
    return request<UploadPolicy>('/api/admin/policies/upload');
  },
  updateUploadPolicy(body: {
    blocked_extensions?: string[];
    strip_exif?: boolean;
    optimize_images?: boolean;
    webdav_enabled?: boolean;
  }) {
    return request<UploadPolicy>('/api/admin/policies/upload', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
  },
  uploadFromURL(body: {
    url: string;
    folder_id?: string;
    storage?: string;
    retention_days?: number;
    pinned?: boolean;
  }) {
    return request<{
      id: string;
      url: string;
      raw_url: string;
      filename: string;
      original_name?: string;
      size: number;
      type?: string;
      kind: string;
      storage_type: string;
    }>('/api/admin/upload-url', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
  },
  passkeyStatus() {
    return request<{ available: boolean; has_passkeys: boolean }>('/api/auth/passkey/status');
  },
  listPasskeys() {
    return request<{ passkeys: PasskeyItem[] }>('/api/account/passkeys');
  },
  passkeyRegisterBegin() {
    return request<PasskeyRegisterBeginResponse>('/api/account/passkeys/register/begin', {
      method: 'POST',
    });
  },
  passkeyRegisterFinish(body: {
    challenge_token: string;
    name: string;
    client_data_json: string;
    attestation_object: string;
    transports: string[];
  }) {
    return request<{ passkey: PasskeyItem }>('/api/account/passkeys/register/finish', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
  },
  deletePasskey(id: string) {
    return request<{ deleted: boolean }>(`/api/account/passkeys/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },
  passkeyLoginBegin(username?: string) {
    return request<PasskeyLoginBeginResponse>('/api/auth/passkey/login/begin', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: username || '' }),
    });
  },
  async passkeyLoginFinish(body: {
    challenge_token: string;
    credential_id: string;
    client_data_json: string;
    authenticator_data: string;
    signature: string;
  }) {
    const res = await request<{ authenticated: boolean; csrf_token?: string; user?: UserProfile; multi_user?: MultiUserInfo }>(
      '/api/auth/passkey/login/finish',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      }
    );
    if (res.csrf_token) csrfToken = res.csrf_token;
    return res;
  },

  /**
   * Resumable chunked upload for files > 8 MB (with retry & cancel),
   * falling back to single-shot multipart for small files.
   */
  uploadSmart(
    file: File,
    opts: { storage?: string; retentionDays?: number; pinned?: boolean; folderId?: string },
    onProgress?: (p: UploadProgress) => void
  ): ResumableHandle {
    const controller = new AbortController();
    let activeXhr: XMLHttpRequest | null = null;
    let sessionId = '';
    let cancelled = false;

    const cancel = () => {
      cancelled = true;
      controller.abort();
      if (activeXhr) activeXhr.abort();
      if (sessionId) {
        fetch(`/api/uploads/${encodeURIComponent(sessionId)}`, {
          method: 'DELETE',
          credentials: 'same-origin',
          headers: { 'X-CSRF-Token': getCSRFToken() },
        }).catch(() => {});
      }
    };

    const startTime = performance.now();
    const emit = (loaded: number, total: number) => {
      if (!onProgress) return;
      const elapsed = Math.max(0.05, (performance.now() - startTime) / 1000);
      const speedBps = loaded / elapsed;
      const etaSeconds = speedBps > 0 ? Math.max(0, (total - loaded) / speedBps) : 0;
      onProgress({
        loaded,
        total,
        percent: total > 0 ? Math.min(100, Math.round((loaded / total) * 100)) : 0,
        speedBps,
        etaSeconds,
      });
    };

    // Small files (<= 8 MB): direct multipart POST /api/admin/upload
    if (file.size <= 8 * 1024 * 1024) {
      const promise = new Promise<FileItem>((resolve, reject) => {
        const xhr = new XMLHttpRequest();
        activeXhr = xhr;
        const sp = new URLSearchParams();
        if (opts.storage) sp.set('storage', opts.storage);
        if (opts.retentionDays !== undefined) sp.set('retention_days', String(opts.retentionDays));
        if (opts.pinned) sp.set('pinned', '1');
        if (opts.folderId) sp.set('folder_id', opts.folderId);
        xhr.open('POST', `/api/admin/upload?${sp.toString()}`);
        xhr.withCredentials = true;
        xhr.setRequestHeader('X-CSRF-Token', getCSRFToken());
        xhr.upload.onprogress = (e) => {
          if (e.lengthComputable) emit(e.loaded, e.total);
        };
        xhr.onload = () => {
          try {
            const data = JSON.parse(xhr.responseText || '{}');
            if (xhr.status >= 200 && xhr.status < 300) resolve(data as FileItem);
            else reject(new Error(data.error || `Upload failed (${xhr.status})`));
          } catch {
            reject(new Error(`Upload failed (${xhr.status})`));
          }
        };
        xhr.onerror = () => reject(new Error('Network error during upload'));
        xhr.onabort = () => reject(new Error('Upload cancelled'));
        const fd = new FormData();
        fd.append('file', file);
        xhr.send(fd);
      });
      return { promise, cancel };
    }

    // Large files (> 8 MB): Resumable chunked upload via /api/uploads
    const promise = (async (): Promise<FileItem> => {
      try {
        const initRes = await request<{ id: string; chunk_size: number; offset: number }>('/api/uploads', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            filename: file.name,
            size: file.size,
            storage: opts.storage || '',
            retention_days: opts.retentionDays,
            pinned: !!opts.pinned,
            folder_id: opts.folderId || '',
          }),
          signal: controller.signal,
        });
        sessionId = initRes.id;
        const chunkSize = initRes.chunk_size || 8 * 1024 * 1024;
        let offset = initRes.offset || 0;
        let stalledConflicts = 0;

        while (offset < file.size) {
          if (cancelled) throw new Error('Upload cancelled');
          const end = Math.min(file.size, offset + chunkSize);
          const slice = file.slice(offset, end);

          let attempts = 0;
          while (true) {
            if (cancelled) throw new Error('Upload cancelled');
            attempts++;
            try {
              const res = await fetch(`/api/uploads/${encodeURIComponent(sessionId)}`, {
                method: 'PATCH',
                credentials: 'same-origin',
                headers: {
                  'X-CSRF-Token': getCSRFToken(),
                  'Upload-Offset': String(offset),
                  'Content-Type': 'application/octet-stream',
                },
                body: slice,
                signal: controller.signal,
              });
              if (res.status === 409) {
                const serverOff = Number(res.headers.get('Upload-Offset') || offset);
                if (serverOff <= offset) {
                  stalledConflicts++;
                  if (stalledConflicts >= 5) {
                    throw new Error('Upload stalled: server offset did not advance');
                  }
                } else {
                  stalledConflicts = 0;
                }
                offset = serverOff;
                break;
              }
              if (!res.ok) {
                const err = await res.json().catch(() => ({}));
                throw new Error(err.error || `Chunk failed (${res.status})`);
              }
              stalledConflicts = 0;
              offset = end;
              emit(offset, file.size);
              break;
            } catch (err) {
              if (cancelled || (err instanceof DOMException && err.name === 'AbortError')) {
                throw new Error('Upload cancelled');
              }
              if (attempts >= 3 || stalledConflicts >= 5) throw err;
              await new Promise((r) => setTimeout(r, 800 * attempts));
            }
          }
        }

        const completed = await request<FileItem>(`/api/uploads/${encodeURIComponent(sessionId)}/complete`, {
          method: 'POST',
          signal: controller.signal,
        });
        sessionId = '';
        return completed;
      } catch (err) {
        if (sessionId && !cancelled) {
          const deadSession = sessionId;
          sessionId = '';
          fetch(`/api/uploads/${encodeURIComponent(deadSession)}`, {
            method: 'DELETE',
            credentials: 'same-origin',
            headers: { 'X-CSRF-Token': getCSRFToken() },
          }).catch(() => {});
        }
        if (cancelled || (err instanceof DOMException && err.name === 'AbortError')) {
          throw new Error('Upload cancelled');
        }
        throw err;
      }
    })();

    return { promise, cancel };
  },
};
