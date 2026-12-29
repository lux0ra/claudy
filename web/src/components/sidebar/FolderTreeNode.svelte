<script lang="ts">
  import { smoothSlide } from '../../lib/content-motion';
  import { ChevronRight, Folder, FolderOpen, MoreHorizontal } from 'lucide-svelte';
  import type { FolderItem } from '../../lib/api';
  import { t } from '../../lib/i18n/index.svelte';
  import Self from './FolderTreeNode.svelte';

  let {
    folder,
    depth = 0,
    childrenMap,
    expandedIds,
    activeFolderId,
    isFoldersSection,
    dragItem = null,
    dropTargetFolderId = null,
    sharedPerm = '',
    onSelectFolder,
    onToggleExpand,
    onOpenContextMenu,
    onDragStartFolder,
    onDragOverFolder,
    onDragLeaveFolder,
    onDropOnFolder,
  }: {
    folder: FolderItem;
    depth?: number;
    childrenMap: Map<string, FolderItem[]>;
    expandedIds: Set<string>;
    activeFolderId: string;
    isFoldersSection: boolean;
    dragItem?: { kind: 'file' | 'folder'; id: string } | null;
    dropTargetFolderId?: string | null;
    sharedPerm?: '' | 'view' | 'edit';
    onSelectFolder: (id: string) => void;
    onToggleExpand: (id: string, isShared: boolean) => void;
    onOpenContextMenu: (e: MouseEvent, folder: FolderItem, sharedPerm: '' | 'view' | 'edit') => void;
    onDragStartFolder: (id: string) => void;
    onDragOverFolder: (id: string) => void;
    onDragLeaveFolder: () => void;
    onDropOnFolder: (id: string) => void;
  } = $props();

  const children = $derived(childrenMap.get(folder.id) ?? []);
  const hasChildren = $derived(children.length > 0 || folder.subfolder_count > 0);
  const isExpanded = $derived(expandedIds.has(folder.id));
  const isActive = $derived(isFoldersSection && activeFolderId === folder.id);
  const canWrite = $derived(!sharedPerm || sharedPerm === 'edit');
  const isDropTarget = $derived(dropTargetFolderId === folder.id);
  // Cap visual indentation so deeply nested folders keep readable labels (UX-02).
  const visualDepth = $derived(Math.min(depth, 5));
</script>

<div>
  <div
    role="treeitem"
    aria-selected={isActive}
    aria-expanded={hasChildren ? isExpanded : undefined}
    tabindex="-1"
    data-context-menu-trigger={canWrite ? '' : undefined}
    draggable={!sharedPerm}
    ondragstart={(e) => {
      if (sharedPerm) return;
      e.stopPropagation();
      onDragStartFolder(folder.id);
    }}
    ondragover={(e) => {
      if (!canWrite || !dragItem) return;
      if (dragItem.kind === 'folder' && dragItem.id === folder.id) return;
      e.preventDefault();
      e.stopPropagation();
      onDragOverFolder(folder.id);
    }}
    ondragleave={(e) => {
      e.stopPropagation();
      onDragLeaveFolder();
    }}
    ondrop={(e) => {
      if (!canWrite || !dragItem) return;
      e.preventDefault();
      e.stopPropagation();
      onDropOnFolder(folder.id);
    }}
    oncontextmenu={(e) => {
      if (!canWrite) return;
      e.preventDefault();
      e.stopPropagation();
      onOpenContextMenu(e, folder, sharedPerm);
    }}
    style={`padding-left: ${visualDepth * 14 + 2}px`}
    class={`group flex items-center gap-1.5 lg:gap-1 rounded-md pr-1 py-2 lg:py-1 text-sm lg:text-[13px] transition-colors select-none ${
      isDropTarget ? 'ring-1 ring-foreground/40' : 'hover:bg-foreground/[0.03]'
    }`}
  >
    {#if hasChildren}
      <button
        type="button"
        aria-label={isExpanded ? t('nav.collapseFolder') : t('nav.expandFolder')}
        onclick={(e) => {
          e.stopPropagation();
          onToggleExpand(folder.id, !!sharedPerm);
        }}
        class="flex h-6 w-6 lg:h-4 lg:w-4 shrink-0 items-center justify-center text-muted-foreground/70 hover:text-foreground cursor-pointer"
      >
        <ChevronRight class={`h-3.5 w-3.5 lg:h-3 lg:w-3 transition-transform duration-150 ${isExpanded ? 'rotate-90' : ''}`} />
      </button>
    {:else}
      <span class="h-6 w-6 lg:h-4 lg:w-4 shrink-0"></span>
    {/if}

    <button
      type="button"
      title={folder.name}
      onclick={() => onSelectFolder(folder.id)}
      class={`flex min-w-0 flex-1 items-center gap-2.5 lg:gap-2 text-left transition-colors cursor-pointer ${
        isActive ? 'text-foreground font-medium' : 'text-muted-foreground hover:text-foreground'
      }`}
    >
      {#if isActive || isExpanded}
        <FolderOpen class={`h-4 w-4 lg:h-3.5 lg:w-3.5 shrink-0 ${isActive ? 'text-foreground' : 'text-muted-foreground/80'}`} strokeWidth={isActive ? 2.1 : 1.75} />
      {:else}
        <Folder class="h-4 w-4 lg:h-3.5 lg:w-3.5 shrink-0 text-muted-foreground/80 group-hover:text-foreground/80" strokeWidth={1.75} />
      {/if}
      <span class="truncate">{folder.name}</span>
    </button>

    {#if sharedPerm === 'view'}
      <span class="shrink-0 text-[11px] lg:text-[10px] text-muted-foreground/60">{t('nav.viewPerm')}</span>
    {:else if canWrite}
      <button
        type="button"
        aria-label={t('nav.folderActions', { name: folder.name })}
        onclick={(e) => {
          e.stopPropagation();
          onOpenContextMenu(e, folder, sharedPerm);
        }}
        class="flex h-7 w-7 lg:h-5 lg:w-5 shrink-0 items-center justify-center rounded text-muted-foreground/70 opacity-100 lg:opacity-0 lg:group-hover:opacity-100 focus:opacity-100 hover:text-foreground transition-opacity cursor-pointer"
      >
        <MoreHorizontal class="h-4 w-4 lg:h-3.5 lg:w-3.5" />
      </button>
    {/if}
  </div>

  {#if isExpanded && children.length > 0}
    <div role="group" transition:smoothSlide={{ duration: 210 }}>
      {#each children as child (child.id)}
        <Self
          folder={child}
          depth={depth + 1}
          {childrenMap}
          {expandedIds}
          {activeFolderId}
          {isFoldersSection}
          {dragItem}
          {dropTargetFolderId}
          {sharedPerm}
          {onSelectFolder}
          {onToggleExpand}
          {onOpenContextMenu}
          {onDragStartFolder}
          {onDragOverFolder}
          {onDragLeaveFolder}
          {onDropOnFolder}
        />
      {/each}
    </div>
  {/if}
</div>
