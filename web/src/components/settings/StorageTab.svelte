<script lang="ts">
  import { onMount } from 'svelte';
  import { Cloud, HardDrive, Trash2 } from 'lucide-svelte';
  import { api, type OrphanObject, type StorageRules, type StorageSettings } from '../../lib/api';
  import { formatBytes, formatDate, t, tp, translateError } from '../../lib/i18n/index.svelte';

  let { onToast }: { onToast: (msg: string, kind?: 'ok' | 'err') => void } = $props();

  const RULE_CATS: Array<{ id: string; key: 'storage.catImage' | 'storage.catVideo' | 'storage.catAudio' | 'storage.catDocument' | 'storage.catArchive' | 'storage.catCode' | 'storage.catOther' }> = [
    { id: 'image', key: 'storage.catImage' },
    { id: 'video', key: 'storage.catVideo' },
    { id: 'audio', key: 'storage.catAudio' },
    { id: 'document', key: 'storage.catDocument' },
    { id: 'archive', key: 'storage.catArchive' },
    { id: 'code', key: 'storage.catCode' },
    { id: 'other', key: 'storage.catOther' },
  ];

  let storageCfg = $state<StorageSettings | null>(null);
  let savingStorage = $state(false);
  let rulesDraft = $state<StorageRules>({
    categories: { image: 'default', video: 'default', audio: 'default', document: 'default', archive: 'default', code: 'default', other: 'default' },
    size_threshold_mb: 0,
    size_target: 'default',
    fallback_enabled: false,
  });
  let savingRules = $state(false);
  let orphanScanning = $state(false);
  let orphanScanned = $state(false);
  let orphanTruncated = $state(false);
  let orphans = $state<OrphanObject[]>([]);
  let showS3Editor = $state(false);
  let s3Preset = $state('aws');
  let s3Endpoint = $state('');
  let s3Region = $state('us-east-1');
  let s3AccessKey = $state('');
  let s3SecretKey = $state('');
  let s3ForcePathStyle = $state(false);
  let s3ScreenshotsBucket = $state('');
  let s3VideosBucket = $state('');
  let s3FilesBucket = $state('');
  let s3Testing = $state(false);
  let s3TestMsg = $state('');

  async function load() {
    try {
      const sRes = await api.getStorageSettings();
      storageCfg = sRes;
      if (sRes.storage_rules) {
        rulesDraft = {
          categories: { ...rulesDraft.categories, ...sRes.storage_rules.categories },
          size_threshold_mb: sRes.storage_rules.size_threshold_mb || 0,
          size_target: sRes.storage_rules.size_target || 'default',
          fallback_enabled: !!sRes.storage_rules.fallback_enabled,
        };
      }
      if (sRes.s3_provider_preset) s3Preset = sRes.s3_provider_preset;
      if (sRes.s3_endpoint) s3Endpoint = sRes.s3_endpoint;
      if (sRes.s3_region) s3Region = sRes.s3_region;
      if (sRes.s3_force_path_style !== undefined) s3ForcePathStyle = sRes.s3_force_path_style;
      if (sRes.s3_screenshots_bucket) s3ScreenshotsBucket = sRes.s3_screenshots_bucket;
      if (sRes.s3_videos_bucket) s3VideosBucket = sRes.s3_videos_bucket;
      if (sRes.s3_files_bucket) s3FilesBucket = sRes.s3_files_bucket;
    } catch (e) {
      onToast(translateError(e), 'err');
    }
  }

  onMount(load);

  async function updateStorage(payload: {
    mode?: string;
    object_provider?: string;
    routing_images?: string;
    routing_videos?: string;
    routing_files?: string;
    storage_rules?: StorageRules;
    s3?: Record<string, unknown>;
  }) {
    savingStorage = true;
    try {
      await api.updateStorageSettings(payload);
      storageCfg = await api.getStorageSettings();
      onToast(t('storage.updated'));
    } catch (err) {
      onToast(translateError(err), 'err');
    } finally {
      savingStorage = false;
    }
  }

  async function saveRules() {
    savingRules = true;
    try {
      await api.updateStorageSettings({ storage_rules: rulesDraft });
      storageCfg = await api.getStorageSettings();
      onToast(t('storage.rulesSaved'));
    } catch (err) {
      onToast(translateError(err), 'err');
    } finally {
      savingRules = false;
    }
  }

  async function scanOrphans(scope: 'local' | 'cloud') {
    orphanScanning = true;
    try {
      const res = await api.scanOrphans(scope);
      orphans = res.orphans;
      orphanTruncated = res.truncated;
      orphanScanned = true;
    } catch (err) {
      onToast(translateError(err), 'err');
    } finally {
      orphanScanning = false;
    }
  }

  async function removeOrphan(obj: OrphanObject) {
    if (!window.confirm(t('storage.deleteOrphanConfirm', { name: `${obj.bucket}/${obj.name}` }))) return;
    try {
      await api.deleteOrphan({ storage_type: obj.storage_type, bucket: obj.bucket, name: obj.name });
      orphans = orphans.filter((o) => !(o.storage_type === obj.storage_type && o.bucket === obj.bucket && o.name === obj.name));
      onToast(t('storage.orphanDeleted'));
    } catch (err) {
      onToast(translateError(err), 'err');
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
      s3TestMsg = res.ok ? t('storage.connected', { region: res.region || '' }) : res.error || t('error.generic');
    } catch (err) {
      s3TestMsg = translateError(err);
    } finally {
      s3Testing = false;
    }
  }
</script>

{#if !storageCfg}
  <div class="flex justify-center py-8"><div class="h-5 w-5 animate-spin rounded-full border-2 border-border border-t-foreground"></div></div>
{:else}
  <section class="rounded-lg border border-border bg-card p-4 space-y-3 text-xs">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-2 font-medium">
        <HardDrive class="h-4 w-4 text-muted-foreground" />
        <span>{t('storage.modeTitle')}</span>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <button
          type="button"
          onclick={() => (showS3Editor = !showS3Editor)}
          class="rounded border border-border bg-background px-2 py-1 text-[11px] text-muted-foreground hover:text-foreground cursor-pointer"
        >
          {showS3Editor ? t('storage.hideS3') : t('storage.configureS3')}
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
      <div class="rounded-md border border-border bg-background p-3 space-y-2.5 inset-surface">
        <div class="grid grid-cols-1 sm:grid-cols-3 gap-2">
          <div>
            <label class="block text-[11px] text-muted-foreground mb-1" for="set-s3-p">{t('storage.s3Provider')}</label>
            <select id="set-s3-p" bind:value={s3Preset} class="h-8 w-full rounded-md border border-border bg-card px-2 text-xs">
              <option value="aws">Amazon S3</option>
              <option value="r2">Cloudflare R2</option>
              <option value="oci">Oracle S3</option>
              <option value="b2">Backblaze B2</option>
              <option value="minio">MinIO</option>
              <option value="wasabi">Wasabi</option>
              <option value="spaces">DO Spaces</option>
              <option value="hetzner">Hetzner</option>
              <option value="custom">{t('storage.customS3')}</option>
            </select>
          </div>
          <div>
            <label class="block text-[11px] text-muted-foreground mb-1" for="set-s3-ep">{t('storage.endpointUrl')}</label>
            <input id="set-s3-ep" bind:value={s3Endpoint} placeholder="https://..." class="h-8 w-full rounded-md border border-border bg-card px-2 font-mono text-xs" />
          </div>
          <div>
            <label class="block text-[11px] text-muted-foreground mb-1" for="set-s3-r">{t('storage.region')}</label>
            <input id="set-s3-r" bind:value={s3Region} placeholder="auto" class="h-8 w-full rounded-md border border-border bg-card px-2 font-mono text-xs" />
          </div>
        </div>
        <div class="grid grid-cols-1 sm:grid-cols-5 gap-2">
          <input bind:value={s3AccessKey} placeholder={t('storage.accessKey')} class="h-8 rounded-md border border-border bg-card px-2 font-mono text-xs" />
          <input type="password" bind:value={s3SecretKey} placeholder={t('storage.secretKey')} class="h-8 rounded-md border border-border bg-card px-2 font-mono text-xs" />
          <input bind:value={s3ScreenshotsBucket} placeholder={t('storage.imagesBucket')} class="h-8 rounded-md border border-border bg-card px-2 font-mono text-xs" />
          <input bind:value={s3VideosBucket} placeholder={t('storage.videosBucket')} class="h-8 rounded-md border border-border bg-card px-2 font-mono text-xs" />
          <input bind:value={s3FilesBucket} placeholder={t('storage.filesBucket')} class="h-8 rounded-md border border-border bg-card px-2 font-mono text-xs" />
        </div>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <label class="inline-flex items-center gap-2 text-[11px] text-muted-foreground cursor-pointer">
            <input type="checkbox" bind:checked={s3ForcePathStyle} class="accent-foreground" />
            <span>{t('storage.pathStyle')}</span>
          </label>
          <div class="flex items-center gap-2">
            <button type="button" onclick={testS3Connection} disabled={s3Testing} class="h-7 rounded border border-border px-2.5 text-[11px] hover:bg-accent cursor-pointer">
              {s3Testing ? t('storage.testing') : t('storage.testS3')}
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
              {t('storage.saveS3')}
            </button>
          </div>
        </div>
        {#if s3TestMsg}
          <p class="text-[11px] text-muted-foreground">{s3TestMsg}</p>
        {/if}
      </div>
    {/if}

    <div class="grid grid-cols-1 gap-2 sm:grid-cols-2 text-muted-foreground">
      <div class="rounded-md border border-border bg-background px-3 py-2 space-y-1 inset-surface">
        <div class="flex items-center justify-between text-foreground font-medium">
          <span class="inline-flex items-center gap-1.5"><HardDrive class="h-3.5 w-3.5" /> {t('storage.localDisk')}</span>
          <span class="font-mono">{tp('plural.file', storageCfg.usage.local_count)}</span>
        </div>
        <div class="font-mono text-[11px]">
          {formatBytes(storageCfg.usage.local_physical_bytes)} / {formatBytes(storageCfg.local_limit_bytes)} ({t('storage.osReserve', { size: formatBytes(storageCfg.min_free_disk) })})
        </div>
      </div>

      {#if storageCfg.mode !== 'local'}
        <div class="rounded-md border border-border bg-background px-3 py-2 space-y-1 inset-surface">
          <div class="flex items-center justify-between text-foreground font-medium">
            <span class="inline-flex items-center gap-1.5">
              <Cloud class="h-3.5 w-3.5" />
              {storageCfg.object_provider === 's3'
                ? `S3 (${(storageCfg.s3_provider_preset || 'custom').toUpperCase()})`
                : t('storage.oracleCloud')}
            </span>
            <span class="font-mono">{storageCfg.oci_connected ? tp('plural.file', storageCfg.usage.oci_count) : t('storage.notConnected')}</span>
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
      <div class="grid grid-cols-1 sm:grid-cols-3 gap-2 pt-1">
        <div>
          <label class="block text-[11px] text-muted-foreground mb-1" for="set-r-img">{t('storage.routingImages')}</label>
          <select id="set-r-img" value={storageCfg.routing.images} onchange={(e) => updateStorage({ routing_images: e.currentTarget.value })} class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs">
            <option value="auto">{t('storage.autoOci')}</option>
            <option value="oci">OCI</option>
            <option value="local">{t('common.local')}</option>
          </select>
        </div>
        <div>
          <label class="block text-[11px] text-muted-foreground mb-1" for="set-r-vid">{t('storage.routingVideos')}</label>
          <select id="set-r-vid" value={storageCfg.routing.videos} onchange={(e) => updateStorage({ routing_videos: e.currentTarget.value })} class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs">
            <option value="auto">{t('storage.autoLocal')}</option>
            <option value="local">{t('common.local')}</option>
            <option value="oci">OCI</option>
          </select>
        </div>
        <div>
          <label class="block text-[11px] text-muted-foreground mb-1" for="set-r-files">{t('storage.routingFiles')}</label>
          <select id="set-r-files" value={storageCfg.routing.files} onchange={(e) => updateStorage({ routing_files: e.currentTarget.value })} class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs">
            <option value="auto">{t('storage.autoLocal')}</option>
            <option value="local">{t('common.local')}</option>
            <option value="oci">OCI</option>
          </select>
        </div>
      </div>
    {/if}

    <!-- Enhanced Storage Overview -->
    <div class="border-t border-border pt-3 space-y-2">
      <div class="text-[11px] font-medium uppercase tracking-wider text-muted-foreground">{t('storage.overviewTitle')}</div>
      <div class="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-6 gap-2 text-[11px]">
        <div class="rounded-md border border-border bg-background px-2.5 py-2 inset-surface">
          <div class="text-muted-foreground truncate">{t('storage.logicalBytes')}</div>
          <div class="font-mono font-medium text-foreground mt-0.5">{formatBytes(storageCfg.usage.total_bytes)}</div>
        </div>
        <div class="rounded-md border border-border bg-background px-2.5 py-2 inset-surface">
          <div class="text-muted-foreground truncate">{t('storage.physicalBytes')}</div>
          <div class="font-mono font-medium text-foreground mt-0.5">{formatBytes(storageCfg.usage.total_physical_bytes)}</div>
        </div>
        <div class="rounded-md border border-border bg-background px-2.5 py-2 inset-surface">
          <div class="text-muted-foreground truncate">{t('storage.inFlightUploads')}</div>
          <div class="font-mono font-medium text-foreground mt-0.5">{formatBytes(storageCfg.usage.temp_upload_bytes || 0)}</div>
        </div>
        <div class="rounded-md border border-border bg-background px-2.5 py-2 inset-surface">
          <div class="text-muted-foreground truncate">{t('storage.freeSpace')}</div>
          <div class="font-mono font-medium text-foreground mt-0.5">{formatBytes(storageCfg.usage.local_free_bytes || 0)}</div>
        </div>
        <div class="rounded-md border border-border bg-background px-2.5 py-2 inset-surface">
          <div class="text-muted-foreground truncate">{t('storage.dedupSaved')}</div>
          <div class="font-mono font-medium text-foreground mt-0.5">{formatBytes(storageCfg.usage.dedup_saved_bytes || 0)}</div>
        </div>
        <div class="rounded-md border border-border bg-background px-2.5 py-2 inset-surface">
          <div class="text-muted-foreground truncate">{t('storage.pendingDeletes')}</div>
          <div class="font-mono font-medium text-foreground mt-0.5">{storageCfg.usage.pending_delete_count || 0} &middot; {formatBytes(storageCfg.usage.pending_delete_bytes || 0)}</div>
        </div>
      </div>
    </div>
  </section>

  <!-- Storage Rules -->
  <section class="rounded-lg border border-border bg-card p-4 space-y-3 text-xs mt-3">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div>
        <div class="font-medium">{t('storage.rulesTitle')}</div>
        <p class="text-[11px] text-muted-foreground mt-0.5">{t('storage.rulesDesc')}</p>
      </div>
      <button
        type="button"
        disabled={savingRules}
        onclick={saveRules}
        class="h-7 rounded-md bg-foreground px-3 text-[11px] font-medium text-background hover:opacity-90 disabled:opacity-40 cursor-pointer"
      >
        {t('storage.saveRules')}
      </button>
    </div>

    <div class="grid grid-cols-2 sm:grid-cols-4 lg:grid-cols-7 gap-2">
      {#each RULE_CATS as cat (cat.id)}
        <div>
          <label class="block text-[11px] text-muted-foreground mb-1 truncate" for={`rule-cat-${cat.id}`}>{t(cat.key)}</label>
          <select
            id={`rule-cat-${cat.id}`}
            bind:value={rulesDraft.categories[cat.id]}
            class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs"
          >
            <option value="default">{t('storage.ruleDefault')}</option>
            <option value="local">{t('storage.ruleLocal')}</option>
            <option value="oci">{t('storage.ruleObject')}</option>
          </select>
        </div>
      {/each}
    </div>

    <div class="flex flex-wrap items-end justify-between gap-3 border-t border-border pt-3">
      <div class="flex flex-wrap items-end gap-2">
        <div>
          <label class="block text-[11px] text-muted-foreground mb-1" for="rule-size-mb">{t('storage.sizeRuleLabel')}</label>
          <input
            id="rule-size-mb"
            type="number"
            min="0"
            step="1"
            bind:value={rulesDraft.size_threshold_mb}
            class="h-8 w-28 rounded-md border border-border bg-background px-2 font-mono text-xs"
          />
        </div>
        <select bind:value={rulesDraft.size_target} class="h-8 rounded-md border border-border bg-background px-2 text-xs">
          <option value="default">{t('storage.ruleDefault')}</option>
          <option value="local">{t('storage.ruleLocal')}</option>
          <option value="oci">{t('storage.ruleObject')}</option>
        </select>
      </div>

      <label class="inline-flex items-start gap-2 cursor-pointer max-w-sm">
        <input type="checkbox" bind:checked={rulesDraft.fallback_enabled} class="mt-0.5 accent-foreground" />
        <span>
          <span class="block text-xs font-medium">{t('storage.fallbackLabel')}</span>
          <span class="block text-[11px] text-muted-foreground">{t('storage.fallbackDesc')}</span>
        </span>
      </label>
    </div>
  </section>

  <!-- Admin Orphaned Objects -->
  <section class="rounded-lg border border-border bg-card p-4 space-y-3 text-xs mt-3">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div>
        <div class="font-medium">{t('storage.orphansTitle')}</div>
        <p class="text-[11px] text-muted-foreground mt-0.5">{t('storage.orphansDesc')}</p>
      </div>
      <div class="flex items-center gap-2">
        <button
          type="button"
          disabled={orphanScanning}
          onclick={() => scanOrphans('local')}
          class="h-7 rounded-md border border-border bg-background px-2.5 text-[11px] hover:bg-accent disabled:opacity-40 cursor-pointer"
        >
          {orphanScanning ? t('storage.scanning') : t('storage.scanLocal')}
        </button>
        {#if storageCfg.oci_connected}
          <button
            type="button"
            disabled={orphanScanning}
            onclick={() => scanOrphans('cloud')}
            class="h-7 rounded-md border border-border bg-background px-2.5 text-[11px] hover:bg-accent disabled:opacity-40 cursor-pointer"
          >
            {orphanScanning ? t('storage.scanning') : t('storage.scanCloud')}
          </button>
        {/if}
      </div>
    </div>

    {#if orphanScanned}
      {#if orphans.length === 0}
        <p class="text-[11px] text-muted-foreground">{t('storage.noOrphans')}</p>
      {:else}
        {#if orphanTruncated}
          <p class="text-[11px] text-muted-foreground">{t('storage.orphansTruncated')}</p>
        {/if}
        <div class="max-h-56 overflow-auto rounded-md border border-border bg-background divide-y divide-border">
          {#each orphans as obj (`${obj.storage_type}:${obj.bucket}:${obj.name}`)}
            <div class="flex items-center justify-between gap-2 px-3 py-2 text-[11px]">
              <div class="min-w-0 truncate">
                <span class="font-mono text-foreground">{obj.bucket}/{obj.name}</span>
                <span class="ml-2 text-muted-foreground">
                  {obj.storage_type.toUpperCase()} &middot; {formatBytes(obj.size)}
                  {#if obj.modified_at} &middot; {formatDate(obj.modified_at)}{/if}
                </span>
              </div>
              <button
                type="button"
                onclick={() => removeOrphan(obj)}
                aria-label={t('common.delete')}
                class="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded border border-border text-muted-foreground hover:text-red-500 hover:border-red-500/40 cursor-pointer"
              >
                <Trash2 class="h-3 w-3" />
              </button>
            </div>
          {/each}
        </div>
      {/if}
    {/if}
  </section>
{/if}
