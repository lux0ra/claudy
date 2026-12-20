<script lang="ts">
  import { onMount } from 'svelte';
  import { Database } from 'lucide-svelte';
  import { api, type BackupInfo } from '../../lib/api';
  import { formatBytes, formatDate } from '../../lib/utils';

  let { onToast }: { onToast: (msg: string, kind?: 'ok' | 'err') => void } = $props();

  let backups = $state<BackupInfo[]>([]);
  let lastLocalBackup = $state('');
  let lastCloudBackup = $state('');
  let creatingBackup = $state(false);

  async function load() {
    try {
      const bRes = await api.listBackups();
      backups = bRes.backups;
      lastLocalBackup = bRes.last_local_at || '';
      lastCloudBackup = bRes.last_cloud_at || '';
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to load backups', 'err');
    }
  }

  onMount(load);

  async function runBackup() {
    creatingBackup = true;
    try {
      await api.createBackup();
      await load();
      onToast('SQLite backup created & verified');
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Backup failed', 'err');
    } finally {
      creatingBackup = false;
    }
  }
</script>

<section class="rounded-lg border border-border bg-card p-4 space-y-3">
  <div class="flex flex-wrap items-center justify-between gap-2">
    <div class="flex items-center gap-2 text-xs font-medium">
      <Database class="h-4 w-4 text-muted-foreground" />
      <span>SQLite Metadata Backups</span>
    </div>
    <button
      type="button"
      onclick={runBackup}
      disabled={creatingBackup}
      class="inline-flex h-8 sm:h-7 items-center gap-1 rounded-md border border-border bg-background px-2.5 text-xs hover:bg-accent disabled:opacity-50 cursor-pointer"
    >
      {creatingBackup ? 'Backing up...' : 'Backup now'}
    </button>
  </div>
  <p class="text-[11px] text-muted-foreground leading-relaxed">
    Daily verified snapshots via <code class="font-mono text-foreground">VACUUM INTO</code> (keeps last 7 copies).
    <strong class="font-medium text-foreground">Metadata only:</strong> includes SQLite records (files, folders, tags, users, settings, share links), not the physical uploaded file contents on disk or cloud storage.
  </p>
  <div class="flex flex-wrap gap-x-4 gap-y-1 font-mono text-[11px] text-muted-foreground">
    <span>Local: {lastLocalBackup ? formatDate(lastLocalBackup) : 'Never'}</span>
    <span>Cloud: {lastCloudBackup ? formatDate(lastCloudBackup) : 'Never'}</span>
  </div>

  <div class="divide-y divide-border rounded-md border border-border inset-surface">
    {#if backups.length === 0}
      <p class="p-3 text-xs text-muted-foreground">No backups created yet.</p>
    {:else}
      {#each backups as b}
        <div class="flex flex-wrap items-center justify-between gap-1 px-3 py-2 text-xs">
          <span class="font-mono truncate">{b.name}</span>
          <span class="font-mono text-[11px] text-muted-foreground">{formatBytes(b.size)} &middot; {formatDate(b.created_at)}</span>
        </div>
      {/each}
    {/if}
  </div>
</section>
