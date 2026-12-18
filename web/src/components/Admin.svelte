<script lang="ts">
  import { onMount, type Component } from 'svelte';
  import {
    AlertTriangle,
    ArrowLeftRight,
    BarChart3,
    Check,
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
    HardDrive,
    LayoutGrid,
    List,
    LogOut,
    MemoryStick,
    MoreHorizontal,
    Music,
    Pencil,
    Pin,
    PinOff,
    RefreshCw,
    RotateCcw,
    Search,
    Settings as SettingsIcon,
    StickyNote,
    Trash2,
    Upload,
    X,
  } from 'lucide-svelte';
  import Logo from './Logo.svelte';
  import ThemeToggle from './ThemeToggle.svelte';
  import Footer from './Footer.svelte';
  import NoteEditorModal from './NoteEditorModal.svelte';
  import { api, type AdminStats, type FileItem, type ResumableHandle } from '../lib/api';
  import {
    copyToClipboard,
    formatBytes,
    formatDate,
    formatDuration,
    formatETA,
    formatRetention,
    formatSpeed,
  } from '../lib/utils';

  let { initialTab = 'files' }: { initialTab?: 'files' | 'analytics' | 'settings' } = $props();

  let authenticated = $state(false);
  let checkingAuth = $state(true);
  let setupNeeded = $state(false);
  let SetupWizardComp = $state<Component<{ onComplete: () => void }> | null>(null);
  let password = $state('');
  let loginError = $state('');
  let loggingIn = $state(false);

  let activeTab = $state<'files' | 'analytics' | 'settings'>('files');
  let AnalyticsComp = $state<Component | null>(null);
  let SettingsComp = $state<Component<{ onToast: (msg: string, kind?: 'ok' | 'err') => void }> | null>(null);

  let files = $state<FileItem[]>([]);
  let total = $state(0);
  let stats = $state<AdminStats | null>(null);
  let loadingFiles = $state(false);
  let listAbort: AbortController | null = null;

  // Filters & sorting
  let searchQuery = $state('');
  let kindFilter = $state<string>('all');
  let storageFilter = $state<'all' | 'local' | 'oci'>('all');
  let pinnedOnly = $state(false);
  let sortBy = $state<'date' | 'name' | 'size' | 'expiry'>('date');
  let sortDir = $state<'desc' | 'asc'>('desc');
  let viewMode = $state<'grid' | 'list'>(
    (localStorage.getItem('claudy-view') as 'grid' | 'list') || 'grid'
  );

  // Pre-upload options & queue
  let uploadStorage = $state<'' | 'local' | 'oci'>('');
  let uploadRetention = $state<number>(30);
  let uploadPinned = $state(false);
  let dragActive = $state(false);

  interface QueueItem {
    uid: string;
    file: File;
    status: 'queued' | 'uploading' | 'done' | 'error' | 'cancelled';
    percent: number;
    speedBps: number;
    etaSeconds: number;
    error?: string;
    handle?: ResumableHandle;
  }
  let queue = $state<QueueItem[]>([]);
  let activeUploads = 0;
  const MAX_CLIENT_CONCURRENT = 2;

  // Multi-select
  let selectedIds = $state<Set<string>>(new Set());

  // Modals & menus
  let menuFileId = $state<string | null>(null);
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

  async function switchTab(tab: 'files' | 'analytics' | 'settings', push = true) {
    activeTab = tab;
    const path = tab === 'files' ? '/' : `/${tab}`;
    if (push && window.location.pathname !== path) {
      window.history.pushState({}, '', path);
    }
    if (tab === 'analytics' && !AnalyticsComp) {
      const mod = await import('./Analytics.svelte');
      AnalyticsComp = mod.default;
    }
    if (tab === 'settings' && !SettingsComp) {
      const mod = await import('./Settings.svelte');
      SettingsComp = mod.default;
    }
  }

  function setView(mode: 'grid' | 'list') {
    viewMode = mode;
    localStorage.setItem('claudy-view', mode);
  }

  async function loadAll() {
    await Promise.all([loadFiles(), loadStats()]);
  }

  async function loadFiles() {
    if (listAbort) listAbort.abort();
    listAbort = new AbortController();
    loadingFiles = true;
    try {
      const res = await api.listFiles(
        {
          q: searchQuery.trim(),
          kind: kindFilter,
          storage: storageFilter,
          pinned: pinnedOnly,
          sort: sortBy,
          dir: sortDir,
          limit: 120,
        },
        listAbort.signal
      );
      files = res.files;
      total = res.total;
    } catch (e) {
      if (e instanceof DOMException && e.name === 'AbortError') return;
      showToast(e instanceof Error ? e.message : 'Failed to load files', 'err');
    } finally {
      loadingFiles = false;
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

    const onPop = () => {
      const p = window.location.pathname;
      if (p === '/analytics') switchTab('analytics', false);
      else if (p === '/settings') switchTab('settings', false);
      else switchTab('files', false);
    };
    const onVis = () => {
      if (!document.hidden && authenticated) loadStats();
    };
    const onDocClick = () => {
      menuFileId = null;
    };

    window.addEventListener('popstate', onPop);
    document.addEventListener('visibilitychange', onVis);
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
        if (authenticated) {
          await switchTab(initialTab, false);
          await loadAll();
          statsInterval = setInterval(loadStats, 15000);
        }
      } finally {
        checkingAuth = false;
      }
    })();

    return () => {
      if (statsInterval) clearInterval(statsInterval);
      window.removeEventListener('popstate', onPop);
      document.removeEventListener('visibilitychange', onVis);
      window.removeEventListener('paste', handleGlobalPaste);
      window.removeEventListener('click', onDocClick);
    };
  });

  async function handleLogin(e: SubmitEvent) {
    e.preventDefault();
    loginError = '';
    loggingIn = true;
    try {
      await api.login(password);
      password = '';
      authenticated = true;
      if (window.location.pathname === '/login') {
        window.history.replaceState({}, '', '/');
      }
      await loadAll();
      if (statsInterval) clearInterval(statsInterval);
      statsInterval = setInterval(loadStats, 15000);
    } catch (err) {
      loginError = err instanceof Error ? err.message : 'Invalid credentials';
    } finally {
      loggingIn = false;
    }
  }

  async function handleLogout(everywhere = false) {
    try {
      await api.logout(everywhere);
    } catch (error) {
      showToast(error instanceof Error ? error.message : 'Sign out failed', 'err');
      return;
    }
    authenticated = false;
    files = [];
    stats = null;
    selectedIds = new Set();
    if (statsInterval) clearInterval(statsInterval);
    window.history.pushState({}, '', '/login');
  }

  function onSearchInput() {
    if (searchTimer) clearTimeout(searchTimer);
    searchTimer = setTimeout(loadFiles, 220);
  }

  // Upload queue engine (client-side concurrency limit = 2)
  function enqueueFiles(list: FileList | File[] | null) {
    if (!list || list.length === 0) return;
    const arr = Array.from(list);
    for (const f of arr) {
      queue = [
        ...queue,
        {
          uid: `${Date.now()}-${Math.random().toString(36).slice(2)}`,
          file: f,
          status: 'queued',
          percent: 0,
          speedBps: 0,
          etaSeconds: 0,
        },
      ];
    }
    pumpQueue();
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
        storage: uploadStorage || undefined,
        retentionDays: uploadRetention,
        pinned: uploadPinned,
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
        const msg = err instanceof Error ? err.message : 'Upload failed';
        const st = msg.includes('cancelled') ? 'cancelled' : 'error';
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

  // Selection helpers
  function toggleSelect(id: string) {
    const next = new Set(selectedIds);
    if (next.has(id)) next.delete(id);
    else next.add(id);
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
      await api.deleteFile(deleteTarget.id);
      files = files.filter((f) => f.id !== deleteTarget?.id);
      total = Math.max(0, total - 1);
      deleteTarget = null;
      showToast('File deleted');
      await loadStats();
    } catch (e) {
      showToast(e instanceof Error ? e.message : 'Delete failed', 'err');
    } finally {
      deleting = false;
    }
  }

  async function saveRename(e: SubmitEvent) {
    e.preventDefault();
    if (!renameTarget || !renameValue.trim()) return;
    try {
      const updated = await api.updateFile(renameTarget.id, { original_name: renameValue.trim() });
      files = files.map((f) => (f.id === updated.id ? updated : f));
      renameTarget = null;
      showToast('Renamed');
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Rename failed', 'err');
    }
  }

  async function togglePin(f: FileItem) {
    try {
      const updated = await api.updateFile(f.id, { pinned: !f.pinned });
      files = files.map((x) => (x.id === updated.id ? updated : x));
      showToast(updated.pinned ? 'Pinned (excluded from auto-delete)' : 'Unpinned');
      loadStats();
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Update failed', 'err');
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
      showToast('Retention updated');
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Update failed', 'err');
    }
  }

  async function moveStorage(f: FileItem) {
    const target = f.storage_type === 'local' ? 'oci' : 'local';
    try {
      showToast(`Moving to ${target.toUpperCase()}...`);
      const updated = await api.moveFile(f.id, target);
      files = files.map((x) => (x.id === updated.id ? updated : x));
      showToast(`Moved to ${target.toUpperCase()} (URL unchanged)`);
      loadStats();
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Move failed', 'err');
    }
  }

  async function runBulk(action: 'delete' | 'pin' | 'unpin' | 'retention', days?: number) {
    const ids = Array.from(selectedIds);
    if (ids.length === 0) return;
    try {
      const res = await api.bulkFiles(action, ids, days);
      selectedIds = new Set();
      bulkDeleteOpen = false;
      showToast(`Updated ${res.affected} file(s)`);
      await loadAll();
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Bulk action failed', 'err');
    }
  }

  async function runBulkZip() {
    const ids = Array.from(selectedIds);
    if (ids.length === 0) return;
    try {
      showToast('Streaming ZIP archive...');
      await api.downloadZip(ids);
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'ZIP download failed', 'err');
    }
  }

  async function handleNoteCreated(created: FileItem) {
    noteOpen = false;
    noteInitTitle = '';
    noteInitContent = '';
    noteInitLang = 'markdown';
    await copyToClipboard(created.view_url);
    showToast('Note published & link copied');
    await loadAll();
  }

  async function handleSync() {
    syncing = true;
    try {
      const res = await api.sync();
      showToast(res.added > 0 ? `Indexed ${res.added} existing files` : 'Index is up to date');
      await loadAll();
    } catch (e) {
      showToast(e instanceof Error ? e.message : 'Sync failed', 'err');
    } finally {
      syncing = false;
    }
  }

  async function copy(url: string, label = 'Link copied') {
    if (await copyToClipboard(url)) showToast(label);
  }

  const localPct = $derived(
    stats && stats.storage.local_limit_bytes > 0
      ? Math.min(100, Math.round((stats.storage.local_physical_bytes / stats.storage.local_limit_bytes) * 100))
      : 0
  );
</script>

{#if checkingAuth}
  <div class="min-h-screen flex items-center justify-center bg-background">
    <div class="h-6 w-6 animate-spin rounded-full border-2 border-border border-t-foreground"></div>
  </div>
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
  <div class="min-h-screen flex flex-col items-center justify-center bg-background p-4">
    <div class="absolute top-4 right-4">
      <ThemeToggle />
    </div>
    <div class="w-full max-w-xs rounded-xl border border-border bg-card p-6 shadow-xs">
      <div class="mb-5 flex items-center gap-2.5">
        <div class="flex h-8 w-8 items-center justify-center rounded-lg border border-border bg-muted text-foreground">
          <Logo size={18} />
        </div>
        <div>
          <h1 class="text-sm font-semibold tracking-tight">Claudy</h1>
          <p class="text-xs text-muted-foreground">Personal file host</p>
        </div>
      </div>

      <form onsubmit={handleLogin} class="flex flex-col gap-3">
        <input
          type="password"
          bind:value={password}
          placeholder="Admin password"
          autocomplete="current-password"
          required
          class="h-9 w-full rounded-md border border-border bg-background px-3 text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-1 focus:ring-foreground"
        />
        {#if loginError}
          <p class="text-xs text-destructive">{loginError}</p>
        {/if}
        <button
          type="submit"
          disabled={loggingIn}
          class="h-9 w-full rounded-md bg-foreground text-xs font-medium text-background transition-opacity hover:opacity-90 disabled:opacity-50 cursor-pointer"
        >
          {loggingIn ? 'Signing in...' : 'Sign in'}
        </button>
      </form>
    </div>
  </div>
{:else}
  <div class="min-h-screen bg-background text-foreground">
    <!-- Top Header -->
    <header class="sticky top-0 z-20 border-b border-border bg-background">
      <div class="mx-auto flex h-13 max-w-7xl items-center justify-between gap-3 px-4 sm:px-6">
        <div class="flex items-center gap-4">
          <button
            type="button"
            onclick={() => switchTab('files')}
            class="flex items-center gap-2 text-sm font-semibold tracking-tight cursor-pointer"
          >
            <Logo size={18} />
            <span>Claudy</span>
          </button>

          <nav class="flex items-center gap-1 text-xs">
            <button
              type="button"
              onclick={() => switchTab('files')}
              class={`rounded-md px-2.5 py-1.5 transition-colors cursor-pointer ${
                activeTab === 'files' ? 'bg-accent text-foreground font-medium' : 'text-muted-foreground hover:text-foreground'
              }`}
            >
              Files <span class="ml-1 font-mono text-[11px] opacity-70">{total}</span>
            </button>
            <button
              type="button"
              onclick={() => switchTab('analytics')}
              class={`inline-flex items-center gap-1.5 rounded-md px-2.5 py-1.5 transition-colors cursor-pointer ${
                activeTab === 'analytics' ? 'bg-accent text-foreground font-medium' : 'text-muted-foreground hover:text-foreground'
              }`}
            >
              <BarChart3 class="h-3.5 w-3.5" />
              <span class="hidden sm:inline">Analytics</span>
            </button>
            <button
              type="button"
              onclick={() => switchTab('settings')}
              class={`inline-flex items-center gap-1.5 rounded-md px-2.5 py-1.5 transition-colors cursor-pointer ${
                activeTab === 'settings' ? 'bg-accent text-foreground font-medium' : 'text-muted-foreground hover:text-foreground'
              }`}
            >
              <SettingsIcon class="h-3.5 w-3.5" />
              <span class="hidden sm:inline">Settings</span>
            </button>
          </nav>
        </div>

        <div class="flex items-center gap-1.5">
          {#if activeTab === 'files'}
            <button
              type="button"
              onclick={() => (noteOpen = true)}
              class="inline-flex h-8 items-center gap-1.5 rounded-md bg-foreground px-2.5 text-xs font-medium text-background hover:opacity-90 cursor-pointer"
            >
              <StickyNote class="h-3.5 w-3.5" />
              <span class="hidden sm:inline">New Note</span>
            </button>
            <button
              type="button"
              onclick={handleSync}
              disabled={syncing}
              title="Sync existing files from storage"
              class="inline-flex h-8 w-8 sm:w-auto sm:px-2.5 items-center justify-center gap-1.5 rounded-md border border-border bg-card text-xs font-medium text-muted-foreground hover:bg-accent hover:text-foreground disabled:opacity-50 cursor-pointer"
            >
              <RefreshCw class={`h-3.5 w-3.5 ${syncing ? 'animate-spin' : ''}`} />
              <span class="hidden sm:inline">Sync</span>
            </button>
          {/if}
          {#if activeTab === 'settings'}
            <button type="button" class="rounded-md border border-border px-2 py-1 text-xs hover:bg-accent" onclick={() => handleLogout(true)}>Logout everywhere</button>
          {/if}
          <ThemeToggle />
          <button
            type="button"
            onclick={() => handleLogout()}
            title="Sign out"
            class="inline-flex h-8 w-8 items-center justify-center rounded-md border border-border bg-card text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"
          >
            <LogOut class="h-3.5 w-3.5" />
          </button>
        </div>
      </div>
    </header>

    <main class="mx-auto max-w-7xl space-y-5 px-4 py-5 sm:px-6">
      {#if activeTab === 'analytics'}
        {#if AnalyticsComp}
          <AnalyticsComp />
        {:else}
          <div class="flex justify-center py-12"><div class="h-6 w-6 animate-spin rounded-full border-2 border-border border-t-foreground"></div></div>
        {/if}
      {:else if activeTab === 'settings'}
        {#if SettingsComp}
          <SettingsComp onToast={showToast} />
        {:else}
          <div class="flex justify-center py-12"><div class="h-6 w-6 animate-spin rounded-full border-2 border-border border-t-foreground"></div></div>
        {/if}
      {:else}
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
            <span>OCI bucket has an active lifecycle delete policy that may override pinned files stored in OCI.</span>
          </div>
        {/if}

        <!-- Telemetry Strip -->
        {#if stats}
          <section class="grid grid-cols-2 gap-3 lg:grid-cols-4">
            <div class="rounded-lg border border-border bg-card p-3.5">
              <div class="flex items-center justify-between text-xs text-muted-foreground">
                <span class="inline-flex items-center gap-1.5"><HardDrive class="h-3.5 w-3.5" /> Local SSD</span>
                <span class="font-mono">{stats.storage.local_count}</span>
              </div>
              <div class="mt-1.5 flex items-baseline justify-between">
                <span class="text-sm font-semibold font-mono">{formatBytes(stats.storage.local_physical_bytes)}</span>
                <span class="text-[11px] font-mono text-muted-foreground">/ {formatBytes(stats.storage.local_limit_bytes)}</span>
              </div>
              <div class="mt-2 h-1 w-full overflow-hidden rounded-full bg-muted">
                <div class="h-full bg-foreground transition-all" style={`width: ${localPct}%`}></div>
              </div>
            </div>

            <div class="rounded-lg border border-border bg-card p-3.5">
              <div class="flex items-center justify-between text-xs text-muted-foreground">
                <span class="inline-flex items-center gap-1.5"><Cloud class="h-3.5 w-3.5" /> Object Storage</span>
                <span class="font-mono">{stats.storage.oci_count}</span>
              </div>
              <div class="mt-1.5 flex items-baseline justify-between">
                <span class="text-sm font-semibold font-mono">{formatBytes(stats.storage.oci_physical_bytes)}</span>
                <span class="text-[11px] text-muted-foreground">{stats.storage.oci_enabled ? 'OCI' : 'Local Only'}</span>
              </div>
              <div class="mt-2 text-[11px] text-muted-foreground">
                Pinned: {stats.storage.pinned_count} &middot; Default: {stats.storage.retention_days}d
              </div>
            </div>

            <div class="rounded-lg border border-border bg-card p-3.5">
              <div class="flex items-center justify-between text-xs text-muted-foreground">
                <span class="inline-flex items-center gap-1.5"><Cpu class="h-3.5 w-3.5" /> CPU</span>
                <span class="font-mono">{stats.system.cpu_cores} vCPU</span>
              </div>
              <div class="mt-1.5 text-sm font-semibold font-mono">{stats.system.cpu_percent.toFixed(1)}%</div>
              <div class="mt-2 h-1 w-full overflow-hidden rounded-full bg-muted">
                <div class="h-full bg-foreground transition-all" style={`width: ${Math.min(100, stats.system.cpu_percent)}%`}></div>
              </div>
            </div>

            <div class="rounded-lg border border-border bg-card p-3.5">
              <div class="flex items-center justify-between text-xs text-muted-foreground">
                <span class="inline-flex items-center gap-1.5"><MemoryStick class="h-3.5 w-3.5" /> Memory</span>
                <span class="font-mono">{stats.system.mem_percent.toFixed(0)}%</span>
              </div>
              <div class="mt-1.5 flex items-baseline justify-between">
                <span class="text-sm font-semibold font-mono">{formatBytes(stats.system.mem_used_bytes)}</span>
                <span class="text-[11px] font-mono text-muted-foreground">/ {formatBytes(stats.system.mem_total_bytes)}</span>
              </div>
              <div class="mt-2 h-1 w-full overflow-hidden rounded-full bg-muted">
                <div class="h-full bg-foreground transition-all" style={`width: ${Math.min(100, stats.system.mem_percent)}%`}></div>
              </div>
            </div>
          </section>
        {/if}

        <!-- Drag & Drop Upload + Pre-upload Controls -->
        <section class="space-y-2.5">
          <label
            ondragover={(e) => {
              e.preventDefault();
              dragActive = true;
            }}
            ondragleave={() => (dragActive = false)}
            ondrop={(e) => {
              e.preventDefault();
              dragActive = false;
              enqueueFiles(e.dataTransfer?.files ?? null);
            }}
            class={`flex flex-col items-center justify-center gap-1.5 rounded-lg border border-dashed px-4 py-4 text-center transition-colors cursor-pointer ${
              dragActive
                ? 'border-foreground bg-accent'
                : 'border-border bg-card/50 hover:border-muted-foreground/50 hover:bg-card'
            }`}
          >
            <input
              type="file"
              multiple
              class="hidden"
              onchange={(e) => {
                const input = e.currentTarget;
                enqueueFiles(input.files);
                input.value = '';
              }}
            />
            <Upload class="h-4 w-4 text-muted-foreground" />
            <p class="text-xs text-foreground font-medium">
              Drop any files, click to upload, or press Cmd/Ctrl + V (paste text to create a note)
            </p>
            <p class="text-[11px] text-muted-foreground">
              Resumable chunked uploads for large files up to 2 GB &middot; SHA-256 deduplication enabled
            </p>
          </label>

          <div class="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
            <span>Target:</span>
            <select
              bind:value={uploadStorage}
              class="h-7 rounded border border-border bg-card px-2 text-xs text-foreground"
            >
              <option value="">Auto (Images → OCI, Other → SSD)</option>
              <option value="local">Local SSD</option>
              <option value="oci">Oracle Object Storage</option>
            </select>

            <span class="ml-1">Expires:</span>
            <select
              bind:value={uploadRetention}
              class="h-7 rounded border border-border bg-card px-2 text-xs text-foreground"
            >
              <option value={1}>24 hours</option>
              <option value={7}>7 days</option>
              <option value={30}>30 days</option>
              <option value={90}>90 days</option>
              <option value={0}>Never</option>
            </select>

            <label class="ml-1 inline-flex items-center gap-1.5 cursor-pointer text-foreground">
              <input type="checkbox" bind:checked={uploadPinned} class="accent-foreground" />
              <span>Pin</span>
            </label>
          </div>

          <!-- Upload Queue -->
          {#if queue.length > 0}
            <div class="rounded-lg border border-border bg-card divide-y divide-border text-xs">
              <div class="flex items-center justify-between px-3 py-2 text-muted-foreground">
                <span class="font-medium text-foreground">Upload Queue ({queue.length})</span>
                <button type="button" onclick={clearFinishedQueue} class="hover:text-foreground cursor-pointer">
                  Clear finished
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
                          Done
                        {:else if q.status === 'error'}
                          {q.error}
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
                        title="Retry"
                        class="rounded p-1 hover:bg-accent cursor-pointer"
                      >
                        <RotateCcw class="h-3.5 w-3.5" />
                      </button>
                    {/if}
                    {#if q.status === 'uploading' || q.status === 'queued'}
                      <button
                        type="button"
                        onclick={() => cancelQueueItem(q.uid)}
                        title="Cancel"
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

        <!-- Bulk Action Bar -->
        {#if selectedIds.size > 0}
          <section class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-foreground/30 bg-card px-3.5 py-2 text-xs">
            <div class="flex items-center gap-2">
              <span class="font-medium">{selectedIds.size} selected</span>
              <button type="button" onclick={() => (selectedIds = new Set())} class="text-muted-foreground hover:text-foreground cursor-pointer">
                Clear
              </button>
            </div>
            <div class="flex flex-wrap items-center gap-1.5">
              <button
                type="button"
                onclick={runBulkZip}
                class="inline-flex h-7 items-center gap-1 rounded border border-border px-2.5 hover:bg-accent cursor-pointer"
              >
                <Download class="h-3.5 w-3.5" /> Download ZIP
              </button>
              <button
                type="button"
                onclick={() => runBulk('pin')}
                class="inline-flex h-7 items-center gap-1 rounded border border-border px-2.5 hover:bg-accent cursor-pointer"
              >
                <Pin class="h-3.5 w-3.5" /> Pin
              </button>
              <button
                type="button"
                onclick={() => runBulk('unpin')}
                class="inline-flex h-7 items-center gap-1 rounded border border-border px-2.5 hover:bg-accent cursor-pointer"
              >
                <PinOff class="h-3.5 w-3.5" /> Unpin
              </button>
              <select
                onchange={(e) => {
                  const v = e.currentTarget.value;
                  if (v !== '') {
                    runBulk('retention', Number(v));
                    e.currentTarget.value = '';
                  }
                }}
                class="h-7 rounded border border-border bg-background px-2 text-xs"
              >
                <option value="">Set expiry...</option>
                <option value="1">24 hours</option>
                <option value="7">7 days</option>
                <option value="30">30 days</option>
                <option value="90">90 days</option>
                <option value="0">Never</option>
              </select>
              <button
                type="button"
                onclick={() => (bulkDeleteOpen = true)}
                class="inline-flex h-7 items-center gap-1 rounded bg-destructive px-2.5 text-white hover:opacity-90 cursor-pointer"
              >
                <Trash2 class="h-3.5 w-3.5" /> Delete
              </button>
            </div>
          </section>
        {/if}

        <!-- Filters, Sort & View Toolbar -->
        <section class="flex flex-wrap items-center justify-between gap-2">
          <div class="relative flex-1 min-w-[180px] max-w-xs">
            <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
            <input
              type="search"
              bind:value={searchQuery}
              oninput={onSearchInput}
              placeholder="Search filename, ID, language..."
              class="h-8 w-full rounded-md border border-border bg-card pl-8 pr-3 text-xs text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-1 focus:ring-foreground"
            />
          </div>

          <div class="flex flex-wrap items-center gap-1.5 text-xs">
            <select
              bind:value={kindFilter}
              onchange={loadFiles}
              class="h-8 rounded-md border border-border bg-card px-2 text-xs text-foreground"
            >
              <option value="all">All types</option>
              <option value="image">Images</option>
              <option value="video">Videos</option>
              <option value="audio">Audio</option>
              <option value="note">Notes</option>
              <option value="code">Code</option>
              <option value="text">Text</option>
              <option value="pdf">PDF</option>
              <option value="archive">Archives</option>
              <option value="file">Other</option>
            </select>

            <select
              bind:value={storageFilter}
              onchange={loadFiles}
              class="h-8 rounded-md border border-border bg-card px-2 text-xs text-foreground"
            >
              <option value="all">All storage</option>
              <option value="local">Local SSD</option>
              <option value="oci">OCI</option>
            </select>

            <button
              type="button"
              onclick={() => {
                pinnedOnly = !pinnedOnly;
                loadFiles();
              }}
              class={`inline-flex h-8 items-center gap-1 rounded-md border px-2.5 transition-colors cursor-pointer ${
                pinnedOnly ? 'border-foreground bg-foreground text-background' : 'border-border bg-card text-muted-foreground hover:text-foreground'
              }`}
            >
              <Pin class="h-3.5 w-3.5" />
              <span>Pinned</span>
            </button>

            <select
              bind:value={sortBy}
              onchange={loadFiles}
              class="h-8 rounded-md border border-border bg-card px-2 text-xs text-foreground"
            >
              <option value="date">Sort: Date</option>
              <option value="name">Sort: Name</option>
              <option value="size">Sort: Size</option>
              <option value="expiry">Sort: Expiry</option>
            </select>

            <button
              type="button"
              onclick={toggleSelectAll}
              class="h-8 rounded-md border border-border bg-card px-2.5 text-muted-foreground hover:text-foreground cursor-pointer"
            >
              {selectedIds.size === files.length && files.length > 0 ? 'Unselect' : 'Select all'}
            </button>

            <div class="inline-flex rounded-md border border-border bg-card p-0.5">
              <button
                type="button"
                onclick={() => setView('grid')}
                title="Grid view"
                class={`rounded p-1.5 cursor-pointer ${viewMode === 'grid' ? 'bg-accent text-foreground' : 'text-muted-foreground'}`}
              >
                <LayoutGrid class="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                onclick={() => setView('list')}
                title="List view"
                class={`rounded p-1.5 cursor-pointer ${viewMode === 'list' ? 'bg-accent text-foreground' : 'text-muted-foreground'}`}
              >
                <List class="h-3.5 w-3.5" />
              </button>
            </div>
          </div>
        </section>

        <!-- Gallery -->
        {#if loadingFiles && files.length === 0}
          <div class="flex justify-center py-16">
            <div class="h-6 w-6 animate-spin rounded-full border-2 border-border border-t-foreground"></div>
          </div>
        {:else if files.length === 0}
          <div class="rounded-lg border border-border bg-card py-14 text-center">
            <p class="text-sm text-muted-foreground">No files found</p>
          </div>
        {:else if viewMode === 'grid'}
          <section class="grid grid-cols-1 gap-3 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4">
            {#each files as f (f.id)}
              <article
                class={`group relative rounded-lg border bg-card transition-colors ${
                  selectedIds.has(f.id) ? 'border-foreground' : 'border-border hover:border-muted-foreground/40'
                }`}
              >
                <div class="relative aspect-video overflow-hidden rounded-t-lg bg-muted">
                  <a href={`/${f.id}`} class="flex h-full w-full items-center justify-center">
                    {#if f.thumb_url}
                      <img src={f.thumb_url} alt={f.original_name} loading="lazy" class="h-full w-full object-cover" />
                    {:else if f.kind === 'image'}
                      <img src={f.raw_url} alt={f.original_name} loading="lazy" class="h-full w-full object-cover" />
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

                  <!-- Select checkbox -->
                  <button
                    type="button"
                    onclick={() => toggleSelect(f.id)}
                    aria-label="Select file"
                    class={`absolute top-2 left-2 flex h-5 w-5 items-center justify-center rounded border text-[10px] transition-opacity cursor-pointer ${
                      selectedIds.has(f.id)
                        ? 'border-foreground bg-foreground text-background opacity-100'
                        : 'border-border bg-background/85 opacity-0 group-hover:opacity-100'
                    }`}
                  >
                    {#if selectedIds.has(f.id)}<Check class="h-3 w-3" />{/if}
                  </button>

                  <div class="absolute top-2 right-2 flex items-center gap-1">
                    {#if f.pinned}
                      <span class="rounded bg-background/85 p-1 text-foreground border border-border/60" title="Pinned">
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
                    <a href={`/${f.id}`} class="truncate text-xs font-medium text-foreground hover:underline" title={f.original_name}>
                      {f.original_name}
                    </a>
                    <span class="shrink-0 text-[11px] font-mono text-muted-foreground">{formatBytes(f.size)}</span>
                  </div>

                  <div class="flex items-center justify-between text-[11px] text-muted-foreground">
                    <span class="inline-flex items-center gap-1">
                      <Clock class="h-3 w-3" />
                      {formatRetention(f.expires_at, f.pinned)}
                    </span>

                    <div class="relative flex items-center gap-0.5">
                      <button
                        type="button"
                        onclick={() => copy(f.url, 'Direct link copied')}
                        title="Copy direct URL"
                        class="rounded p-1 hover:bg-accent hover:text-foreground cursor-pointer"
                      >
                        <Copy class="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        onclick={(e) => {
                          e.stopPropagation();
                          menuFileId = menuFileId === f.id ? null : f.id;
                        }}
                        title="More actions"
                        class="rounded p-1 hover:bg-accent hover:text-foreground cursor-pointer"
                      >
                        <MoreHorizontal class="h-3.5 w-3.5" />
                      </button>

                      {#if menuFileId === f.id}
                        <div
                          role="menu"
                          tabindex="-1"
                          onclick={(e) => e.stopPropagation()}
                          onkeydown={(e) => e.key === 'Escape' && (menuFileId = null)}
                          class="absolute right-0 bottom-7 z-30 w-44 rounded-lg border border-border bg-card p-1 shadow-lg text-xs text-foreground"
                        >
                          <button type="button" onclick={() => { copy(f.view_url, 'Viewer link copied'); menuFileId = null; }} class="flex w-full items-center gap-2 rounded px-2 py-1.5 hover:bg-accent cursor-pointer">
                            <ExternalLink class="h-3.5 w-3.5 text-muted-foreground" /> Copy viewer link
                          </button>
                          <button type="button" onclick={() => { renameTarget = f; renameValue = f.original_name; menuFileId = null; }} class="flex w-full items-center gap-2 rounded px-2 py-1.5 hover:bg-accent cursor-pointer">
                            <Pencil class="h-3.5 w-3.5 text-muted-foreground" /> Rename
                          </button>
                          <button type="button" onclick={() => { togglePin(f); menuFileId = null; }} class="flex w-full items-center gap-2 rounded px-2 py-1.5 hover:bg-accent cursor-pointer">
                            {#if f.pinned}<PinOff class="h-3.5 w-3.5 text-muted-foreground" /> Unpin{:else}<Pin class="h-3.5 w-3.5 text-muted-foreground" /> Pin file{/if}
                          </button>
                          <button type="button" onclick={() => { retentionTarget = f; retentionChoice = '30'; menuFileId = null; }} class="flex w-full items-center gap-2 rounded px-2 py-1.5 hover:bg-accent cursor-pointer">
                            <Clock class="h-3.5 w-3.5 text-muted-foreground" /> Set expiry
                          </button>
                          {#if stats?.storage.oci_enabled}
                            <button type="button" onclick={() => { moveStorage(f); menuFileId = null; }} class="flex w-full items-center gap-2 rounded px-2 py-1.5 hover:bg-accent cursor-pointer">
                              <ArrowLeftRight class="h-3.5 w-3.5 text-muted-foreground" /> Move to {f.storage_type === 'local' ? 'OCI' : 'SSD'}
                            </button>
                          {/if}
                          <button type="button" onclick={() => { deleteTarget = f; menuFileId = null; }} class="flex w-full items-center gap-2 rounded px-2 py-1.5 text-destructive hover:bg-destructive/10 cursor-pointer">
                            <Trash2 class="h-3.5 w-3.5" /> Delete
                          </button>
                        </div>
                      {/if}
                    </div>
                  </div>
                </div>
              </article>
            {/each}
          </section>
        {:else}
          <section class="overflow-x-auto rounded-lg border border-border bg-card">
            <table class="w-full text-left text-xs">
              <thead class="border-b border-border bg-muted/40 text-muted-foreground">
                <tr>
                  <th class="w-8 px-3 py-2.5"></th>
                  <th class="px-3 py-2.5 font-medium">File</th>
                  <th class="px-3 py-2.5 font-medium">Size</th>
                  <th class="px-3 py-2.5 font-medium">Storage</th>
                  <th class="hidden md:table-cell px-3 py-2.5 font-medium">Uploaded</th>
                  <th class="hidden sm:table-cell px-3 py-2.5 font-medium">Retention</th>
                  <th class="px-3 py-2.5 text-right font-medium">Actions</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-border">
                {#each files as f (f.id)}
                  <tr class="transition-colors hover:bg-muted/30">
                    <td class="px-3 py-2.5">
                      <input type="checkbox" checked={selectedIds.has(f.id)} onchange={() => toggleSelect(f.id)} class="accent-foreground cursor-pointer" />
                    </td>
                    <td class="px-3 py-2.5">
                      <a href={`/${f.id}`} class="flex items-center gap-2.5 min-w-0">
                        <div class="flex h-8 w-8 shrink-0 items-center justify-center overflow-hidden rounded border border-border bg-muted">
                          {#if f.thumb_url}
                            <img src={f.thumb_url} alt="" loading="lazy" class="h-full w-full object-cover" />
                          {:else if f.kind === 'image'}
                            <img src={f.raw_url} alt="" loading="lazy" class="h-full w-full object-cover" />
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
                            {#if f.pinned}<Pin class="h-3 w-3 text-muted-foreground shrink-0" />{/if}
                            <span class="truncate max-w-[200px] sm:max-w-xs font-medium text-foreground">{f.original_name}</span>
                          </div>
                          <div class="font-mono text-[11px] text-muted-foreground">{f.id}.{f.ext}</div>
                        </div>
                      </a>
                    </td>
                    <td class="px-3 py-2.5 font-mono text-muted-foreground whitespace-nowrap">{formatBytes(f.size)}</td>
                    <td class="px-3 py-2.5 whitespace-nowrap">
                      <span class="inline-flex items-center gap-1 rounded border border-border bg-muted/60 px-1.5 py-0.5 text-[11px] font-mono">
                        {#if f.storage_type === 'local'}<HardDrive class="h-3 w-3" /> SSD{:else}<Cloud class="h-3 w-3" /> OCI{/if}
                      </span>
                    </td>
                    <td class="hidden md:table-cell px-3 py-2.5 text-muted-foreground whitespace-nowrap">{formatDate(f.uploaded_at)}</td>
                    <td class="hidden sm:table-cell px-3 py-2.5 text-muted-foreground whitespace-nowrap">{formatRetention(f.expires_at, f.pinned)}</td>
                    <td class="px-3 py-2.5 text-right whitespace-nowrap">
                      <div class="inline-flex items-center gap-1">
                        <button type="button" onclick={() => copy(f.url, 'Direct link copied')} title="Copy direct URL" class="rounded p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"><Copy class="h-3.5 w-3.5" /></button>
                        <button type="button" onclick={() => togglePin(f)} title={f.pinned ? 'Unpin' : 'Pin'} class="rounded p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer">{#if f.pinned}<PinOff class="h-3.5 w-3.5" />{:else}<Pin class="h-3.5 w-3.5" />{/if}</button>
                        <button type="button" onclick={() => (deleteTarget = f)} title="Delete" class="rounded p-1.5 text-muted-foreground hover:bg-destructive/10 hover:text-destructive cursor-pointer"><Trash2 class="h-3.5 w-3.5" /></button>
                      </div>
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </section>
        {/if}
      {/if}
    </main>
    <Footer />
  </div>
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
  <div class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-xs">
    <div class="w-full max-w-sm rounded-xl border border-border bg-card p-5 shadow-lg space-y-3">
      <h2 class="text-sm font-semibold">Rename file</h2>
      <form onsubmit={saveRename} class="space-y-3">
        <input
          type="text"
          bind:value={renameValue}
          required
          class="h-8 w-full rounded-md border border-border bg-background px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
        />
        <div class="flex justify-end gap-2 text-xs">
          <button type="button" onclick={() => (renameTarget = null)} class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">Cancel</button>
          <button type="submit" class="h-8 rounded-md bg-foreground px-3 font-medium text-background cursor-pointer">Save</button>
        </div>
      </form>
    </div>
  </div>
{/if}

<!-- Retention Modal -->
{#if retentionTarget}
  <div class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-xs">
    <div class="w-full max-w-sm rounded-xl border border-border bg-card p-5 shadow-lg space-y-3">
      <h2 class="text-sm font-semibold">Set retention</h2>
      <form onsubmit={saveRetention} class="space-y-3 text-xs">
        <select bind:value={retentionChoice} class="h-8 w-full rounded-md border border-border bg-background px-2.5">
          <option value="1">24 hours</option>
          <option value="7">7 days</option>
          <option value="30">30 days</option>
          <option value="90">90 days</option>
          <option value="0">Never delete</option>
          <option value="custom">Custom date...</option>
        </select>
        {#if retentionChoice === 'custom'}
          <input type="datetime-local" bind:value={customExpiryDate} required class="h-8 w-full rounded-md border border-border bg-background px-2.5" />
        {/if}
        <div class="flex justify-end gap-2">
          <button type="button" onclick={() => (retentionTarget = null)} class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">Cancel</button>
          <button type="submit" class="h-8 rounded-md bg-foreground px-3 font-medium text-background cursor-pointer">Apply</button>
        </div>
      </form>
    </div>
  </div>
{/if}

<!-- Delete Confirmation Modal -->
{#if deleteTarget || bulkDeleteOpen}
  <div class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-xs">
    <div class="w-full max-w-sm rounded-xl border border-border bg-card p-5 shadow-lg">
      <h2 class="text-sm font-semibold">{bulkDeleteOpen ? `Delete ${selectedIds.size} files?` : 'Delete file?'}</h2>
      <p class="mt-2 text-xs text-muted-foreground">
        {#if bulkDeleteOpen}
          This will permanently remove the selected files. Shared deduplicated blobs stay intact if referenced elsewhere.
        {:else if deleteTarget}
          Permanently remove <span class="font-mono text-foreground">{deleteTarget.original_name}</span> ({formatBytes(deleteTarget.size)}).
        {/if}
      </p>
      <div class="mt-5 flex justify-end gap-2 text-xs">
        <button type="button" onclick={() => { deleteTarget = null; bulkDeleteOpen = false; }} disabled={deleting} class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">Cancel</button>
        <button type="button" onclick={() => (bulkDeleteOpen ? runBulk('delete') : confirmDelete())} disabled={deleting} class="h-8 rounded-md bg-destructive px-3 font-medium text-white hover:opacity-90 disabled:opacity-50 cursor-pointer">
          {deleting ? 'Deleting...' : 'Delete'}
        </button>
      </div>
    </div>
  </div>
{/if}

<!-- Toast -->
{#if toast}
  <div class="fixed bottom-4 right-4 z-50 flex items-center gap-2 rounded-lg border border-border bg-card px-3.5 py-2 text-xs shadow-md">
    {#if toast.kind === 'ok'}<Check class="h-3.5 w-3.5 text-emerald-500" />{:else}<X class="h-3.5 w-3.5 text-destructive" />{/if}
    <span>{toast.msg}</span>
  </div>
{/if}
