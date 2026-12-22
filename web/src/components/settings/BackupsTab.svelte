<script lang="ts">
  import { onMount } from 'svelte';
  import { Database } from 'lucide-svelte';
  import { api, type BackupInfo } from '../../lib/api';
  import { formatBytes, formatDate, t, translateError } from '../../lib/i18n/index.svelte';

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
      onToast(translateError(e), 'err');
    }
  }

  onMount(load);

  async function runBackup() {
    creatingBackup = true;
    try {
      await api.createBackup();
      await load();
      onToast(t('backups.created'));
    } catch (err) {
      onToast(translateError(err), 'err');
    } finally {
      creatingBackup = false;
    }
  }
</script>

<section class="rounded-lg border border-border bg-card p-4 space-y-3">
  <div class="flex flex-wrap items-center justify-between gap-2">
    <div class="flex items-center gap-2 text-xs font-medium">
      <Database class="h-4 w-4 text-muted-foreground" />
      <span>{t('backups.title')}</span>
    </div>
    <button
      type="button"
      onclick={runBackup}
      disabled={creatingBackup}
      class="inline-flex h-8 sm:h-7 items-center gap-1 rounded-md border border-border bg-background px-2.5 text-xs hover:bg-accent disabled:opacity-50 cursor-pointer"
    >
      {creatingBackup ? t('backups.backingUp') : t('backups.backupNow')}
    </button>
  </div>
  <p class="text-[11px] text-muted-foreground leading-relaxed">
    {t('backups.descPrefix')} <code class="font-mono text-foreground">VACUUM INTO</code> {t('backups.descKeep')}
    <strong class="font-medium text-foreground">{t('backups.metaOnly')}</strong> {t('backups.metaOnlyDesc')}
  </p>
  <div class="flex flex-wrap gap-x-4 gap-y-1 font-mono text-[11px] text-muted-foreground">
    <span>{t('backups.local', { date: lastLocalBackup ? formatDate(lastLocalBackup) : t('common.never') })}</span>
    <span>{t('backups.cloud', { date: lastCloudBackup ? formatDate(lastCloudBackup) : t('common.never') })}</span>
  </div>

  <div class="divide-y divide-border rounded-md border border-border inset-surface">
    {#if backups.length === 0}
      <p class="p-3 text-xs text-muted-foreground">{t('backups.empty')}</p>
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
