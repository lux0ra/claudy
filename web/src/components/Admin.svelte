<script lang="ts">
  import { onMount, tick, type Component } from 'svelte';
  import { flip } from 'svelte/animate';
  import { fade, fly } from 'svelte/transition';
  import {
    AlertTriangle,
    ArrowLeftRight,
    BarChart3,
    Check,
    CheckSquare,
    ChevronDown,
    ChevronLeft,
    ChevronRight,
    Clock,
    Cloud,
    Copy,
    Cpu,
    Download,
    ExternalLink,
    File as FileIcon,
    FileArchive,
    FileCode2,
    FileText,
    Film,
    Fingerprint,
    Folder,
    FolderInput,
    FolderPlus,
    HardDrive,
    Image as ImageIcon,
    LayoutGrid,
    Link2,
    List,
    Lock,
    LogOut,
    MemoryStick,
    MoreHorizontal,
    Music,
    PanelLeft,
    Pencil,
    Pin,
    PinOff,
    QrCode,
    RefreshCw,
    RotateCcw,
    Search,
    Settings as SettingsIcon,
    Share2,
    SlidersHorizontal,
    Star,
    StickyNote,
    Tag,
    Trash2,
    Upload,
    Users,
    X,
  } from 'lucide-svelte';
  import Logo from './Logo.svelte';
  import LanguageToggle from './LanguageToggle.svelte';
  import ThemeToggle from './ThemeToggle.svelte';
  import Footer from './Footer.svelte';
  import NoteEditorModal from './NoteEditorModal.svelte';
  import QrCodeModal from './QrCodeModal.svelte';
  import CommandPalette from './CommandPalette.svelte';
  import LoadingSkeleton from './LoadingSkeleton.svelte';
  import { contentMotion, createTabTransition, iosEase, smoothSlide } from '../lib/content-motion';
  import { loadAppearance, saveAppearance } from '../lib/appearance';
  import { isWebAuthnSupported, loginWithPasskey } from '../lib/webauthn';
  import FileSidebar, { type SidebarSection } from './sidebar/FileSidebar.svelte';
  import {
    api,
    setManagedUser,
    withManagedParam,
    type AdminStats,
    type FileItem,
    type FolderItem,
    type FolderShareItem,
    type MultiUserInfo,
    type ResumableHandle,
    type IntegrityJobState,
    type MoveJobState,
    type TagItem,
    type UserProfile,
  } from '../lib/api';
  import {
    copyImageToClipboard,
    copyToClipboard,
    extractSingleHttpUrl,
    formatDuration,
    formatMarkdownLink,
  } from '../lib/utils';
  import {
    formatBytes,
    formatDate,
    formatETA,
    formatRetention,
    formatSpeed,
    t,
    tp,
    translateError,
  } from '../lib/i18n/index.svelte';

  let { initialTab = 'files' }: { initialTab?: 'files' | 'analytics' | 'settings' } = $props();

  let authenticated = $state(false);
  let checkingAuth = $state(true);
  let setupNeeded = $state(false);
  let SetupWizardComp = $state<Component<{ onComplete: () => void }> | null>(null);
  let password = $state('');
  let loginUsername = $state('');
  let authMode = $state<'login' | 'register'>('login');
  let regInviteCode = $state('');
  let loginError = $state('');
  let loggingIn = $state(false);
  let passkeyAvailable = $state(false);
  let passkeyLoggingIn = $state(false);
  let paletteOpen = $state(false);
  let urlUploadOpen = $state(false);
  let urlUploadValue = $state('');
  let urlUploading = $state(false);
  let urlInputEl = $state<HTMLInputElement | null>(null);
  let sharedPendingFiles = $state<File[]>([]);
  let currentUser = $state<UserProfile | null>(null);

  $effect(() => {
    if (urlUploadOpen) {
      requestAnimationFrame(() => urlInputEl?.focus());
    }
  });

  function refreshPasskeyStatus() {
    if (!isWebAuthnSupported()) {
      passkeyAvailable = false;
      return;
    }
    api
      .passkeyStatus()
      .then((r) => (passkeyAvailable = !!(r.available && r.has_passkeys)))
      .catch(() => (passkeyAvailable = false));
  }
  let multiUser = $state<MultiUserInfo>({ enabled: false, registration_mode: 'closed' });
  let sharedFolders = $state<FolderShareItem[]>([]);
  let sharedFolderPerm = $state<'view' | 'edit' | ''>('');

  let activeTab = $state<'files' | 'analytics' | 'settings'>('files');
  let visibleTab = $state<'files' | 'analytics' | 'settings'>('files');
  let mainStageEl = $state<HTMLElement | null>(null);
  const mainTabTransition = createTabTransition({ exitMs: 95, enterMs: 210 });
  let managedUser = $state<{ id: string; username: string; role: 'admin' | 'user' } | null>(null);
  let managedReturnTo = $state<{ tab: 'settings' | 'analytics'; search: string } | null>(null);
  let analyticsUserRequest = $state<{ id: string }>();

  let AnalyticsComp = $state<Component<{
    stats?: AdminStats | null;
    currentUser?: UserProfile | null;
    userRequest?: { id: string };
    onManageUserFiles?: (user: { id: string; username: string; role: 'admin' | 'user' }) => void;
  }> | null>(null);
  let SettingsComp = $state<Component<{
    currentUser?: UserProfile | null;
    quotaUsedBytes?: number;
    multiUserEnabled?: boolean;
    stats?: AdminStats | null;
    onToast: (msg: string, kind?: 'ok' | 'err') => void;
    onLogoutAll?: () => void;
    onMultiUserChanged?: (enabled: boolean, mode: 'closed' | 'invite' | 'open') => void;
    onManageUserFiles?: (user: { id: string; username: string; role: 'admin' | 'user' }) => void;
    onViewUserAnalytics?: (user: { id: string; username: string }) => void;
  }> | null>(null);

  let files = $state<FileItem[]>([]);
  let total = $state(0);
  let stats = $state<AdminStats | null>(null);
  let loadingFiles = $state(false);
  let listAbort: AbortController | null = null;

  // Section navigation inside Files: All files, Favorites, Recent, Folders, Trash
  type FileSection = SidebarSection;
  function loadSavedNav(): { section: FileSection; folderId: string } {
    try {
      const raw = localStorage.getItem('claudy-nav-state');
      if (raw) {
        const parsed = JSON.parse(raw);
        if (['all', 'recent', 'folders', 'favorites', 'trash'].includes(parsed?.section)) {
          return { section: parsed.section, folderId: typeof parsed.folderId === 'string' ? parsed.folderId : '' };
        }
      }
    } catch { /* ignore */ }
    return { section: 'all', folderId: '' };
  }
  function loadExpandedFolders(): Set<string> {
    try {
      const raw = localStorage.getItem('claudy-expanded-folders');
      if (raw) {
        const arr = JSON.parse(raw);
        if (Array.isArray(arr)) return new Set(arr.filter((x) => typeof x === 'string'));
      }
    } catch { /* ignore */ }
    return new Set();
  }
  const initialNav = loadSavedNav();
  let section = $state<FileSection>(initialNav.section);
  let sidebarCollapsed = $state(localStorage.getItem('claudy-sidebar-collapsed') === '1');
  let mobileSidebarOpen = $state(false);
  let expandedFolderIds = $state<Set<string>>(loadExpandedFolders());
  let sharedChildrenMap = $state<Map<string, FolderItem[]>>(new Map());
  const isReadOnlyShared = $derived(section === 'folders' && sharedFolderPerm === 'view');
  const isSharedEdit = $derived(section === 'folders' && sharedFolderPerm === 'edit');
  const isOwnedFile = $derived(!isReadOnlyShared && !isSharedEdit);
  let currentFolderId = $state(initialNav.section === 'folders' ? initialNav.folderId : '');
  let newFolderParentId = $state('');
  let folders = $state<FolderItem[]>([]);
  let allFolders = $state<FolderItem[]>([]);
  let breadcrumbs = $state<FolderItem[]>([]);
  let tags = $state<TagItem[]>([]);
  let selectedTagId = $state('');

  const TAG_COLORS = ['', 'zinc', 'red', 'amber', 'emerald', 'sky', 'indigo', 'violet', 'rose'] as const;
  function tagDotClass(color?: string): string {
    switch (color) {
      case 'red': return 'bg-red-500';
      case 'amber': return 'bg-amber-500';
      case 'emerald': return 'bg-emerald-500';
      case 'sky': return 'bg-sky-500';
      case 'indigo': return 'bg-indigo-500';
      case 'violet': return 'bg-violet-500';
      case 'rose': return 'bg-rose-500';
      case 'zinc': return 'bg-zinc-400';
      default: return 'bg-muted-foreground/50';
    }
  }

  // Filters, sorting & pagination
  let searchQuery = $state('');
  let searchInputEl = $state<HTMLInputElement | null>(null);
  let kindFilter = $state<string>('all');
  let storageFilter = $state<'all' | 'local' | 'oci'>('all');
  let pinnedOnly = $state(false);
  let showAdvFilters = $state(false);
  let dateFrom = $state('');
  let dateTo = $state('');
  let minSizeMB = $state('');
  let maxSizeMB = $state('');
  let sortBy = $state<'date' | 'name' | 'size' | 'expiry' | 'deleted'>('date');
  let sortDir = $state<'desc' | 'asc'>('desc');
  const PAGE_SIZE = 60;
  let pageOffset = $state(0);
  let viewMode = $state<'grid' | 'list'>(
    (localStorage.getItem('claudy-view') as 'grid' | 'list') || 'grid'
  );

  // Drag & drop between folders
  let dragItem = $state<{ kind: 'file' | 'folder'; id: string } | null>(null);
  let dropTargetFolderId = $state<string | null>(null);
  let lastSelectedId = $state<string>('');

  // Folder / Tag / Trash modals
  let newFolderOpen = $state(false);
  let newFolderName = $state('');
  let renameFolderTarget = $state<FolderItem | null>(null);
  let renameFolderValue = $state('');
  let moveModalFiles = $state<string[] | null>(null);
  let moveFolderTarget = $state<FolderItem | null>(null);
  let moveTargetFolderId = $state('');
  let tagEditorFile = $state<FileItem | null>(null);
  let tagEditorInitial = $state<Set<string>>(new Set());
  let tagEditorSelected = $state<Set<string>>(new Set());
  let tagInput = $state('');
  let tagManagerOpen = $state(false);
  let newTagName = $state('');
  let newTagColor = $state('');
  let emptyTrashOpen = $state(false);
  let deletePermanent = $state(false);
  let deleteFolderTarget = $state<FolderItem | null>(null);
  let deletingFolder = $state(false);
  const trashEnabled = $derived(stats?.storage?.trash_enabled ?? true);
  // Derive current folder label for mobile header (UX-04) with instant fallback before breadcrumbs load.
  const currentFolderName = $derived.by(() => {
    if (!currentFolderId) return '';
    if (breadcrumbs.length > 0) return breadcrumbs[breadcrumbs.length - 1].name;
    const owned = allFolders.find((f) => f.id === currentFolderId);
    if (owned) return owned.name;
    const shared = sharedFolders.find((sf) => sf.folder_id === currentFolderId);
    if (shared) return shared.folder_name || shared.folder_id;
    return '';
  });
  const parentFolderId = $derived(breadcrumbs.length >= 2 ? breadcrumbs[breadcrumbs.length - 2].id : '');
  let ShareModalComp = $state<Component<{
    targetType: 'file' | 'folder';
    targetId: string;
    targetName: string;
    visibility?: 'public' | 'private';
    effectivePrivate?: boolean;
    directUrl?: string;
    multiUserEnabled?: boolean;
    onVisibilityChanged: (next: 'public' | 'private') => void;
    onClose: () => void;
    onToast: (msg: string, kind?: 'ok' | 'err') => void;
  }> | null>(null);
  let qrFileTarget = $state<{ url: string; title: string } | null>(null);
  let shareTarget = $state<{
    type: 'file' | 'folder';
    id: string;
    name: string;
    visibility: 'public' | 'private';
    effectivePrivate: boolean;
    directUrl?: string;
  } | null>(null);

  async function openShareModal(target: {
    type: 'file' | 'folder';
    id: string;
    name: string;
    visibility?: 'public' | 'private';
    effectivePrivate?: boolean;
    directUrl?: string;
  }) {
    shareTarget = {
      type: target.type,
      id: target.id,
      name: target.name,
      visibility: target.visibility === 'private' ? 'private' : 'public',
      effectivePrivate: !!target.effectivePrivate || target.visibility === 'private',
      directUrl: target.directUrl,
    };
    if (!ShareModalComp) {
      const mod = await import('./ShareModal.svelte');
      ShareModalComp = mod.default;
    }
  }

  // Pre-upload options & queue
  let uploadStorage = $state<'' | 'local' | 'oci'>('');
  let uploadRetention = $state<number>(30);
  let uploadPinned = $state(false);
  let dragActive = $state(false);
  let showUploadOptions = $state(false);
  let showMobileStats = $state(false);
  let selectionMode = $state(false);
  let showBulkMore = $state(false);
  let fileInputEl = $state<HTMLInputElement | null>(null);

  interface QueueItem {
    uid: string;
    file: File;
    status: 'queued' | 'uploading' | 'done' | 'error' | 'cancelled';
    percent: number;
    speedBps: number;
    etaSeconds: number;
    error?: string;
    handle?: ResumableHandle;
    storage?: string;
    retentionDays: number;
    pinned: boolean;
    folderId?: string;
  }
  let queue = $state<QueueItem[]>([]);
  let activeUploads = 0;
  const MAX_CLIENT_CONCURRENT = 2;

  // Multi-select
  let selectedIds = $state<Set<string>>(new Set());

  // Modals & menus
  let menuFileId = $state<string | null>(null);
  let fileSidebar = $state<{ closeCtx: () => void }>();
  let fileMenu = $state<HTMLDivElement>();
  let anchoredFileMenu = $state(false);

  async function openFileMenu(event: MouseEvent, fileId: string) {
    fileSidebar?.closeCtx();
    const contextClick = event.type === 'contextmenu';
    if (contextClick) event.preventDefault();
    else event.stopPropagation();
    if (!contextClick && menuFileId === fileId) {
      menuFileId = null;
      return;
    }

    const trigger = (event.currentTarget as HTMLElement).getBoundingClientRect();
    const point = contextClick && (event.clientX || event.clientY)
      ? { x: event.clientX, y: event.clientY }
      : { x: trigger.left, y: trigger.bottom };
    anchoredFileMenu = contextClick || matchMedia('(pointer: fine)').matches;
    menuFileId = fileId;
    if (!anchoredFileMenu) return;

    await tick();
    if (menuFileId !== fileId || !fileMenu) return;
    const { width, height } = fileMenu.getBoundingClientRect();
    const x = Math.max(8, Math.min(point.x, document.documentElement.clientWidth - width - 8));
    const y = Math.max(8, Math.min(point.y, window.innerHeight - height - 8));
    fileMenu.style.left = `${x}px`;
    fileMenu.style.top = `${y}px`;
    fileMenu.focus({ preventScroll: true });
  }
  let deleteTarget = $state<FileItem | null>(null);
  let bulkDeleteOpen = $state(false);
  let deleting = $state(false);
  let renameTarget = $state<FileItem | null>(null);
  let renameValue = $state('');
  let retentionTarget = $state<FileItem | null>(null);
  let retentionChoice = $state<string>('30');
  let customExpiryDate = $state('');
  let noteOpen = $state(false);
  let noteInitTitle = $state('');
  let noteInitContent = $state('');
  let noteInitLang = $state('markdown');
  let syncing = $state(false);

  let toast = $state<{ msg: string; kind: 'ok' | 'err' } | null>(null);
  let toastTimer: ReturnType<typeof setTimeout> | null = null;
  let searchTimer: ReturnType<typeof setTimeout> | null = null;
  let statsInterval: ReturnType<typeof setInterval> | null = null;

  function showToast(msg: string, kind: 'ok' | 'err' = 'ok') {
    toast = { msg, kind };
    if (toastTimer) clearTimeout(toastTimer);
    toastTimer = setTimeout(() => (toast = null), 2800);
  }

  function resetFileWorkspaceState() {
    files = [];
    total = 0;
    folders = [];
    allFolders = [];
    breadcrumbs = [];
    tags = [];
    selectedTagId = '';
    currentFolderId = '';
    section = 'all';
    pageOffset = 0;
    selectedIds = new Set();
    lastSelectedId = '';
    menuFileId = null;
    sharedFolderPerm = '';
    sharedChildrenMap = new Map();
  }

  async function enterManagedMode(user: { id: string; username: string; role: 'admin' | 'user' }, fromTab: 'settings' | 'analytics') {
    managedReturnTo = { tab: fromTab, search: window.location.search };
    managedUser = user;
    setManagedUser(user.id);
    resetFileWorkspaceState();
    ++pageRequest;
    activeTab = 'files';
    if (mainStageEl && visibleTab !== 'files') {
      mainTabTransition.run(mainStageEl, () => {
        visibleTab = 'files';
      });
    } else {
      mainTabTransition.cancel();
      visibleTab = 'files';
    }
    if (window.location.pathname !== '/') {
      window.history.pushState({}, '', '/');
    }
    await loadAll();
  }

  async function exitManagedMode() {
    const ret = managedReturnTo;
    managedReturnTo = null;
    managedUser = null;
    setManagedUser(null);
    resetFileWorkspaceState();
    if (ret) {
      const targetPath = `/${ret.tab}${ret.search || ''}`;
      window.history.pushState({}, '', targetPath);
      await switchTab(ret.tab, false);
      loadStats();
    } else {
      await loadAll();
    }
  }

  async function openUserAnalytics(user: { id: string; username: string }) {
    analyticsUserRequest = { id: user.id };
    if (managedUser) {
      managedUser = null;
      managedReturnTo = null;
      setManagedUser(null);
    }
    window.history.pushState({}, '', `/analytics?tab=users&user=${encodeURIComponent(user.id)}`);
    await switchTab('analytics', false);
  }

  let pageRequest = 0;

  async function switchTab(tab: 'files' | 'analytics' | 'settings', push = true) {
    const request = ++pageRequest;
    try {
      if (tab === 'analytics' && !AnalyticsComp) {
        const mod = await import('./Analytics.svelte');
        AnalyticsComp = mod.default;
      }
      if (tab === 'settings' && !SettingsComp) {
        const mod = await import('./Settings.svelte');
        SettingsComp = mod.default;
      }
    } catch (error) {
      if (request === pageRequest) showToast(translateError(error), 'err');
      return;
    }
    if (request !== pageRequest) return;
    if (tab !== 'files' && managedUser) {
      managedUser = null;
      managedReturnTo = null;
      setManagedUser(null);
      resetFileWorkspaceState();
    }
    const tabChanged = tab !== visibleTab;
    activeTab = tab;
    if (mainStageEl && tabChanged) {
      mainTabTransition.run(mainStageEl, () => {
        visibleTab = tab;
      });
    } else {
      mainTabTransition.cancel();
      visibleTab = tab;
    }
    const path = tab === 'files' ? '/' : `/${tab}`;
    if (push && window.location.pathname !== path) {
      window.history.pushState({}, '', path);
    }
    if (tab === 'files' && authenticated && multiUser.enabled && !managedUser) {
      loadSharedFolders();
    }
  }

  function setView(mode: 'grid' | 'list') {
    viewMode = mode;
    localStorage.setItem('claudy-view', mode);
  }

  async function loadAll() {
    await Promise.all([loadFiles(), loadFolders(), loadTags(), loadStats()]);
  }

  let sharedFoldersInFlight: Promise<void> | null = null;
  let lastSharedFoldersAt = 0;

  async function loadSharedFolders(force = false) {
    if (!multiUser.enabled) {
      sharedFolders = [];
      return;
    }
    if (!force && Date.now() - lastSharedFoldersAt < 2000 && sharedFolders.length > 0) {
      return;
    }
    if (sharedFoldersInFlight) return sharedFoldersInFlight;
    sharedFoldersInFlight = (async () => {
      try {
        const r = await api.listSharedFolders();
        sharedFolders = r.folders;
        lastSharedFoldersAt = Date.now();
      } catch {
        // non-critical
      } finally {
        sharedFoldersInFlight = null;
      }
    })();
    return sharedFoldersInFlight;
  }

  function persistNavState() {
    try {
      localStorage.setItem('claudy-nav-state', JSON.stringify({ section, folderId: currentFolderId }));
    } catch { /* ignore */ }
  }

  function persistExpandedFolders() {
    try {
      localStorage.setItem('claudy-expanded-folders', JSON.stringify(Array.from(expandedFolderIds)));
    } catch { /* ignore */ }
  }

  function toggleSidebar() {
    if (window.innerWidth < 1024) {
      mobileSidebarOpen = !mobileSidebarOpen;
    } else {
      sidebarCollapsed = !sidebarCollapsed;
      try {
        localStorage.setItem('claudy-sidebar-collapsed', sidebarCollapsed ? '1' : '0');
      } catch { /* ignore */ }
    }
  }

  async function toggleFolderExpand(id: string, isShared: boolean) {
    const next = new Set(expandedFolderIds);
    if (next.has(id)) {
      next.delete(id);
    } else {
      next.add(id);
      if (isShared && !sharedChildrenMap.has(id)) {
        try {
          const res = await api.listFolders({ parent_id: id });
          const nextMap = new Map(sharedChildrenMap);
          nextMap.set(id, res.folders);
          sharedChildrenMap = nextMap;
        } catch { /* ignore */ }
      }
    }
    expandedFolderIds = next;
    persistExpandedFolders();
  }

  function openNewFolderModal(parentId: string) {
    newFolderParentId = parentId;
    newFolderName = '';
    newFolderOpen = true;
  }

  async function loadFolders(refreshTree = true) {
    try {
      const needAll = refreshTree || allFolders.length === 0;
      const curPromise = api.listFolders(section === 'trash' ? { trashed: true } : { parent_id: currentFolderId });
      const allPromise = needAll ? api.listFolders({ all: true }) : Promise.resolve(null);
      const [curRes, allRes] = await Promise.all([curPromise, allPromise]);
      folders = curRes.folders;
      breadcrumbs = section === 'folders' ? curRes.breadcrumbs : [];
      sharedFolderPerm = section === 'folders' && curRes.shared_permission ? curRes.shared_permission : '';
      if (allRes) {
        allFolders = allRes.folders;
      }
      // Keep shared folder children fresh when browsing inside a shared tree.
      if (section === 'folders' && sharedFolderPerm && currentFolderId) {
        const nextMap = new Map(sharedChildrenMap);
        nextMap.set(currentFolderId, curRes.folders);
        sharedChildrenMap = nextMap;
      }
      // Auto-expand ancestor breadcrumbs so active deep folder is visible in the tree.
      if (section === 'folders' && curRes.breadcrumbs.length > 1) {
        let changed = false;
        const next = new Set(expandedFolderIds);
        for (let i = 0; i < curRes.breadcrumbs.length - 1; i++) {
          if (!next.has(curRes.breadcrumbs[i].id)) {
            next.add(curRes.breadcrumbs[i].id);
            changed = true;
          }
        }
        if (changed) {
          expandedFolderIds = next;
          persistExpandedFolders();
        }
      }
    } catch {
      // If saved folder was deleted or revoked, fall back to All files cleanly.
      if (section === 'folders' && currentFolderId) {
        section = 'all';
        currentFolderId = '';
        persistNavState();
        loadFiles();
      }
    }
  }

  async function loadTags() {
    try {
      const res = await api.listTags();
      tags = res.tags;
    } catch {
      // non-critical
    }
  }

  function switchSection(next: FileSection, folderId = '') {
    section = next;
    currentFolderId = next === 'folders' ? folderId : '';
    if (next !== 'all' && next !== 'recent') selectedTagId = '';
    pageOffset = 0;
    selectedIds = new Set();
    lastSelectedId = '';
    if (next === 'trash' && sortBy !== 'deleted') sortBy = 'deleted';
    else if (next === 'recent') {
      sortBy = 'date';
      sortDir = 'desc';
    } else if (next !== 'trash' && sortBy === 'deleted') sortBy = 'date';
    persistNavState();
    Promise.all([loadFiles(), loadFolders(false)]);
  }

  function openFolder(id: string) {
    section = 'folders';
    currentFolderId = id;
    pageOffset = 0;
    selectedIds = new Set();
    lastSelectedId = '';
    persistNavState();
    Promise.all([loadFiles(), loadFolders(false)]);
  }

  function selectSidebarTag(tagId: string) {
    selectedTagId = tagId;
    if (tagId && (section === 'trash' || section === 'folders')) {
      section = 'all';
      currentFolderId = '';
      persistNavState();
    }
    pageOffset = 0;
    loadFiles();
  }

  const fileScope = $derived(JSON.stringify([section, section === 'folders' ? currentFolderId : '', managedUser?.id]));
  let loadedFileScope = $state('');
  let animateFileReorder = $state(true);

  async function loadFiles() {
    if (listAbort) listAbort.abort();
    const request = new AbortController();
    listAbort = request;
    const scope = fileScope;
    loadingFiles = true;
    try {
      const minB = minSizeMB ? Math.round(Number(minSizeMB) * 1024 * 1024) : 0;
      const maxB = maxSizeMB ? Math.round(Number(maxSizeMB) * 1024 * 1024) : 0;
      const folderParam = section === 'folders' ? (currentFolderId || 'root') : '';
      const res = await api.listFiles(
        {
          q: searchQuery.trim(),
          kind: kindFilter,
          storage: storageFilter,
          folder_id: folderParam,
          tag: selectedTagId,
          favorite: section === 'favorites',
          pinned: pinnedOnly,
          trashed: section === 'trash',
          date_from: dateFrom,
          date_to: dateTo,
          min_size: minB > 0 ? minB : undefined,
          max_size: maxB > 0 ? maxB : undefined,
          sort: section === 'recent' ? 'date' : sortBy,
          dir: section === 'recent' ? 'desc' : sortDir,
          limit: section === 'recent' ? 30 : PAGE_SIZE,
          offset: pageOffset,
        },
        request.signal
      );
      if (request.signal.aborted) return;
      if (res.files.length === 0 && pageOffset > 0 && res.total > 0) {
        pageOffset = Math.floor((res.total - 1) / PAGE_SIZE) * PAGE_SIZE;
        await loadFiles();
        return;
      }
      animateFileReorder = loadedFileScope === scope;
      loadedFileScope = scope;
      files = res.files;
      total = res.total;
      // Prune selection & anchor to visible result set so hidden files are never accidentally targeted.
      if (selectedIds.size > 0) {
        const visible = new Set(res.files.map((f) => f.id));
        const kept = new Set(Array.from(selectedIds).filter((id) => visible.has(id)));
        if (kept.size !== selectedIds.size) selectedIds = kept;
      }
      if (lastSelectedId && !res.files.some((f) => f.id === lastSelectedId)) {
        lastSelectedId = '';
      }
    } catch (e) {
      if (e instanceof DOMException && e.name === 'AbortError') return;
      showToast(translateError(e, 'files.loadFailed'), 'err');
    } finally {
      if (listAbort === request) loadingFiles = false;
    }
  }

  async function loadStats() {
    if (document.hidden) return;
    try {
      stats = await api.stats();
    } catch {
      // ignore transient telemetry error
    }
  }

  function handleGlobalPaste(e: ClipboardEvent) {
    if (!authenticated || activeTab !== 'files') return;
    const active = document.activeElement;
    if (
      active &&
      (active.tagName === 'INPUT' ||
        active.tagName === 'TEXTAREA' ||
        (active as HTMLElement).isContentEditable)
    ) {
      return;
    }
    const cd = e.clipboardData;
    if (!cd) return;

    if (cd.files && cd.files.length > 0) {
      e.preventDefault();
      enqueueFiles(cd.files);
      return;
    }

    const pastedText = cd.getData('text/plain');
    if (pastedText && pastedText.trim().length > 0) {
      e.preventDefault();
      const singleUrl = extractSingleHttpUrl(pastedText);
      if (singleUrl && !managedUser && section !== 'trash' && !isReadOnlyShared) {
        urlUploadValue = singleUrl;
        urlUploadOpen = true;
        return;
      }
      noteInitContent = pastedText;
      noteInitTitle = '';
      import('../lib/highlight').then(({ detectLanguageFromContent }) => {
        const detected = detectLanguageFromContent(pastedText);
        noteInitLang = detected === 'plaintext' ? 'markdown' : detected;
      });
      noteOpen = true;
    }
  }

  onMount(() => {
    document.title = 'Claudy';
    activeTab = initialTab;
    visibleTab = initialTab;

    const onPop = () => {
      const p = window.location.pathname;
      if (p === '/analytics') switchTab('analytics', false);
      else if (p === '/settings') switchTab('settings', false);
      else switchTab('files', false);
    };
    const onVis = () => {
      if (!document.hidden && authenticated) {
        if (activeTab !== 'settings') loadStats();
        if (multiUser.enabled && activeTab === 'files') loadSharedFolders();
      }
    };
    const onFocus = () => {
      if (authenticated && multiUser.enabled && activeTab === 'files') loadSharedFolders();
    };
    const onDocClick = () => {
      menuFileId = null;
    };

    window.addEventListener('popstate', onPop);
    document.addEventListener('visibilitychange', onVis);
    window.addEventListener('focus', onFocus);
    window.addEventListener('paste', handleGlobalPaste);
    window.addEventListener('click', onDocClick);

    (async () => {
      try {
        const setupRes = await api.setupStatus().catch(() => ({ needed: false }));
        if (setupRes.needed || window.location.pathname === '/setup') {
          if (setupRes.needed) {
            setupNeeded = true;
            const mod = await import('./SetupWizard.svelte');
            SetupWizardComp = mod.default;
            return;
          }
        }
        const res = await api.me();
        authenticated = res.authenticated;
        currentUser = res.user ?? null;
        if (res.multi_user) multiUser = res.multi_user;
        if (authenticated) {
          await switchTab(initialTab, false);
          await loadAll();
          consumeSharedTargetFiles();
          statsInterval = setInterval(() => {
            // Skip background stats polling on Settings where telemetry is not displayed (P-08).
            if (activeTab !== 'settings') loadStats();
          }, 15000);
        } else {
          refreshPasskeyStatus();
        }
      } finally {
        checkingAuth = false;
      }
    })();

    const onKeyDown = (e: KeyboardEvent) => {
      if (!authenticated) return;
      if (urlUploadOpen) {
        if (e.key === 'Escape' && !urlUploading) {
          e.preventDefault();
          urlUploadOpen = false;
        }
        return;
      }
      if (sharedPendingFiles.length > 0) {
        if (e.key === 'Escape') {
          e.preventDefault();
          sharedPendingFiles = [];
        }
        return;
      }
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        paletteOpen = !paletteOpen;
        return;
      }
      if (paletteOpen || activeTab !== 'files') return;
      const el = document.activeElement;
      const inInput = el && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT');
      if (e.key === 'Escape') {
        menuFileId = null;
        if (selectedIds.size > 0) selectedIds = new Set();
        return;
      }
      if (inInput) return;
      if (e.key === '/') {
        e.preventDefault();
        searchInputEl?.focus();
      } else if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'a') {
        e.preventDefault();
        toggleSelectAll();
      } else if ((e.key === 'Delete' || e.key === 'Backspace') && selectedIds.size > 0) {
        e.preventDefault();
        deletePermanent = section === 'trash';
        bulkDeleteOpen = true;
      }
    };
    window.addEventListener('keydown', onKeyDown);

    return () => {
      if (statsInterval) clearInterval(statsInterval);
      window.removeEventListener('popstate', onPop);
      document.removeEventListener('visibilitychange', onVis);
      window.removeEventListener('focus', onFocus);
      window.removeEventListener('paste', handleGlobalPaste);
      window.removeEventListener('click', onDocClick);
      window.removeEventListener('keydown', onKeyDown);
    };
  });

  async function handleLogin(e: SubmitEvent) {
    e.preventDefault();
    loginError = '';
    loggingIn = true;
    try {
      if (authMode === 'register' && multiUser.enabled) {
        const res = await api.register(loginUsername.trim(), password, regInviteCode.trim());
        currentUser = res.user ?? null;
      } else {
        const res = await api.login(password, multiUser.enabled ? loginUsername.trim() : '');
        currentUser = res.user ?? null;
        if (res.multi_user) multiUser = res.multi_user;
      }
      password = '';
      regInviteCode = '';
      authenticated = true;
      if (window.location.pathname === '/login') {
        window.history.replaceState({}, '', '/');
      }
      if (activeTab !== 'files') {
        await switchTab(activeTab, false);
      }
      await loadAll();
      if (multiUser.enabled) {
        api.listSharedFolders().then((r) => (sharedFolders = r.folders)).catch(() => {});
      }
      if (statsInterval) clearInterval(statsInterval);
      statsInterval = setInterval(loadStats, 15000);
      consumeSharedTargetFiles();
    } catch (err) {
      loginError = translateError(err, 'err.auth.invalid_credentials');
    } finally {
      loggingIn = false;
    }
  }

  async function handlePasskeyLogin() {
    loginError = '';
    passkeyLoggingIn = true;
    try {
      const res = await loginWithPasskey(multiUser.enabled ? loginUsername.trim() : '');
      currentUser = res.user ?? null;
      if (res.multi_user) multiUser = res.multi_user;
      authenticated = true;
      if (window.location.pathname === '/login') {
        window.history.replaceState({}, '', '/');
      }
      if (activeTab !== 'files') {
        await switchTab(activeTab, false);
      }
      await loadAll();
      if (multiUser.enabled) {
        api.listSharedFolders().then((r) => (sharedFolders = r.folders)).catch(() => {});
      }
      if (statsInterval) clearInterval(statsInterval);
      statsInterval = setInterval(loadStats, 15000);
      consumeSharedTargetFiles();
    } catch (err) {
      loginError = translateError(err, 'err.passkey_invalid');
    } finally {
      passkeyLoggingIn = false;
    }
  }

  async function consumeSharedTargetFiles() {
    if (typeof window === 'undefined' || !('caches' in window)) return;
    const params = new URLSearchParams(window.location.search);
    if (params.get('shared') !== '1') return;
    params.delete('shared');
    const cleanSearch = params.toString();
    window.history.replaceState({}, '', `${window.location.pathname}${cleanSearch ? `?${cleanSearch}` : ''}`);
    try {
      const cache = await caches.open('claudy-share-target-v1');
      const keys = await cache.keys();
      const extracted: File[] = [];
      for (const req of keys) {
        if (req.url.endsWith('/manifest.json')) {
          await cache.delete(req);
          continue;
        }
        const resp = await cache.match(req);
        if (!resp) continue;
        const blob = await resp.blob();
        const rawName = resp.headers.get('X-File-Name') || resp.headers.get('X-Filename') || 'shared-file';
        let name = rawName;
        try { name = decodeURIComponent(rawName); } catch { /* keep raw */ }
        extracted.push(new File([blob], name, { type: blob.type || 'application/octet-stream' }));
        await cache.delete(req);
      }
      // Require explicit user confirmation before uploading cached Share Target files (prevents Cross-Site Upload CSRF).
      if (extracted.length > 0) {
        await switchTab('files', false);
        sharedPendingFiles = extracted;
      }
    } catch {
      // non-critical
    }
  }

  function confirmSharedUpload() {
    const batch = sharedPendingFiles;
    sharedPendingFiles = [];
    if (batch.length > 0) enqueueFiles(batch);
  }

  function toggleQuickTheme() {
    const cur = loadAppearance();
    const isDark = document.documentElement.classList.contains('dark');
    saveAppearance({ ...cur, mode: isDark ? 'light' : 'dark' });
  }

  async function submitUrlUpload(e: SubmitEvent) {
    e.preventDefault();
    const raw = urlUploadValue.trim();
    if (!raw || urlUploading) return;
    urlUploading = true;
    try {
      const res = await api.uploadFromURL({
        url: raw,
        folder_id: section === 'folders' ? currentFolderId : undefined,
        storage: uploadStorage || undefined,
        retention_days: uploadRetention,
        pinned: uploadPinned,
      });
      urlUploadValue = '';
      urlUploadOpen = false;
      showToast(t('files.uploadFromUrlDone', { name: res.original_name || res.filename }));
      await Promise.all([loadFiles(), loadStats(), loadFolders(false)]);
    } catch (err) {
      showToast(translateError(err, 'err.url_fetch_failed'), 'err');
    } finally {
      urlUploading = false;
    }
  }

  async function handleLogout(everywhere = false) {
    try {
      await api.logout(everywhere);
    } catch (error) {
      showToast(translateError(error), 'err');
      return;
    }
    ++pageRequest;
    authenticated = false;
    currentUser = null;
    analyticsUserRequest = undefined;
    sharedFolders = [];
    files = [];
    stats = null;
    selectedIds = new Set();
    if (statsInterval) clearInterval(statsInterval);
    window.history.pushState({}, '', '/login');
    refreshPasskeyStatus();
  }

  function onSearchInput() {
    pageOffset = 0;
    if (searchTimer) clearTimeout(searchTimer);
    searchTimer = setTimeout(loadFiles, 220);
  }

  // Upload queue engine (client-side concurrency limit = 2)
  function enqueueFiles(list: FileList | File[] | null, folderIdOverride?: string) {
    if (!list || list.length === 0) return;
    const arr = Array.from(list);
    // Snapshot destination folder and upload options at enqueue time so navigating away never redirects queued items.
    const snapStorage = uploadStorage || undefined;
    const snapRetention = uploadRetention;
    const snapPinned = uploadPinned;
    const snapFolderId = folderIdOverride !== undefined
      ? (folderIdOverride || undefined)
      : (section === 'folders' ? currentFolderId : undefined);
    const now = Date.now();
    const additions: QueueItem[] = arr.map((f, idx) => ({
      uid: `${now}-${idx}-${Math.random().toString(36).slice(2)}`,
      file: f,
      status: 'queued',
      percent: 0,
      speedBps: 0,
      etaSeconds: 0,
      storage: snapStorage,
      retentionDays: snapRetention,
      pinned: snapPinned,
      folderId: snapFolderId,
    }));
    queue = [...queue, ...additions];
    pumpQueue();
  }

  // Recursive folder drag-and-drop via FileSystemEntry API (preserves virtual folder hierarchy)
  const MAX_FOLDER_DROP_DEPTH = 16;
  const MAX_FOLDER_DROP_FILES = 1000;

  async function handleDropUpload(e: DragEvent) {
    e.preventDefault();
    dragActive = false;
    if (section === 'trash' || isReadOnlyShared || managedUser) return;
    const dt = e.dataTransfer;
    if (!dt) return;

    type EntryLike = {
      isFile: boolean;
      isDirectory: boolean;
      name: string;
      file?: (cb: (f: File) => void, err?: (e: unknown) => void) => void;
      createReader?: () => { readEntries: (cb: (entries: EntryLike[]) => void, err?: (e: unknown) => void) => void };
    };
    const entries: EntryLike[] = [];
    if (dt.items && dt.items.length > 0) {
      for (let i = 0; i < dt.items.length; i++) {
        const item = dt.items[i] as DataTransferItem & { webkitGetAsEntry?: () => EntryLike | null };
        const entry = item.webkitGetAsEntry?.();
        if (entry) entries.push(entry);
      }
    }

    const hasDir = entries.some((en) => en.isDirectory);
    if (!hasDir) {
      enqueueFiles(dt.files ?? null);
      return;
    }

    const collected: { relDirs: string[]; file: File }[] = [];
    let truncated = false;
    const readAllEntries = (dir: EntryLike): Promise<EntryLike[]> =>
      new Promise((resolve) => {
        const reader = dir.createReader?.();
        if (!reader) return resolve([]);
        const out: EntryLike[] = [];
        const step = () => {
          reader.readEntries(
            (batch) => {
              if (!batch || batch.length === 0) return resolve(out);
              out.push(...batch);
              step();
            },
            () => resolve(out)
          );
        };
        step();
      });

    const walk = async (entry: EntryLike, prefix: string[]) => {
      if (collected.length >= MAX_FOLDER_DROP_FILES) {
        truncated = true;
        return;
      }
      if (entry.isFile && entry.file) {
        const file = await new Promise<File | null>((resolve) =>
          entry.file!((f) => resolve(f), () => resolve(null))
        );
        if (file && !file.name.startsWith('.DS_Store')) {
          collected.push({ relDirs: prefix, file });
        }
      } else if (entry.isDirectory) {
        if (prefix.length >= MAX_FOLDER_DROP_DEPTH) return;
        const children = await readAllEntries(entry);
        const nextPrefix = [...prefix, entry.name];
        for (const child of children) {
          if (collected.length >= MAX_FOLDER_DROP_FILES) {
            truncated = true;
            break;
          }
          await walk(child, nextPrefix);
        }
      }
    };

    for (const en of entries) {
      await walk(en, []);
    }
    if (collected.length === 0) return;
    if (truncated) {
      showToast(t('files.folderDropLimit', { max: MAX_FOLDER_DROP_FILES }), 'err');
    } else {
      showToast(t('files.folderDropProgress', { count: collected.length }));
    }
    const baseParentId = section === 'folders' ? currentFolderId : '';
    const dirIdCache = new Map<string, string>();
    // Seed existing known folders so dropping into an existing name reuses it cleanly.
    for (const f of allFolders) {
      dirIdCache.set(`${f.parent_id || ''}/${f.name.toLowerCase()}`, f.id);
    }

    const ensureDir = async (segments: string[]): Promise<string> => {
      let parentId = baseParentId;
      for (const seg of segments) {
        const key = `${parentId}/${seg.toLowerCase()}`;
        const cached = dirIdCache.get(key);
        if (cached) {
          parentId = cached;
          continue;
        }
        try {
          const created = await api.createFolder(seg, parentId);
          dirIdCache.set(key, created.id);
          parentId = created.id;
        } catch {
          // Folder may already exist on server; refresh cache once.
          try {
            const list = await api.listFolders({ parent_id: parentId });
            const match = list.folders.find((f) => f.name.toLowerCase() === seg.toLowerCase());
            if (match) {
              dirIdCache.set(key, match.id);
              parentId = match.id;
            }
          } catch {
            // Fall back to parentId
          }
        }
      }
      return parentId;
    };

    const grouped = new Map<string, File[]>();
    for (const item of collected) {
      const targetId = item.relDirs.length > 0 ? await ensureDir(item.relDirs) : baseParentId;
      const bucket = grouped.get(targetId) || [];
      bucket.push(item.file);
      grouped.set(targetId, bucket);
    }
    for (const [folderId, batch] of grouped) {
      enqueueFiles(batch, folderId);
    }
    loadFolders(true);
  }

  function pumpQueue() {
    while (activeUploads < MAX_CLIENT_CONCURRENT) {
      const next = queue.find((q) => q.status === 'queued');
      if (!next) break;
      startQueueItem(next.uid);
    }
  }

  function startQueueItem(uid: string) {
    const idx = queue.findIndex((q) => q.uid === uid);
    if (idx === -1) return;
    activeUploads++;
    const item = queue[idx];
    const handle = api.uploadSmart(
      item.file,
      {
        storage: item.storage,
        retentionDays: item.retentionDays,
        pinned: item.pinned,
        folderId: item.folderId,
      },
      (p) => {
        queue = queue.map((q) =>
          q.uid === uid
            ? { ...q, percent: p.percent, speedBps: p.speedBps, etaSeconds: p.etaSeconds }
            : q
        );
      }
    );
    queue = queue.map((q) => (q.uid === uid ? { ...q, status: 'uploading', handle, error: undefined } : q));

    handle.promise
      .then(() => {
        queue = queue.map((q) => (q.uid === uid ? { ...q, status: 'done', percent: 100 } : q));
        loadAll();
      })
      .catch((err) => {
        const isAbort =
          (err instanceof DOMException && err.name === 'AbortError') ||
          (err instanceof Error && (err.name === 'AbortError' || err.message.toLowerCase().includes('cancelled')));
        const msg = isAbort ? t('common.cancelled') : translateError(err, 'files.uploadFailed');
        const st = isAbort ? 'cancelled' : 'error';
        queue = queue.map((q) => (q.uid === uid ? { ...q, status: st, error: msg } : q));
      })
      .finally(() => {
        activeUploads--;
        pumpQueue();
      });
  }

  function cancelQueueItem(uid: string) {
    const item = queue.find((q) => q.uid === uid);
    if (!item) return;
    if (item.status === 'uploading' && item.handle) {
      item.handle.cancel();
    } else {
      queue = queue.filter((q) => q.uid !== uid);
    }
  }

  function retryQueueItem(uid: string) {
    queue = queue.map((q) => (q.uid === uid ? { ...q, status: 'queued', percent: 0, error: undefined } : q));
    pumpQueue();
  }

  function clearFinishedQueue() {
    queue = queue.filter((q) => q.status === 'queued' || q.status === 'uploading');
  }

  // Selection helpers (with Shift+Click range select anchored by file ID)
  function toggleSelect(id: string, e?: MouseEvent) {
    const idx = files.findIndex((f) => f.id === id);
    const anchorIdx = lastSelectedId ? files.findIndex((f) => f.id === lastSelectedId) : -1;
    const next = new Set(selectedIds);
    if (e?.shiftKey && anchorIdx >= 0 && idx >= 0) {
      const lo = Math.min(anchorIdx, idx);
      const hi = Math.max(anchorIdx, idx);
      for (let i = lo; i <= hi; i++) next.add(files[i].id);
    } else {
      if (next.has(id)) next.delete(id);
      else next.add(id);
    }
    lastSelectedId = id;
    selectedIds = next;
  }

  function toggleSelectAll() {
    if (selectedIds.size === files.length && files.length > 0) {
      selectedIds = new Set();
    } else {
      selectedIds = new Set(files.map((f) => f.id));
    }
  }

  // File actions
  async function confirmDelete() {
    if (!deleteTarget || deleting) return;
    deleting = true;
    try {
      const res = await api.deleteFile(deleteTarget.id, deletePermanent || section === 'trash');
      const nextTotal = Math.max(0, total - 1);
      deleteTarget = null;
      deletePermanent = false;
      showToast(res.trashed ? t('files.movedToTrash') : t('files.permanentlyDeleted'));
      if (files.length <= 1 && pageOffset > 0 && nextTotal > 0) {
        pageOffset = Math.floor((nextTotal - 1) / PAGE_SIZE) * PAGE_SIZE;
      }
      await loadAll();
    } catch (e) {
      showToast(translateError(e), 'err');
    } finally {
      deleting = false;
    }
  }

  async function restoreSingleFile(f: FileItem) {
    try {
      await api.restoreFile(f.id);
      showToast(t('files.fileRestored'));
      await loadAll();
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function toggleFavorite(f: FileItem) {
    try {
      const updated = await api.updateFile(f.id, { favorite: !f.favorite });
      if (section === 'favorites' && !updated.favorite) {
        files = files.filter((x) => x.id !== updated.id);
        total = Math.max(0, total - 1);
      } else {
        files = files.map((x) => (x.id === updated.id ? updated : x));
      }
      showToast(updated.favorite ? t('files.addedFavorite') : t('files.removedFavorite'));
      loadStats();
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  // Folder actions
  async function createNewFolder(e: SubmitEvent) {
    e.preventDefault();
    if (!newFolderName.trim()) return;
    try {
      const parentId = newFolderParentId;
      await api.createFolder(newFolderName.trim(), parentId);
      if (parentId) {
        const next = new Set(expandedFolderIds);
        next.add(parentId);
        expandedFolderIds = next;
        persistExpandedFolders();
      }
      newFolderName = '';
      newFolderParentId = '';
      newFolderOpen = false;
      showToast(t('files.folderCreated'));
      await loadFolders();
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function saveFolderRename(e: SubmitEvent) {
    e.preventDefault();
    if (!renameFolderTarget || !renameFolderValue.trim()) return;
    try {
      await api.updateFolder(renameFolderTarget.id, { name: renameFolderValue.trim() });
      renameFolderTarget = null;
      showToast(t('files.folderRenamed'));
      await loadFolders();
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function removeFolder(folder: FolderItem, permanent = false) {
    const isPermanent = permanent || section === 'trash' || !trashEnabled;
    if (isPermanent) {
      deleteFolderTarget = folder;
      return;
    }
    try {
      const res = await api.deleteFolder(folder.id, false, 'trash');
      showToast(res.trashed ? t('files.folderMovedToTrash') : t('files.folderDeleted'));
      await loadAll();
    } catch (err) {
      const msg = err instanceof Error ? err.message : '';
      // If Trash policy was disabled while UI was open, require explicit permanent-delete confirmation (F-01).
      if (msg.toLowerCase().includes('trash is disabled')) {
        loadStats();
        deleteFolderTarget = folder;
        return;
      }
      showToast(translateError(err), 'err');
    }
  }

  async function confirmPermanentDeleteFolder() {
    if (!deleteFolderTarget || deletingFolder) return;
    deletingFolder = true;
    const target = deleteFolderTarget;
    try {
      const res = await api.deleteFolder(target.id, true, 'permanent');
      deleteFolderTarget = null;
      if (res.pending_cleanup) {
        showToast(t('files.folderDeletedPending'));
      } else {
        showToast(t('files.folderDeletedPerm'));
      }
      if (currentFolderId === target.id) {
        currentFolderId = parentFolderId;
        persistNavState();
      }
      await loadAll();
    } catch (err) {
      showToast(translateError(err), 'err');
    } finally {
      deletingFolder = false;
    }
  }

  async function restoreFolderItem(folder: FolderItem) {
    try {
      await api.restoreFolder(folder.id);
      showToast(t('files.folderRestored', { name: folder.name }));
      await loadAll();
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function handleDropOnFolder(targetFolderId: string) {
    dropTargetFolderId = null;
    if (!dragItem) return;
    const item = dragItem;
    dragItem = null;
    try {
      if (item.kind === 'file') {
        const ids = selectedIds.has(item.id) ? Array.from(selectedIds) : [item.id];
        await api.bulkFiles('move_folder', ids, { folderId: targetFolderId });
        selectedIds = new Set();
        showToast(t('files.movedCount', { count: ids.length }));
      } else {
        if (item.id === targetFolderId) return;
        await api.updateFolder(item.id, { parent_id: targetFolderId });
        showToast(t('files.folderMoved'));
      }
      await loadAll();
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function confirmMoveFiles(e: SubmitEvent) {
    e.preventDefault();
    if (!moveModalFiles || moveModalFiles.length === 0) return;
    try {
      await api.bulkFiles('move_folder', moveModalFiles, { folderId: moveTargetFolderId });
      moveModalFiles = null;
      selectedIds = new Set();
      selectionMode = false;
      showToast(t('files.movedToFolder'));
      await loadAll();
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function confirmMoveFolder(e: SubmitEvent) {
    e.preventDefault();
    if (!moveFolderTarget) return;
    try {
      await api.updateFolder(moveFolderTarget.id, { parent_id: moveTargetFolderId });
      moveFolderTarget = null;
      showToast(t('files.folderMoved'));
      await loadAll();
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  function resetAllFilters() {
    kindFilter = 'all';
    storageFilter = 'all';
    selectedTagId = '';
    pinnedOnly = false;
    dateFrom = '';
    dateTo = '';
    minSizeMB = '';
    maxSizeMB = '';
    pageOffset = 0;
    loadFiles();
  }

  const activeFilterCount = $derived(
    (kindFilter !== 'all' ? 1 : 0) +
      (storageFilter !== 'all' ? 1 : 0) +
      (selectedTagId ? 1 : 0) +
      (pinnedOnly ? 1 : 0) +
      (dateFrom ? 1 : 0) +
      (dateTo ? 1 : 0) +
      (minSizeMB ? 1 : 0) +
      (maxSizeMB ? 1 : 0)
  );

  const uploadOptionsSummary = $derived.by(() => {
    const target = uploadStorage === 'local' ? 'SSD' : uploadStorage === 'oci' ? 'OCI' : t('files.auto');
    const exp = uploadRetention === 0 ? t('time.permanent') : uploadRetention === 1 ? t('time.hours24') : t('time.daysShort', { count: uploadRetention });
    return uploadPinned ? `${target} · ${exp} · ${t('time.pinned')}` : `${target} · ${exp}`;
  });

  // Tag actions
  function openTagEditor(f: FileItem) {
    tagEditorFile = f;
    const init = new Set((f.tags || []).map((t) => t.id));
    tagEditorInitial = new Set(init);
    tagEditorSelected = init;
    tagInput = '';
  }

  const tagEditorDirty = $derived.by(() => {
    if (tagEditorInitial.size !== tagEditorSelected.size) return true;
    for (const id of tagEditorSelected) {
      if (!tagEditorInitial.has(id)) return true;
    }
    return false;
  });

  async function saveFileTags() {
    if (!tagEditorFile || !tagEditorDirty) return;
    try {
      const updated = await api.updateFile(tagEditorFile.id, { tag_ids: Array.from(tagEditorSelected) });
      files = files.map((x) => (x.id === updated.id ? updated : x));
      tagEditorFile = null;
      showToast(t('files.tagsUpdated'));
      loadTags();
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function createTagQuick(name: string, color = '') {
    if (!name.trim()) return;
    try {
      const created = await api.createTag(name.trim(), color);
      tags = [...tags, created].sort((a, b) => a.name.localeCompare(b.name));
      if (tagEditorFile) {
        const next = new Set(tagEditorSelected);
        next.add(created.id);
        tagEditorSelected = next;
        tagInput = '';
      }
      newTagName = '';
      newTagColor = '';
      showToast(t('files.tagCreated', { name: created.name }));
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function removeTagGlobal(id: string) {
    try {
      await api.deleteTag(id);
      if (selectedTagId === id) selectedTagId = '';
      showToast(t('files.tagDeleted'));
      await loadAll();
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function confirmEmptyTrash() {
    try {
      const res = await api.emptyTrash();
      emptyTrashOpen = false;
      showToast(t('files.trashEmptied', { count: res.purged }));
      await loadAll();
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function saveRename(e: SubmitEvent) {
    e.preventDefault();
    if (!renameTarget || !renameValue.trim()) return;
    try {
      const updated = await api.updateFile(renameTarget.id, { original_name: renameValue.trim() });
      files = files.map((f) => (f.id === updated.id ? updated : f));
      renameTarget = null;
      showToast(t('files.fileRenamed'));
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function togglePin(f: FileItem) {
    try {
      const updated = await api.updateFile(f.id, { pinned: !f.pinned });
      files = files.map((x) => (x.id === updated.id ? updated : x));
      showToast(updated.pinned ? t('files.pinned') : t('files.unpinned'));
      loadStats();
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function saveRetention(e: SubmitEvent) {
    e.preventDefault();
    if (!retentionTarget) return;
    try {
      let payload: { retention_days?: number; expires_at?: string } = {};
      if (retentionChoice === 'custom' && customExpiryDate) {
        payload = { expires_at: new Date(customExpiryDate).toISOString() };
      } else {
        payload = { retention_days: Number(retentionChoice) };
      }
      const updated = await api.updateFile(retentionTarget.id, payload);
      files = files.map((x) => (x.id === updated.id ? updated : x));
      retentionTarget = null;
      showToast(t('files.retentionUpdated'));
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function moveStorage(f: FileItem) {
    const target = f.storage_type === 'local' ? 'oci' : 'local';
    try {
      showToast(t('files.movingTo', { target: target.toUpperCase() }));
      const updated = await api.moveFile(f.id, target);
      files = files.map((x) => (x.id === updated.id ? updated : x));
      showToast(t('files.movedToStorage', { target: target.toUpperCase() }));
      loadStats();
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function runBulk(
    action: 'delete' | 'permanent_delete' | 'restore' | 'move_folder' | 'favorite' | 'unfavorite' | 'add_tag' | 'remove_tag' | 'pin' | 'unpin' | 'retention' | 'set_visibility',
    opts?: { retentionDays?: number; folderId?: string; tagId?: string; visibility?: 'public' | 'private' }
  ) {
    const ids = Array.from(selectedIds);
    if (ids.length === 0 || deleting) return;
    deleting = true;
    try {
      const res = await api.bulkFiles(action, ids, opts);
      selectedIds = new Set();
      lastSelectedId = '';
      bulkDeleteOpen = false;
      deletePermanent = false;
      showToast(t('files.bulkUpdated', { count: res.affected }));
      await loadAll();
    } catch (err) {
      showToast(translateError(err), 'err');
    } finally {
      deleting = false;
    }
  }

  async function runBulkZip() {
    const ids = Array.from(selectedIds);
    if (ids.length === 0) return;
    try {
      showToast(t('files.streamingZip'));
      await api.downloadZip(ids);
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  let moveJob = $state<MoveJobState | null>(null);
  let integrityJob = $state<IntegrityJobState | null>(null);
  let jobPollTimer: ReturnType<typeof setInterval> | null = null;

  function ensureJobPolling() {
    if (jobPollTimer) return;
    jobPollTimer = setInterval(async () => {
      try {
        const [mRes, iRes] = await Promise.all([
          moveJob?.status === 'running' ? api.getMoveJob() : Promise.resolve({ job: moveJob }),
          integrityJob?.status === 'running' ? api.getIntegrityJob() : Promise.resolve({ job: integrityJob }),
        ]);
        const wasMoving = moveJob?.status === 'running';
        if (mRes.job) moveJob = mRes.job;
        if (iRes.job) integrityJob = iRes.job;
        if (wasMoving && moveJob?.status !== 'running') {
          loadAll();
        }
        if (moveJob?.status !== 'running' && integrityJob?.status !== 'running') {
          if (jobPollTimer) {
            clearInterval(jobPollTimer);
            jobPollTimer = null;
          }
        }
      } catch {
        // transient poll error ignored
      }
    }, 1000);
  }

  async function runBulkMove(target: 'local' | 'oci') {
    const ids = Array.from(selectedIds);
    if (ids.length === 0) return;
    try {
      moveJob = await api.startBulkMove(ids, target);
      showToast(t('storage.moveStarted'));
      ensureJobPolling();
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function runBulkIntegrity() {
    const ids = Array.from(selectedIds);
    if (ids.length === 0) return;
    try {
      integrityJob = await api.startIntegrityCheck(ids);
      showToast(t('storage.integrityStarted'));
      ensureJobPolling();
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function cancelMove() {
    if (!moveJob) return;
    try {
      moveJob = await api.cancelMoveJob(moveJob.id);
      showToast(t('storage.jobCancelled'));
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function retryMove() {
    if (!moveJob) return;
    try {
      moveJob = await api.retryMoveJob(moveJob.id);
      ensureJobPolling();
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function cancelIntegrity() {
    if (!integrityJob) return;
    try {
      integrityJob = await api.cancelIntegrityJob(integrityJob.id);
      showToast(t('storage.jobCancelled'));
    } catch (err) {
      showToast(translateError(err), 'err');
    }
  }

  async function handleNoteCreated(created: FileItem) {
    noteOpen = false;
    noteInitTitle = '';
    noteInitContent = '';
    noteInitLang = 'markdown';
    const copied = await copyToClipboard(created.view_url);
    showToast(copied ? t('files.notePublishedCopied') : t('files.notePublished', { url: created.view_url }));
    await loadAll();
  }

  async function handleSync() {
    syncing = true;
    try {
      const res = await api.sync();
      showToast(res.added > 0 ? t('files.syncDone', { count: res.added }) : t('files.syncUpToDate'));
      await loadAll();
    } catch (e) {
      showToast(translateError(e), 'err');
    } finally {
      syncing = false;
    }
  }

  async function copy(url: string, label = t('shareModal.linkCopied')) {
    if (await copyToClipboard(url)) showToast(label);
  }

  async function copyImageFile(f: FileItem) {
    const ok = await copyImageToClipboard(f.url);
    showToast(ok ? t('files.imageCopied') : t('files.imageCopyFailed'), ok ? 'ok' : 'err');
  }

  async function handleDownloadFolderZip(folder: FolderItem) {
    try {
      await api.downloadFolderZip(folder.id, folder.name);
    } catch (e) {
      showToast(translateError(e), 'err');
    }
  }

  const localPct = $derived(
    stats && stats.storage.local_limit_bytes > 0
      ? Math.min(100, Math.round((stats.storage.local_physical_bytes / stats.storage.local_limit_bytes) * 100))
      : 0
  );
</script>

{#if checkingAuth}
  <LoadingSkeleton variant="app" tab={initialTab} />
{:else if setupNeeded && SetupWizardComp}
  <SetupWizardComp
    onComplete={async () => {
      setupNeeded = false;
      authenticated = true;
      window.history.replaceState({}, '', '/');
      await loadAll();
      if (statsInterval) clearInterval(statsInterval);
      statsInterval = setInterval(loadStats, 15000);
    }}
  />
{:else if !authenticated}
  <div class="min-h-[100dvh] flex flex-col items-center justify-center bg-background px-5 py-10">
    <div class="fixed top-[max(1rem,env(safe-area-inset-top,0px))] right-[max(1rem,env(safe-area-inset-right,0px))] z-10 flex items-center gap-1">
      <LanguageToggle />
      <ThemeToggle />
    </div>

    <div class="w-full max-w-[300px] space-y-5 claudy-section-in">
      <!-- Brand -->
      <div class="flex items-center gap-2.5 text-left">
        <div class="shrink-0 text-foreground">
          <Logo size={28} />
        </div>
        <div class="min-w-0">
          <h1 class="page-title text-lg text-foreground leading-tight">Claudy</h1>
          <p class="truncate font-mono text-[11px] text-muted-foreground">{window.location.host}</p>
        </div>
      </div>

      <!-- Auth Form -->
      <form onsubmit={handleLogin} class="flex flex-col gap-2.5">
        {#if multiUser.enabled}
          <input
            type="text"
            bind:value={loginUsername}
            placeholder={t('auth.username')}
            autocomplete="username"
            required
            class="h-9.5 w-full rounded-lg border border-border/80 bg-card/80 px-3 text-[13px] text-foreground placeholder:text-muted-foreground/80 transition-colors focus:border-foreground/50 focus:bg-card focus:outline-none"
          />
        {/if}
        <input
          type="password"
          bind:value={password}
          placeholder={multiUser.enabled ? t('auth.password') : t('auth.adminPassword')}
          autocomplete={authMode === 'register' ? 'new-password' : 'current-password'}
          required
          class="h-9.5 w-full rounded-lg border border-border/80 bg-card/80 px-3 text-[13px] text-foreground placeholder:text-muted-foreground/80 transition-colors focus:border-foreground/50 focus:bg-card focus:outline-none"
        />
        {#if multiUser.enabled && authMode === 'register' && multiUser.registration_mode === 'invite'}
          <div transition:smoothSlide={{ duration: 210 }}>
            <input
              type="text"
              bind:value={regInviteCode}
              placeholder={t('auth.inviteCode')}
              required
              class="h-9.5 w-full rounded-lg border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground placeholder:text-muted-foreground/80 transition-colors focus:border-foreground/50 focus:bg-card focus:outline-none"
            />
          </div>
        {/if}

        {#if loginError}
          <div
            transition:smoothSlide={{ duration: 200 }}
            class="rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs text-destructive"
          >
            {loginError}
          </div>
        {/if}

        <button
          type="submit"
          disabled={loggingIn || passkeyLoggingIn}
          class="mt-0.5 h-9.5 w-full rounded-lg bg-foreground text-[13px] font-medium text-background transition-opacity hover:opacity-90 disabled:opacity-50 cursor-pointer"
        >
          {loggingIn
            ? (authMode === 'register' ? t('auth.registering') : t('auth.signingIn'))
            : (authMode === 'register' ? t('auth.register') : t('auth.signIn'))}
        </button>

        {#if authMode === 'login' && passkeyAvailable}
          <button
            type="button"
            transition:smoothSlide={{ duration: 210 }}
            disabled={loggingIn || passkeyLoggingIn}
            onclick={handlePasskeyLogin}
            class="inline-flex h-9.5 w-full items-center justify-center gap-1.5 rounded-lg bg-muted/75 text-[13px] font-medium text-foreground transition-colors hover:bg-muted disabled:opacity-50 cursor-pointer"
          >
            <Fingerprint class="h-3.5 w-3.5 text-muted-foreground" />
            <span>{passkeyLoggingIn ? t('passkey.signingIn') : t('passkey.signIn')}</span>
          </button>
        {/if}

        {#if multiUser.enabled && multiUser.registration_mode !== 'closed'}
          <p class="pt-1.5 text-center text-xs text-muted-foreground">
            {#if authMode === 'login'}
              {t('auth.noAccountPrompt')}
              <button
                type="button"
                onclick={() => { authMode = 'register'; loginError = ''; }}
                class="ml-1 font-medium text-foreground underline-offset-4 hover:underline cursor-pointer"
              >
                {t('auth.switchToRegister')}
              </button>
            {:else}
              {t('auth.hasAccountPrompt')}
              <button
                type="button"
                onclick={() => { authMode = 'login'; loginError = ''; }}
                class="ml-1 font-medium text-foreground underline-offset-4 hover:underline cursor-pointer"
              >
                {t('auth.signIn')}
              </button>
            {/if}
          </p>
        {/if}
      </form>
    </div>
  </div>
{:else}
  <div class="min-h-screen flex flex-col bg-background text-foreground mobile-main-pad">
    <!-- Top navbar: borderless glass header with text navigation -->
    <header class="sticky top-0 z-20 glass-header">
      <div class="mx-auto flex h-13 max-w-7xl items-center justify-between gap-2 px-3 sm:px-6">
        <div class="flex min-w-0 items-center gap-4 sm:gap-6">
          <button
            type="button"
            onclick={() => switchTab('files')}
            class="flex items-center gap-2 text-sm font-semibold tracking-tight shrink-0 cursor-pointer"
          >
            <Logo size={18} />
            <span>Claudy</span>
          </button>

          <nav class="hidden sm:flex items-center gap-1 text-xs" aria-label={t('nav.library')}>
            <button
              type="button"
              onclick={() => switchTab('files')}
              aria-current={activeTab === 'files' ? 'page' : undefined}
              class={`rounded-md px-2.5 py-1.5 transition-colors cursor-pointer ${
                activeTab === 'files' ? 'text-foreground font-semibold' : 'text-muted-foreground hover:text-foreground'
              }`}
            >
              {t('nav.files')}
            </button>
            <button
              type="button"
              onclick={() => switchTab('analytics')}
              aria-current={activeTab === 'analytics' ? 'page' : undefined}
              class={`rounded-md px-2.5 py-1.5 transition-colors cursor-pointer ${
                activeTab === 'analytics' ? 'text-foreground font-semibold' : 'text-muted-foreground hover:text-foreground'
              }`}
            >
              {t('nav.analytics')}
            </button>
            <button
              type="button"
              onclick={() => switchTab('settings')}
              aria-current={activeTab === 'settings' ? 'page' : undefined}
              class={`rounded-md px-2.5 py-1.5 transition-colors cursor-pointer ${
                activeTab === 'settings' ? 'text-foreground font-semibold' : 'text-muted-foreground hover:text-foreground'
              }`}
            >
              {t('nav.settings')}
            </button>
          </nav>
        </div>

        <div class="flex items-center gap-1 shrink-0">
          <button
            type="button"
            onclick={() => (paletteOpen = true)}
            title={`${t('common.search')} (⌘K)`}
            aria-label={t('common.search')}
            class="inline-flex h-8 px-2.5 items-center justify-center gap-1.5 rounded-md text-xs text-muted-foreground transition-colors hover:bg-accent hover:text-foreground cursor-pointer"
          >
            <Search class="h-3.5 w-3.5" />
            <span class="hidden sm:inline">{t('common.search')}</span>
          </button>
          {#if activeTab === 'files' && !managedUser && (!currentUser || currentUser.role === 'admin')}
            <button
              type="button"
              onclick={handleSync}
              disabled={syncing}
              title={t('files.syncStorage')}
              class="hidden sm:inline-flex h-8 px-2.5 items-center justify-center gap-1.5 rounded-md text-xs text-muted-foreground transition-colors hover:bg-accent hover:text-foreground disabled:opacity-50 cursor-pointer"
            >
              <RefreshCw class={`h-3.5 w-3.5 ${syncing ? 'animate-spin' : ''}`} />
              <span>{t('files.syncStorage')}</span>
            </button>
          {/if}
          <LanguageToggle />
          <ThemeToggle />
          <button
            type="button"
            onclick={() => handleLogout()}
            title={t('auth.logout')}
            aria-label={t('auth.logout')}
            class="inline-flex h-8 w-8 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground cursor-pointer"
          >
            <LogOut class="h-3.5 w-3.5" />
          </button>
        </div>
      </div>
    </header>

    <main bind:this={mainStageEl} class="flex-1 w-full mx-auto max-w-7xl px-3 py-4 sm:px-6 sm:py-5">
      <div hidden={visibleTab !== 'analytics'}>
        {#if AnalyticsComp}
          <AnalyticsComp
            {stats}
            {currentUser}
            userRequest={analyticsUserRequest}
            onManageUserFiles={(u) => enterManagedMode(u, 'analytics')}
          />
        {:else}
          <LoadingSkeleton variant="analytics" />
        {/if}
      </div>

      <div hidden={visibleTab !== 'settings'}>
        {#if SettingsComp}
          <SettingsComp
            {currentUser}
            quotaUsedBytes={stats?.personal?.quota_used_bytes ?? stats?.storage.quota_used_bytes ?? 0}
            multiUserEnabled={multiUser.enabled}
            {stats}
            onToast={showToast}
            onLogoutAll={() => handleLogout(true)}
            onMultiUserChanged={(enabled, registration_mode) => {
              multiUser = { enabled, registration_mode };
              if (enabled) {
                loadSharedFolders();
              } else {
                sharedFolders = [];
              }
            }}
            onManageUserFiles={(u) => enterManagedMode(u, 'settings')}
            onViewUserAnalytics={(u) => openUserAnalytics(u)}
          />
        {:else}
          <LoadingSkeleton variant="settings" />
        {/if}
      </div>

      <div hidden={visibleTab !== 'files'} class="space-y-4 sm:space-y-5">
        <!-- Storage Alert / OCI Lifecycle Warning -->
        {#if stats?.alert}
          <div
            class={`flex items-center gap-2 rounded-lg border px-3.5 py-2.5 text-xs ${
              stats.alert.level === 'critical'
                ? 'border-destructive/50 bg-destructive/10 text-destructive'
                : stats.alert.level === 'warning'
                  ? 'border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300'
                  : 'border-border bg-muted/60 text-foreground'
            }`}
          >
            <AlertTriangle class="h-4 w-4 shrink-0" />
            <span>{stats.alert.message}</span>
          </div>
        {/if}

        {#if stats?.storage.oci_lifecycle_warn}
          <div class="flex items-center gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 px-3.5 py-2 text-xs text-amber-700 dark:text-amber-300">
            <AlertTriangle class="h-3.5 w-3.5 shrink-0" />
            <span>{t('files.ociLifecycleWarn')}</span>
          </div>
        {/if}

        <!-- Admin Managed-User Context Banner -->
        {#if managedUser}
          <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-foreground/25 bg-card px-3.5 py-2 text-xs">
            <div class="flex items-center gap-2 min-w-0">
              <Users class="h-4 w-4 shrink-0 text-foreground" />
              <span class="truncate">
                {t('files.managingUser', { username: managedUser.username })}
                <span class="hidden sm:inline text-muted-foreground">&middot; {t('files.managingHint')}</span>
              </span>
            </div>
            <button
              type="button"
              onclick={exitManagedMode}
              class="inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md bg-foreground px-2.5 text-xs font-medium text-background hover:opacity-90 cursor-pointer"
            >
              {t('files.exitManagement')}
            </button>
          </div>
        {/if}

        <!-- Finder/Vercel-inspired File Manager Layout: Flat Left Tree + Main Content -->
        <div class="flex items-start gap-8 lg:gap-10">
          <FileSidebar
            bind:this={fileSidebar}
            onOpenFolderMenu={() => (menuFileId = null)}
            {section}
            {currentFolderId}
            {allFolders}
            {sharedFolders}
            {sharedChildrenMap}
            {tags}
            {selectedTagId}
            {stats}
            {currentUser}
            multiUserEnabled={multiUser.enabled}
            {trashEnabled}
            expandedIds={expandedFolderIds}
            {dragItem}
            {dropTargetFolderId}
            collapsed={sidebarCollapsed}
            mobileOpen={mobileSidebarOpen}
            {tagDotClass}
            onToggleCollapse={toggleSidebar}
            onCloseMobile={() => (mobileSidebarOpen = false)}
            onSelectSection={(s) => switchSection(s)}
            onSelectFolder={(id) => openFolder(id)}
            onToggleExpand={toggleFolderExpand}
            onSelectTag={selectSidebarTag}
            onOpenTagManager={() => (tagManagerOpen = true)}
            onCreateFolder={(parentId) => openNewFolderModal(parentId)}
            onRenameFolder={(f) => { renameFolderTarget = f; renameFolderValue = f.name; }}
            onShareFolder={(f) => openShareModal({ type: 'folder', id: f.id, name: f.name, visibility: f.visibility })}
            onMoveFolder={(f) => { moveFolderTarget = f; moveTargetFolderId = f.parent_id || ''; }}
            onDeleteFolder={(f) => removeFolder(f, false)}
            onDownloadFolderZip={handleDownloadFolderZip}
            onDragStartFolder={(id) => (dragItem = { kind: 'folder', id })}
            onDragOverFolder={(id) => (dropTargetFolderId = id)}
            onDragLeaveFolder={() => (dropTargetFolderId = null)}
            onDropOnFolder={(id) => handleDropOnFolder(id)}
          />

          <div class="min-w-0 flex-1 space-y-4">
            <!-- Workspace Header: Compact Heading + Contextual Task Actions -->
            <div class="flex min-h-8.5 flex-wrap items-center justify-between gap-x-3 gap-y-2 pb-0.5">
              <div class="flex min-w-0 max-w-full flex-wrap items-center gap-2">
                <div class="inline-flex min-w-0 max-w-full items-center gap-2">
                  <button
                    type="button"
                    onclick={toggleSidebar}
                    title={t('nav.toggleSidebar')}
                    aria-label={t('nav.toggleSidebar')}
                    class={`flex h-6 w-6 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground transition-colors cursor-pointer ${sidebarCollapsed ? '' : 'lg:hidden'}`}
                  >
                    <PanelLeft class="h-3.5 w-3.5" />
                  </button>

                  <div
                    use:contentMotion={{ key: `${section}:${currentFolderId}`, duration: '--dur-content-tab' }}
                    class="inline-flex min-w-0 max-w-full items-center gap-2"
                  >
                  {#if section === 'folders'}
                    <!-- Mobile folder header with back navigation and truncated current folder name -->
                    <div class="flex sm:hidden min-w-0 items-center gap-1.5">
                      {#if currentFolderId !== ''}
                        <button
                          type="button"
                          onclick={() => openFolder(parentFolderId)}
                          aria-label={t('nav.backToParent')}
                          title={t('common.back')}
                          class="-ml-1 flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground transition-colors cursor-pointer"
                        >
                          <ChevronLeft class="h-4 w-4" />
                        </button>
                        <h1
                          title={currentFolderName || t('nav.folders')}
                          class="min-w-0 truncate text-xl page-title text-foreground"
                        >
                          {currentFolderName || t('nav.folders')}
                        </h1>
                      {:else}
                        <h1 class="text-xl page-title text-foreground truncate">{t('nav.folders')}</h1>
                      {/if}
                    </div>

                    <!-- Desktop breadcrumbs -->
                    <nav class="hidden sm:flex min-w-0 items-center gap-1 overflow-x-auto no-scrollbar whitespace-nowrap" aria-label={t('nav.folders')}>
                      <button
                        type="button"
                        onclick={() => openFolder('')}
                        ondragover={(e) => { if (dragItem) { e.preventDefault(); dropTargetFolderId = ''; } }}
                        ondragleave={() => (dropTargetFolderId = null)}
                        ondrop={(e) => { e.preventDefault(); handleDropOnFolder(''); }}
                        class={`shrink-0 rounded-md px-1 py-0.5 transition-colors cursor-pointer ${
                          currentFolderId === ''
                            ? 'text-xl page-title text-foreground'
                            : 'text-sm text-muted-foreground hover:text-foreground'
                        } ${dropTargetFolderId === '' ? 'ring-1 ring-foreground/40' : ''}`}
                      >
                        {t('nav.folders')}
                      </button>
                      {#each breadcrumbs as bc (bc.id)}
                        <span in:fly={{ x: -6, duration: 170, easing: iosEase }} class="inline-flex shrink-0 items-center gap-1">
                          <ChevronRight class="h-3.5 w-3.5 shrink-0 text-muted-foreground/60" />
                          <button
                            type="button"
                            onclick={() => openFolder(bc.id)}
                            ondragover={(e) => { if (dragItem && dragItem.id !== bc.id) { e.preventDefault(); dropTargetFolderId = bc.id; } }}
                            ondragleave={() => (dropTargetFolderId = null)}
                            ondrop={(e) => { e.preventDefault(); handleDropOnFolder(bc.id); }}
                            class={`shrink-0 rounded-md px-1 py-0.5 transition-colors cursor-pointer ${
                              currentFolderId === bc.id
                                ? 'text-xl page-title text-foreground'
                                : 'text-sm text-muted-foreground hover:text-foreground'
                            } ${dropTargetFolderId === bc.id ? 'ring-1 ring-foreground/40' : ''}`}
                          >
                            {bc.name}
                          </button>
                        </span>
                      {/each}
                    </nav>
                  {:else}
                    <h1 class="text-xl page-title text-foreground truncate">
                      {section === 'all' ? t('nav.allFiles') : section === 'favorites' ? t('nav.favorites') : section === 'recent' ? t('nav.recent') : t('nav.trash')}
                    </h1>
                  {/if}

                  <span class="shrink-0 rounded-md bg-muted px-2 py-0.5 font-mono text-[11px] text-muted-foreground">
                    {total}
                  </span>
                  </div>
                </div>

                {#if sharedFolderPerm === 'view'}
                  <span class="rounded bg-muted px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground">{t('nav.readOnly')}</span>
                {:else if sharedFolderPerm === 'edit'}
                  <span class="rounded bg-muted px-1.5 py-0.5 text-[10px] font-medium text-foreground">{t('nav.canEdit')}</span>
                {/if}

                {#if selectedTagId}
                  {@const activeTag = tags.find((t) => t.id === selectedTagId)}
                  {#if activeTag}
                    <button
                      type="button"
                      onclick={() => selectSidebarTag('')}
                      class="inline-flex shrink-0 items-center gap-1.5 rounded-md border border-border px-2 py-0.5 text-[11px] text-foreground hover:bg-accent cursor-pointer"
                    >
                      <span class={`h-1.5 w-1.5 rounded-full ${tagDotClass(activeTag.color)}`}></span>
                      <span>{activeTag.name}</span>
                      <X class="h-3 w-3 text-muted-foreground" />
                    </button>
                  {/if}
                {/if}
              </div>

              <div class="flex items-center gap-1.5 text-xs">
                {#if !managedUser && section !== 'trash' && !isReadOnlyShared}
                  <button
                    type="button"
                    in:fade={{ duration: 150 }}
                    onclick={() => (urlUploadOpen = true)}
                    class="inline-flex h-8 items-center gap-1.5 rounded-md border border-border bg-card px-2.5 text-xs font-medium text-foreground hover:bg-accent cursor-pointer"
                  >
                    <Link2 class="h-3.5 w-3.5 text-muted-foreground" />
                    <span class="hidden sm:inline">{t('files.uploadFromUrl')}</span>
                  </button>
                  <button
                    type="button"
                    in:fade={{ duration: 150 }}
                    onclick={() => (noteOpen = true)}
                    class="inline-flex h-8 items-center gap-1.5 rounded-md border border-border bg-card px-2.5 text-xs font-medium text-foreground hover:bg-accent cursor-pointer"
                  >
                    <StickyNote class="h-3.5 w-3.5 text-muted-foreground" />
                    <span>{t('files.newNote')}</span>
                  </button>
                {/if}
                {#if section === 'folders' && !isReadOnlyShared}
                  <button
                    type="button"
                    in:fly={{ x: 6, duration: 160, easing: iosEase }}
                    out:fade={{ duration: 90 }}
                    onclick={() => openNewFolderModal(currentFolderId)}
                    class="inline-flex h-8 items-center gap-1.5 rounded-md bg-foreground px-2.5 text-xs font-medium text-background hover:opacity-90 cursor-pointer"
                  >
                    <FolderPlus class="h-3.5 w-3.5" />
                    <span>{t('nav.newFolder')}</span>
                  </button>
                {/if}
                {#if section === 'trash' && ((stats?.personal?.trash_count ?? stats?.storage.trash_count ?? 0) > 0 || folders.length > 0)}
                  <button
                    type="button"
                    in:fly={{ x: 6, duration: 160, easing: iosEase }}
                    out:fade={{ duration: 90 }}
                    onclick={() => (emptyTrashOpen = true)}
                    class="inline-flex h-8 items-center gap-1.5 rounded-md bg-destructive px-2.5 text-white hover:opacity-90 cursor-pointer"
                  >
                    <Trash2 class="h-3.5 w-3.5" />
                    <span>{t('files.emptyTrash')}</span>
                  </button>
                {/if}
              </div>
            </div>

        <!-- Compact Drag & Drop Upload Bar + Collapsible Pre-upload Options (hidden in Trash, read-only shared folders, and managed-user mode) -->
        {#if section !== 'trash' && !isReadOnlyShared && !managedUser}
        <section transition:smoothSlide={{ duration: 240 }} class="space-y-2">
          <input
            bind:this={fileInputEl}
            type="file"
            multiple
            class="hidden"
            onchange={(e) => {
              const input = e.currentTarget;
              enqueueFiles(input.files);
              input.value = '';
            }}
          />
          <div
            role="button"
            tabindex="0"
            onclick={() => fileInputEl?.click()}
            onkeydown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); fileInputEl?.click(); } }}
            ondragover={(e) => {
              e.preventDefault();
              dragActive = true;
            }}
            ondragleave={() => (dragActive = false)}
            ondrop={handleDropUpload}
            class={`flex items-center justify-between gap-3 rounded-lg border border-dashed px-3.5 transition-all cursor-pointer ${
              dragActive
                ? 'border-foreground bg-accent py-6'
                : 'border-border bg-transparent py-2.5 hover:border-muted-foreground/50 hover:bg-card'
            }`}
          >
            <div class="flex min-w-0 items-center gap-2.5">
              <Upload class="h-4 w-4 shrink-0 text-muted-foreground" />
              <div class="min-w-0">
                <p class="truncate text-xs font-medium text-foreground">
                  <span class="hidden sm:inline">{t('files.dropPromptDesktop')}</span>
                  <span class="sm:hidden">{t('files.dropPromptMobile')}</span>
                </p>
                {#if section === 'folders' && breadcrumbs.length > 0}
                  <p
                    transition:smoothSlide={{ duration: 180 }}
                    use:contentMotion={{ key: currentFolderId, duration: '--dur-content-tab' }}
                    class="truncate text-[11px] text-muted-foreground"
                  >
                    {t('files.uploadInto')} <span class="font-medium text-foreground">{breadcrumbs[breadcrumbs.length - 1].name}</span>
                  </p>
                {/if}
              </div>
            </div>

            <div class="flex items-center gap-1.5 shrink-0" role="presentation" onclick={(e) => e.stopPropagation()}>
              <button
                type="button"
                onclick={() => (showUploadOptions = !showUploadOptions)}
                class={`inline-flex h-7 items-center gap-1 rounded-md border px-2 text-[11px] font-mono transition-colors cursor-pointer ${
                  showUploadOptions || uploadStorage || uploadRetention !== 30 || uploadPinned
                    ? 'border-foreground/50 bg-accent text-foreground'
                    : 'border-border bg-background text-muted-foreground hover:text-foreground'
                }`}
                title={t('files.uploadOptionsTitle')}
              >
                <span>{uploadOptionsSummary}</span>
                <ChevronDown class={`h-3 w-3 transition-transform ${showUploadOptions ? 'rotate-180' : ''}`} />
              </button>
            </div>
          </div>

          {#if showUploadOptions}
            <div transition:smoothSlide={{ duration: 230 }} class="flex flex-wrap items-center gap-2.5 rounded-lg border border-border bg-card px-3 py-2 text-xs text-muted-foreground">
              <label class="inline-flex items-center gap-1.5">
                <span>{t('files.target')}</span>
                <select
                  bind:value={uploadStorage}
                  class="h-7 rounded border border-border bg-background px-2 text-xs text-foreground"
                >
                  <option value="">{t('files.auto')}</option>
                  <option value="local">{t('files.storageLocal')}</option>
                  <option value="oci">{t('files.storageOci')}</option>
                </select>
              </label>

              <label class="inline-flex items-center gap-1.5">
                <span>{t('files.expires')}</span>
                <select
                  bind:value={uploadRetention}
                  class="h-7 rounded border border-border bg-background px-2 text-xs text-foreground"
                >
                  <option value={1}>{t('time.hours24')}</option>
                  <option value={7}>{t('time.days7')}</option>
                  <option value={30}>{t('time.days30')}</option>
                  <option value={90}>{t('time.days90')}</option>
                  <option value={0}>{t('time.permanent')}</option>
                </select>
              </label>

              <label class="inline-flex items-center gap-1.5 cursor-pointer text-foreground">
                <input type="checkbox" bind:checked={uploadPinned} class="accent-foreground" />
                <span>{t('files.pin')}</span>
              </label>

              <span class="hidden sm:inline ml-auto text-[11px] text-muted-foreground">
                {t('files.uploadLimitHint')}
              </span>
            </div>
          {/if}

          <!-- Upload Queue -->
          {#if queue.length > 0}
            <div transition:smoothSlide={{ duration: 230 }} class="rounded-lg border border-border bg-card divide-y divide-border text-xs">
              <div class="flex items-center justify-between px-3 py-2 text-muted-foreground">
                <span class="font-medium text-foreground">{t('files.uploadQueue')} ({queue.length})</span>
                <button type="button" onclick={clearFinishedQueue} class="hover:text-foreground cursor-pointer">
                  {t('files.clearCompleted')}
                </button>
              </div>
              {#each queue as q (q.uid)}
                <div class="flex items-center justify-between gap-3 px-3 py-2">
                  <div class="min-w-0 flex-1 space-y-1">
                    <div class="flex items-center justify-between gap-2">
                      <span class="truncate font-medium">{q.file.name}</span>
                      <span class="shrink-0 font-mono text-[11px] text-muted-foreground">
                        {#if q.status === 'uploading'}
                          {q.percent}% {formatSpeed(q.speedBps)} {q.etaSeconds ? `· ${formatETA(q.etaSeconds)}` : ''}
                        {:else if q.status === 'done'}
                          {t('common.done')}
                        {:else if q.status === 'error'}
                          {q.error}
                        {:else if q.status === 'queued'}
                          {t('files.queued')}
                        {:else if q.status === 'cancelled'}
                          {t('common.cancelled')}
                        {:else}
                          {q.status}
                        {/if}
                      </span>
                    </div>
                    <div class="h-1 w-full overflow-hidden rounded-full bg-muted">
                      <div
                        class={`h-full transition-all ${q.status === 'error' ? 'bg-destructive' : 'bg-foreground'}`}
                        style={`width: ${q.percent}%`}
                      ></div>
                    </div>
                  </div>
                  <div class="flex items-center gap-1 shrink-0">
                    {#if q.status === 'error' || q.status === 'cancelled'}
                      <button
                        type="button"
                        onclick={() => retryQueueItem(q.uid)}
                        title={t('common.retry')}
                        aria-label={t('common.retry')}
                        class="rounded p-1 hover:bg-accent cursor-pointer"
                      >
                        <RotateCcw class="h-3.5 w-3.5" />
                      </button>
                    {/if}
                    {#if q.status === 'uploading' || q.status === 'queued'}
                      <button
                        type="button"
                        onclick={() => cancelQueueItem(q.uid)}
                        title={t('common.cancel')}
                        aria-label={t('common.cancel')}
                        class="rounded p-1 hover:bg-destructive/10 hover:text-destructive cursor-pointer"
                      >
                        <X class="h-3.5 w-3.5" />
                      </button>
                    {/if}
                  </div>
                </div>
              {/each}
            </div>
          {/if}
        </section>
        {/if}

        <!-- Folders Grid (Folders view or trashed folders in Trash) -->
        {#if (section === 'folders' || section === 'trash') && folders.length > 0}
          <section transition:smoothSlide={{ duration: 240 }} class="grid grid-cols-1 gap-2.5 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4">
            {#each folders as folder (folder.id)}
              <div
                role="button"
                tabindex="0"
                draggable={section === 'folders'}
                ondragstart={() => (dragItem = { kind: 'folder', id: folder.id })}
                ondragend={() => { dragItem = null; dropTargetFolderId = null; }}
                ondragover={(e) => {
                  if (section === 'folders' && dragItem && dragItem.id !== folder.id) {
                    e.preventDefault();
                    dropTargetFolderId = folder.id;
                  }
                }}
                ondragleave={() => (dropTargetFolderId = null)}
                ondrop={(e) => {
                  e.preventDefault();
                  if (section === 'folders') handleDropOnFolder(folder.id);
                }}
                onclick={() => { if (section === 'folders') openFolder(folder.id); }}
                onkeydown={(e) => { if (section === 'folders' && e.key === 'Enter') openFolder(folder.id); }}
                class={`group flex items-center justify-between gap-2 rounded-lg border bg-card px-3 py-2.5 text-xs transition-colors cursor-pointer ${
                  dropTargetFolderId === folder.id ? 'border-foreground bg-accent' : 'border-border hover:border-muted-foreground/50'
                }`}
              >
                <div class="flex items-center gap-2.5 min-w-0">
                  <Folder class="h-4 w-4 shrink-0 text-muted-foreground" />
                  <div class="min-w-0">
                    <div class="flex items-center gap-1.5 min-w-0">
                      <span class="truncate font-medium text-foreground">{folder.name}</span>
                      {#if folder.visibility === 'private'}
                        <Lock class="h-3 w-3 shrink-0 text-muted-foreground" />
                      {/if}
                    </div>
                    <div class="font-mono text-[10px] text-muted-foreground">
                      {tp('plural.file', folder.file_count)}{folder.subfolder_count > 0 ? ` · ${tp('plural.folder', folder.subfolder_count)}` : ''}
                    </div>
                  </div>
                </div>
                <div class="flex items-center gap-0.5 shrink-0" role="presentation" onclick={(e) => e.stopPropagation()}>
                  {#if section === 'trash'}
                    <button type="button" onclick={() => restoreFolderItem(folder)} title={t('files.restoreFolderTooltip')} aria-label={t('files.restoreFolderTooltip')} class="rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">
                      <RotateCcw class="h-3.5 w-3.5" />
                    </button>
                    <button type="button" onclick={() => removeFolder(folder, true)} title={t('files.deleteFolderPermTooltip')} aria-label={t('files.deleteFolderPermTooltip')} class="rounded p-1 text-muted-foreground hover:bg-destructive/10 hover:text-destructive cursor-pointer">
                      <Trash2 class="h-3.5 w-3.5" />
                    </button>
                  {:else if !sharedFolderPerm}
                    <button type="button" onclick={() => handleDownloadFolderZip(folder)} title={t('files.downloadZip')} aria-label={t('files.downloadZip')} class="rounded p-1.5 sm:p-1 text-muted-foreground sm:opacity-0 sm:group-hover:opacity-100 hover:bg-accent hover:text-foreground cursor-pointer">
                      <Download class="h-3.5 w-3.5" />
                    </button>
                    <button type="button" onclick={() => openShareModal({ type: 'folder', id: folder.id, name: folder.name, visibility: folder.visibility })} title={t('files.shareAccess')} aria-label={t('files.shareAccess')} class="rounded p-1.5 sm:p-1 text-muted-foreground sm:opacity-0 sm:group-hover:opacity-100 hover:bg-accent hover:text-foreground cursor-pointer">
                      <Share2 class="h-3.5 w-3.5" />
                    </button>
                    <button type="button" onclick={() => { renameFolderTarget = folder; renameFolderValue = folder.name; }} title={t('files.renameFolderTooltip')} aria-label={t('files.renameFolderTooltip')} class="rounded p-1.5 sm:p-1 text-muted-foreground sm:opacity-0 sm:group-hover:opacity-100 hover:bg-accent hover:text-foreground cursor-pointer">
                      <Pencil class="h-3.5 w-3.5" />
                    </button>
                    <button type="button" onclick={() => { moveFolderTarget = folder; moveTargetFolderId = folder.parent_id || ''; }} title={t('files.moveFolderTooltip')} aria-label={t('files.moveFolderTooltip')} class="rounded p-1.5 sm:p-1 text-muted-foreground sm:opacity-0 sm:group-hover:opacity-100 hover:bg-accent hover:text-foreground cursor-pointer">
                      <FolderInput class="h-3.5 w-3.5" />
                    </button>
                    <button type="button" onclick={() => removeFolder(folder, false)} title={trashEnabled ? t('files.deleteFolderTooltip') : t('files.deleteFolderPermTooltip')} aria-label={trashEnabled ? t('files.deleteFolderTooltip') : t('files.deleteFolderPermTooltip')} class="rounded p-1.5 sm:p-1 text-muted-foreground sm:opacity-0 sm:group-hover:opacity-100 hover:bg-destructive/10 hover:text-destructive cursor-pointer">
                      <Trash2 class="h-3.5 w-3.5" />
                    </button>
                  {:else if sharedFolderPerm === 'edit'}
                    <button type="button" onclick={() => { renameFolderTarget = folder; renameFolderValue = folder.name; }} title={t('files.renameFolderTooltip')} aria-label={t('files.renameFolderTooltip')} class="rounded p-1.5 sm:p-1 text-muted-foreground sm:opacity-0 sm:group-hover:opacity-100 hover:bg-accent hover:text-foreground cursor-pointer">
                      <Pencil class="h-3.5 w-3.5" />
                    </button>
                  {/if}
                </div>
              </div>
            {/each}
          </section>
        {/if}

        <!-- Active/Recent Move & Integrity Job Bars -->
        {#if moveJob}
          <section transition:smoothSlide={{ duration: 220 }} class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card px-3 py-2 text-xs">
            <div class="flex flex-wrap items-center gap-2">
              <ArrowLeftRight class="h-3.5 w-3.5 text-muted-foreground" />
              <span>{t('storage.moveProgress', { target: moveJob.target.toUpperCase(), done: moveJob.completed, total: moveJob.total })}</span>
              {#if moveJob.pending > 0}
                <span class="text-muted-foreground">&middot; {t('storage.movePending', { count: moveJob.pending })}</span>
              {/if}
              {#if moveJob.failed > 0}
                <span class="text-red-500">&middot; {t('storage.moveFailed', { count: moveJob.failed })}</span>
              {/if}
            </div>
            <div class="flex items-center gap-1.5">
              {#if moveJob.status === 'running'}
                <button type="button" onclick={cancelMove} class="rounded border border-border px-2 py-0.5 text-[11px] hover:bg-accent cursor-pointer">{t('common.cancel')}</button>
              {:else}
                {#if moveJob.failed > 0 || moveJob.cancelled > 0}
                  <button type="button" onclick={retryMove} class="rounded border border-border px-2 py-0.5 text-[11px] hover:bg-accent cursor-pointer">{t('storage.retryFailed')}</button>
                {/if}
                <button type="button" onclick={() => (moveJob = null)} class="rounded border border-border px-2 py-0.5 text-[11px] text-muted-foreground hover:text-foreground cursor-pointer">{t('storage.dismiss')}</button>
              {/if}
            </div>
          </section>
        {/if}
        {#if integrityJob}
          <section transition:smoothSlide={{ duration: 220 }} class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card px-3 py-2 text-xs">
            <div class="flex flex-wrap items-center gap-2">
              <CheckSquare class="h-3.5 w-3.5 text-muted-foreground" />
              <span>{t('storage.integrityProgress', { checked: integrityJob.checked, total: integrityJob.total, ok: integrityJob.ok_count, mismatch: integrityJob.mismatch_count, missing: integrityJob.missing_count })}</span>
            </div>
            <div class="flex items-center gap-1.5">
              {#if integrityJob.status === 'running'}
                <button type="button" onclick={cancelIntegrity} class="rounded border border-border px-2 py-0.5 text-[11px] hover:bg-accent cursor-pointer">{t('common.cancel')}</button>
              {:else}
                <button type="button" onclick={() => (integrityJob = null)} class="rounded border border-border px-2 py-0.5 text-[11px] text-muted-foreground hover:text-foreground cursor-pointer">{t('storage.dismiss')}</button>
              {/if}
            </div>
          </section>
        {/if}

        <!-- Bulk Action Bar -->
        {#if selectedIds.size > 0}
          <section transition:fly={{ y: 10, duration: 220, easing: iosEase }} class="fixed mobile-above-nav left-3 right-3 z-30 sm:static flex flex-wrap items-center justify-between gap-2 rounded-lg border border-foreground/30 bg-card/85 backdrop-blur-md px-3 py-2 text-xs shadow-lg sm:shadow-none">
            <div class="flex items-center gap-2">
              <span class="font-medium font-mono">{tp('plural.selected', selectedIds.size)}</span>
              <button
                type="button"
                onclick={toggleSelectAll}
                class="text-muted-foreground hover:text-foreground cursor-pointer"
              >
                {selectedIds.size === files.length ? t('common.none') : t('common.all')}
              </button>
              <button
                type="button"
                onclick={() => { selectedIds = new Set(); selectionMode = false; showBulkMore = false; }}
                class="text-muted-foreground hover:text-foreground cursor-pointer"
              >
                {t('common.done')}
              </button>
            </div>
            <div class="flex flex-wrap items-center gap-1.5">
              {#if section === 'trash'}
                <button
                  type="button"
                  onclick={() => runBulk('restore')}
                  class="inline-flex h-8 sm:h-7 items-center gap-1 rounded border border-border px-2.5 hover:bg-accent cursor-pointer"
                >
                  <RotateCcw class="h-3.5 w-3.5" /> {t('common.restore')}
                </button>
                <button
                  type="button"
                  onclick={() => { deletePermanent = true; bulkDeleteOpen = true; }}
                  class="inline-flex h-8 sm:h-7 items-center gap-1 rounded bg-destructive px-2.5 text-white hover:opacity-90 cursor-pointer"
                >
                  <Trash2 class="h-3.5 w-3.5" /> {t('common.delete')}
                </button>
              {:else}
                <button
                  type="button"
                  onclick={() => { moveModalFiles = Array.from(selectedIds); moveTargetFolderId = currentFolderId; }}
                  class="inline-flex h-8 sm:h-7 items-center gap-1 rounded border border-border px-2.5 hover:bg-accent cursor-pointer"
                >
                  <FolderInput class="h-3.5 w-3.5" /> {t('common.move')}
                </button>
                <button
                  type="button"
                  onclick={() => runBulk('favorite')}
                  class="inline-flex h-8 sm:h-7 items-center gap-1 rounded border border-border px-2.5 hover:bg-accent cursor-pointer"
                >
                  <Star class="h-3.5 w-3.5" /> <span class="hidden sm:inline">{t('files.favoriteAction')}</span>
                </button>
                <button
                  type="button"
                  onclick={runBulkZip}
                  class="hidden sm:inline-flex h-7 items-center gap-1 rounded border border-border px-2.5 hover:bg-accent cursor-pointer"
                >
                  <Download class="h-3.5 w-3.5" /> ZIP
                </button>
                <div class="relative">
                  <button
                    type="button"
                    onclick={(e) => { e.stopPropagation(); showBulkMore = !showBulkMore; }}
                    class="inline-flex h-8 sm:h-7 items-center gap-1 rounded border border-border px-2.5 hover:bg-accent cursor-pointer"
                  >
                    <MoreHorizontal class="h-3.5 w-3.5" />
                    <span class="hidden sm:inline">{t('files.more')}</span>
                  </button>
                  {#if showBulkMore}
                    <div
                      role="menu"
                      tabindex="-1"
                      onclick={(e) => e.stopPropagation()}
                      onkeydown={(e) => e.key === 'Escape' && (showBulkMore = false)}
                      class="absolute right-0 bottom-9 sm:bottom-auto sm:top-8 z-40 w-max min-w-48 max-w-[calc(100vw-16px)] rounded-lg border border-border bg-card p-1.5 shadow-lg space-y-1 text-xs [&>button]:whitespace-nowrap [&>button]:text-left [&>button>svg]:shrink-0"
                    >
                      <button type="button" onclick={() => { runBulkZip(); showBulkMore = false; }} class="flex sm:hidden w-full items-center gap-2 rounded px-2 py-1.5 hover:bg-accent cursor-pointer">
                        <Download class="h-3.5 w-3.5 text-muted-foreground" /> {t('files.downloadZip')}
                      </button>
                      <button type="button" onclick={() => { runBulk('pin'); showBulkMore = false; }} class="flex w-full items-center gap-2 rounded px-2 py-1.5 hover:bg-accent cursor-pointer">
                        <Pin class="h-3.5 w-3.5 text-muted-foreground" /> {t('files.pinSelected')}
                      </button>
                      <button type="button" onclick={() => { runBulk('unpin'); showBulkMore = false; }} class="flex w-full items-center gap-2 rounded px-2 py-1.5 hover:bg-accent cursor-pointer">
                        <PinOff class="h-3.5 w-3.5 text-muted-foreground" /> {t('files.unpinSelected')}
                      </button>
                      <button type="button" onclick={() => { runBulk('set_visibility', { visibility: 'private' }); showBulkMore = false; }} class="flex w-full items-center gap-2 rounded px-2 py-1.5 hover:bg-accent cursor-pointer">
                        <Lock class="h-3.5 w-3.5 text-muted-foreground" /> {t('files.makePrivate')}
                      </button>
                      <button type="button" onclick={() => { runBulk('set_visibility', { visibility: 'public' }); showBulkMore = false; }} class="flex w-full items-center gap-2 rounded px-2 py-1.5 hover:bg-accent cursor-pointer">
                        <Share2 class="h-3.5 w-3.5 text-muted-foreground" /> {t('files.makePublic')}
                      </button>
                      {#if stats?.storage.oci_enabled}
                        <button type="button" onclick={() => { runBulkMove('local'); showBulkMore = false; }} class="flex w-full items-center gap-2 rounded px-2 py-1.5 hover:bg-accent cursor-pointer">
                          <HardDrive class="h-3.5 w-3.5 text-muted-foreground" /> {t('storage.moveToLocal')}
                        </button>
                        <button type="button" onclick={() => { runBulkMove('oci'); showBulkMore = false; }} class="flex w-full items-center gap-2 rounded px-2 py-1.5 hover:bg-accent cursor-pointer">
                          <Cloud class="h-3.5 w-3.5 text-muted-foreground" /> {t('storage.moveToObject')}
                        </button>
                      {/if}
                      <button type="button" onclick={() => { runBulkIntegrity(); showBulkMore = false; }} class="flex w-full items-center gap-2 rounded px-2 py-1.5 hover:bg-accent cursor-pointer">
                        <CheckSquare class="h-3.5 w-3.5 text-muted-foreground" /> {t('storage.integrityCheck')}
                      </button>
                      {#if tags.length > 0}
                        <select
                          onchange={(e) => {
                            const v = e.currentTarget.value;
                            if (v) {
                              const [op, tid] = v.split(':');
                              runBulk(op === 'add' ? 'add_tag' : 'remove_tag', { tagId: tid });
                              e.currentTarget.value = '';
                              showBulkMore = false;
                            }
                          }}
                          class="h-7 w-full rounded border border-border bg-background px-2 text-xs"
                        >
                          <option value="">{t('files.tagSelected')}</option>
                          {#each tags as t (t.id)}
                            <option value={`add:${t.id}`}>+ {t.name}</option>
                          {/each}
                          {#each tags as t (t.id)}
                            <option value={`rem:${t.id}`}>− {t.name}</option>
                          {/each}
                        </select>
                      {/if}
                      <select
                        onchange={(e) => {
                          const v = e.currentTarget.value;
                          if (v !== '') {
                            runBulk('retention', { retentionDays: Number(v) });
                            e.currentTarget.value = '';
                            showBulkMore = false;
                          }
                        }}
                        class="h-7 w-full rounded border border-border bg-background px-2 text-xs"
                      >
                        <option value="">{t('files.setExpiry')}</option>
                        <option value="1">{t('time.hours24')}</option>
                        <option value="7">{t('time.days7')}</option>
                        <option value="30">{t('time.days30')}</option>
                        <option value="90">{t('time.days90')}</option>
                        <option value="0">{t('time.permanent')}</option>
                      </select>
                    </div>
                  {/if}
                </div>
                <button
                  type="button"
                  onclick={() => { deletePermanent = false; bulkDeleteOpen = true; showBulkMore = false; }}
                  class="inline-flex h-8 sm:h-7 items-center gap-1 rounded bg-destructive px-2.5 text-white hover:opacity-90 cursor-pointer"
                >
                  <Trash2 class="h-3.5 w-3.5" /> {t('files.trashAction')}
                </button>
              {/if}
            </div>
          </section>
        {/if}

        <!-- Filters, Sort & View Toolbar -->
        <section class="space-y-2">
        <div class="flex flex-wrap items-center gap-2">
          <div class="relative flex-1 min-w-[160px] sm:max-w-xs">
            <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
            <input
              bind:this={searchInputEl}
              type="search"
              bind:value={searchQuery}
              oninput={onSearchInput}
              placeholder={t('files.searchPlaceholder')}
              class="h-9 sm:h-8 w-full rounded-md border border-border bg-card pl-8 pr-3 text-xs text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-1 focus:ring-foreground"
            />
          </div>

          <div class="flex flex-wrap items-center gap-1.5 text-xs sm:ml-auto">
            <button
              type="button"
              onclick={() => (showAdvFilters = !showAdvFilters)}
              class={`inline-flex h-9 sm:h-8 items-center gap-1.5 rounded-md border px-2.5 transition-colors cursor-pointer ${
                showAdvFilters || activeFilterCount > 0
                  ? 'border-foreground bg-accent text-foreground font-medium'
                  : 'border-border bg-card text-muted-foreground hover:text-foreground'
              }`}
            >
              <SlidersHorizontal class="h-3.5 w-3.5" />
              <span>{t('files.filters')}</span>
              {#if activeFilterCount > 0}
                <span class="rounded bg-foreground px-1 py-0.2 font-mono text-[10px] text-background">{activeFilterCount}</span>
              {/if}
            </button>

            <select
              bind:value={sortBy}
              onchange={() => { pageOffset = 0; loadFiles(); }}
              aria-label={t('dialog.sortAria')}
              class="h-9 sm:h-8 rounded-md border border-border bg-card px-2 text-xs text-foreground"
            >
              <option value="date">{t('files.sortDate')}</option>
              <option value="name">{t('files.sortName')}</option>
              <option value="size">{t('files.sortSize')}</option>
              <option value="expiry">{t('files.sortExpiry')}</option>
              {#if section === 'trash'}<option value="deleted">{t('files.sortDeleted')}</option>{/if}
            </select>

            <button
              type="button"
              onclick={() => {
                selectionMode = !selectionMode;
                if (!selectionMode) selectedIds = new Set();
              }}
              title={t('files.toggleSelectTitle')}
              class={`inline-flex h-9 sm:h-8 items-center gap-1 rounded-md border px-2.5 transition-colors cursor-pointer ${
                selectionMode || selectedIds.size > 0
                  ? 'border-foreground bg-foreground text-background font-medium'
                  : 'border-border bg-card text-muted-foreground hover:text-foreground'
              }`}
            >
              <CheckSquare class="h-3.5 w-3.5" />
              <span class="hidden sm:inline">{t('files.selectMode')}</span>
            </button>

            <div class="inline-flex h-9 sm:h-8 items-center rounded-md border border-border bg-card p-0.5">
              <button
                type="button"
                onclick={() => setView('grid')}
                title={t('files.gridView')}
                aria-label={t('files.gridView')}
                class={`rounded p-1.5 cursor-pointer ${viewMode === 'grid' ? 'bg-accent text-foreground' : 'text-muted-foreground'}`}
              >
                <LayoutGrid class="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                onclick={() => setView('list')}
                title={t('files.listView')}
                aria-label={t('files.listView')}
                class={`rounded p-1.5 cursor-pointer ${viewMode === 'list' ? 'bg-accent text-foreground' : 'text-muted-foreground'}`}
              >
                <List class="h-3.5 w-3.5" />
              </button>
            </div>
          </div>
        </div>

        {#if showAdvFilters}
          <div transition:smoothSlide={{ duration: 240 }} class="grid grid-cols-2 sm:flex sm:flex-wrap items-center gap-2 rounded-lg border border-border bg-card p-3 text-xs text-muted-foreground">
            <select
              bind:value={kindFilter}
              onchange={() => { pageOffset = 0; loadFiles(); }}
              class="h-8 rounded-md border border-border bg-background px-2 text-xs text-foreground"
            >
              <option value="all">{t('files.kindAll')}</option>
              <option value="image">{t('files.kindImage')}</option>
              <option value="video">{t('files.kindVideo')}</option>
              <option value="audio">{t('files.kindAudio')}</option>
              <option value="note">{t('files.kindNote')}</option>
              <option value="code">{t('files.kindCode')}</option>
              <option value="text">{t('files.kindText')}</option>
              <option value="pdf">{t('files.kindPdf')}</option>
              <option value="archive">{t('files.kindArchive')}</option>
              <option value="file">{t('files.kindOther')}</option>
            </select>

            <select
              bind:value={storageFilter}
              onchange={() => { pageOffset = 0; loadFiles(); }}
              class="h-8 rounded-md border border-border bg-background px-2 text-xs text-foreground"
            >
              <option value="all">{t('files.storageAll')}</option>
              <option value="local">{t('files.storageLocal')}</option>
              <option value="oci">{t('files.storageOci')}</option>
            </select>

            {#if tags.length > 0}
              <select
                bind:value={selectedTagId}
                onchange={() => { pageOffset = 0; loadFiles(); }}
                class="h-8 rounded-md border border-border bg-background px-2 text-xs text-foreground"
              >
                <option value="">{t('files.allTags')}</option>
                {#each tags as t (t.id)}
                  <option value={t.id}>#{t.name}</option>
                {/each}
              </select>
            {/if}

            <button
              type="button"
              onclick={() => { pinnedOnly = !pinnedOnly; pageOffset = 0; loadFiles(); }}
              class={`inline-flex h-8 items-center justify-center gap-1 rounded-md border px-2.5 transition-colors cursor-pointer ${
                pinnedOnly ? 'border-foreground bg-foreground text-background' : 'border-border bg-background text-muted-foreground hover:text-foreground'
              }`}
            >
              <Pin class="h-3.5 w-3.5" />
              <span>{t('files.pinnedOnly')}</span>
            </button>

            <label class="inline-flex items-center gap-1.5">
              <span class="shrink-0">{t('files.dateFrom')}</span>
              <input type="date" bind:value={dateFrom} onchange={() => { pageOffset = 0; loadFiles(); }} class="h-8 w-full sm:w-auto rounded-md border border-border bg-background px-2 text-xs text-foreground" />
            </label>
            <label class="inline-flex items-center gap-1.5">
              <span class="shrink-0">{t('files.dateTo')}</span>
              <input type="date" bind:value={dateTo} onchange={() => { pageOffset = 0; loadFiles(); }} class="h-8 w-full sm:w-auto rounded-md border border-border bg-background px-2 text-xs text-foreground" />
            </label>
            <label class="inline-flex items-center gap-1.5">
              <span class="shrink-0">{t('files.minSize')}</span>
              <input type="number" min="0" step="0.5" bind:value={minSizeMB} onchange={() => { pageOffset = 0; loadFiles(); }} placeholder="0" class="h-8 w-full sm:w-18 rounded-md border border-border bg-background px-2 text-xs text-foreground" />
            </label>
            <label class="inline-flex items-center gap-1.5">
              <span class="shrink-0">{t('files.maxSize')}</span>
              <input type="number" min="0" step="0.5" bind:value={maxSizeMB} onchange={() => { pageOffset = 0; loadFiles(); }} placeholder="∞" class="h-8 w-full sm:w-18 rounded-md border border-border bg-background px-2 text-xs text-foreground" />
            </label>

            {#if activeFilterCount > 0}
              <button
                type="button"
                onclick={resetAllFilters}
                class="col-span-2 sm:col-span-1 sm:ml-auto h-8 rounded-md border border-border px-2.5 text-xs text-foreground hover:bg-accent cursor-pointer"
              >
                {t('files.resetFilters')}
              </button>
            {/if}
          </div>
        {:else if activeFilterCount > 0}
          <div transition:smoothSlide={{ duration: 200 }} class="flex flex-wrap items-center gap-1.5 text-[11px]">
            {#if kindFilter !== 'all'}
              <button type="button" onclick={() => { kindFilter = 'all'; pageOffset = 0; loadFiles(); }} class="inline-flex items-center gap-1 rounded-md border border-border bg-card px-2 py-0.5 text-foreground hover:bg-accent cursor-pointer">
                {t('files.typeChip', { kind: kindFilter })} <X class="h-3 w-3 text-muted-foreground" />
              </button>
            {/if}
            {#if storageFilter !== 'all'}
              <button type="button" onclick={() => { storageFilter = 'all'; pageOffset = 0; loadFiles(); }} class="inline-flex items-center gap-1 rounded-md border border-border bg-card px-2 py-0.5 text-foreground hover:bg-accent cursor-pointer">
                {t('files.storageChip', { storage: storageFilter.toUpperCase() })} <X class="h-3 w-3 text-muted-foreground" />
              </button>
            {/if}
            {#if selectedTagId}
              <button type="button" onclick={() => { selectedTagId = ''; pageOffset = 0; loadFiles(); }} class="inline-flex items-center gap-1 rounded-md border border-border bg-card px-2 py-0.5 text-foreground hover:bg-accent cursor-pointer">
                #{tags.find((t) => t.id === selectedTagId)?.name || 'tag'} <X class="h-3 w-3 text-muted-foreground" />
              </button>
            {/if}
            {#if pinnedOnly}
              <button type="button" onclick={() => { pinnedOnly = false; pageOffset = 0; loadFiles(); }} class="inline-flex items-center gap-1 rounded-md border border-border bg-card px-2 py-0.5 text-foreground hover:bg-accent cursor-pointer">
                {t('time.pinned')} <X class="h-3 w-3 text-muted-foreground" />
              </button>
            {/if}
            <button type="button" onclick={resetAllFilters} class="text-muted-foreground hover:text-foreground px-1 cursor-pointer">
              {t('files.clearAll')}
            </button>
          </div>
        {/if}
        </section>

        <div
          class="space-y-4"
          inert={loadingFiles && loadedFileScope !== '' && fileScope !== loadedFileScope}
          use:contentMotion={{ key: activeTab === 'files' && loadedFileScope ? JSON.stringify([loadedFileScope, viewMode]) : null }}
        >
        <!-- Gallery -->
        {#if loadingFiles && files.length === 0}
          <LoadingSkeleton
            variant={viewMode === 'list' ? 'files-list' : 'files-grid'}
            count={viewMode === 'list' ? 6 : 8}
          />
        {:else if files.length === 0}
          <div class="flex flex-col items-center gap-2 px-4 py-16 text-center">
            <p class="section-title text-base">
              {#if searchQuery.trim() || activeFilterCount > 0}
                {t('files.noMatchingFiles')}
              {:else if section === 'trash'}
                {t('files.emptyTrashDesc')}
              {:else if section === 'favorites'}
                {t('files.emptyFavorites')}
              {:else if section === 'folders'}
                {folders.length > 0 ? t('files.emptyFolderNoDirect') : t('files.emptyFolderTitle')}
              {:else}
                {t('files.emptyTitle')}
              {/if}
            </p>
            <p class="max-w-sm text-xs text-muted-foreground">
              {#if searchQuery.trim() || activeFilterCount > 0}
                {t('files.noMatchingDesc')}
              {:else if section === 'trash'}
                {t('files.trashEmptyDesc')}
              {:else if section === 'favorites'}
                {t('files.favoritesEmptyDesc')}
              {:else if section === 'folders'}
                {isReadOnlyShared
                  ? t('files.emptyFolderReadOnly')
                  : t('files.emptyFolderDesc')}
              {:else}
                {t('files.emptySubtitle')}
              {/if}
            </p>
            {#if searchQuery.trim() || activeFilterCount > 0}
              <button
                type="button"
                onclick={() => { searchQuery = ''; resetAllFilters(); }}
                class="mt-2 inline-flex h-8 items-center rounded-md border border-border bg-card px-3 text-xs hover:bg-accent cursor-pointer"
              >
                {t('files.resetSearchFilters')}
              </button>
            {/if}
          </div>
        {:else if viewMode === 'grid'}
          <section class="grid grid-cols-1 gap-3.5 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4">
            {#each files as f (f.id)}
              <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
              <article
                animate:flip={{ duration: animateFileReorder && files.length <= 60 ? 250 : 0, easing: iosEase }}
                data-context-menu-trigger
                draggable={section !== 'trash'}
                ondragstart={() => (dragItem = { kind: 'file', id: f.id })}
                ondragend={() => { dragItem = null; dropTargetFolderId = null; }}
                oncontextmenu={(e) => openFileMenu(e, f.id)}
                onclick={(e) => {
                  if (selectionMode) {
                    e.preventDefault();
                    toggleSelect(f.id, e);
                  }
                }}
                onkeydown={(e) => {
                  if (selectionMode && (e.key === 'Enter' || e.key === ' ')) {
                    e.preventDefault();
                    toggleSelect(f.id);
                  }
                }}
                class={`group relative surface-panel transition-colors ${
                  selectedIds.has(f.id) ? '!border-foreground ring-1 ring-foreground/20' : 'hover:!border-foreground/25'
                } ${selectionMode ? 'cursor-pointer' : ''}`}
              >
                <div class="relative aspect-video overflow-hidden rounded-t-lg bg-muted">
                  <a
                    href={`/${f.id}`}
                    onclick={(e) => { if (selectionMode) e.preventDefault(); }}
                    class="flex h-full w-full items-center justify-center"
                  >
                    {#if f.thumb_url}
                      <img src={withManagedParam(f.thumb_url)} alt={f.original_name} loading="lazy" class="h-full w-full object-cover" />
                    {:else if f.kind === 'image'}
                      <img src={withManagedParam(f.raw_url)} alt={f.original_name} loading="lazy" class="h-full w-full object-cover" />
                    {:else if f.kind === 'video'}
                      <div class="flex flex-col items-center gap-1 text-muted-foreground">
                        <Film class="h-7 w-7" />
                        <span class="text-[11px] font-mono uppercase">{f.ext} {formatDuration(f.duration_ms)}</span>
                      </div>
                    {:else if f.kind === 'audio'}
                      <Music class="h-7 w-7 text-muted-foreground" />
                    {:else if f.kind === 'code' || f.kind === 'text' || f.is_note}
                      <div class="flex flex-col items-center gap-1 text-muted-foreground">
                        <FileCode2 class="h-7 w-7" />
                        <span class="text-[11px] font-mono">{f.language || f.ext}</span>
                      </div>
                    {:else if f.kind === 'archive'}
                      <FileArchive class="h-7 w-7 text-muted-foreground" />
                    {:else if f.kind === 'pdf'}
                      <FileText class="h-7 w-7 text-muted-foreground" />
                    {:else}
                      <FileIcon class="h-7 w-7 text-muted-foreground" />
                    {/if}
                  </a>

                  <!-- Select checkbox (always visible when selectionMode or selected) -->
                  <button
                    type="button"
                    onclick={(e) => { e.stopPropagation(); toggleSelect(f.id, e); }}
                    aria-label={t('files.selectFileAria')}
                    class={`absolute top-2 left-2 flex h-6 w-6 sm:h-5 sm:w-5 items-center justify-center rounded border text-[10px] transition-opacity cursor-pointer ${
                      selectedIds.has(f.id)
                        ? 'border-foreground bg-foreground text-background opacity-100'
                        : selectionMode
                          ? 'border-border bg-background/90 opacity-100'
                          : 'border-border bg-background/85 opacity-0 group-hover:opacity-100'
                    }`}
                  >
                    {#if selectedIds.has(f.id)}<Check class="h-3 w-3" />{/if}
                  </button>

                  <div class="absolute top-2 right-2 flex items-center gap-1">
                    {#if f.effective_private || f.visibility === 'private'}
                      <span class="rounded bg-background/85 p-1 text-foreground border border-border/60" title={t('common.private')}>
                        <Lock class="h-3 w-3" />
                      </span>
                    {/if}
                    {#if f.pinned}
                      <span class="rounded bg-background/85 p-1 text-foreground border border-border/60" title={t('time.pinned')}>
                        <Pin class="h-3 w-3" />
                      </span>
                    {/if}
                    <span class="rounded bg-background/85 px-1.5 py-0.5 text-[10px] font-mono uppercase text-foreground border border-border/60">
                      {f.storage_type === 'local' ? 'SSD' : 'OCI'}
                    </span>
                  </div>
                </div>

                <div class="p-3 space-y-2">
                  <div class="flex items-start justify-between gap-2">
                    <a
                      href={`/${f.id}`}
                      onclick={(e) => { if (selectionMode) e.preventDefault(); }}
                      class="truncate text-xs font-medium text-foreground hover:underline"
                      title={f.original_name}
                    >
                      {f.original_name}
                    </a>
                    <span class="shrink-0 text-[11px] font-mono text-muted-foreground">{formatBytes(f.size)}</span>
                  </div>

                  {#if f.tags && f.tags.length > 0}
                    <div class="flex flex-wrap gap-1">
                      {#each f.tags as t (t.id)}
                        <button
                          type="button"
                          onclick={(e) => { e.stopPropagation(); selectedTagId = selectedTagId === t.id ? '' : t.id; pageOffset = 0; loadFiles(); }}
                          class="inline-flex items-center gap-1 rounded border border-border bg-background px-1.5 py-0.5 text-[10px] text-muted-foreground hover:text-foreground cursor-pointer"
                        >
                          <span class={`h-1.5 w-1.5 rounded-full ${tagDotClass(t.color)}`}></span>
                          <span>{t.name}</span>
                        </button>
                      {/each}
                    </div>
                  {/if}

                  <div class="flex items-center justify-between text-[11px] text-muted-foreground">
                    <span class="inline-flex items-center gap-1 truncate">
                      <Clock class="h-3 w-3 shrink-0" />
                      {section === 'trash' && f.trash_purge_at ? t('files.purgesAt', { date: formatDate(f.trash_purge_at) }) : formatRetention(f.expires_at, f.pinned)}
                    </span>

                    <div class="relative flex items-center gap-0.5 shrink-0" role="presentation" onclick={(e) => e.stopPropagation()}>
                      {#if section === 'trash'}
                        <button
                          type="button"
                          onclick={() => restoreSingleFile(f)}
                          title={t('files.restoreFileTooltip')}
                          aria-label={t('files.restoreFileTooltip')}
                          class="rounded p-1.5 sm:p-1 hover:bg-accent hover:text-foreground cursor-pointer"
                        >
                          <RotateCcw class="h-3.5 w-3.5" />
                        </button>
                        <button
                          type="button"
                          onclick={() => { deleteTarget = f; deletePermanent = true; }}
                          title={t('common.deletePermanent')}
                          aria-label={t('common.deletePermanent')}
                          class="rounded p-1.5 sm:p-1 hover:bg-destructive/10 hover:text-destructive cursor-pointer"
                        >
                          <Trash2 class="h-3.5 w-3.5" />
                        </button>
                      {:else}
                        <button
                          type="button"
                          onclick={() => toggleFavorite(f)}
                          title={f.favorite ? t('files.removeFavorite') : t('files.addFavorite')}
                          aria-label={f.favorite ? t('files.removeFavorite') : t('files.addFavorite')}
                          class={`rounded p-1.5 sm:p-1 hover:bg-accent cursor-pointer ${f.favorite ? 'text-amber-500' : 'hover:text-foreground'}`}
                        >
                          <Star class="h-3.5 w-3.5" fill={f.favorite ? 'currentColor' : 'none'} />
                        </button>
                        <button
                          type="button"
                          onclick={() => copy(f.url, t('files.directLinkCopied'))}
                          title={t('files.copyDirectLink')}
                          aria-label={t('files.copyDirectLink')}
                          class="rounded p-1.5 sm:p-1 hover:bg-accent hover:text-foreground cursor-pointer"
                        >
                          <Copy class="h-3.5 w-3.5" />
                        </button>
                        <button
                          type="button"
                          onclick={(e) => openFileMenu(e, f.id)}
                          title={t('files.moreActions')}
                          aria-label={t('files.moreActions')}
                          class="rounded p-1.5 sm:p-1 hover:bg-accent hover:text-foreground cursor-pointer"
                        >
                          <MoreHorizontal class="h-3.5 w-3.5" />
                        </button>
                      {/if}
                    </div>
                  </div>
                </div>
              </article>
            {/each}
          </section>
        {:else}
          <section class="overflow-x-auto surface-panel">
            <table class="w-full text-left text-xs">
              <thead class="border-b border-border bg-muted/40 text-muted-foreground">
                <tr>
                  <th class="w-8 px-3 py-2.5"></th>
                  <th class="px-3 py-2.5 font-medium">{t('files.colFile')}</th>
                  <th class="px-3 py-2.5 font-medium">{t('common.size')}</th>
                  <th class="hidden sm:table-cell px-3 py-2.5 font-medium">{t('files.colStorage')}</th>
                  <th class="hidden md:table-cell px-3 py-2.5 font-medium">{t('files.colUploaded')}</th>
                  <th class="hidden sm:table-cell px-3 py-2.5 font-medium">{t('files.colRetention')}</th>
                  <th class="px-3 py-2.5 text-right font-medium">{t('common.actions')}</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-border">
                {#each files as f (f.id)}
                  <tr
                    animate:flip={{ duration: animateFileReorder && files.length <= 60 ? 250 : 0, easing: iosEase }}
                    data-context-menu-trigger
                    oncontextmenu={(e) => openFileMenu(e, f.id)}
                    class={`transition-colors hover:bg-muted/30 ${selectedIds.has(f.id) ? 'bg-accent/50' : ''}`}
                  >
                    <td class="px-3 py-2.5">
                      <input type="checkbox" checked={selectedIds.has(f.id)} onchange={() => toggleSelect(f.id)} class="accent-foreground cursor-pointer" />
                    </td>
                    <td class="px-3 py-2.5">
                      <a href={`/${f.id}`} class="flex items-center gap-2.5 min-w-0">
                        <div class="flex h-8 w-8 shrink-0 items-center justify-center overflow-hidden rounded border border-border bg-muted">
                          {#if f.thumb_url}
                            <img src={withManagedParam(f.thumb_url)} alt="" loading="lazy" class="h-full w-full object-cover" />
                          {:else if f.kind === 'image'}
                            <img src={withManagedParam(f.raw_url)} alt="" loading="lazy" class="h-full w-full object-cover" />
                          {:else if f.kind === 'video'}
                            <Film class="h-4 w-4 text-muted-foreground" />
                          {:else if f.kind === 'code' || f.is_note}
                            <FileCode2 class="h-4 w-4 text-muted-foreground" />
                          {:else}
                            <FileIcon class="h-4 w-4 text-muted-foreground" />
                          {/if}
                        </div>
                        <div class="min-w-0">
                          <div class="flex items-center gap-1.5">
                            {#if f.effective_private || f.visibility === 'private'}<Lock class="h-3 w-3 text-muted-foreground shrink-0" />{/if}
                            {#if f.pinned}<Pin class="h-3 w-3 text-muted-foreground shrink-0" />{/if}
                            <span class="truncate max-w-[140px] sm:max-w-xs font-medium text-foreground">{f.original_name}</span>
                          </div>
                          <div class="font-mono text-[11px] text-muted-foreground">{f.id}.{f.ext}</div>
                        </div>
                      </a>
                    </td>
                    <td class="px-3 py-2.5 font-mono text-muted-foreground whitespace-nowrap">{formatBytes(f.size)}</td>
                    <td class="hidden sm:table-cell px-3 py-2.5 whitespace-nowrap">
                      <span class="inline-flex items-center gap-1 rounded border border-border bg-muted/60 px-1.5 py-0.5 text-[11px] font-mono">
                        {#if f.storage_type === 'local'}<HardDrive class="h-3 w-3" /> SSD{:else}<Cloud class="h-3 w-3" /> OCI{/if}
                      </span>
                    </td>
                    <td class="hidden md:table-cell px-3 py-2.5 text-muted-foreground whitespace-nowrap">{formatDate(f.uploaded_at)}</td>
                    <td class="hidden sm:table-cell px-3 py-2.5 text-muted-foreground whitespace-nowrap">{formatRetention(f.expires_at, f.pinned)}</td>
                    <td class="px-3 py-2.5 text-right whitespace-nowrap">
                      <div class="inline-flex items-center gap-0.5">
                        {#if section === 'trash'}
                          <button type="button" onclick={() => restoreSingleFile(f)} title={t('common.restore')} aria-label={t('common.restore')} class="rounded p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"><RotateCcw class="h-3.5 w-3.5" /></button>
                          <button type="button" onclick={() => { deleteTarget = f; deletePermanent = true; }} title={t('common.deletePermanent')} aria-label={t('common.deletePermanent')} class="rounded p-1.5 text-muted-foreground hover:bg-destructive/10 hover:text-destructive cursor-pointer"><Trash2 class="h-3.5 w-3.5" /></button>
                        {:else}
                          <button type="button" onclick={() => toggleFavorite(f)} title={f.favorite ? t('files.removeFavorite') : t('files.addFavorite')} aria-label={f.favorite ? t('files.removeFavorite') : t('files.addFavorite')} class={`rounded p-1.5 hover:bg-accent cursor-pointer ${f.favorite ? 'text-amber-500' : 'text-muted-foreground hover:text-foreground'}`}><Star class="h-3.5 w-3.5" fill={f.favorite ? 'currentColor' : 'none'} /></button>
                          <button type="button" onclick={() => copy(f.url, t('files.directLinkCopied'))} title={t('files.copyDirectLink')} aria-label={t('files.copyDirectLink')} class="rounded p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"><Copy class="h-3.5 w-3.5" /></button>
                          <button type="button" onclick={(e) => openFileMenu(e, f.id)} title={t('files.moreActions')} aria-label={t('files.moreActions')} class="rounded p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"><MoreHorizontal class="h-3.5 w-3.5" /></button>
                        {/if}
                      </div>
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </section>
        {/if}

        <!-- Backend Pagination -->
        {#if total > PAGE_SIZE}
          <nav class="flex items-center justify-between text-xs text-muted-foreground pt-1">
            <span class="font-mono text-[11px]">
              {t('files.pageInfo', { from: pageOffset + 1, to: Math.min(pageOffset + PAGE_SIZE, total), total })}
            </span>
            <div class="inline-flex items-center gap-1.5">
              <button
                type="button"
                disabled={pageOffset === 0}
                onclick={() => { pageOffset = Math.max(0, pageOffset - PAGE_SIZE); loadFiles(); }}
                class="inline-flex h-7 items-center gap-1 rounded border border-border bg-card px-2.5 hover:bg-accent hover:text-foreground disabled:opacity-40 cursor-pointer"
              >
                <ChevronLeft class="h-3.5 w-3.5" /> {t('files.prevPage')}
              </button>
              <button
                type="button"
                disabled={pageOffset + PAGE_SIZE >= total}
                onclick={() => { pageOffset += PAGE_SIZE; loadFiles(); }}
                class="inline-flex h-7 items-center gap-1 rounded border border-border bg-card px-2.5 hover:bg-accent hover:text-foreground disabled:opacity-40 cursor-pointer"
              >
                {t('files.nextPage')} <ChevronRight class="h-3.5 w-3.5" />
              </button>
            </div>
          </nav>
        {/if}
          </div>
          </div>
        </div>
      </div>
    </main>
    <Footer />

    <!-- Mobile One-Handed Bottom Navigation -->
    <nav
      aria-label={t('files.mobileNavAria')}
      class="fixed bottom-0 inset-x-0 z-20 flex sm:hidden items-center justify-around glass-header mobile-bottom-nav text-[11px]"
    >
      <button
        type="button"
        onclick={() => switchTab('files')}
        class={`flex flex-1 flex-col items-center gap-0.5 rounded-md py-1 transition-colors cursor-pointer ${
          activeTab === 'files' ? 'text-foreground font-medium' : 'text-muted-foreground'
        }`}
      >
        <FileIcon class="h-4 w-4" />
        <span>{t('nav.files')}</span>
      </button>
      <button
        type="button"
        onclick={() => switchTab('analytics')}
        class={`flex flex-1 flex-col items-center gap-0.5 rounded-md py-1 transition-colors cursor-pointer ${
          activeTab === 'analytics' ? 'text-foreground font-medium' : 'text-muted-foreground'
        }`}
      >
        <BarChart3 class="h-4 w-4" />
        <span>{t('nav.analytics')}</span>
      </button>
      <button
        type="button"
        onclick={() => switchTab('settings')}
        class={`flex flex-1 flex-col items-center gap-0.5 rounded-md py-1 transition-colors cursor-pointer ${
          activeTab === 'settings' ? 'text-foreground font-medium' : 'text-muted-foreground'
        }`}
      >
        <SettingsIcon class="h-4 w-4" />
        <span>{t('nav.settings')}</span>
      </button>
    </nav>
  </div>
{/if}

<svelte:window onresize={() => { if (anchoredFileMenu) menuFileId = null; }} />

{#if menuFileId}
  {@const mf = files.find((x) => x.id === menuFileId)}
  {#if mf}
    <div
      role="presentation"
      onclick={() => (menuFileId = null)}
      oncontextmenu={(e) => {
        e.preventDefault();
        const overlay = e.currentTarget as HTMLElement;
        const oldVisibility = overlay.style.visibility;
        overlay.style.visibility = 'hidden';
        const target = document.elementFromPoint(e.clientX, e.clientY)?.closest<HTMLElement>('[data-context-menu-trigger]');
        overlay.style.visibility = oldVisibility;
        target?.dispatchEvent(new MouseEvent('contextmenu', {
          bubbles: true,
          cancelable: true,
          clientX: e.clientX,
          clientY: e.clientY,
        }));
      }}
      onkeydown={(e) => e.key === 'Escape' && (menuFileId = null)}
      class={`fixed inset-0 z-50 ${anchoredFileMenu ? '' : 'flex items-end sm:items-center justify-center bg-black/45 p-0 sm:p-4 backdrop-blur-md'}`}
    >
      <div
        role="menu"
        tabindex="-1"
        bind:this={fileMenu}
        onclick={(e) => e.stopPropagation()}
        onkeydown={(e) => e.key === 'Escape' && (menuFileId = null)}
        class={`overflow-y-auto border-border text-xs text-foreground ${anchoredFileMenu
          ? 'fixed w-max min-w-48 max-w-[calc(100vw-16px)] max-h-[calc(100dvh-16px)] rounded-lg border bg-card/95 backdrop-blur-md p-1 shadow-lg [&>button]:gap-2 [&>button]:px-2.5 [&>button]:py-1.5 [&>button]:whitespace-nowrap [&>button]:text-left [&>button>svg]:shrink-0'
          : 'w-full sm:max-w-xs max-h-[85dvh] rounded-t-xl sm:rounded-xl border-t sm:border bg-card p-2 safe-bottom'}`}
      >
        {#if !anchoredFileMenu}
          <div class="mb-1 flex items-center justify-between gap-2 border-b border-border px-2.5 py-2">
            <div class="min-w-0">
              <p class="truncate font-medium text-foreground">{mf.original_name}</p>
              <p class="font-mono text-[10px] text-muted-foreground">{formatBytes(mf.size)} &middot; {mf.storage_type === 'local' ? 'SSD' : 'OCI'}</p>
            </div>
            <button type="button" onclick={() => (menuFileId = null)} aria-label={t('common.close')} class="rounded p-1 text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">
              <X class="h-4 w-4" />
            </button>
          </div>
        {/if}

        {#if isOwnedFile}
          <button type="button" onclick={() => { openShareModal({ type: 'file', id: mf.id, name: mf.original_name, visibility: mf.visibility, effectivePrivate: mf.effective_private, directUrl: mf.url }); menuFileId = null; }} class="flex w-full items-center gap-2.5 rounded-md px-2.5 py-2.5 sm:py-2 hover:bg-accent cursor-pointer">
            <Share2 class="h-4 w-4 sm:h-3.5 sm:w-3.5 text-muted-foreground" /> {t('files.shareAccess')}
          </button>
        {/if}
        <button type="button" onclick={() => { copy(mf.url, t('files.directLinkCopied')); menuFileId = null; }} class="flex w-full items-center gap-2.5 rounded-md px-2.5 py-2.5 sm:py-2 hover:bg-accent cursor-pointer">
          <Copy class="h-4 w-4 sm:h-3.5 sm:w-3.5 text-muted-foreground" /> {t('files.copyDirectLink')}
        </button>
        <button type="button" onclick={() => { copy(mf.view_url, t('files.viewerLinkCopied')); menuFileId = null; }} class="flex w-full items-center gap-2.5 rounded-md px-2.5 py-2.5 sm:py-2 hover:bg-accent cursor-pointer">
          <ExternalLink class="h-4 w-4 sm:h-3.5 sm:w-3.5 text-muted-foreground" /> {t('files.copyViewerLink')}
        </button>
        <button type="button" onclick={() => { qrFileTarget = { url: mf.view_url || mf.url, title: mf.original_name }; menuFileId = null; }} class="flex w-full items-center gap-2.5 rounded-md px-2.5 py-2.5 sm:py-2 hover:bg-accent cursor-pointer">
          <QrCode class="h-4 w-4 sm:h-3.5 sm:w-3.5 text-muted-foreground" /> {t('qr.show')}
        </button>
        {#if mf.kind === 'image' && mf.mime_type !== 'image/svg+xml'}
          <button type="button" onclick={() => { copyImageFile(mf); menuFileId = null; }} class="flex w-full items-center gap-2.5 rounded-md px-2.5 py-2.5 sm:py-2 hover:bg-accent cursor-pointer">
            <ImageIcon class="h-4 w-4 sm:h-3.5 sm:w-3.5 text-muted-foreground" /> {t('files.copyImage')}
          </button>
        {/if}
        <button type="button" onclick={() => { copy(formatMarkdownLink(mf.original_name, mf.kind === 'image' ? mf.url : mf.view_url, mf.kind === 'image'), t('files.markdownCopied')); menuFileId = null; }} class="flex w-full items-center gap-2.5 rounded-md px-2.5 py-2.5 sm:py-2 hover:bg-accent cursor-pointer">
          <FileCode2 class="h-4 w-4 sm:h-3.5 sm:w-3.5 text-muted-foreground" /> {t('files.copyMarkdown')}
        </button>
        {#if !isReadOnlyShared}
          <button type="button" onclick={() => { renameTarget = mf; renameValue = mf.original_name; menuFileId = null; }} class="flex w-full items-center gap-2.5 rounded-md px-2.5 py-2.5 sm:py-2 hover:bg-accent cursor-pointer">
            <Pencil class="h-4 w-4 sm:h-3.5 sm:w-3.5 text-muted-foreground" /> {t('common.rename')}
          </button>
          {#if isOwnedFile}
            <button type="button" onclick={() => { toggleFavorite(mf); menuFileId = null; }} class="flex w-full items-center gap-2.5 rounded-md px-2.5 py-2.5 sm:py-2 hover:bg-accent cursor-pointer">
              <Star class="h-4 w-4 sm:h-3.5 sm:w-3.5 text-muted-foreground" /> {mf.favorite ? t('files.removeFavorite') : t('files.addFavorite')}
            </button>
            <button type="button" onclick={() => { openTagEditor(mf); menuFileId = null; }} class="flex w-full items-center gap-2.5 rounded-md px-2.5 py-2.5 sm:py-2 hover:bg-accent cursor-pointer">
              <Tag class="h-4 w-4 sm:h-3.5 sm:w-3.5 text-muted-foreground" /> {t('files.editTags')}
            </button>
            <button type="button" onclick={() => { moveModalFiles = [mf.id]; moveTargetFolderId = mf.folder_id || ''; menuFileId = null; }} class="flex w-full items-center gap-2.5 rounded-md px-2.5 py-2.5 sm:py-2 hover:bg-accent cursor-pointer">
              <FolderInput class="h-4 w-4 sm:h-3.5 sm:w-3.5 text-muted-foreground" /> {t('files.moveToFolder')}
            </button>
          {/if}
          <button type="button" onclick={() => { togglePin(mf); menuFileId = null; }} class="flex w-full items-center gap-2.5 rounded-md px-2.5 py-2.5 sm:py-2 hover:bg-accent cursor-pointer">
            {#if mf.pinned}<PinOff class="h-4 w-4 sm:h-3.5 sm:w-3.5 text-muted-foreground" /> {t('files.unpinFile')}{:else}<Pin class="h-4 w-4 sm:h-3.5 sm:w-3.5 text-muted-foreground" /> {t('files.pinFile')}{/if}
          </button>
          <button type="button" onclick={() => { retentionTarget = mf; retentionChoice = '30'; menuFileId = null; }} class="flex w-full items-center gap-2.5 rounded-md px-2.5 py-2.5 sm:py-2 hover:bg-accent cursor-pointer">
            <Clock class="h-4 w-4 sm:h-3.5 sm:w-3.5 text-muted-foreground" /> {t('dialog.setRetentionTitle')}
          </button>
          {#if isOwnedFile && stats?.storage.oci_enabled}
            <button type="button" onclick={() => { moveStorage(mf); menuFileId = null; }} class="flex w-full items-center gap-2.5 rounded-md px-2.5 py-2.5 sm:py-2 hover:bg-accent cursor-pointer">
              <ArrowLeftRight class="h-4 w-4 sm:h-3.5 sm:w-3.5 text-muted-foreground" /> {mf.storage_type === 'local' ? t('files.moveToOci') : t('files.moveToSsd')}
            </button>
          {/if}
          {#if isOwnedFile || stats?.storage.trash_enabled !== false}
            <div class="my-1 border-t border-border"></div>
            <button type="button" onclick={() => { deleteTarget = mf; deletePermanent = isOwnedFile && stats?.storage.trash_enabled === false; menuFileId = null; }} class="flex w-full items-center gap-2.5 rounded-md px-2.5 py-2.5 sm:py-2 text-destructive hover:bg-destructive/10 cursor-pointer">
              <Trash2 class="h-4 w-4 sm:h-3.5 sm:w-3.5" /> {isOwnedFile && stats?.storage.trash_enabled === false ? t('common.deletePermanent') : t('files.moveToTrash')}
            </button>
          {/if}
        {/if}
      </div>
    </div>
  {/if}
{/if}

<!-- Share & Privacy Modal (lazy-loaded) -->
{#if shareTarget && ShareModalComp}
  <ShareModalComp
    targetType={shareTarget.type}
    targetId={shareTarget.id}
    targetName={shareTarget.name}
    visibility={shareTarget.visibility}
    effectivePrivate={shareTarget.effectivePrivate}
    directUrl={shareTarget.directUrl}
    multiUserEnabled={multiUser.enabled}
    onVisibilityChanged={(next) => {
      if (shareTarget) shareTarget = { ...shareTarget, visibility: next };
      loadAll();
    }}
    onClose={() => (shareTarget = null)}
    onToast={showToast}
  />
{/if}

<!-- New Note / Markdown Editor Modal -->
{#if noteOpen}
  <NoteEditorModal
    initialTitle={noteInitTitle}
    initialContent={noteInitContent}
    initialLanguage={noteInitLang}
    onClose={() => {
      noteOpen = false;
      noteInitTitle = '';
      noteInitContent = '';
      noteInitLang = 'markdown';
    }}
    onCreated={handleNoteCreated}
    onToast={showToast}
  />
{/if}

<!-- Rename Modal -->
{#if renameTarget}
  <div transition:fade={{ duration: 175 }} class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-md">
    <div class="w-full max-w-sm rounded-xl border border-border bg-card p-5 shadow-lg space-y-3">
      <h2 class="text-sm font-semibold">{t('dialog.renameFileTitle')}</h2>
      <form onsubmit={saveRename} class="space-y-3">
        <input
          type="text"
          bind:value={renameValue}
          required
          class="h-8 w-full rounded-md border border-border bg-background px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
        />
        <div class="flex justify-end gap-2 text-xs">
          <button type="button" onclick={() => (renameTarget = null)} class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">{t('common.cancel')}</button>
          <button type="submit" class="h-8 rounded-md bg-foreground px-3 font-medium text-background cursor-pointer">{t('common.save')}</button>
        </div>
      </form>
    </div>
  </div>
{/if}

<!-- Retention Modal -->
{#if retentionTarget}
  <div transition:fade={{ duration: 175 }} class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-md">
    <div class="w-full max-w-sm rounded-xl border border-border bg-card p-5 shadow-lg space-y-3">
      <h2 class="text-sm font-semibold">{t('dialog.setRetentionTitle')}</h2>
      <form onsubmit={saveRetention} class="space-y-3 text-xs">
        <select bind:value={retentionChoice} class="h-8 w-full rounded-md border border-border bg-background px-2.5">
          <option value="1">{t('time.hours24')}</option>
          <option value="7">{t('time.days7')}</option>
          <option value="30">{t('time.days30')}</option>
          <option value="90">{t('time.days90')}</option>
          <option value="0">{t('dialog.neverDelete')}</option>
          <option value="custom">{t('dialog.customDate')}</option>
        </select>
        {#if retentionChoice === 'custom'}
          <input type="datetime-local" bind:value={customExpiryDate} required class="h-8 w-full rounded-md border border-border bg-background px-2.5" />
        {/if}
        <div class="flex justify-end gap-2">
          <button type="button" onclick={() => (retentionTarget = null)} class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">{t('common.cancel')}</button>
          <button type="submit" class="h-8 rounded-md bg-foreground px-3 font-medium text-background cursor-pointer">{t('common.apply')}</button>
        </div>
      </form>
    </div>
  </div>
{/if}

<!-- Delete Confirmation Modal -->
{#if deleteTarget || bulkDeleteOpen}
  {@const isPerm = deletePermanent || section === 'trash' || stats?.storage.trash_enabled === false}
  <div transition:fade={{ duration: 175 }} class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-md">
    <div class="w-full max-w-sm rounded-xl border border-border bg-card p-5 shadow-lg">
      <h2 class="text-sm font-semibold">
        {#if bulkDeleteOpen}
          {isPerm ? t('dialog.deleteBulkPerm', { count: selectedIds.size }) : t('dialog.deleteBulkTrash', { count: selectedIds.size })}
        {:else}
          {isPerm ? t('dialog.deleteSinglePerm') : t('dialog.deleteSingleTrash')}
        {/if}
        {#if managedUser} (@{managedUser.username}){/if}
      </h2>
      <p class="mt-2 text-xs text-muted-foreground">
        {isPerm ? t('dialog.deletePermDesc') : t('dialog.deleteTrashDesc')}
      </p>
      <div class="mt-5 flex justify-end gap-2 text-xs">
        <button type="button" onclick={() => { deleteTarget = null; bulkDeleteOpen = false; deletePermanent = false; }} disabled={deleting} class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">{t('common.cancel')}</button>
        <button type="button" onclick={() => (bulkDeleteOpen ? runBulk(isPerm ? 'permanent_delete' : 'delete') : confirmDelete())} disabled={deleting} class="h-8 rounded-md bg-destructive px-3 font-medium text-white hover:opacity-90 disabled:opacity-50 cursor-pointer">
          {deleting ? t('dialog.working') : isPerm ? t('common.deletePermanent') : t('files.moveToTrash')}
        </button>
      </div>
    </div>
  </div>
{/if}

<!-- New Folder Modal -->
{#if newFolderOpen}
  <div transition:fade={{ duration: 175 }} class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-md">
    <div class="w-full max-w-sm rounded-xl border border-border bg-card p-5 shadow-lg space-y-3">
      <h2 class="text-sm font-semibold">{t('dialog.newFolderTitle')}</h2>
      <form onsubmit={createNewFolder} class="space-y-3">
        <input type="text" bind:value={newFolderName} placeholder={t('dialog.folderNamePlaceholder')} required class="h-8 w-full rounded-md border border-border bg-background px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground" />
        <div class="flex justify-end gap-2 text-xs">
          <button type="button" onclick={() => (newFolderOpen = false)} class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">{t('common.cancel')}</button>
          <button type="submit" class="h-8 rounded-md bg-foreground px-3 font-medium text-background cursor-pointer">{t('common.create')}</button>
        </div>
      </form>
    </div>
  </div>
{/if}

<!-- Rename Folder Modal -->
{#if renameFolderTarget}
  <div transition:fade={{ duration: 175 }} class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-md">
    <div class="w-full max-w-sm rounded-xl border border-border bg-card p-5 shadow-lg space-y-3">
      <h2 class="text-sm font-semibold">{t('dialog.renameFolderTitle')}</h2>
      <form onsubmit={saveFolderRename} class="space-y-3">
        <input type="text" bind:value={renameFolderValue} required class="h-8 w-full rounded-md border border-border bg-background px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground" />
        <div class="flex justify-end gap-2 text-xs">
          <button type="button" onclick={() => (renameFolderTarget = null)} class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">{t('common.cancel')}</button>
          <button type="submit" class="h-8 rounded-md bg-foreground px-3 font-medium text-background cursor-pointer">{t('common.save')}</button>
        </div>
      </form>
    </div>
  </div>
{/if}

<!-- Move Folder Modal (touch-friendly folder reorganization) -->
{#if moveFolderTarget}
  <div transition:fade={{ duration: 175 }} class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-md">
    <div class="w-full max-w-sm max-h-[90dvh] overflow-y-auto rounded-xl border border-border bg-card p-5 shadow-lg space-y-3">
      <h2 class="text-sm font-semibold truncate">{t('dialog.moveFolderTitle')} &middot; {moveFolderTarget.name}</h2>
      <form onsubmit={confirmMoveFolder} class="space-y-3 text-xs">
        <select bind:value={moveTargetFolderId} class="h-9 sm:h-8 w-full rounded-md border border-border bg-background px-2.5">
          <option value="">{t('dialog.rootTopLevel')}</option>
          {#each allFolders.filter((fl) => fl.id !== moveFolderTarget?.id) as fl (fl.id)}
            <option value={fl.id}>{fl.name}</option>
          {/each}
        </select>
        <div class="flex justify-end gap-2">
          <button type="button" onclick={() => (moveFolderTarget = null)} class="h-9 sm:h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">{t('common.cancel')}</button>
          <button type="submit" class="h-9 sm:h-8 rounded-md bg-foreground px-3 font-medium text-background cursor-pointer">{t('common.move')}</button>
        </div>
      </form>
    </div>
  </div>
{/if}

<!-- Move Files to Folder Modal -->
{#if moveModalFiles}
  <div transition:fade={{ duration: 175 }} class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-md">
    <div class="w-full max-w-sm max-h-[90dvh] overflow-y-auto rounded-xl border border-border bg-card p-5 shadow-lg space-y-3">
      <h2 class="text-sm font-semibold">{t('dialog.moveFilesCount', { count: moveModalFiles.length })}</h2>
      <form onsubmit={confirmMoveFiles} class="space-y-3 text-xs">
        <select bind:value={moveTargetFolderId} class="h-9 sm:h-8 w-full rounded-md border border-border bg-background px-2.5">
          <option value="">{t('dialog.rootNoFolder')}</option>
          {#each allFolders as fl (fl.id)}
            <option value={fl.id}>{fl.name}</option>
          {/each}
        </select>
        <div class="flex justify-end gap-2">
          <button type="button" onclick={() => (moveModalFiles = null)} class="h-9 sm:h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">{t('common.cancel')}</button>
          <button type="submit" class="h-9 sm:h-8 rounded-md bg-foreground px-3 font-medium text-background cursor-pointer">{t('common.move')}</button>
        </div>
      </form>
    </div>
  </div>
{/if}

<!-- Edit File Tags Modal (with autocomplete & quick create) -->
{#if tagEditorFile}
  {@const filteredTags = tags.filter((t) => !tagInput.trim() || t.name.toLowerCase().includes(tagInput.trim().toLowerCase()))}
  <div transition:fade={{ duration: 175 }} class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-md">
    <div class="w-full max-w-sm rounded-xl border border-border bg-card p-5 shadow-lg space-y-3 text-xs">
      <h2 class="text-sm font-semibold truncate">{t('files.manageTags')} &middot; {tagEditorFile.original_name}</h2>
      <div class="flex gap-1.5">
        <input
          type="text"
          bind:value={tagInput}
          placeholder={t('dialog.filterOrCreateTag')}
          class="h-8 flex-1 rounded-md border border-border bg-background px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
        />
        {#if tagInput.trim() && !tags.some((t) => t.name.toLowerCase() === tagInput.trim().toLowerCase())}
          <button type="button" onclick={() => createTagQuick(tagInput)} class="h-8 rounded-md border border-border px-2.5 hover:bg-accent cursor-pointer">
            {t('dialog.createTagBtn')}
          </button>
        {/if}
      </div>
      <div class="max-h-48 overflow-y-auto divide-y divide-border rounded-md border border-border">
        {#if filteredTags.length === 0}
          <p class="p-3 text-muted-foreground">{t('dialog.noMatchingTags')}</p>
        {:else}
          {#each filteredTags as tg (tg.id)}
            <label class="flex items-center justify-between px-3 py-2 hover:bg-muted/40 cursor-pointer">
              <span class="inline-flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={tagEditorSelected.has(tg.id)}
                  onchange={() => {
                    const next = new Set(tagEditorSelected);
                    if (next.has(tg.id)) next.delete(tg.id);
                    else next.add(tg.id);
                    tagEditorSelected = next;
                  }}
                  class="accent-foreground"
                />
                <span class={`h-2 w-2 rounded-full ${tagDotClass(tg.color)}`}></span>
                <span>{tg.name}</span>
              </span>
              <span class="font-mono text-[10px] text-muted-foreground">{tg.file_count ?? 0}</span>
            </label>
          {/each}
        {/if}
      </div>
      <div class="flex items-center justify-between gap-2">
        {#if tagInput.trim() && !tags.some((t) => t.name.toLowerCase() === tagInput.trim().toLowerCase())}
          <span class="text-[11px] text-muted-foreground">{t('dialog.clickCreateTag', { name: tagInput.trim() })}</span>
        {:else}
          <span></span>
        {/if}
        <div class="flex gap-2">
          <button type="button" onclick={() => (tagEditorFile = null)} class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">{t('common.cancel')}</button>
          <button type="button" onclick={saveFileTags} disabled={!tagEditorDirty} class="h-8 rounded-md bg-foreground px-3 font-medium text-background disabled:opacity-40 cursor-pointer">{t('common.save')}</button>
        </div>
      </div>
    </div>
  </div>
{/if}

<!-- Tag Manager Modal -->
{#if tagManagerOpen}
  <div transition:fade={{ duration: 175 }} class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-md">
    <div class="w-full max-w-md rounded-xl border border-border bg-card p-5 shadow-lg space-y-3 text-xs">
      <div class="flex items-center justify-between">
        <h2 class="text-sm font-semibold">{t('dialog.manageTagsTitle')}</h2>
        <button type="button" onclick={() => (tagManagerOpen = false)} aria-label={t('common.close')} class="rounded p-1 hover:bg-accent cursor-pointer"><X class="h-4 w-4" /></button>
      </div>
      <form onsubmit={(e) => { e.preventDefault(); createTagQuick(newTagName, newTagColor); }} class="flex flex-wrap items-center gap-1.5">
        <input type="text" bind:value={newTagName} placeholder={t('dialog.newTagPlaceholder')} required class="h-8 flex-1 min-w-[140px] rounded-md border border-border bg-background px-2.5 text-xs" />
        <select bind:value={newTagColor} class="h-8 rounded-md border border-border bg-background px-2 text-xs">
          {#each TAG_COLORS as c}
            <option value={c}>{c || t('dialog.neutralColor')}</option>
          {/each}
        </select>
        <button type="submit" class="h-8 rounded-md bg-foreground px-3 font-medium text-background cursor-pointer">{t('common.add')}</button>
      </form>
      <div class="max-h-56 overflow-y-auto divide-y divide-border rounded-md border border-border">
        {#if tags.length === 0}
          <p class="p-3 text-muted-foreground">{t('dialog.noTags')}</p>
        {:else}
          {#each tags as t (t.id)}
            <div class="flex items-center justify-between px-3 py-2">
              <span class="inline-flex items-center gap-2">
                <span class={`h-2 w-2 rounded-full ${tagDotClass(t.color)}`}></span>
                <span class="font-medium">{t.name}</span>
                <span class="font-mono text-[10px] text-muted-foreground">({t.file_count ?? 0})</span>
              </span>
              <button type="button" onclick={() => removeTagGlobal(t.id)} class="rounded p-1 text-muted-foreground hover:bg-destructive/10 hover:text-destructive cursor-pointer">
                <Trash2 class="h-3.5 w-3.5" />
              </button>
            </div>
          {/each}
        {/if}
      </div>
    </div>
  </div>
{/if}

<!-- Permanent Folder Delete Confirmation Modal (F-01) -->
{#if deleteFolderTarget}
  <div transition:fade={{ duration: 175 }} class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-md">
    <div
      role="dialog"
      aria-modal="true"
      aria-labelledby="delete-folder-modal-title"
      class="w-full max-w-sm rounded-xl border border-border bg-card p-5 shadow-lg"
    >
      <h2 id="delete-folder-modal-title" class="text-sm font-semibold">{t('dialog.deleteFolderTitle')}</h2>
      <p class="mt-2 text-xs text-muted-foreground">
        {#if deleteFolderTarget.file_count > 0 || deleteFolderTarget.subfolder_count > 0}
          {t('dialog.deleteFolderBodyWithCounts', {
            name: deleteFolderTarget.name,
            counts: deleteFolderTarget.subfolder_count > 0
              ? `${tp('plural.file', deleteFolderTarget.file_count)}, ${tp('plural.subfolder', deleteFolderTarget.subfolder_count)}`
              : tp('plural.file', deleteFolderTarget.file_count),
          })}
        {:else}
          {t('dialog.deleteFolderBody', { name: deleteFolderTarget.name })}
        {/if}
      </p>
      <div class="mt-5 flex justify-end gap-2 text-xs">
        <button
          type="button"
          onclick={() => (deleteFolderTarget = null)}
          disabled={deletingFolder}
          class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer disabled:opacity-50"
        >
          {t('common.cancel')}
        </button>
        <button
          type="button"
          onclick={confirmPermanentDeleteFolder}
          disabled={deletingFolder}
          class="h-8 rounded-md bg-destructive px-3 font-medium text-white hover:opacity-90 cursor-pointer disabled:opacity-50"
        >
          {deletingFolder ? t('common.deleting') : t('common.deletePermanent')}
        </button>
      </div>
    </div>
  </div>
{/if}

<!-- Empty Trash Confirmation Modal -->
{#if emptyTrashOpen}
  <div transition:fade={{ duration: 175 }} class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-md">
    <div class="w-full max-w-sm rounded-xl border border-border bg-card p-5 shadow-lg">
      <h2 class="text-sm font-semibold">{t('dialog.emptyTrashTitle')}</h2>
      <p class="mt-2 text-xs text-muted-foreground">
        {t('dialog.emptyTrashBody', { size: formatBytes(stats?.storage.trash_bytes || 0) })}
      </p>
      <div class="mt-5 flex justify-end gap-2 text-xs">
        <button type="button" onclick={() => (emptyTrashOpen = false)} class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">{t('common.cancel')}</button>
        <button type="button" onclick={confirmEmptyTrash} class="h-8 rounded-md bg-destructive px-3 font-medium text-white hover:opacity-90 cursor-pointer">{t('files.emptyTrash')}</button>
      </div>
    </div>
  </div>
{/if}

<!-- Command Palette (Cmd+K / Ctrl+K) -->
{#if authenticated}
  <CommandPalette
    open={paletteOpen}
    canUpload={!managedUser && section !== 'trash' && !isReadOnlyShared}
    managedUserId={managedUser?.id || ''}
    folders={allFolders}
    {tags}
    onClose={() => (paletteOpen = false)}
    onNavigateTab={(tab) => switchTab(tab)}
    onSelectSection={(sec) => switchSection(sec)}
    onOpenFolder={(id) => openFolder(id)}
    onSelectTag={(id) => selectSidebarTag(id)}
    onUpload={() => {
      if (activeTab === 'files' && fileInputEl) {
        fileInputEl.click();
      } else {
        switchTab('files').then(() => fileInputEl?.click());
      }
    }}
    onUploadUrl={() => {
      switchTab('files');
      urlUploadOpen = true;
    }}
    onNewNote={() => {
      switchTab('files');
      noteOpen = true;
    }}
    onNewFolder={() => {
      switchTab('files');
      openNewFolderModal(section === 'folders' ? currentFolderId : '');
    }}
    onToggleTheme={toggleQuickTheme}
  />
{/if}

<!-- Upload from URL Modal -->
{#if urlUploadOpen}
  <div
    role="presentation"
    transition:fade={{ duration: 175 }}
    onclick={() => !urlUploading && (urlUploadOpen = false)}
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-md"
  >
    <div
      role="dialog"
      aria-modal="true"
      aria-labelledby="url-upload-modal-title"
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={(e) => e.key === 'Escape' && !urlUploading && (urlUploadOpen = false)}
      class="w-full max-w-md surface-panel p-5 space-y-4"
    >
      <div class="space-y-1">
        <h2 id="url-upload-modal-title" class="section-title">{t('files.uploadFromUrlTitle')}</h2>
        <p class="text-xs text-muted-foreground">{t('files.uploadFromUrlDesc')}</p>
      </div>
      <form onsubmit={submitUrlUpload} class="space-y-3">
        <input
          bind:this={urlInputEl}
          type="url"
          bind:value={urlUploadValue}
          placeholder={t('files.uploadFromUrlPlaceholder')}
          required
          disabled={urlUploading}
          class="h-9 w-full rounded-md border border-border bg-background px-3 text-xs font-mono text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-1 focus:ring-foreground"
        />
        <div class="flex justify-end gap-2 text-xs">
          <button
            type="button"
            disabled={urlUploading}
            onclick={() => (urlUploadOpen = false)}
            class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer disabled:opacity-50"
          >
            {t('common.cancel')}
          </button>
          <button
            type="submit"
            disabled={urlUploading || !urlUploadValue.trim()}
            class="h-8 rounded-md bg-foreground px-3.5 font-medium text-background hover:opacity-90 cursor-pointer disabled:opacity-50"
          >
            {urlUploading ? t('files.uploadingFromUrl') : t('files.uploadFromUrlAction')}
          </button>
        </div>
      </form>
    </div>
  </div>
{/if}

<!-- PWA Share Target Confirmation Modal (defends against Cross-Site Upload CSRF) -->
{#if sharedPendingFiles.length > 0}
  <div
    role="presentation"
    transition:fade={{ duration: 175 }}
    onclick={() => (sharedPendingFiles = [])}
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-md"
  >
    <div
      role="dialog"
      aria-modal="true"
      aria-labelledby="shared-confirm-title"
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={(e) => e.key === 'Escape' && (sharedPendingFiles = [])}
      class="w-full max-w-md surface-panel p-5 space-y-4"
    >
      <div class="space-y-1">
        <h2 id="shared-confirm-title" class="section-title">{t('files.sharedConfirmTitle')}</h2>
        <p class="text-xs text-muted-foreground">{t('files.sharedConfirmDesc')}</p>
      </div>
      <div class="max-h-48 overflow-y-auto divide-y divide-border rounded-md border border-border inset-surface text-xs">
        {#each sharedPendingFiles as sf, i (`${sf.name}-${i}`)}
          <div class="flex items-center justify-between gap-2 px-3 py-2">
            <span class="truncate font-medium text-foreground">{sf.name}</span>
            <span class="shrink-0 font-mono text-[11px] text-muted-foreground">{formatBytes(sf.size)}</span>
          </div>
        {/each}
      </div>
      <div class="flex justify-end gap-2 text-xs">
        <button
          type="button"
          onclick={() => (sharedPendingFiles = [])}
          class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer"
        >
          {t('common.cancel')}
        </button>
        <button
          type="button"
          onclick={confirmSharedUpload}
          class="h-8 rounded-md bg-foreground px-3.5 font-medium text-background hover:opacity-90 cursor-pointer"
        >
          {t('files.sharedConfirmAction', { count: sharedPendingFiles.length })}
        </button>
      </div>
    </div>
  </div>
{/if}

{#if qrFileTarget}
  <QrCodeModal url={qrFileTarget.url} title={qrFileTarget.title} onClose={() => (qrFileTarget = null)} />
{/if}

<!-- Toast -->
{#if toast}
  <div
    role="status"
    transition:fly={{ y: 12, duration: 220, easing: iosEase }}
    class="fixed mobile-above-nav right-3 sm:right-4 z-50 flex items-center gap-2 rounded-lg border border-border bg-card px-3.5 py-2 text-xs shadow-md"
  >
    {#if toast.kind === 'ok'}<Check class="h-3.5 w-3.5 text-emerald-500 claudy-icon-pop" />{:else}<X class="h-3.5 w-3.5 text-destructive claudy-icon-pop" />{/if}
    <span>{toast.msg}</span>
  </div>
{/if}
