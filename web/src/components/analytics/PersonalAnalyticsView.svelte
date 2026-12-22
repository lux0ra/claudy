<script lang="ts">
  import {
    ArrowLeft,
    Clock,
    Download,
    Eye,
    File as FileIcon,
    Folder,
    FolderOpen,
    HardDrive,
    Pin,
    Star,
    Trash2,
  } from 'lucide-svelte';
  import type { DetailedUserAnalytics } from '../../lib/api';
  import { formatBytes, t, tp } from '../../lib/i18n/index.svelte';

  let {
    data,
    isAdminInspection = false,
    onBack,
    onManageFiles,
  }: {
    data: DetailedUserAnalytics;
    isAdminInspection?: boolean;
    onBack?: () => void;
    onManageFiles?: () => void;
  } = $props();

  const hasQuota = $derived(data.quota_bytes > 0);
  const quotaPct = $derived(hasQuota ? Math.min(100, Math.round((data.storage_used_bytes / data.quota_bytes) * 100)) : 0);
  const totalKindBytes = $derived(Math.max(1, data.by_kind.reduce((a, b) => a + b.bytes, 0)));
  const totalPlacementBytes = $derived(Math.max(1, data.local_logical_bytes + data.oci_logical_bytes));
</script>

<div class="space-y-4 text-xs">
  {#if isAdminInspection}
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-2">
        {#if onBack}
          <button
            type="button"
            onclick={onBack}
            class="inline-flex h-7 items-center gap-1 rounded-md border border-border bg-card px-2.5 text-xs text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"
          >
            <ArrowLeft class="h-3.5 w-3.5" /> {t('analytics.allUsers')}
          </button>
        {/if}
        <span class="font-medium text-foreground">@{data.username}</span>
        <span class="rounded bg-muted px-1.5 py-0.5 text-[10px] uppercase text-muted-foreground">{data.role}</span>
        {#if data.disabled}
          <span class="rounded bg-destructive/15 px-1.5 py-0.5 text-[10px] text-destructive">{t('analytics.disabled')}</span>
        {/if}
      </div>
      {#if onManageFiles}
        <button
          type="button"
          onclick={onManageFiles}
          class="inline-flex h-7 items-center gap-1.5 rounded-md bg-foreground px-2.5 text-xs font-medium text-background hover:opacity-90 cursor-pointer"
        >
          <FolderOpen class="h-3.5 w-3.5" /> {t('users.manageFiles')}
        </button>
      {/if}
    </div>
  {/if}

  <!-- Quota & Logical Storage Summary -->
  <section class="rounded-lg border border-border bg-card p-4 space-y-2.5">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-2 font-medium">
        <HardDrive class="h-4 w-4 text-muted-foreground" />
        <span>{t('analytics.storageAndQuota')}</span>
      </div>
      <div class="font-mono text-xs text-foreground">
        {formatBytes(data.storage_used_bytes)}
        {#if hasQuota}
          <span class="text-muted-foreground"> / {formatBytes(data.quota_bytes)}</span>
          <span class="ml-1.5 text-[11px] text-muted-foreground">({t('analytics.remaining', { size: formatBytes(data.quota_remaining_bytes) })})</span>
        {:else}
          <span class="ml-1.5 text-[11px] text-muted-foreground">&middot; {t('analytics.unlimitedQuota')}</span>
        {/if}
      </div>
    </div>
    {#if hasQuota}
      <div class="h-1.5 w-full overflow-hidden rounded-full bg-muted">
        <div
          class={`h-full rounded-full transition-all ${quotaPct >= 90 ? 'bg-destructive' : 'bg-foreground'}`}
          style={`width: ${quotaPct}%`}
        ></div>
      </div>
    {/if}
    <p class="text-[11px] text-muted-foreground">
      {t('analytics.quotaNote', { username: data.username })}
    </p>
  </section>

  <!-- Core Counters -->
  <section class="grid grid-cols-2 gap-2.5 lg:grid-cols-4">
    <div class="rounded-lg border border-border bg-card p-3">
      <div class="flex items-center justify-between text-muted-foreground">
        <span>{t('analytics.activeFiles')}</span>
        <FileIcon class="h-3.5 w-3.5" />
      </div>
      <div class="mt-1 font-mono text-base font-semibold">{data.active_files}</div>
      <div class="mt-0.5 font-mono text-[11px] text-muted-foreground">{tp('plural.folder', data.folder_count)}</div>
    </div>

    <div class="rounded-lg border border-border bg-card p-3">
      <div class="flex items-center justify-between text-muted-foreground">
        <span>{t('analytics.totalViews')}</span>
        <Eye class="h-3.5 w-3.5" />
      </div>
      <div class="mt-1 font-mono text-base font-semibold">{data.total_views}</div>
      <div class="mt-0.5 text-[11px] text-muted-foreground">{t('analytics.lifetimeOwned')}</div>
    </div>

    <div class="rounded-lg border border-border bg-card p-3">
      <div class="flex items-center justify-between text-muted-foreground">
        <span>{t('analytics.totalDownloads')}</span>
        <Download class="h-3.5 w-3.5" />
      </div>
      <div class="mt-1 font-mono text-base font-semibold">{data.total_downloads}</div>
      <div class="mt-0.5 text-[11px] text-muted-foreground">{t('analytics.lifetimeOwned')}</div>
    </div>

    <div class="rounded-lg border border-border bg-card p-3">
      <div class="flex items-center justify-between text-muted-foreground">
        <span>{t('analytics.trashUsage')}</span>
        <Trash2 class="h-3.5 w-3.5" />
      </div>
      <div class="mt-1 font-mono text-base font-semibold">{formatBytes(data.trash_bytes)}</div>
      <div class="mt-0.5 font-mono text-[11px] text-muted-foreground">{t('analytics.inTrash', { count: data.trash_count })}</div>
    </div>
  </section>

  <!-- Secondary Counters -->
  <section class="grid grid-cols-3 gap-2.5 text-[11px]">
    <div class="flex items-center justify-between rounded-lg border border-border bg-card px-3 py-2.5">
      <span class="inline-flex items-center gap-1.5 text-muted-foreground"><Star class="h-3.5 w-3.5" /> {t('nav.favorites')}</span>
      <span class="font-mono font-medium text-foreground">{data.favorites_count}</span>
    </div>
    <div class="flex items-center justify-between rounded-lg border border-border bg-card px-3 py-2.5">
      <span class="inline-flex items-center gap-1.5 text-muted-foreground"><Pin class="h-3.5 w-3.5" /> {t('time.pinned')}</span>
      <span class="font-mono font-medium text-foreground">{data.pinned_count}</span>
    </div>
    <div class="flex items-center justify-between rounded-lg border border-border bg-card px-3 py-2.5">
      <span class="inline-flex items-center gap-1.5 text-muted-foreground"><Clock class="h-3.5 w-3.5" /> {t('analytics.expiring7d')}</span>
      <span class="font-mono font-medium text-foreground">{data.expiring_soon_count}</span>
    </div>
  </section>

  <!-- Storage Placement & File Types Breakdown -->
  <section class="grid gap-3 md:grid-cols-2">
    <div class="rounded-lg border border-border bg-card p-4 space-y-3">
      <div class="font-medium">{t('analytics.placementLogical')}</div>
      <div class="space-y-2.5 text-[11px]">
        <div class="space-y-1">
          <div class="flex items-center justify-between">
            <span class="text-muted-foreground">{t('analytics.localSsdCount', { files: tp('plural.file', data.local_count) })}</span>
            <span class="font-mono text-foreground">{formatBytes(data.local_logical_bytes)}</span>
          </div>
          <div class="h-1.5 w-full overflow-hidden rounded-full bg-muted">
            <div class="h-full rounded-full bg-foreground" style={`width: ${Math.round((data.local_logical_bytes / totalPlacementBytes) * 100)}%`}></div>
          </div>
        </div>
        <div class="space-y-1">
          <div class="flex items-center justify-between">
            <span class="text-muted-foreground">{t('analytics.objectCount', { files: tp('plural.file', data.oci_count) })}</span>
            <span class="font-mono text-foreground">{formatBytes(data.oci_logical_bytes)}</span>
          </div>
          <div class="h-1.5 w-full overflow-hidden rounded-full bg-muted">
            <div class="h-full rounded-full bg-foreground/70" style={`width: ${Math.round((data.oci_logical_bytes / totalPlacementBytes) * 100)}%`}></div>
          </div>
        </div>
      </div>
    </div>

    <div class="rounded-lg border border-border bg-card p-4 space-y-3">
      <div class="font-medium">{t('analytics.fileTypes')}</div>
      {#if data.by_kind.length === 0}
        <p class="text-[11px] text-muted-foreground">{t('analytics.noActiveFiles')}</p>
      {:else}
        <div class="space-y-2 text-[11px]">
          {#each data.by_kind as row (row.kind)}
            {@const pct = Math.max(2, Math.round((row.bytes / totalKindBytes) * 100))}
            <div class="space-y-1">
              <div class="flex items-center justify-between">
                <span class="capitalize text-muted-foreground">{row.kind} ({row.count})</span>
                <span class="font-mono text-foreground">{formatBytes(row.bytes)}</span>
              </div>
              <div class="h-1.5 w-full overflow-hidden rounded-full bg-muted">
                <div class="h-full rounded-full bg-foreground/80" style={`width: ${pct}%`}></div>
              </div>
            </div>
          {/each}
        </div>
      {/if}
    </div>
  </section>

  <!-- Top Files -->
  <section class="rounded-lg border border-border bg-card p-4 space-y-3">
    <div class="font-medium">{t('analytics.topFiles')}</div>
    {#if data.top_files.length === 0}
      <p class="text-[11px] text-muted-foreground">{t('analytics.noActivity')}</p>
    {:else}
      <div class="divide-y divide-border rounded-md border border-border inset-surface">
        {#each data.top_files as f (f.id)}
          <div class="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs">
            <div class="min-w-0 flex-1">
              <div class="truncate font-medium text-foreground">{f.original_name || f.filename}</div>
              <div class="font-mono text-[10px] text-muted-foreground">{f.id} &middot; {formatBytes(f.size)}</div>
            </div>
            <div class="flex items-center gap-3 font-mono text-[11px] text-muted-foreground">
              <span class="inline-flex items-center gap-1"><Eye class="h-3 w-3" /> {f.views}</span>
              <span class="inline-flex items-center gap-1"><Download class="h-3 w-3" /> {f.downloads}</span>
            </div>
          </div>
        {/each}
      </div>
    {/if}
  </section>
</div>
