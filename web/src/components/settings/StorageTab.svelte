<script lang="ts">
  import { onMount } from 'svelte';
  import { Cloud, HardDrive } from 'lucide-svelte';
  import { api, type StorageSettings } from '../../lib/api';
  import { formatBytes, t, tp, translateError } from '../../lib/i18n/index.svelte';

  let { onToast }: { onToast: (msg: string, kind?: 'ok' | 'err') => void } = $props();

  let storageCfg = $state<StorageSettings | null>(null);
  let savingStorage = $state(false);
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
  </section>
{/if}
