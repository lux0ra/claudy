<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Check, Cloud, Copy, Database, Download, ExternalLink, HardDrive, KeyRound, LogOut, Plus, RefreshCw, ShieldAlert, Trash2 } from 'lucide-svelte';
  import { api, type APIToken, type BackupInfo, type StorageSettings, type TrashSettings, type UpdateMode, type UpdateStatus, type UserProfile } from '../lib/api';
  import { copyToClipboard, formatBytes, formatDate } from '../lib/utils';
  import UsersSettings from './UsersSettings.svelte';

  let {
    currentUser = null,
    quotaUsedBytes = 0,
    onToast,
    onLogoutAll,
    onMultiUserChanged,
  }: {
    currentUser?: UserProfile | null;
    quotaUsedBytes?: number;
    onToast: (msg: string, kind?: 'ok' | 'err') => void;
    onLogoutAll?: () => void;
    onMultiUserChanged?: (enabled: boolean, mode: 'closed' | 'invite' | 'open') => void;
  } = $props();

  const isAdmin = $derived(!currentUser || currentUser.role === 'admin');

  const UPDATE_MODES: Array<{ value: UpdateMode; label: string; desc: string }> = [
    { value: 'manual', label: 'Manual', desc: 'Check and install updates manually' },
    { value: 'notify', label: 'Notify', desc: 'Check automatically every 24 hours' },
    { value: 'auto_patch', label: 'Auto Patch', desc: 'Automatically install stable patches' },
    { value: 'auto_all', label: 'Auto All', desc: 'Automatically install all stable releases' },
  ];

  const INSTALL_UPDATE_STATES = new Set(['downloading', 'verifying', 'backing_up', 'applying', 'restarting']);

  let tokens = $state<APIToken[]>([]);
  let backups = $state<BackupInfo[]>([]);
  let lastLocalBackup = $state('');
  let lastCloudBackup = $state('');
  let storageCfg = $state<StorageSettings | null>(null);
  let trashCfg = $state<TrashSettings | null>(null);
  let savingTrash = $state(false);
  let updateStatus = $state<UpdateStatus | null>(null);
  let savingUpdateMode = $state(false);
  let checkingUpdate = $state(false);
  let installingUpdate = $state(false);
  let reconnecting = $state(false);
  let updatePollTimer: ReturnType<typeof setInterval> | null = null;
  let versionBeforeUpdate = $state('');
  let savingStorage = $state(false);
  let showS3Editor = $state(false);
  let s3Preset = $state('aws');
  let s3Endpoint = $state('');
  let s3Region = $state('us-east-1');
  let s3AccessKey = $state('');
  let s3SecretKey = $state('');
  let s3ForcePathStyle = $state(false);
  let s3ScreenshotsBucket = $state('screenshots');
  let s3VideosBucket = $state('videos');
  let s3FilesBucket = $state('');
  let s3Testing = $state(false);
  let s3TestMsg = $state('');
  let tokenName = $state('');
  let tokenExpireDays = $state('0');
  let newSecret = $state('');
  let copiedSecret = $state(false);
  let copiedEndpoint = $state(false);
  let creatingBackup = $state(false);

  async function load() {
    try {
      if (!isAdmin) {
        const tRes = await api.listTokens();
        tokens = tRes.tokens;
        return;
      }
      const [tRes, bRes, sRes, uRes, trRes] = await Promise.all([
        api.listTokens(),
        api.listBackups(),
        api.getStorageSettings(),
        api.getUpdateStatus().catch(() => null),
        api.getTrashSettings().catch(() => null),
      ]);
      tokens = tRes.tokens;
      backups = bRes.backups;
      lastLocalBackup = bRes.last_local_at || '';
      lastCloudBackup = bRes.last_cloud_at || '';
      storageCfg = sRes;
      if (trRes) trashCfg = trRes;
      if (uRes) {
        updateStatus = uRes;
        if (INSTALL_UPDATE_STATES.has(uRes.state)) startUpdatePoll();
      }
      if (sRes.s3_provider_preset) s3Preset = sRes.s3_provider_preset;
      if (sRes.s3_endpoint) s3Endpoint = sRes.s3_endpoint;
      if (sRes.s3_region) s3Region = sRes.s3_region;
      if (sRes.s3_force_path_style !== undefined) s3ForcePathStyle = sRes.s3_force_path_style;
      if (sRes.s3_screenshots_bucket) s3ScreenshotsBucket = sRes.s3_screenshots_bucket;
      if (sRes.s3_videos_bucket) s3VideosBucket = sRes.s3_videos_bucket;
      if (sRes.s3_files_bucket) s3FilesBucket = sRes.s3_files_bucket;
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to load settings', 'err');
    }
  }

  function stopUpdatePoll() {
    if (updatePollTimer) {
      clearInterval(updatePollTimer);
      updatePollTimer = null;
    }
  }

  function startUpdatePoll() {
    stopUpdatePoll();
    if (!versionBeforeUpdate && updateStatus?.current_version) {
      versionBeforeUpdate = updateStatus.current_version;
    }
    updatePollTimer = setInterval(async () => {
      try {
        const st = await api.getUpdateStatus();
        reconnecting = false;
        updateStatus = st;
        if (!INSTALL_UPDATE_STATES.has(st.state)) {
          installingUpdate = false;
          stopUpdatePoll();
          if (versionBeforeUpdate && st.current_version !== versionBeforeUpdate) {
            onToast(`Updated to v${st.current_version} — reloading...`);
            setTimeout(() => window.location.reload(), 1200);
          } else if (st.state === 'succeeded' || st.last_result?.startsWith('Updated')) {
            onToast(st.last_result || 'Update installed');
          } else if (st.state === 'failed' || st.state === 'rolled_back') {
            onToast(st.last_error || st.message || 'Update failed', 'err');
          }
          versionBeforeUpdate = '';
        }
      } catch {
        // Expected briefly while the systemd service restarts.
        reconnecting = true;
      }
    }, 1200);
  }

  async function setUpdateMode(mode: UpdateMode) {
    savingUpdateMode = true;
    try {
      updateStatus = await api.setUpdateMode(mode);
      onToast('Update mode saved');
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed to save update mode', 'err');
    } finally {
      savingUpdateMode = false;
    }
  }

  async function checkUpdates() {
    checkingUpdate = true;
    try {
      const st = await api.checkForUpdates();
      updateStatus = st;
      onToast(st.update_available ? `Claudy v${st.available_version} is available` : 'Claudy is up to date');
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Update check failed', 'err');
      try {
        updateStatus = await api.getUpdateStatus();
      } catch { /* ignore */ }
    } finally {
      checkingUpdate = false;
    }
  }

  async function downloadAndInstall() {
    versionBeforeUpdate = updateStatus?.current_version || '';
    installingUpdate = true;
    try {
      updateStatus = await api.installUpdate();
      startUpdatePoll();
      onToast('Update started — verifying signature and preparing backup');
    } catch (err) {
      installingUpdate = false;
      versionBeforeUpdate = '';
      onToast(err instanceof Error ? err.message : 'Failed to start update', 'err');
    }
  }

  async function saveTrashSettings(payload: { enabled?: boolean; retention_days?: number }) {
    savingTrash = true;
    try {
      trashCfg = await api.updateTrashSettings(payload);
      onToast('Trash settings updated');
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed to save trash settings', 'err');
    } finally {
      savingTrash = false;
    }
  }

  onDestroy(stopUpdatePoll);

  async function updateStorage(payload: {
    mode?: string;
    object_provider?: string;
    routing_images?: string;
    routing_videos?: string;
    routing_files?: string;
    s3?: Record<string, unknown>;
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

  async function testS3Connection() {
    s3Testing = true;
    s3TestMsg = '';
    try {
      const res = await api.adminTestS3({
        provider_preset: s3Preset,
        endpoint: s3Endpoint,
        region: s3Region,
        access_key_id: s3AccessKey,
        secret_access_key: s3SecretKey,
        force_path_style: s3ForcePathStyle,
        screenshots_bucket: s3ScreenshotsBucket,
        videos_bucket: s3VideosBucket,
        files_bucket: s3FilesBucket || s3ScreenshotsBucket,
        test_bucket: s3ScreenshotsBucket,
      });
      s3TestMsg = res.ok ? `Connected (${res.region} · read/write verified)` : res.error || 'Test failed';
    } catch (err) {
      s3TestMsg = err instanceof Error ? err.message : 'Test failed';
    } finally {
      s3Testing = false;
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
      await api.createBackup();
      const bRes = await api.listBackups();
      backups = bRes.backups;
      lastLocalBackup = bRes.last_local_at || '';
      lastCloudBackup = bRes.last_cloud_at || '';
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
  async function copyEndpoint() {
    if (await copyToClipboard(`${window.location.origin}/api/upload`)) {
      copiedEndpoint = true;
      setTimeout(() => (copiedEndpoint = false), 1800);
    }
  }
</script>

<div class="space-y-6">
  <div>
    <h1 class="text-sm font-semibold">Settings</h1>
    <p class="text-xs text-muted-foreground">
      {isAdmin ? 'Updates, storage, accounts, access tokens, backups, and session security' : 'Account, personal upload tokens, and session security'}
    </p>
  </div>

  <!-- Account & Multi-user -->
  <UsersSettings {currentUser} {quotaUsedBytes} {onToast} {onMultiUserChanged} />

  <!-- Group 1: System & Updates (Admin only) -->
  {#if isAdmin}
  <div class="space-y-2.5">
    <h2 class="text-[11px] font-medium uppercase tracking-wider text-muted-foreground px-0.5">System &amp; Updates</h2>
  <!-- Software Update -->
  {#if updateStatus}
    {@const isChecking = checkingUpdate || !!updateStatus.checking}
    {@const isInstalling = installingUpdate || INSTALL_UPDATE_STATES.has(updateStatus.state)}
    {@const isBusy = isChecking || isInstalling}
    {@const canInstall = updateStatus.update_available && updateStatus.supported && updateStatus.helper_ready && updateStatus.signing_key_configured && !isBusy}
    <section class="rounded-lg border border-border bg-card p-4 space-y-3 text-xs">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2 font-medium">
          <RefreshCw class={`h-4 w-4 text-muted-foreground ${isBusy ? 'animate-spin' : ''}`} />
          <span>Software Update</span>
        </div>
        <div class="inline-flex flex-wrap rounded-md border border-border bg-background p-0.5">
          {#each UPDATE_MODES as opt}
            <button
              type="button"
              disabled={savingUpdateMode || isBusy}
              title={opt.desc}
              onclick={() => setUpdateMode(opt.value)}
              class={`rounded px-2.5 py-1 text-[11px] transition-colors cursor-pointer disabled:opacity-40 ${
                updateStatus.mode === opt.value
                  ? 'bg-foreground text-background font-medium'
                  : 'text-muted-foreground hover:text-foreground'
              }`}
            >
              {opt.label}
            </button>
          {/each}
        </div>
      </div>

      <div class="grid grid-cols-1 gap-2 sm:grid-cols-2 text-muted-foreground">
        <div class="rounded-md border border-border bg-background px-3 py-2 space-y-1">
          <div class="flex items-center justify-between text-foreground font-medium">
            <span>Current Version</span>
            <span class="font-mono">v{updateStatus.current_version}</span>
          </div>
          <div class="font-mono text-[11px]">
            {updateStatus.os}/{updateStatus.arch} &middot; github.com/lux0ra/claudy
          </div>
        </div>

        <div class="rounded-md border border-border bg-background px-3 py-2 space-y-1">
          <div class="flex items-center justify-between text-foreground font-medium">
            <span>Available Version</span>
            {#if updateStatus.update_available && updateStatus.available_version}
              <span class="rounded bg-emerald-500/15 px-1.5 py-0.5 font-mono text-[11px] text-emerald-700 dark:text-emerald-300">
                v{updateStatus.available_version}
              </span>
            {:else if !updateStatus.last_check}
              <span class="font-mono text-muted-foreground">Not checked</span>
            {:else if updateStatus.last_error}
              <span class="font-mono text-destructive">Check failed</span>
            {:else}
              <span class="font-mono text-muted-foreground">Up to date</span>
            {/if}
          </div>
          <div class="font-mono text-[11px]">
            {#if updateStatus.last_check}
              Last checked {formatDate(updateStatus.last_check)}
            {:else}
              Not checked yet
            {/if}
          </div>
        </div>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-2">
        <p class="text-[11px] text-muted-foreground">
          {UPDATE_MODES.find((m) => m.value === updateStatus?.mode)?.desc || 'Check automatically every 24 hours'}
        </p>
        <div class="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onclick={checkUpdates}
            disabled={isBusy}
            class="inline-flex h-7 items-center gap-1.5 rounded-md border border-border bg-background px-2.5 text-xs hover:bg-accent disabled:opacity-50 cursor-pointer"
          >
            <RefreshCw class={`h-3 w-3 ${isChecking ? 'animate-spin' : ''}`} />
            <span>{isChecking ? 'Checking...' : 'Check for updates'}</span>
          </button>
          <button
            type="button"
            onclick={downloadAndInstall}
            disabled={!canInstall}
            title={!updateStatus.update_available
              ? 'Already running the latest release'
              : !updateStatus.supported
                ? 'Automatic install requires Linux AMD64/ARM64'
                : !updateStatus.signing_key_configured
                  ? 'Release signing key not embedded in this build'
                  : !updateStatus.helper_ready
                    ? 'Install the systemd update helper first (install.sh --setup-updater)'
                    : 'Download, verify signature & SHA-256, backup, and install'}
            class="inline-flex h-7 items-center gap-1.5 rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90 disabled:opacity-40 cursor-pointer"
          >
            <Download class="h-3 w-3" />
            <span>{isInstalling ? 'Updating...' : 'Download & Install'}</span>
          </button>
        </div>
      </div>

      {#if isInstalling || reconnecting}
        <div class="rounded-md border border-border bg-background p-3 space-y-2">
          <div class="flex items-center justify-between text-[11px]">
            <span class="font-medium text-foreground">
              {reconnecting ? 'Restarting Claudy service...' : updateStatus.message || `Stage: ${updateStatus.state}`}
            </span>
            <span class="font-mono text-muted-foreground">{updateStatus.progress}%</span>
          </div>
          <div class="h-1.5 w-full overflow-hidden rounded-full bg-muted">
            <div
              class="h-full bg-foreground transition-all duration-300"
              style={`width: ${Math.max(5, Math.min(100, updateStatus.progress))}%`}
            ></div>
          </div>
        </div>
      {/if}

      {#if updateStatus.last_result && !updateStatus.last_error}
        <div class="rounded-md border border-emerald-500/40 bg-emerald-500/10 px-3 py-2 text-[11px] text-emerald-700 dark:text-emerald-300">
          {updateStatus.last_result}
        </div>
      {/if}

      {#if updateStatus.last_error}
        <div class="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-[11px] text-destructive space-y-0.5">
          {#if updateStatus.last_result}
            <p class="font-medium">{updateStatus.last_result}</p>
          {/if}
          <p>{updateStatus.last_error}</p>
        </div>
      {/if}

      {#if updateStatus.update_available && (!updateStatus.supported || !updateStatus.helper_ready || !updateStatus.signing_key_configured)}
        <p class="text-[11px] text-muted-foreground">
          {#if !updateStatus.supported}
            In-app install is available on Linux AMD64/ARM64 deployments.
          {:else if !updateStatus.signing_key_configured}
            This development build has no embedded release signing key. Use an official signed release binary.
          {:else}
            Systemd update helper is not enabled yet. Run <code class="rounded bg-muted px-1 py-0.5 font-mono text-foreground">sudo bash install.sh --setup-updater</code> or deploy via <code class="rounded bg-muted px-1 py-0.5 font-mono text-foreground">deploy.sh</code>.
          {/if}
        </p>
      {/if}

      {#if updateStatus.update_available && updateStatus.release_notes}
        <div class="rounded-md border border-border bg-background p-3 space-y-1.5">
          <div class="flex items-center justify-between">
            <span class="font-medium text-foreground">Release Notes &middot; v{updateStatus.available_version}</span>
            {#if updateStatus.release_url}
              <a
                href={updateStatus.release_url}
                target="_blank"
                rel="noopener noreferrer"
                class="inline-flex items-center gap-1 text-[11px] text-muted-foreground hover:text-foreground"
              >
                <span>GitHub Release</span>
                <ExternalLink class="h-3 w-3" />
              </a>
            {/if}
          </div>
          <div class="max-h-48 overflow-y-auto space-y-1 text-[11px] leading-relaxed text-muted-foreground">
            {#each updateStatus.release_notes.split('\n').filter((l) => l.trim() !== '') as line}
              <p class="break-words">{line.replace(/\*\*(.*?)\*\*/g, '$1')}</p>
            {/each}
          </div>
        </div>
      {/if}
    </section>
  {/if}
  </div>

  <!-- Group 2: Storage & Retention -->
  <div class="space-y-3">
    <h2 class="text-[11px] font-medium uppercase tracking-wider text-muted-foreground px-0.5">Storage &amp; Retention</h2>
  <!-- Storage Configuration -->
  {#if storageCfg}
    <section class="rounded-lg border border-border bg-card p-4 space-y-3 text-xs">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2 font-medium">
          <HardDrive class="h-4 w-4 text-muted-foreground" />
          <span>Storage Mode</span>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onclick={() => (showS3Editor = !showS3Editor)}
            class="rounded border border-border bg-background px-2 py-1 text-[11px] text-muted-foreground hover:text-foreground cursor-pointer"
          >
            {showS3Editor ? 'Hide S3 Config' : 'Configure S3'}
          </button>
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
      </div>

      {#if showS3Editor}
        <div class="rounded-md border border-border bg-background p-3 space-y-2.5">
          <div class="grid grid-cols-1 sm:grid-cols-3 gap-2">
            <div>
              <label class="block text-[11px] text-muted-foreground mb-1" for="set-s3-p">S3 Provider</label>
              <select id="set-s3-p" bind:value={s3Preset} class="h-8 w-full rounded-md border border-border bg-card px-2 text-xs">
                <option value="aws">Amazon S3</option>
                <option value="r2">Cloudflare R2</option>
                <option value="oci">Oracle S3</option>
                <option value="b2">Backblaze B2</option>
                <option value="minio">MinIO</option>
                <option value="wasabi">Wasabi</option>
                <option value="spaces">DO Spaces</option>
                <option value="hetzner">Hetzner</option>
                <option value="custom">Custom S3</option>
              </select>
            </div>
            <div>
              <label class="block text-[11px] text-muted-foreground mb-1" for="set-s3-ep">Endpoint URL</label>
              <input id="set-s3-ep" bind:value={s3Endpoint} placeholder="https://..." class="h-8 w-full rounded-md border border-border bg-card px-2 font-mono text-xs" />
            </div>
            <div>
              <label class="block text-[11px] text-muted-foreground mb-1" for="set-s3-r">Region</label>
              <input id="set-s3-r" bind:value={s3Region} placeholder="auto" class="h-8 w-full rounded-md border border-border bg-card px-2 font-mono text-xs" />
            </div>
          </div>
          <div class="grid grid-cols-1 sm:grid-cols-5 gap-2">
            <input bind:value={s3AccessKey} placeholder="Access Key ID" class="h-8 rounded-md border border-border bg-card px-2 font-mono text-xs" />
            <input type="password" bind:value={s3SecretKey} placeholder="Secret Access Key" class="h-8 rounded-md border border-border bg-card px-2 font-mono text-xs" />
            <input bind:value={s3ScreenshotsBucket} placeholder="Images bucket" class="h-8 rounded-md border border-border bg-card px-2 font-mono text-xs" />
            <input bind:value={s3VideosBucket} placeholder="Videos bucket" class="h-8 rounded-md border border-border bg-card px-2 font-mono text-xs" />
            <input bind:value={s3FilesBucket} placeholder="Files bucket (optional)" class="h-8 rounded-md border border-border bg-card px-2 font-mono text-xs" />
          </div>
          <div class="flex flex-wrap items-center justify-between gap-2">
            <label class="inline-flex items-center gap-2 text-[11px] text-muted-foreground cursor-pointer">
              <input type="checkbox" bind:checked={s3ForcePathStyle} class="accent-foreground" />
              <span>Path-style URLs</span>
            </label>
            <div class="flex items-center gap-2">
              <button type="button" onclick={testS3Connection} disabled={s3Testing} class="h-7 rounded border border-border px-2.5 text-[11px] hover:bg-accent cursor-pointer">
                {s3Testing ? 'Testing...' : 'Test S3'}
              </button>
              <button
                type="button"
                onclick={() => updateStorage({
                  object_provider: 's3',
                  s3: {
                    provider_preset: s3Preset,
                    endpoint: s3Endpoint,
                    region: s3Region,
                    access_key_id: s3AccessKey,
                    secret_access_key: s3SecretKey,
                    force_path_style: s3ForcePathStyle,
                    screenshots_bucket: s3ScreenshotsBucket,
                    videos_bucket: s3VideosBucket,
                    files_bucket: s3FilesBucket || s3ScreenshotsBucket,
                  }
                })}
                disabled={savingStorage || !s3AccessKey || !s3SecretKey}
                class="h-7 rounded bg-foreground px-3 text-[11px] font-medium text-background hover:opacity-90 disabled:opacity-40 cursor-pointer"
              >
                Save S3
              </button>
            </div>
          </div>
          {#if s3TestMsg}
            <p class="text-[11px] text-muted-foreground">{s3TestMsg}</p>
          {/if}
        </div>
      {/if}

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
              <span class="inline-flex items-center gap-1.5">
                <Cloud class="h-3.5 w-3.5" />
                {storageCfg.object_provider === 's3'
                  ? `S3 (${(storageCfg.s3_provider_preset || 'custom').toUpperCase()})`
                  : 'Oracle Object Storage'}
              </span>
              <span class="font-mono">{storageCfg.oci_connected ? `${storageCfg.usage.oci_count} files` : 'Not connected'}</span>
            </div>
            <div class="font-mono text-[11px] truncate">
              {#if storageCfg.object_provider === 's3'}
                {formatBytes(storageCfg.usage.oci_physical_bytes)} &middot; {storageCfg.s3_screenshots_bucket || 'screenshots'}, {storageCfg.s3_videos_bucket || 'videos'}
              {:else}
                {formatBytes(storageCfg.usage.oci_physical_bytes)} &middot; {storageCfg.oci_screenshots_bucket}, {storageCfg.oci_videos_bucket}
              {/if}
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

  <!-- Trash Settings -->
  {#if trashCfg}
    <section class="rounded-lg border border-border bg-card p-4 space-y-3 text-xs">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2 font-medium">
          <Trash2 class="h-4 w-4 text-muted-foreground" />
          <span>Trash &amp; Soft Delete</span>
        </div>
        <div class="flex flex-wrap items-center gap-3">
          <label class="inline-flex items-center gap-1.5 cursor-pointer text-foreground">
            <input
              type="checkbox"
              checked={trashCfg.enabled}
              disabled={savingTrash}
              onchange={(e) => saveTrashSettings({ enabled: e.currentTarget.checked })}
              class="accent-foreground"
            />
            <span>Enable Trash</span>
          </label>
          <select
            value={String(trashCfg.retention_days)}
            disabled={savingTrash || !trashCfg.enabled}
            onchange={(e) => saveTrashSettings({ retention_days: Number(e.currentTarget.value) })}
            class="h-7 rounded-md border border-border bg-background px-2 text-xs disabled:opacity-40"
          >
            <option value="1">Purge after 1 day</option>
            <option value="3">Purge after 3 days</option>
            <option value="7">Purge after 7 days</option>
            <option value="14">Purge after 14 days</option>
            <option value="30">Purge after 30 days</option>
          </select>
        </div>
      </div>
      <p class="text-[11px] text-muted-foreground">
        Trashed items are hidden from all public links until purged. Usage: <span class="font-mono text-foreground">{trashCfg.trash_count} files ({formatBytes(trashCfg.trash_bytes)})</span>.
      </p>
    </section>
  {/if}
  </div>

  <!-- Group 3: Access & Integrations -->
  {/if}
  <div class="space-y-3">
    <h2 class="text-[11px] font-medium uppercase tracking-wider text-muted-foreground px-0.5">Access &amp; Integrations</h2>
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
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
                <span class="font-medium break-all">{t.name}</span>
                <code class="shrink-0 rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground">{t.prefix}...</code>
                {#if t.revoked}
                  <span class="shrink-0 rounded bg-destructive/10 px-1.5 py-0.5 text-[10px] text-destructive">Revoked</span>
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

  <!-- Quick Integration Reference -->
  <section class="rounded-lg border border-border bg-card p-4 space-y-2.5 text-xs">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h3 class="font-medium">Client Integration (MacShot, OBS, CLI)</h3>
      <button
        type="button"
        onclick={copyEndpoint}
        class="inline-flex h-7 items-center gap-1 rounded border border-border bg-background px-2 text-[11px] hover:bg-accent cursor-pointer"
      >
        {#if copiedEndpoint}
          <Check class="h-3 w-3 text-emerald-500" /> Copied URL
        {:else}
          <Copy class="h-3 w-3 text-muted-foreground" /> Copy URL
        {/if}
      </button>
    </div>
    <div class="rounded-md border border-border bg-background px-3 py-2 font-mono text-[11px] break-all text-foreground">
      {window.location.origin}/api/upload
    </div>
    <p class="text-[11px] text-muted-foreground leading-relaxed">
      Header: <code class="rounded bg-muted px-1 py-0.5 font-mono text-foreground">X-Upload-Token</code> &middot;
      Field: <code class="rounded bg-muted px-1 py-0.5 font-mono text-foreground">file</code> &middot;
      Template: <code class="rounded bg-muted px-1 py-0.5 font-mono text-foreground">{'{json:url}'}</code>
    </p>
  </section>
  </div>

  <!-- Group 4: Backups & Security -->
  <div class="space-y-3">
    <h2 class="text-[11px] font-medium uppercase tracking-wider text-muted-foreground px-0.5">{isAdmin ? 'Backups & Security' : 'Security'}</h2>
  <!-- SQLite Backups (Admin only) -->
  {#if isAdmin}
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
    <p class="text-[11px] text-muted-foreground">
      Daily verified snapshots via <code class="font-mono text-foreground">VACUUM INTO</code> (keeps last 7 copies; metadata only).
    </p>
    <div class="flex flex-wrap gap-x-4 gap-y-1 font-mono text-[11px] text-muted-foreground">
      <span>Local: {lastLocalBackup ? formatDate(lastLocalBackup) : 'Never'}</span>
      <span>Cloud: {lastCloudBackup ? formatDate(lastCloudBackup) : 'Never'}</span>
    </div>

    <div class="divide-y divide-border rounded-md border border-border">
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
  {/if}

  <!-- Danger Zone / Session Security -->
  {#if onLogoutAll}
    <section class="rounded-lg border border-destructive/30 bg-card p-4 text-xs">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="space-y-0.5">
          <div class="flex items-center gap-1.5 font-medium text-foreground">
            <ShieldAlert class="h-4 w-4 text-destructive" />
            <span>Active Sessions</span>
          </div>
          <p class="text-[11px] text-muted-foreground">
            Sign out of all browsers and devices immediately. You will need to sign in again.
          </p>
        </div>
        <button
          type="button"
          onclick={onLogoutAll}
          class="inline-flex h-8 items-center gap-1.5 rounded-md border border-destructive/40 px-3 text-xs font-medium text-destructive hover:bg-destructive hover:text-white transition-colors cursor-pointer"
        >
          <LogOut class="h-3.5 w-3.5" />
          <span>Logout everywhere</span>
        </button>
      </div>
    </section>
  {/if}
  </div>
</div>
