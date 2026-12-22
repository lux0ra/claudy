<script lang="ts">
  import { onMount } from 'svelte';
  import { AlertTriangle, FolderOpen, Search, Users } from 'lucide-svelte';
  import {
    api,
    type DetailedUserAnalytics,
    type UserAnalyticsRow,
    type UsersAnalyticsSummary,
  } from '../../lib/api';
  import { formatBytes, t, translateError } from '../../lib/i18n/index.svelte';
  import PersonalAnalyticsView from './PersonalAnalyticsView.svelte';

  let {
    initialUserId = '',
    onManageUserFiles,
  }: {
    initialUserId?: string;
    onManageUserFiles?: (user: { id: string; username: string; role: 'admin' | 'user' }) => void;
  } = $props();

  const PAGE_SIZE = 20;
  let summary = $state<UsersAnalyticsSummary | null>(null);
  let rows = $state<UserAnalyticsRow[]>([]);
  let total = $state(0);
  let q = $state('');
  let sortBy = $state<'storage_used' | 'username' | 'files' | 'quota' | 'quota_usage' | 'views' | 'downloads'>('storage_used');
  let dir = $state<'desc' | 'asc'>('desc');
  let offset = $state(0);
  let loading = $state(true);
  let error = $state('');
  let searchTimer: ReturnType<typeof setTimeout> | null = null;

  let selectedUser = $state<DetailedUserAnalytics | null>(null);
  let loadingDetail = $state(false);

  async function loadTable() {
    loading = true;
    error = '';
    try {
      const res = await api.analyticsUsers({
        q: q.trim() || undefined,
        sort: sortBy,
        dir,
        limit: PAGE_SIZE,
        offset,
      });
      summary = res.summary;
      rows = res.users;
      total = res.total;
    } catch (e) {
      error = translateError(e);
    } finally {
      loading = false;
    }
  }

  async function inspectUser(id: string) {
    loadingDetail = true;
    error = '';
    try {
      selectedUser = await api.analyticsUserDetail(id);
    } catch (e) {
      error = translateError(e);
    } finally {
      loadingDetail = false;
    }
  }

  onMount(async () => {
    await loadTable();
    if (initialUserId) {
      await inspectUser(initialUserId);
    }
  });

  function toggleSort(col: typeof sortBy) {
    if (sortBy === col) {
      dir = dir === 'desc' ? 'asc' : 'desc';
    } else {
      sortBy = col;
      dir = col === 'username' ? 'asc' : 'desc';
    }
    offset = 0;
    loadTable();
  }

  function onSearchInput() {
    if (searchTimer) clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      offset = 0;
      loadTable();
    }, 220);
  }
</script>

{#if loadingDetail}
  <div class="flex justify-center py-12">
    <div class="h-6 w-6 animate-spin rounded-full border-2 border-border border-t-foreground"></div>
  </div>
{:else if selectedUser}
  <PersonalAnalyticsView
    data={selectedUser}
    isAdminInspection={true}
    onBack={() => (selectedUser = null)}
    onManageFiles={onManageUserFiles
      ? () => onManageUserFiles({ id: selectedUser!.user_id, username: selectedUser!.username, role: selectedUser!.role })
      : undefined}
  />
{:else}
  <div class="space-y-4 text-xs">
    {#if error}
      <div class="rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-destructive">{error}</div>
    {/if}

    {#if summary}
      <section class="grid grid-cols-2 gap-2.5 lg:grid-cols-6">
        <div class="rounded-lg border border-border bg-card p-3">
          <div class="text-[11px] text-muted-foreground">{t('analytics.totalAccounts')}</div>
          <div class="mt-1 font-mono text-base font-semibold">{summary.total_accounts}</div>
        </div>
        <div class="rounded-lg border border-border bg-card p-3">
          <div class="text-[11px] text-muted-foreground">{t('analytics.enabledDisabled')}</div>
          <div class="mt-1 font-mono text-base font-semibold">
            {summary.enabled_accounts} <span class="text-xs font-normal text-muted-foreground">/ {summary.disabled_accounts}</span>
          </div>
        </div>
        <div class="rounded-lg border border-border bg-card p-3">
          <div class="text-[11px] text-muted-foreground">{t('analytics.totalUserFiles')}</div>
          <div class="mt-1 font-mono text-base font-semibold">{summary.total_user_files}</div>
        </div>
        <div class="rounded-lg border border-border bg-card p-3">
          <div class="text-[11px] text-muted-foreground">{t('analytics.logicalStorage')}</div>
          <div class="mt-1 font-mono text-base font-semibold">{formatBytes(summary.total_logical_bytes)}</div>
          {#if (summary.total_reserved_bytes ?? 0) > 0}
            <div class="mt-0.5 font-mono text-[10px] text-muted-foreground">{t('analytics.reservedMeta', { size: formatBytes(summary.total_reserved_bytes ?? 0) })}</div>
          {/if}
        </div>
        <div class="rounded-lg border border-border bg-card p-3">
          <div class="text-[11px] text-muted-foreground">{t('analytics.limitedQuota')}</div>
          <div class="mt-1 font-mono text-base font-semibold">{summary.limited_quota_count}</div>
        </div>
        <div class="rounded-lg border border-border bg-card p-3">
          <div class="flex items-center justify-between text-[11px] text-muted-foreground">
            <span>{t('analytics.nearQuota')}</span>
            {#if summary.near_quota_count > 0}<AlertTriangle class="h-3.5 w-3.5 text-amber-500" />{/if}
          </div>
          <div class="mt-1 font-mono text-base font-semibold">{summary.near_quota_count}</div>
        </div>
      </section>
    {/if}

    <section class="rounded-lg border border-border bg-card p-4 space-y-3">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2 font-medium">
          <Users class="h-4 w-4 text-muted-foreground" />
          <span>{t('analytics.accountsBreakdown', { count: total })}</span>
        </div>
        <div class="relative">
          <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
          <input
            type="text"
            bind:value={q}
            oninput={onSearchInput}
            placeholder={t('analytics.searchUsername')}
            class="h-7 w-44 sm:w-56 rounded-md border border-border bg-background pl-8 pr-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
          />
        </div>
      </div>

      {#if loading && rows.length === 0}
        <p class="py-4 text-muted-foreground">{t('analytics.loadingUsers')}</p>
      {:else if rows.length === 0}
        <p class="py-4 text-muted-foreground">{t('analytics.noMatchingAccounts')}</p>
      {:else}
        <div class="overflow-x-auto rounded-md border border-border inset-surface">
          <table class="w-full text-left text-xs">
            <thead class="border-b border-border bg-muted/30 text-[11px] text-muted-foreground">
              <tr>
                <th class="px-3 py-2 font-medium"><button type="button" onclick={() => toggleSort('username')} class="hover:text-foreground cursor-pointer">{t('analytics.colUsername')}</button></th>
                <th class="px-3 py-2 font-medium">{t('analytics.colStatus')}</th>
                <th class="px-3 py-2 font-medium text-right"><button type="button" onclick={() => toggleSort('files')} class="hover:text-foreground cursor-pointer">{t('analytics.colFiles')}</button></th>
                <th class="px-3 py-2 font-medium text-right"><button type="button" onclick={() => toggleSort('storage_used')} class="hover:text-foreground cursor-pointer">{t('analytics.colStorageUsed')}</button></th>
                <th class="px-3 py-2 font-medium text-right"><button type="button" onclick={() => toggleSort('quota')} class="hover:text-foreground cursor-pointer">{t('analytics.colQuota')}</button></th>
                <th class="px-3 py-2 font-medium text-right"><button type="button" onclick={() => toggleSort('quota_usage')} class="hover:text-foreground cursor-pointer">{t('analytics.colUsage')}</button></th>
                <th class="px-3 py-2 font-medium text-right"><button type="button" onclick={() => toggleSort('views')} class="hover:text-foreground cursor-pointer">{t('analytics.colViews')}</button></th>
                <th class="px-3 py-2 font-medium text-right"><button type="button" onclick={() => toggleSort('downloads')} class="hover:text-foreground cursor-pointer">{t('analytics.colDownloads')}</button></th>
                <th class="px-3 py-2 text-right"></th>
              </tr>
            </thead>
            <tbody class="divide-y divide-border">
              {#each rows as row (row.id)}
                <tr class="hover:bg-muted/20 transition-colors">
                  <td class="px-3 py-2">
                    <button
                      type="button"
                      onclick={() => inspectUser(row.id)}
                      class="font-medium text-foreground hover:underline cursor-pointer"
                    >
                      @{row.username}
                    </button>
                  </td>
                  <td class="px-3 py-2">
                    {#if row.disabled}
                      <span class="rounded bg-destructive/15 px-1.5 py-0.5 text-[10px] text-destructive">{t('analytics.disabled')}</span>
                    {:else}
                      <span class="text-muted-foreground">{t('analytics.active')}</span>
                    {/if}
                  </td>
                  <td class="px-3 py-2 text-right font-mono text-muted-foreground">{row.file_count}</td>
                  <td class="px-3 py-2 text-right font-mono">{formatBytes(row.storage_used_bytes)}</td>
                  <td class="px-3 py-2 text-right font-mono text-muted-foreground">{row.quota_bytes > 0 ? formatBytes(row.quota_bytes) : t('common.unlimited')}</td>
                  <td class="px-3 py-2 text-right font-mono">
                    {#if row.quota_bytes > 0}
                      <span class={row.quota_usage_pct >= 85 ? 'text-destructive font-medium' : 'text-muted-foreground'}>
                        {row.quota_usage_pct.toFixed(0)}%
                      </span>
                    {:else}
                      <span class="text-muted-foreground">&mdash;</span>
                    {/if}
                  </td>
                  <td class="px-3 py-2 text-right font-mono text-muted-foreground">{row.views}</td>
                  <td class="px-3 py-2 text-right font-mono text-muted-foreground">{row.downloads}</td>
                  <td class="px-3 py-2 text-right whitespace-nowrap">
                    <button
                      type="button"
                      onclick={() => inspectUser(row.id)}
                      class="rounded border border-border px-2 py-1 text-[11px] hover:bg-accent cursor-pointer"
                    >
                      {t('common.view')}
                    </button>
                    {#if onManageUserFiles && row.role !== 'admin'}
                      <button
                        type="button"
                        onclick={() => onManageUserFiles({ id: row.id, username: row.username, role: row.role })}
                        title={t('files.managingUser', { username: row.username })}
                        class="ml-1 inline-flex items-center rounded border border-border px-2 py-1 text-[11px] hover:bg-accent cursor-pointer"
                      >
                        <FolderOpen class="h-3 w-3" />
                      </button>
                    {/if}
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>

        {#if total > PAGE_SIZE}
          <div class="flex items-center justify-between pt-1 text-[11px] text-muted-foreground">
            <span>{t('files.pageInfo', { from: offset + 1, to: Math.min(total, offset + rows.length), total })}</span>
            <div class="flex items-center gap-1.5">
              <button
                type="button"
                disabled={offset === 0}
                onclick={() => { offset = Math.max(0, offset - PAGE_SIZE); loadTable(); }}
                class="h-7 rounded border border-border px-2.5 hover:bg-accent disabled:opacity-40 cursor-pointer"
              >
                {t('files.prevPage')}
              </button>
              <button
                type="button"
                disabled={offset + PAGE_SIZE >= total}
                onclick={() => { offset += PAGE_SIZE; loadTable(); }}
                class="h-7 rounded border border-border px-2.5 hover:bg-accent disabled:opacity-40 cursor-pointer"
              >
                {t('files.nextPage')}
              </button>
            </div>
          </div>
        {/if}
      {/if}
    </section>
  </div>
{/if}
