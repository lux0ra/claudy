<script lang="ts">
  import { onDestroy } from 'svelte';
  import { fade } from 'svelte/transition';
  import {
    BarChart3,
    Clock,
    File as FileIcon,
    Folder,
    FolderPlus,
    Link2,
    Moon,
    Search,
    Settings,
    Star,
    StickyNote,
    Tag,
    Trash2,
    Upload,
    X,
  } from 'lucide-svelte';
  import { api, type FileItem, type FolderItem, type TagItem } from '../lib/api';
  import { formatBytes, t } from '../lib/i18n/index.svelte';

  let {
    open = false,
    canUpload = true,
    managedUserId = '',
    folders = [],
    tags = [],
    onClose,
    onNavigateTab,
    onSelectSection,
    onOpenFolder,
    onSelectTag,
    onUpload,
    onUploadUrl,
    onNewNote,
    onNewFolder,
    onToggleTheme,
  }: {
    open: boolean;
    canUpload?: boolean;
    managedUserId?: string;
    folders: FolderItem[];
    tags: TagItem[];
    onClose: () => void;
    onNavigateTab: (tab: 'files' | 'analytics' | 'settings') => void;
    onSelectSection: (s: 'all' | 'recent' | 'favorites' | 'trash') => void;
    onOpenFolder: (id: string) => void;
    onSelectTag: (id: string) => void;
    onUpload: () => void;
    onUploadUrl?: () => void;
    onNewNote: () => void;
    onNewFolder: () => void;
    onToggleTheme: () => void;
  } = $props();

  interface PaletteItem {
    id: string;
    group: string;
    label: string;
    meta?: string;
    kind: 'action' | 'nav' | 'folder' | 'tag' | 'file';
    icon: typeof Search;
    run: () => void;
  }

  let query = $state('');
  let selectedIdx = $state(0);
  let fileResults = $state<FileItem[]>([]);
  let searching = $state(false);
  let inputEl = $state<HTMLInputElement | null>(null);
  let listEl = $state<HTMLDivElement | null>(null);
  let searchTimer: ReturnType<typeof setTimeout> | null = null;
  let searchSeq = 0;
  let prevFocused: HTMLElement | null = null;

  $effect(() => {
    if (open) {
      prevFocused = document.activeElement instanceof HTMLElement ? document.activeElement : null;
      query = '';
      selectedIdx = 0;
      fileResults = [];
      document.body.style.overflow = 'hidden';
      requestAnimationFrame(() => inputEl?.focus());
      return () => {
        document.body.style.overflow = '';
        prevFocused?.focus?.();
      };
    }
  });

  $effect(() => {
    if (!open) return;
    const q = query.trim();
    if (searchTimer) clearTimeout(searchTimer);
    if (!q) {
      fileResults = [];
      searching = false;
      return;
    }
    searching = true;
    const seq = ++searchSeq;
    searchTimer = setTimeout(async () => {
      try {
        const res = await api.listFiles({ q, limit: 8 });
        if (seq === searchSeq) fileResults = res.files;
      } catch {
        if (seq === searchSeq) fileResults = [];
      } finally {
        if (seq === searchSeq) searching = false;
      }
    }, 150);
    return () => {
      if (searchTimer) clearTimeout(searchTimer);
      searchSeq++;
    };
  });

  onDestroy(() => {
    if (searchTimer) clearTimeout(searchTimer);
  });

  function exec(fn: () => void) {
    onClose();
    fn();
  }

  const items = $derived.by((): PaletteItem[] => {
    const q = query.trim().toLowerCase();
    const out: PaletteItem[] = [];

    const actions: PaletteItem[] = [
      ...(canUpload
        ? [
            { id: 'act-upload', group: t('cmd.groupActions'), label: t('cmd.actionUpload'), kind: 'action' as const, icon: Upload, run: () => exec(onUpload) },
            ...(onUploadUrl
              ? [{ id: 'act-url', group: t('cmd.groupActions'), label: t('cmd.actionUploadUrl'), kind: 'action' as const, icon: Link2, run: () => exec(onUploadUrl) }]
              : []),
            { id: 'act-note', group: t('cmd.groupActions'), label: t('cmd.actionNewNote'), kind: 'action' as const, icon: StickyNote, run: () => exec(onNewNote) },
            { id: 'act-folder', group: t('cmd.groupActions'), label: t('cmd.actionNewFolder'), kind: 'action' as const, icon: FolderPlus, run: () => exec(onNewFolder) },
          ]
        : []),
      { id: 'act-theme', group: t('cmd.groupActions'), label: t('cmd.actionToggleTheme'), kind: 'action', icon: Moon, run: () => exec(onToggleTheme) },
    ];
    for (const a of actions) {
      if (!q || a.label.toLowerCase().includes(q)) out.push(a);
    }

    const navs: PaletteItem[] = [
      { id: 'nav-all', group: t('cmd.groupNavigation'), label: t('nav.allFiles'), kind: 'nav', icon: FileIcon, run: () => exec(() => { onNavigateTab('files'); onSelectSection('all'); }) },
      { id: 'nav-fav', group: t('cmd.groupNavigation'), label: t('nav.favorites'), kind: 'nav', icon: Star, run: () => exec(() => { onNavigateTab('files'); onSelectSection('favorites'); }) },
      { id: 'nav-rec', group: t('cmd.groupNavigation'), label: t('nav.recent'), kind: 'nav', icon: Clock, run: () => exec(() => { onNavigateTab('files'); onSelectSection('recent'); }) },
      { id: 'nav-trash', group: t('cmd.groupNavigation'), label: t('nav.trash'), kind: 'nav', icon: Trash2, run: () => exec(() => { onNavigateTab('files'); onSelectSection('trash'); }) },
      { id: 'nav-analytics', group: t('cmd.groupNavigation'), label: t('nav.analytics'), kind: 'nav', icon: BarChart3, run: () => exec(() => onNavigateTab('analytics')) },
      { id: 'nav-settings', group: t('cmd.groupNavigation'), label: t('nav.settings'), kind: 'nav', icon: Settings, run: () => exec(() => onNavigateTab('settings')) },
    ];
    for (const n of navs) {
      if (!q || n.label.toLowerCase().includes(q)) out.push(n);
    }

    const matchedFolders = folders
      .filter((f) => !q || f.name.toLowerCase().includes(q))
      .slice(0, q ? 6 : 4);
    for (const f of matchedFolders) {
      out.push({
        id: `fld-${f.id}`,
        group: t('cmd.groupFolders'),
        label: f.name,
        kind: 'folder',
        icon: Folder,
        run: () => exec(() => { onNavigateTab('files'); onOpenFolder(f.id); }),
      });
    }

    const matchedTags = tags
      .filter((tg) => !q || tg.name.toLowerCase().includes(q))
      .slice(0, q ? 6 : 4);
    for (const tg of matchedTags) {
      out.push({
        id: `tag-${tg.id}`,
        group: t('cmd.groupTags'),
        label: `#${tg.name}`,
        kind: 'tag',
        icon: Tag,
        run: () => exec(() => { onNavigateTab('files'); onSelectTag(tg.id); }),
      });
    }

    const suffix = managedUserId ? `?as_user=${encodeURIComponent(managedUserId)}` : '';
    for (const f of fileResults) {
      out.push({
        id: `file-${f.id}`,
        group: t('cmd.groupFiles'),
        label: f.original_name || f.filename,
        meta: formatBytes(f.size),
        kind: 'file',
        icon: FileIcon,
        run: () => exec(() => { window.location.href = `/${f.id}${suffix}`; }),
      });
    }

    return out;
  });

  $effect(() => {
    if (selectedIdx >= items.length) {
      selectedIdx = Math.max(0, items.length - 1);
    }
  });

  $effect(() => {
    if (!open || !listEl) return;
    const active = listEl.querySelector(`[data-idx="${selectedIdx}"]`) as HTMLElement | null;
    active?.scrollIntoView?.({ block: 'nearest' });
  });

  // Lock background page scroll while the palette is open to stop trackpad/wheel scroll chaining.
  $effect(() => {
    if (!open || typeof document === 'undefined') return;
    const prevHtml = document.documentElement.style.overflow;
    const prevBody = document.body.style.overflow;
    document.documentElement.style.overflow = 'hidden';
    document.body.style.overflow = 'hidden';
    return () => {
      document.documentElement.style.overflow = prevHtml;
      document.body.style.overflow = prevBody;
    };
  });

  function onKeydown(e: KeyboardEvent) {
    if (!open) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      onClose();
    } else if (e.key === 'Tab') {
      // Keep keyboard focus trapped inside the command palette while open.
      e.preventDefault();
      e.stopPropagation();
      inputEl?.focus();
    } else if (e.key === 'ArrowDown') {
      e.preventDefault();
      e.stopPropagation();
      selectedIdx = items.length ? (selectedIdx + 1) % items.length : 0;
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      e.stopPropagation();
      selectedIdx = items.length ? (selectedIdx - 1 + items.length) % items.length : 0;
    } else if (e.key === 'Enter' && items[selectedIdx]) {
      e.preventDefault();
      e.stopPropagation();
      items[selectedIdx].run();
    }
  }
</script>

<svelte:window onkeydown={onKeydown} />

{#if open}
  <div
    role="presentation"
    transition:fade={{ duration: 140 }}
    onclick={onClose}
    class="fixed inset-0 z-50 flex items-start sm:items-center justify-center bg-black/50 px-3 pt-[calc(1rem+env(safe-area-inset-top,0px))] sm:p-6 backdrop-blur-sm overscroll-contain"
  >
    <div
      role="dialog"
      aria-modal="true"
      aria-label={t('cmd.placeholder')}
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={onKeydown}
      class="w-full max-w-xl overflow-hidden rounded-2xl border border-border bg-card shadow-2xl"
    >
      <div class="flex items-center gap-3 border-b border-border/70 px-4 py-3.5">
        <Search class="h-4 w-4 shrink-0 text-muted-foreground/80" />
        <input
          bind:this={inputEl}
          type="text"
          role="combobox"
          aria-expanded="true"
          aria-controls="cmd-palette-listbox"
          aria-activedescendant={items[selectedIdx] ? `cmd-opt-${items[selectedIdx].id}` : undefined}
          bind:value={query}
          placeholder={t('cmd.placeholder')}
          class="w-full bg-transparent text-sm text-foreground placeholder:text-muted-foreground/70 !outline-none focus:!outline-none focus-visible:!outline-none"
        />
        {#if searching}
          <div class="h-3.5 w-3.5 shrink-0 animate-spin rounded-full border-2 border-border border-t-foreground"></div>
        {/if}
        <kbd class="hidden sm:inline-flex items-center rounded-md bg-muted/70 px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground/80">{'Esc'}</kbd>
        <button
          type="button"
          onclick={onClose}
          aria-label={t('common.close')}
          class="sm:hidden inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"
        >
          <X class="h-4 w-4" />
        </button>
      </div>

      <div
        bind:this={listEl}
        id="cmd-palette-listbox"
        role="listbox"
        class="max-h-[min(60vh,460px)] overflow-y-auto overscroll-contain p-2"
      >
        {#if items.length === 0}
          <p class="px-3 py-10 text-center text-xs text-muted-foreground">{t('cmd.noResults')}</p>
        {:else}
          {#each items as item, idx (item.id)}
            {@const showGroup = idx === 0 || items[idx - 1].group !== item.group}
            {@const Icon = item.icon}
            {#if showGroup}
              <div class={`px-3 pb-1 text-[10px] font-medium uppercase tracking-wider text-muted-foreground/70 ${idx === 0 ? 'pt-1' : 'pt-3'}`}>
                {item.group}
              </div>
            {/if}
            <button
              id={`cmd-opt-${item.id}`}
              type="button"
              role="option"
              aria-selected={selectedIdx === idx}
              data-idx={idx}
              onmouseenter={() => (selectedIdx = idx)}
              onclick={item.run}
              class={`flex w-full items-center justify-between gap-3 rounded-lg px-3 py-2 text-left text-[13px] transition-colors cursor-pointer !outline-none focus-visible:!outline-none ${
                selectedIdx === idx ? 'bg-accent text-foreground font-medium' : 'text-foreground/85 hover:bg-accent/55'
              }`}
            >
              <span class="flex min-w-0 items-center gap-2.5">
                <Icon class={`h-4 w-4 shrink-0 ${selectedIdx === idx ? 'text-foreground' : 'text-muted-foreground/80'}`} />
                <span class="truncate">{item.label}</span>
              </span>
              {#if item.meta}
                <span class="shrink-0 font-mono text-[11px] text-muted-foreground">{item.meta}</span>
              {/if}
            </button>
          {/each}
        {/if}
      </div>

      <div class="hidden sm:flex items-center justify-between border-t border-border/70 bg-muted/25 px-4 py-2 text-[11px] text-muted-foreground/80">
        <span>{t('cmd.hint')}</span>
      </div>
    </div>
  </div>
{/if}
