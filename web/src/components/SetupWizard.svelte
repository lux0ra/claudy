<script lang="ts">
  import {
    ArrowLeft,
    ArrowRight,
    Check,
    Cloud,
    Copy,
    HardDrive,
    Layers,
    RefreshCw,
    ShieldCheck,
  } from 'lucide-svelte';
  import Logo from './Logo.svelte';
  import LanguageToggle from './LanguageToggle.svelte';
  import ThemeToggle from './ThemeToggle.svelte';
  import { api, type OCIDiscoverResult, type OCITestResult } from '../lib/api';
  import { copyToClipboard } from '../lib/utils';
  import { t, translateError } from '../lib/i18n/index.svelte';

  let { onComplete }: { onComplete: () => void } = $props();

  let step = $state<1 | 2 | 3 | 4 | 5>(1);
  let setupToken = $state('');
  let adminPassword = $state('');
  let adminPasswordConfirm = $state('');
  let baseURL = $state(window.location.origin);

  let storageMode = $state<'local' | 'object' | 'hybrid'>('local');
  let cloudProvider = $state<'oci_native' | 'aws' | 'r2' | 'oci' | 'b2' | 'minio' | 'wasabi' | 'spaces' | 'hetzner' | 'custom'>('oci_native');
  let localLimit = $state('30GB');
  let retentionDays = $state(30);
  let routingImages = $state('auto');
  let routingVideos = $state('auto');
  let routingFiles = $state('auto');

  // Native Oracle Object Storage fields (strictly hidden in local mode)
  let ociAuthMode = $state<'instance_principal' | 'config'>('instance_principal');
  let ociRegion = $state('');
  let ociCompartment = $state('');
  let ociConfigPath = $state('~/.oci/config');
  let ociProfile = $state('DEFAULT');
  let ociScreenshotsBucket = $state('screenshots');
  let ociVideosBucket = $state('videos');
  let ociFilesBucket = $state('screenshots');

  // Universal S3-compatible fields (AWS, R2, OCI S3, B2, MinIO, Wasabi, Spaces, Hetzner, Custom)
  let s3Endpoint = $state('');
  let s3Region = $state('us-east-1');
  let s3AccessKey = $state('');
  let s3SecretKey = $state('');
  let s3SessionToken = $state('');
  let s3ForcePathStyle = $state(false);
  let s3ScreenshotsBucket = $state('screenshots');
  let s3VideosBucket = $state('videos');
  let s3FilesBucket = $state('screenshots');

  let importExisting = $state(false);

  let discovering = $state(false);
  let discoverRes = $state<OCIDiscoverResult | null>(null);
  let testing = $state(false);
  let testRes = $state<OCITestResult | null>(null);

  let submitting = $state(false);
  let error = $state('');
  let createdToken = $state('');
  let copiedTok = $state(false);

  const needsCloud = $derived(storageMode === 'object' || storageMode === 'hybrid');
  const isNativeOCI = $derived(cloudProvider === 'oci_native');

  function applyS3PresetDefaults(preset: string) {
    discoverRes = null;
    testRes = null;
    if (preset === 'r2') {
      s3Region = 'auto';
      s3ForcePathStyle = false;
      if (!s3Endpoint) s3Endpoint = 'https://<account_id>.r2.cloudflarestorage.com';
    } else if (preset === 'aws') {
      s3Region = 'us-east-1';
      s3Endpoint = 'https://s3.us-east-1.amazonaws.com';
      s3ForcePathStyle = false;
    } else if (preset === 'b2') {
      s3Region = 'us-west-004';
      s3Endpoint = 'https://s3.us-west-004.backblazeb2.com';
      s3ForcePathStyle = false;
    } else if (preset === 'minio') {
      s3Region = 'us-east-1';
      s3Endpoint = 'http://127.0.0.1:9000';
      s3ForcePathStyle = true;
    } else if (preset === 'wasabi') {
      s3Region = 'us-east-1';
      s3Endpoint = 'https://s3.us-east-1.wasabisys.com';
      s3ForcePathStyle = false;
    } else if (preset === 'spaces') {
      s3Region = 'nyc3';
      s3Endpoint = 'https://nyc3.digitaloceanspaces.com';
      s3ForcePathStyle = false;
    } else if (preset === 'hetzner') {
      s3Region = 'fsn1';
      s3Endpoint = 'https://fsn1.your-objectstorage.com';
      s3ForcePathStyle = false;
    } else if (preset === 'oci') {
      s3Region = 'eu-frankfurt-1';
      s3Endpoint = 'https://<namespace>.compat.objectstorage.eu-frankfurt-1.oraclecloud.com';
      s3ForcePathStyle = true;
    } else {
      s3Region = 'us-east-1';
      s3Endpoint = '';
      s3ForcePathStyle = true;
    }
  }

  function ociPayload() {
    return {
      auth_mode: ociAuthMode,
      config_path: ociConfigPath,
      profile: ociProfile,
      region: ociRegion,
      compartment_ocid: ociCompartment,
      screenshots_bucket: ociScreenshotsBucket,
      videos_bucket: ociVideosBucket,
      files_bucket: ociFilesBucket || ociScreenshotsBucket,
      test_bucket: ociScreenshotsBucket,
    };
  }

  function s3Payload() {
    return {
      provider_preset: cloudProvider,
      endpoint: s3Endpoint.trim(),
      region: s3Region.trim(),
      access_key_id: s3AccessKey.trim(),
      secret_access_key: s3SecretKey.trim(),
      session_token: s3SessionToken.trim(),
      force_path_style: s3ForcePathStyle,
      screenshots_bucket: s3ScreenshotsBucket.trim(),
      videos_bucket: s3VideosBucket.trim(),
      files_bucket: (s3FilesBucket || s3ScreenshotsBucket).trim(),
      test_bucket: s3ScreenshotsBucket.trim(),
    };
  }

  function nextStep() {
    error = '';
    if (step === 1) {
      if (!setupToken.trim()) {
        error = t('setup.errTokenRequired');
        return;
      }
      if (adminPassword.length < 12) {
        error = t('setup.errPassShort');
        return;
      }
      if (adminPassword !== adminPasswordConfirm) {
        error = t('setup.errPassMismatch');
        return;
      }
      if (!baseURL.startsWith('https://') && !baseURL.startsWith('http://')) {
        error = t('setup.errBaseUrl');
        return;
      }
      step = 2;
      return;
    }
    if (step === 2) {
      step = needsCloud ? 3 : 4;
      return;
    }
    if (step === 3) {
      if (isNativeOCI) {
        if (!ociScreenshotsBucket.trim()) {
          error = t('setup.errBucket');
          return;
        }
      } else {
        if (!s3AccessKey.trim() || !s3SecretKey.trim()) {
          error = t('setup.errS3Keys');
          return;
        }
        if (!s3ScreenshotsBucket.trim()) {
          error = t('setup.errBucket');
          return;
        }
      }
      step = 4;
      return;
    }
  }

  function prevStep() {
    error = '';
    if (step === 4) {
      step = needsCloud ? 3 : 2;
    } else if (step > 1) {
      step = (step - 1) as 1 | 2 | 3;
    }
  }

  async function discoverCloud() {
    discovering = true;
    error = '';
    try {
      if (isNativeOCI) {
        discoverRes = await api.setupDiscoverOCI(setupToken.trim(), ociPayload());
        if (discoverRes.ok) {
          if (discoverRes.region && !ociRegion) ociRegion = discoverRes.region;
          if (discoverRes.compartments?.length && !ociCompartment) {
            ociCompartment = discoverRes.compartments[0].id;
          }
          if (discoverRes.buckets?.length) {
            const names = discoverRes.buckets.map((b) => b.name);
            if (!names.includes(ociScreenshotsBucket)) ociScreenshotsBucket = names[0];
            if (!names.includes(ociVideosBucket)) ociVideosBucket = names[0];
          }
        }
      } else {
        discoverRes = await api.setupDiscoverS3(setupToken.trim(), s3Payload());
        if (discoverRes.ok && discoverRes.buckets?.length) {
          const names = discoverRes.buckets.map((b) => b.name);
          if (!names.includes(s3ScreenshotsBucket)) s3ScreenshotsBucket = names[0];
          if (!names.includes(s3VideosBucket)) s3VideosBucket = names[0];
          if (!names.includes(s3FilesBucket)) s3FilesBucket = names[0];
        }
      }
    } catch (e) {
      error = translateError(e);
    } finally {
      discovering = false;
    }
  }

  async function testCloud() {
    testing = true;
    error = '';
    try {
      testRes = isNativeOCI
        ? await api.setupTestOCI(setupToken.trim(), ociPayload())
        : await api.setupTestS3(setupToken.trim(), s3Payload());
    } catch (e) {
      error = translateError(e);
    } finally {
      testing = false;
    }
  }

  async function finishSetup() {
    submitting = true;
    error = '';
    try {
      const res = await api.setupComplete(setupToken.trim(), {
        admin_password: adminPassword,
        base_url: baseURL.trim(),
        storage_mode: storageMode,
        object_provider: isNativeOCI ? 'oci' : 's3',
        local_storage_limit: localLimit,
        retention_days: retentionDays,
        routing_images: routingImages,
        routing_videos: routingVideos,
        routing_files: routingFiles,
        oci: needsCloud && isNativeOCI ? ociPayload() : {},
        s3: needsCloud && !isNativeOCI ? s3Payload() : {},
        import_existing: needsCloud ? importExisting : false,
      });
      createdToken = res.upload_token || '';
      step = 5;
    } catch (e) {
      error = translateError(e);
    } finally {
      submitting = false;
    }
  }

  async function copyToken() {
    if (!createdToken) return;
    await copyToClipboard(createdToken);
    copiedTok = true;
    setTimeout(() => (copiedTok = false), 1800);
  }
</script>

<div class="min-h-screen flex flex-col items-center justify-center bg-background p-4 text-foreground">
  <div class="absolute top-4 right-4 flex items-center gap-1">
    <LanguageToggle />
    <ThemeToggle />
  </div>

  <div class="w-full max-w-lg rounded-xl border border-border bg-card p-6 shadow-sm space-y-5">
    <!-- Brand & Progress -->
    <div class="flex items-center justify-between border-b border-border pb-4">
      <div class="flex items-center gap-2.5">
        <div class="flex h-8 w-8 items-center justify-center rounded-lg border border-border bg-muted">
          <Logo size={18} />
        </div>
        <div>
          <h1 class="text-sm font-semibold tracking-tight">{t('setup.title')}</h1>
          <p class="text-xs text-muted-foreground">{t('setup.subtitle')}</p>
        </div>
      </div>
      {#if step < 5}
        <span class="font-mono text-[11px] text-muted-foreground">{t('setup.step', { step })}</span>
      {/if}
    </div>

    {#if error}
      <div class="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive">
        {error}
      </div>
    {/if}

    {#if step === 1}
      <div class="space-y-3 text-xs">
        <div>
          <label class="block text-muted-foreground mb-1" for="setup-token">{t('setup.tokenLabel')}</label>
          <input
            id="setup-token"
            type="password"
            bind:value={setupToken}
            placeholder={t('setup.tokenPlaceholder')}
            class="h-9 w-full rounded-md border border-border bg-background px-3 font-mono text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
          />
        </div>
        <div>
          <label class="block text-muted-foreground mb-1" for="admin-pass">{t('setup.adminPassLabel')}</label>
          <input
            id="admin-pass"
            type="password"
            bind:value={adminPassword}
            placeholder={t('setup.adminPassPlaceholder')}
            class="h-9 w-full rounded-md border border-border bg-background px-3 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
          />
        </div>
        <div>
          <label class="block text-muted-foreground mb-1" for="admin-pass2">{t('setup.confirmPassLabel')}</label>
          <input
            id="admin-pass2"
            type="password"
            bind:value={adminPasswordConfirm}
            placeholder={t('setup.confirmPassPlaceholder')}
            class="h-9 w-full rounded-md border border-border bg-background px-3 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
          />
        </div>
        <div>
          <label class="block text-muted-foreground mb-1" for="base-url">{t('setup.baseUrlLabel')}</label>
          <input
            id="base-url"
            type="url"
            bind:value={baseURL}
            placeholder="https://files.example.com"
            class="h-9 w-full rounded-md border border-border bg-background px-3 font-mono text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
          />
        </div>
      </div>
    {:else if step === 2}
      <div class="space-y-2.5 text-xs">
        <p class="text-muted-foreground">{t('setup.storageDesc')}</p>

        <button
          type="button"
          onclick={() => (storageMode = 'local')}
          class={`flex w-full items-start gap-3 rounded-lg border p-3.5 text-left transition-colors cursor-pointer ${
            storageMode === 'local' ? 'border-foreground bg-accent/60' : 'border-border bg-background hover:bg-accent/30'
          }`}
        >
          <HardDrive class="mt-0.5 h-4 w-4 shrink-0" />
          <div>
            <div class="font-medium">{t('setup.localOnly')} <span class="ml-1 rounded bg-muted px-1.5 py-0.5 text-[10px] font-mono">{t('setup.recommended')}</span></div>
            <p class="mt-0.5 text-muted-foreground">{t('setup.localDesc')}</p>
          </div>
        </button>

        <button
          type="button"
          onclick={() => (storageMode = 'hybrid')}
          class={`flex w-full items-start gap-3 rounded-lg border p-3.5 text-left transition-colors cursor-pointer ${
            storageMode === 'hybrid' ? 'border-foreground bg-accent/60' : 'border-border bg-background hover:bg-accent/30'
          }`}
        >
          <Layers class="mt-0.5 h-4 w-4 shrink-0" />
          <div>
            <div class="font-medium">{t('setup.hybrid')}</div>
            <p class="mt-0.5 text-muted-foreground">{t('setup.hybridDesc')}</p>
          </div>
        </button>

        <button
          type="button"
          onclick={() => (storageMode = 'object')}
          class={`flex w-full items-start gap-3 rounded-lg border p-3.5 text-left transition-colors cursor-pointer ${
            storageMode === 'object' ? 'border-foreground bg-accent/60' : 'border-border bg-background hover:bg-accent/30'
          }`}
        >
          <Cloud class="mt-0.5 h-4 w-4 shrink-0" />
          <div>
            <div class="font-medium">{t('setup.objectOnly')}</div>
            <p class="mt-0.5 text-muted-foreground">{t('setup.objectDesc')}</p>
          </div>
        </button>
      </div>
    {:else if step === 3 && needsCloud}
      <div class="space-y-3 text-xs">
        <div>
          <label class="block text-muted-foreground mb-1" for="cloud-provider">{t('setup.providerLabel')}</label>
          <select
            id="cloud-provider"
            bind:value={cloudProvider}
            onchange={(e) => {
              const v = e.currentTarget.value;
              if (v !== 'oci_native') applyS3PresetDefaults(v);
              else { discoverRes = null; testRes = null; }
            }}
            class="h-8 w-full rounded-md border border-border bg-background px-2"
          >
            <option value="oci_native">Oracle OCI (Instance Principal / Config)</option>
            <option value="aws">Amazon S3</option>
            <option value="r2">Cloudflare R2</option>
            <option value="oci">Oracle Object Storage (S3)</option>
            <option value="b2">Backblaze B2</option>
            <option value="minio">MinIO</option>
            <option value="wasabi">Wasabi</option>
            <option value="spaces">DigitalOcean Spaces</option>
            <option value="hetzner">Hetzner Object Storage</option>
            <option value="custom">{t('storage.customS3')}</option>
          </select>
        </div>

        {#if isNativeOCI}
          <div class="grid grid-cols-2 gap-2">
            <div>
              <label class="block text-muted-foreground mb-1" for="oci-auth">{t('setup.ociAuthLabel')}</label>
              <select id="oci-auth" bind:value={ociAuthMode} class="h-8 w-full rounded-md border border-border bg-background px-2">
                <option value="instance_principal">{t('setup.ociAuthIP')}</option>
                <option value="config">{t('setup.ociAuthConfig')}</option>
              </select>
            </div>
            <div>
              <label class="block text-muted-foreground mb-1" for="oci-region">{t('setup.ociRegionOpt')}</label>
              <input id="oci-region" bind:value={ociRegion} placeholder="eu-frankfurt-1" class="h-8 w-full rounded-md border border-border bg-background px-2.5 font-mono" />
            </div>
          </div>

          {#if ociAuthMode === 'config'}
            <div class="grid grid-cols-2 gap-2">
              <div>
                <label class="block text-muted-foreground mb-1" for="oci-cfg">{t('setup.ociConfigPath')}</label>
                <input id="oci-cfg" bind:value={ociConfigPath} class="h-8 w-full rounded-md border border-border bg-background px-2.5 font-mono" />
              </div>
              <div>
                <label class="block text-muted-foreground mb-1" for="oci-prof">{t('setup.ociProfile')}</label>
                <input id="oci-prof" bind:value={ociProfile} class="h-8 w-full rounded-md border border-border bg-background px-2.5 font-mono" />
              </div>
            </div>
          {/if}
        {:else}
          <div class="grid grid-cols-3 gap-2">
            <div class="col-span-2">
              <label class="block text-muted-foreground mb-1" for="s3-ep">{t('storage.endpointUrl')}</label>
              <input id="s3-ep" bind:value={s3Endpoint} placeholder="https://s3.us-east-1.amazonaws.com" class="h-8 w-full rounded-md border border-border bg-background px-2.5 font-mono" />
            </div>
            <div>
              <label class="block text-muted-foreground mb-1" for="s3-reg">{t('storage.region')}</label>
              <input id="s3-reg" bind:value={s3Region} placeholder="auto" class="h-8 w-full rounded-md border border-border bg-background px-2.5 font-mono" />
            </div>
          </div>
          <div class="grid grid-cols-2 gap-2">
            <div>
              <label class="block text-muted-foreground mb-1" for="s3-ak">{t('storage.accessKey')}</label>
              <input id="s3-ak" bind:value={s3AccessKey} placeholder="AKIA..." class="h-8 w-full rounded-md border border-border bg-background px-2.5 font-mono" />
            </div>
            <div>
              <label class="block text-muted-foreground mb-1" for="s3-sk">{t('storage.secretKey')}</label>
              <input id="s3-sk" type="password" bind:value={s3SecretKey} placeholder="••••••••" class="h-8 w-full rounded-md border border-border bg-background px-2.5 font-mono" />
            </div>
          </div>
          <div class="grid grid-cols-2 gap-2 items-center">
            <div>
              <label class="block text-muted-foreground mb-1" for="s3-st">{t('setup.s3SessionToken')}</label>
              <input id="s3-st" type="password" bind:value={s3SessionToken} placeholder={t('setup.s3SessionPlaceholder')} class="h-8 w-full rounded-md border border-border bg-background px-2.5 font-mono" />
            </div>
            <label class="inline-flex items-center gap-2 cursor-pointer text-muted-foreground pt-4">
              <input type="checkbox" bind:checked={s3ForcePathStyle} class="accent-foreground" />
              <span>{t('setup.forcePathStyle')}</span>
            </label>
          </div>
        {/if}

        <div class="flex items-center gap-2">
          <button
            type="button"
            onclick={discoverCloud}
            disabled={discovering}
            class="inline-flex h-8 items-center gap-1.5 rounded-md border border-border bg-background px-3 hover:bg-accent cursor-pointer"
          >
            <RefreshCw class={`h-3.5 w-3.5 ${discovering ? 'animate-spin' : ''}`} />
            <span>{t('setup.discover')}</span>
          </button>
          <button
            type="button"
            onclick={testCloud}
            disabled={testing}
            class="inline-flex h-8 items-center gap-1.5 rounded-md border border-border bg-background px-3 hover:bg-accent cursor-pointer"
          >
            <ShieldCheck class="h-3.5 w-3.5" />
            <span>{testing ? t('storage.testing') : t('setup.testConnection')}</span>
          </button>
        </div>

        {#if discoverRes?.warnings?.length}
          <p class="text-[11px] text-amber-600 dark:text-amber-400">{discoverRes.warnings[0]}</p>
        {/if}
        {#if testRes}
          <div class={`rounded-md border px-3 py-2 text-[11px] ${testRes.ok ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300' : 'border-destructive/40 bg-destructive/10 text-destructive'}`}>
            {testRes.ok ? t('setup.connectedNs', { target: testRes.namespace || testRes.region || '' }) : testRes.error}
          </div>
        {/if}

        {#if isNativeOCI}
          <div>
            <label class="block text-muted-foreground mb-1" for="oci-comp">{t('setup.ociCompartment')}</label>
            {#if discoverRes?.compartments?.length}
              <select id="oci-comp" bind:value={ociCompartment} class="h-8 w-full rounded-md border border-border bg-background px-2 font-mono">
                {#each discoverRes.compartments as c}
                  <option value={c.id}>{c.name}</option>
                {/each}
              </select>
            {:else}
              <input id="oci-comp" bind:value={ociCompartment} placeholder="ocid1.compartment.oc1..xxxx" class="h-8 w-full rounded-md border border-border bg-background px-2.5 font-mono" />
            {/if}
          </div>

          <div class="grid grid-cols-2 gap-2">
            <div>
              <label class="block text-muted-foreground mb-1" for="oci-b1">{t('setup.imagesDefaultBucket')}</label>
              <input id="oci-b1" bind:value={ociScreenshotsBucket} list="cloud-buckets-list" class="h-8 w-full rounded-md border border-border bg-background px-2.5 font-mono" />
            </div>
            <div>
              <label class="block text-muted-foreground mb-1" for="oci-b2">{t('storage.videosBucket')}</label>
              <input id="oci-b2" bind:value={ociVideosBucket} list="cloud-buckets-list" class="h-8 w-full rounded-md border border-border bg-background px-2.5 font-mono" />
            </div>
          </div>
        {:else}
          <div class="grid grid-cols-2 gap-2">
            <div>
              <label class="block text-muted-foreground mb-1" for="s3-b1">{t('setup.imagesDefaultBucket')}</label>
              <input id="s3-b1" bind:value={s3ScreenshotsBucket} list="cloud-buckets-list" class="h-8 w-full rounded-md border border-border bg-background px-2.5 font-mono" />
            </div>
            <div>
              <label class="block text-muted-foreground mb-1" for="s3-b2">{t('storage.videosBucket')}</label>
              <input id="s3-b2" bind:value={s3VideosBucket} list="cloud-buckets-list" class="h-8 w-full rounded-md border border-border bg-background px-2.5 font-mono" />
            </div>
          </div>
        {/if}

        <datalist id="cloud-buckets-list">
          {#each discoverRes?.buckets || [] as b}
            <option value={b.name}></option>
          {/each}
        </datalist>

        <label class="inline-flex items-center gap-2 cursor-pointer text-muted-foreground">
          <input type="checkbox" bind:checked={importExisting} class="accent-foreground" />
          <span>{t('setup.importExisting')}</span>
        </label>
      </div>
    {:else if step === 4}
      <div class="space-y-3 text-xs">
        <div class="grid grid-cols-2 gap-3">
          <div>
            <label class="block text-muted-foreground mb-1" for="local-lim">{t('setup.localLimit')}</label>
            <input id="local-lim" bind:value={localLimit} placeholder="30GB" class="h-8 w-full rounded-md border border-border bg-background px-2.5 font-mono" />
          </div>
          <div>
            <label class="block text-muted-foreground mb-1" for="ret-days">{t('setup.retentionDaysLabel')}</label>
            <input id="ret-days" type="number" min="0" bind:value={retentionDays} class="h-8 w-full rounded-md border border-border bg-background px-2.5 font-mono" />
          </div>
        </div>

        {#if storageMode === 'hybrid'}
          <div class="grid grid-cols-3 gap-2 pt-1">
            <div>
              <label class="block text-muted-foreground mb-1" for="r-img">{t('storage.routingImages')}</label>
              <select id="r-img" bind:value={routingImages} class="h-8 w-full rounded-md border border-border bg-background px-2">
                <option value="auto">{t('storage.autoOci')}</option>
                <option value="oci">OCI</option>
                <option value="local">{t('common.local')}</option>
              </select>
            </div>
            <div>
              <label class="block text-muted-foreground mb-1" for="r-vid">{t('storage.routingVideos')}</label>
              <select id="r-vid" bind:value={routingVideos} class="h-8 w-full rounded-md border border-border bg-background px-2">
                <option value="auto">{t('storage.autoLocal')}</option>
                <option value="local">{t('common.local')}</option>
                <option value="oci">OCI</option>
              </select>
            </div>
            <div>
              <label class="block text-muted-foreground mb-1" for="r-file">{t('storage.routingFiles')}</label>
              <select id="r-file" bind:value={routingFiles} class="h-8 w-full rounded-md border border-border bg-background px-2">
                <option value="auto">{t('storage.autoLocal')}</option>
                <option value="local">{t('common.local')}</option>
                <option value="oci">OCI</option>
              </select>
            </div>
          </div>
        {/if}

        <div class="rounded-lg border border-border bg-muted/40 p-3 space-y-1 text-[11px] text-muted-foreground">
          <div><strong class="text-foreground">{t('setup.summaryPublicUrl')}</strong> <span class="font-mono">{baseURL}</span></div>
          <div><strong class="text-foreground">{t('setup.summaryStorageMode')}</strong> <span class="font-mono uppercase">{storageMode}</span></div>
          <div><strong class="text-foreground">{t('setup.summaryLocalLimit')}</strong> <span class="font-mono">{localLimit}</span> &middot; <strong class="text-foreground">{t('setup.summaryRetention')}</strong> {retentionDays === 0 ? t('common.never') : t('time.daysShort', { count: retentionDays })}</div>
          {#if needsCloud}
            <div>
              <strong class="text-foreground">{t('setup.summaryBuckets', { provider: isNativeOCI ? 'OCI' : cloudProvider.toUpperCase() })}</strong>
              <span class="font-mono">{isNativeOCI ? `${ociScreenshotsBucket}, ${ociVideosBucket}` : `${s3ScreenshotsBucket}, ${s3VideosBucket}`}</span>
            </div>
          {/if}
        </div>
      </div>
    {:else if step === 5}
      <div class="space-y-4 text-xs">
        <div class="flex items-center gap-2 text-emerald-600 dark:text-emerald-400 font-medium">
          <Check class="h-4 w-4" />
          <span>{t('setup.completeTitle')}</span>
        </div>

        <p class="text-muted-foreground">{t('setup.completeDesc')}</p>

        {#if createdToken}
          <div class="rounded-md border border-border bg-muted/50 p-3 space-y-1.5">
            <p class="font-medium">{t('tokens.copyNow')}</p>
            <div class="flex items-center gap-2">
              <code class="flex-1 truncate rounded bg-background px-2 py-1 font-mono text-[11px]">{createdToken}</code>
              <button type="button" onclick={copyToken} class="inline-flex h-7 items-center gap-1 rounded border border-border bg-card px-2 hover:bg-accent cursor-pointer">
                {#if copiedTok}<Check class="h-3 w-3 text-emerald-500" /> {t('common.copied')}{:else}<Copy class="h-3 w-3" /> {t('common.copy')}{/if}
              </button>
            </div>
          </div>
        {/if}

        <button
          type="button"
          onclick={onComplete}
          class="h-9 w-full rounded-md bg-foreground text-xs font-medium text-background hover:opacity-90 cursor-pointer"
        >
          {t('setup.goToAdmin')}
        </button>
      </div>
    {/if}

    {#if step < 5}
      <div class="flex items-center justify-between border-t border-border pt-4 text-xs">
        {#if step > 1}
          <button type="button" onclick={prevStep} class="inline-flex h-8 items-center gap-1 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">
            <ArrowLeft class="h-3.5 w-3.5" /> {t('common.back')}
          </button>
        {:else}
          <span></span>
        {/if}

        {#if step < 4}
          <button type="button" onclick={nextStep} class="inline-flex h-8 items-center gap-1 rounded-md bg-foreground px-3.5 font-medium text-background hover:opacity-90 cursor-pointer">
            {t('common.next')} <ArrowRight class="h-3.5 w-3.5" />
          </button>
        {:else}
          <button
            type="button"
            onclick={finishSetup}
            disabled={submitting}
            class="inline-flex h-8 items-center gap-1 rounded-md bg-foreground px-4 font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer"
          >
            {submitting ? t('setup.finishing') : t('setup.finish')}
          </button>
        {/if}
      </div>
    {/if}
  </div>
</div>
