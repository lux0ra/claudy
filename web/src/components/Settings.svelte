<script lang="ts">
  import { onMount } from 'svelte';
  import { Check, Cloud, Copy, Database, HardDrive, KeyRound, Plus, Trash2 } from 'lucide-svelte';
  import { api, type APIToken, type BackupInfo, type StorageSettings } from '../lib/api';
  import { copyToClipboard, formatBytes, formatDate } from '../lib/utils';

  let { onToast }: { onToast: (msg: string, kind?: 'ok' | 'err') => void } = $props();

  let tokens = $state<APIToken[]>([]);
  let backups = $state<BackupInfo[]>([]);
  let storageCfg = $state<StorageSettings | null>(null);
  let savingStorage = $state(false);
  let tokenName = $state('');
  let tokenExpireDays = $state('0');
  let newSecret = $state('');
  let copiedSecret = $state(false);
  let creatingBackup = $state(false);

  async function load() {
    try {
      const [tRes, bRes, sRes] = await Promise.all([
        api.listTokens(),
        api.listBackups(),
        api.getStorageSettings(),
      ]);
      tokens = tRes.tokens;
      backups = bRes.backups;
      storageCfg = sRes;
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to load settings', 'err');
    }
  }

  async function updateStorage(payload: {
    mode?: string;
    routing_images?: string;
    routing_videos?: string;
    routing_files?: string;
  }) {
    savingStorage = true;
    try {
      await api.updateStorageSettings(payload);
      storageCfg = await api.getStorageSettings();
      onToast('Storage settings updated');
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Storage update failed', 'err');
    } finally {
      savingStorage = false;
    }
  }

  onMount(load);

  async function createToken(e: SubmitEvent) {
    e.preventDefault();
    if (!tokenName.trim()) return;
    try {
      const days = Number(tokenExpireDays);
      const res = await api.createToken({
        name: tokenName.trim(),
        scopes: 'upload',
        expire_days: days > 0 ? days : undefined,
      });
      newSecret = res.secret;
      tokenName = '';
      tokens = [res.token, ...tokens];
      onToast('API token created');
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed creating token', 'err');
    }
  }

  async function revokeToken(id: string) {
    try {
      await api.revokeToken(id);
      tokens = tokens.map((t) => (t.id === id ? { ...t, revoked: true } : t));
      onToast('Token revoked');
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed revoking token', 'err');
    }
  }

  async function runBackup() {
    creatingBackup = true;
    try {
      const info = await api.createBackup();
      backups = [info, ...backups];
      onToast('SQLite backup created & verified');
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Backup failed', 'err');
    } finally {
      creatingBackup = false;
    }
  }

  async function copySecret() {
    if (!newSecret) return;
    await copyToClipboard(newSecret);
    copiedSecret = true;
    setTimeout(() => (copiedSecret = false), 1800);
  }
</script>

<div class="space-y-6">
  <div>
    <h1 class="text-sm font-semibold">Settings</h1>
    <p class="text-xs text-muted-foreground">Storage modes, API tokens, SQLite backups, and client integrations</p>
  </div>

  <!-- Storage Configuration -->
  {#if storageCfg}
    <section class="rounded-lg border border-border bg-card p-4 space-y-3 text-xs">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2 font-medium">
          <HardDrive class="h-4 w-4 text-muted-foreground" />
          <span>Storage Mode</span>
        </div>
        <div class="inline-flex rounded-md border border-border bg-background p-0.5">
          {#each ['local', 'hybrid', 'object'] as m}
            <button
              type="button"
              disabled={savingStorage || (m !== 'local' && !storageCfg.oci_connected)}
              onclick={() => updateStorage({ mode: m })}
              class={`rounded px-2.5 py-1 text-[11px] uppercase font-mono transition-colors cursor-pointer disabled:opacity-40 ${
                storageCfg.mode === m ? 'bg-foreground text-background font-medium' : 'text-muted-foreground hover:text-foreground'
              }`}
            >
              {m}
            </button>
          {/each}
        </div>
      </div>

      <div class="grid grid-cols-1 gap-2 sm:grid-cols-2 text-muted-foreground">
        <div class="rounded-md border border-border bg-background px-3 py-2 space-y-1">
          <div class="flex items-center justify-between text-foreground font-medium">
            <span class="inline-flex items-center gap-1.5"><HardDrive class="h-3.5 w-3.5" /> Local Disk</span>
            <span class="font-mono">{storageCfg.usage.local_count} files</span>
          </div>
          <div class="font-mono text-[11px]">
            {formatBytes(storageCfg.usage.local_physical_bytes)} / {formatBytes(storageCfg.local_limit_bytes)} (OS reserve {formatBytes(storageCfg.min_free_disk)})
          </div>
        </div>

        {#if storageCfg.mode !== 'local'}
          <div class="rounded-md border border-border bg-background px-3 py-2 space-y-1">
            <div class="flex items-center justify-between text-foreground font-medium">
              <span class="inline-flex items-center gap-1.5"><Cloud class="h-3.5 w-3.5" /> Oracle Object Storage</span>
              <span class="font-mono">{storageCfg.oci_connected ? `${storageCfg.usage.oci_count} files` : 'Not connected'}</span>
            </div>
            <div class="font-mono text-[11px] truncate">
              {formatBytes(storageCfg.usage.oci_physical_bytes)} &middot; {storageCfg.oci_screenshots_bucket}, {storageCfg.oci_videos_bucket}
            </div>
          </div>
        {/if}
      </div>

      {#if storageCfg.mode === 'hybrid'}
        <div class="grid grid-cols-3 gap-2 pt-1">
          <div>
            <label class="block text-[11px] text-muted-foreground mb-1" for="set-r-img">Images</label>
            <select
              id="set-r-img"
              value={storageCfg.routing.images}
              onchange={(e) => updateStorage({ routing_images: e.currentTarget.value })}
              class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs"
            >
              <option value="auto">Auto (OCI)</option>
              <option value="oci">OCI</option>
              <option value="local">Local</option>
            </select>
          </div>
          <div>
            <label class="block text-[11px] text-muted-foreground mb-1" for="set-r-vid">Videos</label>
            <select
              id="set-r-vid"
              value={storageCfg.routing.videos}
              onchange={(e) => updateStorage({ routing_videos: e.currentTarget.value })}
              class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs"
            >
              <option value="auto">Auto (Local)</option>
              <option value="local">Local</option>
              <option value="oci">OCI</option>
            </select>
          </div>
          <div>
            <label class="block text-[11px] text-muted-foreground mb-1" for="set-r-files">Other Files</label>
            <select
              id="set-r-files"
              value={storageCfg.routing.files}
              onchange={(e) => updateStorage({ routing_files: e.currentTarget.value })}
              class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs"
            >
              <option value="auto">Auto (Local)</option>
              <option value="local">Local</option>
              <option value="oci">OCI</option>
            </select>
          </div>
        </div>
      {/if}
    </section>
  {/if}

  <!-- API Tokens -->
  <section class="rounded-lg border border-border bg-card p-4 space-y-4">
    <div class="flex items-center gap-2 text-xs font-medium">
      <KeyRound class="h-4 w-4 text-muted-foreground" />
      <span>API Upload Tokens (MacShot, OBS, CLI)</span>
    </div>

    <form onsubmit={createToken} class="flex flex-wrap items-center gap-2">
      <input
        type="text"
        bind:value={tokenName}
        placeholder="Token name (e.g. MacShot, OBS macOS)"
        required
        class="h-8 flex-1 min-w-[180px] rounded-md border border-border bg-background px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
      />
      <select
        bind:value={tokenExpireDays}
        class="h-8 rounded-md border border-border bg-background px-2 text-xs text-foreground"
      >
        <option value="0">Never expires</option>
        <option value="30">30 days</option>
        <option value="90">90 days</option>
        <option value="365">1 year</option>
      </select>
      <button
        type="submit"
        class="inline-flex h-8 items-center gap-1 rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90 cursor-pointer"
      >
        <Plus class="h-3.5 w-3.5" />
        <span>Create Token</span>
      </button>
    </form>

    {#if newSecret}
      <div class="rounded-md border border-emerald-500/40 bg-emerald-500/10 p-3 space-y-1.5 text-xs">
        <p class="font-medium text-emerald-700 dark:text-emerald-300">
          Copy this token now — it will never be shown again:
        </p>
        <div class="flex items-center gap-2">
          <code class="flex-1 truncate rounded bg-background px-2 py-1 font-mono text-[11px]">{newSecret}</code>
          <button
            type="button"
            onclick={copySecret}
            class="inline-flex h-7 items-center gap-1 rounded border border-border bg-card px-2 text-xs hover:bg-accent cursor-pointer"
          >
            {#if copiedSecret}
              <Check class="h-3 w-3 text-emerald-500" /> Copied
            {:else}
              <Copy class="h-3 w-3" /> Copy
            {/if}
          </button>
        </div>
      </div>
    {/if}

    <div class="divide-y divide-border rounded-md border border-border">
      {#if tokens.length === 0}
        <p class="p-3 text-xs text-muted-foreground">No scoped API tokens yet. Your .env UPLOAD_TOKEN continues to work.</p>
      {:else}
        {#each tokens as t (t.id)}
          <div class="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs">
            <div class="min-w-0">
              <div class="flex items-center gap-2">
                <span class="font-medium">{t.name}</span>
                <code class="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground">{t.prefix}...</code>
                {#if t.revoked}
                  <span class="rounded bg-destructive/10 px-1.5 py-0.5 text-[10px] text-destructive">Revoked</span>
                {/if}
              </div>
              <p class="text-[11px] text-muted-foreground">
                Created {formatDate(t.created_at)}
                {#if t.last_used_at} &middot; Last used {formatDate(t.last_used_at)}{/if}
              </p>
            </div>
            {#if !t.revoked}
              <button
                type="button"
                onclick={() => revokeToken(t.id)}
                class="inline-flex h-7 items-center gap-1 rounded border border-border px-2 text-[11px] text-muted-foreground hover:border-destructive hover:text-destructive cursor-pointer"
              >
                <Trash2 class="h-3 w-3" /> Revoke
              </button>
            {/if}
          </div>
        {/each}
      {/if}
    </div>
  </section>

  <!-- SQLite Backups -->
  <section class="rounded-lg border border-border bg-card p-4 space-y-3">
    <div class="flex items-center justify-between">
      <div class="flex items-center gap-2 text-xs font-medium">
        <Database class="h-4 w-4 text-muted-foreground" />
        <span>SQLite Metadata Backups</span>
      </div>
      <button
        type="button"
        onclick={runBackup}
        disabled={creatingBackup}
        class="inline-flex h-7 items-center gap-1 rounded-md border border-border bg-background px-2.5 text-xs hover:bg-accent disabled:opacity-50 cursor-pointer"
      >
        {creatingBackup ? 'Backing up...' : 'Backup now'}
      </button>
    </div>
    <p class="text-[11px] text-muted-foreground">
      Daily consistent snapshots via SQLite VACUUM INTO + integrity check (keeps last 7 copies). Metadata backups do not duplicate media files.
    </p>

    <div class="divide-y divide-border rounded-md border border-border">
      {#if backups.length === 0}
        <p class="p-3 text-xs text-muted-foreground">No backups created yet.</p>
      {:else}
        {#each backups as b}
          <div class="flex items-center justify-between px-3 py-2 text-xs">
            <span class="font-mono">{b.name}</span>
            <span class="font-mono text-muted-foreground">{formatBytes(b.size)} &middot; {formatDate(b.created_at)}</span>
          </div>
        {/each}
      {/if}
    </div>
  </section>

  <!-- Quick Integration Reference -->
  <section class="rounded-lg border border-border bg-card p-4 space-y-2 text-xs">
    <h2 class="font-medium">Client Integration Endpoint</h2>
    <p class="text-muted-foreground">
      MacShot &amp; OBS Upload URL: <code class="rounded bg-muted px-1.5 py-0.5 font-mono text-foreground">{window.location.origin}/api/upload</code>
    </p>
    <p class="text-muted-foreground">
      Header: <code class="rounded bg-muted px-1.5 py-0.5 font-mono text-foreground">X-Upload-Token</code> &middot; Multipart field: <code class="rounded bg-muted px-1.5 py-0.5 font-mono text-foreground">file</code> &middot; URL template: <code class="rounded bg-muted px-1.5 py-0.5 font-mono text-foreground">{'{json:url}'}</code>
    </p>
  </section>
</div>
