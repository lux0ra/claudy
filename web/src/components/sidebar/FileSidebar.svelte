<script lang="ts">
  import { fade, fly } from 'svelte/transition';
  import { iosEase } from '../../lib/content-motion';
  import {
    Clock,
    Download,
    File as FileIcon,
    FolderInput,
    FolderPlus,
    HardDrive,
    PanelLeft,
    Pencil,
    Plus,
    Share2,
    Star,
    Tag,
    Trash2,
    X,
  } from 'lucide-svelte';
  import type { AdminStats, FolderItem, FolderShareItem, TagItem, UserProfile } from '../../lib/api';
  import { formatBytes, t } from '../../lib/i18n/index.svelte';
  import FolderTreeNode from './FolderTreeNode.svelte';

  export type SidebarSection = 'all' | 'recent' | 'folders' | 'favorites' | 'trash';

  let {
    section,
    currentFolderId,
    allFolders,
    sharedFolders,
    sharedChildrenMap,
    tags,
    selectedTagId,
    stats,
    currentUser = null,
    multiUserEnabled = false,
    trashEnabled = true,
    expandedIds,
    dragItem = null,
    dropTargetFolderId = null,
    collapsed = false,
    mobileOpen = false,
    tagDotClass,
    onToggleCollapse,
    onCloseMobile,
    onSelectSection,
    onSelectFolder,
    onToggleExpand,
    onSelectTag,
    onOpenTagManager,
    onOpenFolderMenu,
    onCreateFolder,
    onRenameFolder,
    onShareFolder,
    onMoveFolder,
    onDeleteFolder,
    onDownloadFolderZip,
    onDragStartFolder,
    onDragOverFolder,
    onDragLeaveFolder,
    onDropOnFolder,
  }: {
    section: SidebarSection;
    currentFolderId: string;
    allFolders: FolderItem[];
    sharedFolders: FolderShareItem[];
    sharedChildrenMap: Map<string, FolderItem[]>;
    tags: TagItem[];
    selectedTagId: string;
    stats: AdminStats | null;
    currentUser?: UserProfile | null;
    multiUserEnabled?: boolean;
    trashEnabled?: boolean;
    expandedIds: Set<string>;
    dragItem?: { kind: 'file' | 'folder'; id: string } | null;
    dropTargetFolderId?: string | null;
    collapsed?: boolean;
    mobileOpen?: boolean;
    tagDotClass: (color?: string) => string;
    onToggleCollapse?: () => void;
    onCloseMobile: () => void;
    onSelectSection: (s: SidebarSection) => void;
    onSelectFolder: (id: string) => void;
    onToggleExpand: (id: string, isShared: boolean) => void;
    onSelectTag: (tagId: string) => void;
    onOpenTagManager: () => void;
    onOpenFolderMenu: () => void;
    onCreateFolder: (parentId: string) => void;
    onRenameFolder: (folder: FolderItem) => void;
    onShareFolder: (folder: FolderItem) => void;
    onMoveFolder: (folder: FolderItem) => void;
    onDeleteFolder: (folder: FolderItem) => void;
    onDownloadFolderZip?: (folder: FolderItem) => void;
    onDragStartFolder: (id: string) => void;
    onDragOverFolder: (id: string) => void;
    onDragLeaveFolder: () => void;
    onDropOnFolder: (id: string) => void;
  } = $props();

  // Build parent -> sorted children map in O(N) without extra requests.
  const folderTree = $derived.by(() => {
    const map = new Map<string, FolderItem[]>();
    const byId = new Set(allFolders.map((f) => f.id));
    for (const f of allFolders) {
      const parentKey = f.parent_id && byId.has(f.parent_id) ? f.parent_id : '';
      const arr = map.get(parentKey);
      if (arr) arr.push(f);
      else map.set(parentKey, [f]);
    }
    for (const list of map.values()) {
      list.sort((a, b) => a.name.localeCompare(b.name));
    }
    return map;
  });

  const rootFolders = $derived(folderTree.get('') ?? []);

  // Merge shared children into a lookup map for recursive shared tree rendering.
  const sharedTreeMap = $derived.by(() => {
    const map = new Map<string, FolderItem[]>();
    for (const [k, v] of sharedChildrenMap.entries()) {
      map.set(k, v);
    }
    return map;
  });

  // Convert FolderShareItem into FolderItem shape for FolderTreeNode.
  function asFolderItem(sf: FolderShareItem): FolderItem {
    return {
      id: sf.folder_id,
      name: sf.folder_name || sf.folder_id,
      parent_id: '',
      created_at: sf.created_at,
      updated_at: sf.created_at,
      file_count: sf.file_count ?? 0,
      subfolder_count: 1, // allow lazy expand check on shared roots
    };
  }

  let ctxMenu = $state<{
    x: number;
    y: number;
    folder: FolderItem;
    sharedPerm: '' | 'view' | 'edit';
  } | null>(null);

  function openContextMenu(e: MouseEvent, folder: FolderItem, sharedPerm: '' | 'view' | 'edit') {
    onOpenFolderMenu();
    const x = Math.min(e.clientX, window.innerWidth - 184);
    const y = Math.min(e.clientY, window.innerHeight - 190);
    ctxMenu = { x: Math.max(8, x), y: Math.max(8, y), folder, sharedPerm };
  }

  export function closeCtx() {
    ctxMenu = null;
  }

  const totalCount = $derived(stats?.personal?.total_count ?? stats?.storage.total_count ?? 0);
  const favoritesCount = $derived(stats?.personal?.favorites_count ?? stats?.storage.favorites_count ?? 0);
  const trashCount = $derived(stats?.personal?.trash_count ?? stats?.storage.trash_count ?? 0);

  function pickSection(s: SidebarSection) {
    onSelectSection(s);
    onCloseMobile();
  }

  function pickFolder(id: string) {
    onSelectFolder(id);
    onCloseMobile();
  }

  function pickTag(id: string) {
    onSelectTag(id);
    onCloseMobile();
  }
</script>

<svelte:window onclick={closeCtx} onkeydown={(e) => e.key === 'Escape' && (closeCtx(), mobileOpen && onCloseMobile())} />

{#snippet navBody()}
  <div class="flex h-full flex-col">
    <div class="flex-1 overflow-y-auto no-scrollbar space-y-5 pr-1">
      <!-- Library -->
      <div class="space-y-1 lg:space-y-0.5">
        <div class="flex items-center justify-between px-1.5 pb-1 select-none">
          <span class="text-xs lg:text-[11px] font-medium text-muted-foreground">{t('nav.library')}</span>
          {#if onToggleCollapse}
            <button
              type="button"
              onclick={onToggleCollapse}
              title={t('nav.toggleSidebar')}
              aria-label={t('nav.toggleSidebar')}
              class="hidden lg:flex h-6 w-6 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground transition-colors cursor-pointer"
            >
              <PanelLeft class="h-3.5 w-3.5" />
            </button>
          {/if}
        </div>

        <button
          type="button"
          onclick={() => pickSection('all')}
          class={`flex w-full items-center justify-between gap-2 rounded-md px-2 py-2 lg:py-1.5 text-sm lg:text-[13px] transition-colors cursor-pointer ${
            section === 'all' && !selectedTagId ? 'bg-foreground/[0.06] text-foreground font-medium' : 'text-muted-foreground hover:bg-foreground/[0.03] hover:text-foreground'
          }`}
        >
          <span class="flex items-center gap-2.5 lg:gap-2 min-w-0">
            <FileIcon class="h-4 w-4 lg:h-3.5 lg:w-3.5 shrink-0" strokeWidth={section === 'all' && !selectedTagId ? 2.1 : 1.75} />
            <span class="truncate">{t('nav.allFiles')}</span>
          </span>
          {#if stats}
            <span class="font-mono text-xs lg:text-[11px] text-muted-foreground/65">{totalCount}</span>
          {/if}
        </button>

        <button
          type="button"
          onclick={() => pickSection('favorites')}
          class={`flex w-full items-center justify-between gap-2 rounded-md px-2 py-2 lg:py-1.5 text-sm lg:text-[13px] transition-colors cursor-pointer ${
            section === 'favorites' ? 'bg-foreground/[0.06] text-foreground font-medium' : 'text-muted-foreground hover:bg-foreground/[0.03] hover:text-foreground'
          }`}
        >
          <span class="flex items-center gap-2.5 lg:gap-2 min-w-0">
            <Star class="h-4 w-4 lg:h-3.5 lg:w-3.5 shrink-0" strokeWidth={section === 'favorites' ? 2.1 : 1.75} />
            <span class="truncate">{t('nav.favorites')}</span>
          </span>
          {#if favoritesCount > 0}
            <span class="font-mono text-xs lg:text-[11px] text-muted-foreground/65">{favoritesCount}</span>
          {/if}
        </button>

        <button
          type="button"
          onclick={() => pickSection('recent')}
          class={`flex w-full items-center justify-between gap-2 rounded-md px-2 py-2 lg:py-1.5 text-sm lg:text-[13px] transition-colors cursor-pointer ${
            section === 'recent' ? 'bg-foreground/[0.06] text-foreground font-medium' : 'text-muted-foreground hover:bg-foreground/[0.03] hover:text-foreground'
          }`}
        >
          <span class="flex items-center gap-2.5 lg:gap-2 min-w-0">
            <Clock class="h-4 w-4 lg:h-3.5 lg:w-3.5 shrink-0" strokeWidth={section === 'recent' ? 2.1 : 1.75} />
            <span class="truncate">{t('nav.recent')}</span>
          </span>
        </button>

        <button
          type="button"
          onclick={() => pickSection('trash')}
          class={`flex w-full items-center justify-between gap-2 rounded-md px-2 py-2 lg:py-1.5 text-sm lg:text-[13px] transition-colors cursor-pointer ${
            section === 'trash' ? 'bg-foreground/[0.06] text-foreground font-medium' : 'text-muted-foreground hover:bg-foreground/[0.03] hover:text-foreground'
          }`}
        >
          <span class="flex items-center gap-2.5 lg:gap-2 min-w-0">
            <Trash2 class="h-4 w-4 lg:h-3.5 lg:w-3.5 shrink-0" strokeWidth={section === 'trash' ? 2.1 : 1.75} />
            <span class="truncate">{t('nav.trash')}</span>
          </span>
          {#if trashCount > 0}
            <span class="font-mono text-xs lg:text-[11px] text-muted-foreground/65">{trashCount}</span>
          {/if}
        </button>
      </div>

      <!-- Folders -->
      <div class="space-y-1 lg:space-y-0.5">
        <div
          role="presentation"
          ondragover={(e) => {
            if (!dragItem) return;
            e.preventDefault();
            onDragOverFolder('');
          }}
          ondragleave={onDragLeaveFolder}
          ondrop={(e) => {
            if (!dragItem) return;
            e.preventDefault();
            onDropOnFolder('');
          }}
          class={`flex items-center justify-between rounded-md px-1.5 pb-1 text-xs lg:text-[11px] font-medium select-none ${
            dropTargetFolderId === '' ? 'ring-1 ring-foreground/40 text-foreground' : 'text-muted-foreground'
          }`}
        >
          <button
            type="button"
            onclick={() => pickFolder('')}
            class={`hover:text-foreground transition-colors cursor-pointer ${
              section === 'folders' && currentFolderId === '' ? 'text-foreground' : ''
            }`}
          >
            {t('nav.folders')}
          </button>
          <button
            type="button"
            title={t('nav.newFolder')}
            aria-label={t('nav.newFolder')}
            onclick={() => onCreateFolder('')}
            class="flex h-6 w-6 lg:h-5 lg:w-5 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground transition-colors cursor-pointer"
          >
            <Plus class="h-3.5 w-3.5" />
          </button>
        </div>

        {#if rootFolders.length > 0}
          <div role="tree" aria-label={t('nav.folders')}>
            {#each rootFolders as folder (folder.id)}
              <FolderTreeNode
                {folder}
                depth={0}
                childrenMap={folderTree}
                {expandedIds}
                activeFolderId={currentFolderId}
                isFoldersSection={section === 'folders'}
                {dragItem}
                {dropTargetFolderId}
                onSelectFolder={pickFolder}
                {onToggleExpand}
                onOpenContextMenu={openContextMenu}
                {onDragStartFolder}
                {onDragOverFolder}
                {onDragLeaveFolder}
                {onDropOnFolder}
              />
            {/each}
          </div>
        {:else}
          <button
            type="button"
            onclick={() => onCreateFolder('')}
            class="flex w-full items-center gap-2.5 lg:gap-2 rounded-md px-1.5 py-2 lg:py-1 text-sm lg:text-xs text-muted-foreground/60 hover:text-foreground transition-colors cursor-pointer"
          >
            <FolderPlus class="h-4 w-4 lg:h-3.5 lg:w-3.5 shrink-0" strokeWidth={1.75} />
            <span>{t('nav.newFolder')}</span>
          </button>
        {/if}
      </div>

      <!-- Shared with me (only shown when Multi-user is enabled and folders are shared) -->
      {#if multiUserEnabled && sharedFolders.length > 0}
        <div class="space-y-1 lg:space-y-0.5">
          <div class="px-1.5 pb-1 text-xs lg:text-[11px] font-medium text-muted-foreground/65 select-none">{t('nav.sharedWithMe')}</div>
          <div role="tree" aria-label={t('nav.sharedWithMe')}>
            {#each sharedFolders as sf (sf.folder_id)}
              <FolderTreeNode
                folder={asFolderItem(sf)}
                depth={0}
                childrenMap={sharedTreeMap}
                {expandedIds}
                activeFolderId={currentFolderId}
                isFoldersSection={section === 'folders'}
                {dragItem}
                {dropTargetFolderId}
                sharedPerm={sf.permission}
                onSelectFolder={pickFolder}
                {onToggleExpand}
                onOpenContextMenu={openContextMenu}
                {onDragStartFolder}
                {onDragOverFolder}
                {onDragLeaveFolder}
                {onDropOnFolder}
              />
            {/each}
          </div>
        </div>
      {/if}

      <!-- Tags -->
      <div class="space-y-1 lg:space-y-0.5">
        <div class="flex items-center justify-between px-1.5 pb-1 text-xs lg:text-[11px] font-medium text-muted-foreground select-none">
          <span>{t('nav.tags')}</span>
          <button
            type="button"
            title={t('nav.manageTags')}
            aria-label={t('nav.manageTags')}
            onclick={() => {
              onCloseMobile();
              onOpenTagManager();
            }}
            class="flex h-6 w-6 lg:h-5 lg:w-5 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground transition-colors cursor-pointer"
          >
            <Plus class="h-3.5 w-3.5" />
          </button>
        </div>

        {#if tags.length > 0}
          {#each tags as tag (tag.id)}
            {@const active = selectedTagId === tag.id}
            <button
              type="button"
              onclick={() => pickTag(active ? '' : tag.id)}
              class={`flex w-full items-center justify-between gap-2 rounded-md px-1.5 py-2 lg:py-1 text-sm lg:text-[13px] transition-colors hover:bg-foreground/[0.03] cursor-pointer ${
                active ? 'text-foreground font-medium' : 'text-muted-foreground hover:text-foreground'
              }`}
            >
              <span class="flex items-center gap-2.5 lg:gap-2 min-w-0">
                <span class={`h-2.5 w-2.5 lg:h-2 lg:w-2 shrink-0 rounded-full ${tagDotClass(tag.color)}`}></span>
                <span class="truncate">{tag.name}</span>
              </span>
              {#if (tag.file_count ?? 0) > 0}
                <span class="font-mono text-xs lg:text-[11px] text-muted-foreground/65">{tag.file_count}</span>
              {/if}
            </button>
          {/each}
        {:else}
          <button
            type="button"
            onclick={() => {
              onCloseMobile();
              onOpenTagManager();
            }}
            class="flex w-full items-center gap-2.5 lg:gap-2 rounded-md px-1.5 py-2 lg:py-1 text-sm lg:text-xs text-muted-foreground/60 hover:text-foreground transition-colors cursor-pointer"
          >
            <Tag class="h-4 w-4 lg:h-3.5 lg:w-3.5 shrink-0" strokeWidth={1.75} />
            <span>{t('common.add')}</span>
          </button>
        {/if}
      </div>
    </div>

    <!-- Compact Storage & Quota Footer (flat on page background, no box/card) -->
    {#if stats?.personal}
      {@const p = stats.personal}
      {@const hasQuota = p.quota_bytes > 0}
      {@const isGlobalAdmin = currentUser?.role === 'admin' && stats.scope === 'global'}
      {@const st = stats.storage}
      {@const hasLocalLimit = st.local_limit_bytes > 0}
      {@const showCloudSplit = isGlobalAdmin && st.oci_enabled && st.oci_physical_bytes > 0}
      {@const qPct = hasQuota ? Math.min(100, Math.round((p.quota_used_bytes / p.quota_bytes) * 100)) : 0}
      {@const diskPct = hasLocalLimit ? Math.min(100, Math.round((st.local_physical_bytes / st.local_limit_bytes) * 100)) : 0}
      {@const localFree = hasLocalLimit ? Math.max(0, st.local_limit_bytes - st.local_physical_bytes) : 0}
      <div class="mt-4 pt-3 px-1.5 space-y-2 text-xs lg:text-[11px] text-muted-foreground">
        <div class="space-y-1.5 lg:space-y-1">
          <div class="flex items-center justify-between gap-1">
            <span class="inline-flex items-center gap-1.5 text-muted-foreground/80">
              <HardDrive class="h-3.5 w-3.5 lg:h-3 lg:w-3 shrink-0" />
              <span>{hasQuota ? t('analytics.colQuota') : t('nav.storageLabel')}</span>
            </span>
            <span class="font-mono text-[11px] lg:text-[10px] text-foreground">
              {#if hasQuota}
                {formatBytes(p.quota_used_bytes)} / {formatBytes(p.quota_bytes)}
              {:else if isGlobalAdmin && !showCloudSplit && hasLocalLimit}
                {formatBytes(st.local_physical_bytes)} / {formatBytes(st.local_limit_bytes)}
              {:else if isGlobalAdmin}
                {formatBytes(st.total_physical_bytes)}
              {:else}
                {formatBytes(p.quota_used_bytes)}
              {/if}
            </span>
          </div>
          {#if hasQuota}
            <div class="h-1.5 lg:h-1 w-full overflow-hidden rounded-full bg-foreground/10">
              <div class={`h-full rounded-full transition-all ${qPct >= 90 ? 'bg-destructive' : 'bg-foreground/80'}`} style={`width: ${qPct}%`}></div>
            </div>
            <div class="text-[11px] lg:text-[10px] text-muted-foreground/70 font-mono">
              {t('analytics.remaining', { size: formatBytes(p.quota_remaining_bytes) })}
            </div>
          {:else if isGlobalAdmin}
            {#if hasLocalLimit}
              <div class="h-1.5 lg:h-1 w-full overflow-hidden rounded-full bg-foreground/10">
                <div class={`h-full rounded-full transition-all ${diskPct >= 90 ? 'bg-destructive' : 'bg-foreground/80'}`} style={`width: ${diskPct}%`}></div>
              </div>
            {/if}
            {#if showCloudSplit}
              <div class="space-y-0.5 text-[11px] lg:text-[10px] text-muted-foreground/70 font-mono">
                {#if hasLocalLimit || st.local_physical_bytes > 0}
                  <div class="flex items-center justify-between gap-1">
                    <span>{t('nav.storageSsd')}</span>
                    <span>{formatBytes(st.local_physical_bytes)}{#if hasLocalLimit} / {formatBytes(st.local_limit_bytes)}{/if}</span>
                  </div>
                {/if}
                <div class="flex items-center justify-between gap-1">
                  <span>{t('nav.storageCloud')}</span>
                  <span>{formatBytes(st.oci_physical_bytes)}</span>
                </div>
              </div>
            {:else if hasLocalLimit}
              <div class="text-[11px] lg:text-[10px] text-muted-foreground/70 font-mono">
                {t('analytics.remaining', { size: formatBytes(localFree) })}
              </div>
            {:else if st.oci_enabled}
              <div class="text-[11px] lg:text-[10px] text-muted-foreground/70">
                {t('analytics.objectStorage')}
              </div>
            {/if}
          {:else}
            <div class="text-[11px] lg:text-[10px] text-muted-foreground/70">
              {t('analytics.unlimitedQuota')}
            </div>
          {/if}
        </div>
      </div>
    {/if}
  </div>
{/snippet}

<!-- Desktop Sidebar: flat on page background, smooth collapse/expand shell -->
<aside
  aria-label={t('nav.toggleSidebar')}
  aria-hidden={collapsed || undefined}
  inert={collapsed || undefined}
  data-collapsed={collapsed ? '1' : undefined}
  class="hidden lg:block shrink-0 sticky top-[72px] h-[calc(100vh-5.75rem)] sidebar-shell"
>
  <div class="w-52 h-full">
    {@render navBody()}
  </div>
</aside>

<!-- Mobile Slide-over Drawer -->
{#if mobileOpen}
  <div class="fixed inset-0 z-50 lg:hidden flex">
    <div
      role="presentation"
      transition:fade={{ duration: 190 }}
      onclick={onCloseMobile}
      class="fixed inset-0 bg-black/45 backdrop-blur-[2px]"
    ></div>
    <aside
      aria-label={t('nav.toggleSidebar')}
      transition:fly={{ x: -280, duration: 280, easing: iosEase }}
      class="relative z-10 flex h-full w-72 max-w-[86vw] flex-col bg-background pr-4 mobile-drawer-safe shadow-xl"
    >
      <div class="mb-4 flex items-center justify-between px-1.5">
        <span class="text-sm font-semibold text-foreground">{t('nav.library')}</span>
        <button
          type="button"
          aria-label={t('common.close')}
          onclick={onCloseMobile}
          class="flex h-8 w-8 items-center justify-center rounded-md text-muted-foreground hover:text-foreground cursor-pointer"
        >
          <X class="h-4 w-4" />
        </button>
      </div>
      <div class="min-h-0 flex-1">
        {@render navBody()}
      </div>
    </aside>
  </div>
{/if}

<!-- Folder Context Menu -->
{#if ctxMenu}
  {@const m = ctxMenu}
  <div
    role="menu"
    tabindex="-1"
    onclick={(e) => e.stopPropagation()}
    onkeydown={(e) => e.key === 'Escape' && closeCtx()}
    style={`left: ${m.x}px; top: ${m.y}px`}
    class="fixed z-50 w-max min-w-44 max-w-[calc(100vw-16px)] rounded-lg border border-border bg-card/95 backdrop-blur-md p-1 text-xs shadow-lg [&>button]:whitespace-nowrap [&>button]:text-left [&>button>svg]:shrink-0"
  >
    <button
      type="button"
      onclick={() => {
        onCreateFolder(m.folder.id);
        closeCtx();
      }}
      class="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-accent cursor-pointer"
    >
      <FolderPlus class="h-3.5 w-3.5 text-muted-foreground" /> {t('nav.newSubfolder')}
    </button>
    <button
      type="button"
      onclick={() => {
        onRenameFolder(m.folder);
        closeCtx();
      }}
      class="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-accent cursor-pointer"
    >
      <Pencil class="h-3.5 w-3.5 text-muted-foreground" /> {t('common.rename')}
    </button>
    {#if onDownloadFolderZip}
      <button
        type="button"
        onclick={() => {
          onDownloadFolderZip(m.folder);
          closeCtx();
        }}
        class="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-accent cursor-pointer"
      >
        <Download class="h-3.5 w-3.5 text-muted-foreground" /> {t('files.downloadZip')}
      </button>
    {/if}
    {#if !m.sharedPerm}
      <button
        type="button"
        onclick={() => {
          onShareFolder(m.folder);
          closeCtx();
        }}
        class="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-accent cursor-pointer"
      >
        <Share2 class="h-3.5 w-3.5 text-muted-foreground" /> {t('files.shareAccess')}
      </button>
      <button
        type="button"
        onclick={() => {
          onMoveFolder(m.folder);
          closeCtx();
        }}
        class="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-accent cursor-pointer"
      >
        <FolderInput class="h-3.5 w-3.5 text-muted-foreground" /> {t('common.moveTo')}
      </button>
      <div class="my-1 h-px bg-border"></div>
      <button
        type="button"
        onclick={() => {
          onDeleteFolder(m.folder);
          closeCtx();
        }}
        class="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-destructive hover:bg-destructive/10 cursor-pointer"
      >
        <Trash2 class="h-3.5 w-3.5" /> {trashEnabled ? t('files.moveToTrash') : t('common.deletePermanent')}
      </button>
    {/if}
  </div>
{/if}
