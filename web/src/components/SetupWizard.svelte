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

<div class="min-h-[100dvh] flex flex-col items-center justify-center bg-background px-5 py-12 text-foreground">
  <div class="fixed top-[max(1rem,env(safe-area-inset-top,0px))] right-[max(1rem,env(safe-area-inset-right,0px))] z-10 flex items-center gap-1">
    <LanguageToggle />
    <ThemeToggle />
  </div>

  <div class="w-full max-w-[460px] space-y-6 claudy-section-in">
    <!-- Brand & Progress -->
    <div class="space-y-4">
      <div class="flex items-center justify-between gap-3">
        <div class="flex items-center gap-3.5">
          <div class="shrink-0 text-foreground">
            <Logo size={34} />
          </div>
          <div class="space-y-0.5">
            <h1 class="page-title text-xl sm:text-2xl text-foreground">{t('setup.title')}</h1>
            <p class="text-[13px] text-muted-foreground">{t('setup.subtitle')}</p>
          </div>
        </div>
        {#if step < 5}
          <span class="shrink-0 font-mono text-[11px] text-muted-foreground">{t('setup.step', { step })}</span>
        {/if}
      </div>

      {#if step < 5}
        <div class="grid grid-cols-4 gap-1.5" aria-hidden="true">
          {#each [1, 2, 3, 4] as s}
            <div
              class={`h-1 rounded-full transition-colors duration-200 ${
                s <= step ? 'bg-foreground' : 'bg-muted'
              }`}
            ></div>
          {/each}
        </div>
      {/if}
    </div>

    {#if error}
      <div class="rounded-xl border border-destructive/30 bg-destructive/10 px-3.5 py-2.5 text-xs text-destructive">
        {error}
      </div>
    {/if}

    {#key step}
      <div class="claudy-section-in">
        {#if step === 1}
          <div class="space-y-3.5 text-xs">
            <div class="space-y-1.5">
              <label class="block text-muted-foreground" for="setup-token">{t('setup.tokenLabel')}</label>
              <input
                id="setup-token"
                type="password"
                bind:value={setupToken}
                placeholder={t('setup.tokenPlaceholder')}
                class="h-10.5 w-full rounded-xl border border-border/80 bg-card/80 px-3.5 font-mono text-xs text-foreground placeholder:text-muted-foreground/80 transition-colors focus:border-foreground/50 focus:bg-card focus:outline-none"
              />
            </div>
            <div class="space-y-1.5">
              <label class="block text-muted-foreground" for="admin-pass">{t('setup.adminPassLabel')}</label>
              <input
                id="admin-pass"
                type="password"
                bind:value={adminPassword}
                placeholder={t('setup.adminPassPlaceholder')}
                class="h-10.5 w-full rounded-xl border border-border/80 bg-card/80 px-3.5 text-sm text-foreground placeholder:text-muted-foreground/80 transition-colors focus:border-foreground/50 focus:bg-card focus:outline-none"
              />
            </div>
            <div class="space-y-1.5">
              <label class="block text-muted-foreground" for="admin-pass2">{t('setup.confirmPassLabel')}</label>
              <input
                id="admin-pass2"
                type="password"
                bind:value={adminPasswordConfirm}
                placeholder={t('setup.confirmPassPlaceholder')}
                class="h-10.5 w-full rounded-xl border border-border/80 bg-card/80 px-3.5 text-sm text-foreground placeholder:text-muted-foreground/80 transition-colors focus:border-foreground/50 focus:bg-card focus:outline-none"
              />
            </div>
            <div class="space-y-1.5">
              <label class="block text-muted-foreground" for="base-url">{t('setup.baseUrlLabel')}</label>
              <input
                id="base-url"
                type="url"
                bind:value={baseURL}
                placeholder="https://files.example.com"
                class="h-10.5 w-full rounded-xl border border-border/80 bg-card/80 px-3.5 font-mono text-xs text-foreground placeholder:text-muted-foreground/80 transition-colors focus:border-foreground/50 focus:bg-card focus:outline-none"
              />
            </div>
          </div>
        {:else if step === 2}
          <div class="space-y-3 text-xs">
            <p class="text-[13px] text-muted-foreground">{t('setup.storageDesc')}</p>

            <button
              type="button"
              onclick={() => (storageMode = 'local')}
              class={`flex w-full items-start gap-3.5 rounded-xl border p-4 text-left transition-colors cursor-pointer ${
                storageMode === 'local'
                  ? 'border-foreground bg-card'
                  : 'border-border/70 bg-card/40 hover:bg-card/80'
              }`}
            >
              <div class={`flex h-8 w-8 shrink-0 items-center justify-center rounded-lg ${storageMode === 'local' ? 'bg-foreground text-background' : 'bg-muted text-muted-foreground'}`}>
                <HardDrive class="h-4 w-4" />
              </div>
              <div class="min-w-0">
                <div class="text-[13px] font-medium text-foreground">
                  {t('setup.localOnly')}
                  <span class="ml-1.5 rounded-md bg-muted px-1.5 py-0.5 text-[10px] font-mono text-muted-foreground">{t('setup.recommended')}</span>
                </div>
                <p class="mt-0.5 text-muted-foreground">{t('setup.localDesc')}</p>
              </div>
            </button>

            <button
              type="button"
              onclick={() => (storageMode = 'hybrid')}
              class={`flex w-full items-start gap-3.5 rounded-xl border p-4 text-left transition-colors cursor-pointer ${
                storageMode === 'hybrid'
                  ? 'border-foreground bg-card'
                  : 'border-border/70 bg-card/40 hover:bg-card/80'
              }`}
            >
              <div class={`flex h-8 w-8 shrink-0 items-center justify-center rounded-lg ${storageMode === 'hybrid' ? 'bg-foreground text-background' : 'bg-muted text-muted-foreground'}`}>
                <Layers class="h-4 w-4" />
              </div>
              <div class="min-w-0">
                <div class="text-[13px] font-medium text-foreground">{t('setup.hybrid')}</div>
                <p class="mt-0.5 text-muted-foreground">{t('setup.hybridDesc')}</p>
              </div>
            </button>

            <button
              type="button"
              onclick={() => (storageMode = 'object')}
              class={`flex w-full items-start gap-3.5 rounded-xl border p-4 text-left transition-colors cursor-pointer ${
                storageMode === 'object'
                  ? 'border-foreground bg-card'
                  : 'border-border/70 bg-card/40 hover:bg-card/80'
              }`}
            >
              <div class={`flex h-8 w-8 shrink-0 items-center justify-center rounded-lg ${storageMode === 'object' ? 'bg-foreground text-background' : 'bg-muted text-muted-foreground'}`}>
                <Cloud class="h-4 w-4" />
              </div>
              <div class="min-w-0">
                <div class="text-[13px] font-medium text-foreground">{t('setup.objectOnly')}</div>
                <p class="mt-0.5 text-muted-foreground">{t('setup.objectDesc')}</p>
              </div>
            </button>
          </div>
        {:else if step === 3 && needsCloud}
          <div class="space-y-3.5 text-xs">
            <div class="space-y-1.5">
              <label class="block text-muted-foreground" for="cloud-provider">{t('setup.providerLabel')}</label>
              <select
                id="cloud-provider"
                bind:value={cloudProvider}
                onchange={(e) => {
                  const v = e.currentTarget.value;
                  if (v !== 'oci_native') applyS3PresetDefaults(v);
                  else { discoverRes = null; testRes = null; }
                }}
                class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none"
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
              <div class="grid grid-cols-2 gap-2.5">
                <div class="space-y-1.5">
                  <label class="block text-muted-foreground" for="oci-auth">{t('setup.ociAuthLabel')}</label>
                  <select id="oci-auth" bind:value={ociAuthMode} class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none">
                    <option value="instance_principal">{t('setup.ociAuthIP')}</option>
                    <option value="config">{t('setup.ociAuthConfig')}</option>
                  </select>
                </div>
                <div class="space-y-1.5">
                  <label class="block text-muted-foreground" for="oci-region">{t('setup.ociRegionOpt')}</label>
                  <input id="oci-region" bind:value={ociRegion} placeholder="eu-frankfurt-1" class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none" />
                </div>
              </div>

              {#if ociAuthMode === 'config'}
                <div class="grid grid-cols-2 gap-2.5">
                  <div class="space-y-1.5">
                    <label class="block text-muted-foreground" for="oci-cfg">{t('setup.ociConfigPath')}</label>
                    <input id="oci-cfg" bind:value={ociConfigPath} class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none" />
                  </div>
                  <div class="space-y-1.5">
                    <label class="block text-muted-foreground" for="oci-prof">{t('setup.ociProfile')}</label>
                    <input id="oci-prof" bind:value={ociProfile} class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none" />
                  </div>
                </div>
              {/if}
            {:else}
              <div class="grid grid-cols-3 gap-2.5">
                <div class="col-span-2 space-y-1.5">
                  <label class="block text-muted-foreground" for="s3-ep">{t('storage.endpointUrl')}</label>
                  <input id="s3-ep" bind:value={s3Endpoint} placeholder="https://s3.us-east-1.amazonaws.com" class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none" />
                </div>
                <div class="space-y-1.5">
                  <label class="block text-muted-foreground" for="s3-reg">{t('storage.region')}</label>
                  <input id="s3-reg" bind:value={s3Region} placeholder="auto" class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none" />
                </div>
              </div>
              <div class="grid grid-cols-2 gap-2.5">
                <div class="space-y-1.5">
                  <label class="block text-muted-foreground" for="s3-ak">{t('storage.accessKey')}</label>
                  <input id="s3-ak" bind:value={s3AccessKey} placeholder="AKIA..." class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none" />
                </div>
                <div class="space-y-1.5">
                  <label class="block text-muted-foreground" for="s3-sk">{t('storage.secretKey')}</label>
                  <input id="s3-sk" type="password" bind:value={s3SecretKey} placeholder="••••••••" class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none" />
                </div>
              </div>
              <div class="grid grid-cols-2 gap-2.5 items-center">
                <div class="space-y-1.5">
                  <label class="block text-muted-foreground" for="s3-st">{t('setup.s3SessionToken')}</label>
                  <input id="s3-st" type="password" bind:value={s3SessionToken} placeholder={t('setup.s3SessionPlaceholder')} class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none" />
                </div>
                <label class="inline-flex items-center gap-2 cursor-pointer text-muted-foreground pt-5">
                  <input type="checkbox" bind:checked={s3ForcePathStyle} class="accent-foreground" />
                  <span>{t('setup.forcePathStyle')}</span>
                </label>
              </div>
            {/if}

            <div class="flex items-center gap-2 pt-0.5">
              <button
                type="button"
                onclick={discoverCloud}
                disabled={discovering}
                class="inline-flex h-9 items-center gap-1.5 rounded-xl bg-muted/80 px-3.5 text-foreground hover:bg-muted transition-colors cursor-pointer"
              >
                <RefreshCw class={`h-3.5 w-3.5 ${discovering ? 'animate-spin' : ''}`} />
                <span>{t('setup.discover')}</span>
              </button>
              <button
                type="button"
                onclick={testCloud}
                disabled={testing}
                class="inline-flex h-9 items-center gap-1.5 rounded-xl bg-muted/80 px-3.5 text-foreground hover:bg-muted transition-colors cursor-pointer"
              >
                <ShieldCheck class="h-3.5 w-3.5" />
                <span>{testing ? t('storage.testing') : t('setup.testConnection')}</span>
              </button>
            </div>

            {#if discoverRes?.warnings?.length}
              <p class="text-[11px] text-amber-600 dark:text-amber-400">{discoverRes.warnings[0]}</p>
            {/if}
            {#if testRes}
              <div class={`rounded-xl border px-3.5 py-2.5 text-[11px] ${testRes.ok ? 'border-emerald-500/35 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300' : 'border-destructive/35 bg-destructive/10 text-destructive'}`}>
                {testRes.ok ? t('setup.connectedNs', { target: testRes.namespace || testRes.region || '' }) : testRes.error}
              </div>
            {/if}

            {#if isNativeOCI}
              <div class="space-y-1.5">
                <label class="block text-muted-foreground" for="oci-comp">{t('setup.ociCompartment')}</label>
                {#if discoverRes?.compartments?.length}
                  <select id="oci-comp" bind:value={ociCompartment} class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none">
                    {#each discoverRes.compartments as c}
                      <option value={c.id}>{c.name}</option>
                    {/each}
                  </select>
                {:else}
                  <input id="oci-comp" bind:value={ociCompartment} placeholder="ocid1.compartment.oc1..xxxx" class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none" />
                {/if}
              </div>

              <div class="grid grid-cols-2 gap-2.5">
                <div class="space-y-1.5">
                  <label class="block text-muted-foreground" for="oci-b1">{t('setup.imagesDefaultBucket')}</label>
                  <input id="oci-b1" bind:value={ociScreenshotsBucket} list="cloud-buckets-list" class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none" />
                </div>
                <div class="space-y-1.5">
                  <label class="block text-muted-foreground" for="oci-b2">{t('storage.videosBucket')}</label>
                  <input id="oci-b2" bind:value={ociVideosBucket} list="cloud-buckets-list" class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none" />
                </div>
              </div>
            {:else}
              <div class="grid grid-cols-2 gap-2.5">
                <div class="space-y-1.5">
                  <label class="block text-muted-foreground" for="s3-b1">{t('setup.imagesDefaultBucket')}</label>
                  <input id="s3-b1" bind:value={s3ScreenshotsBucket} list="cloud-buckets-list" class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none" />
                </div>
                <div class="space-y-1.5">
                  <label class="block text-muted-foreground" for="s3-b2">{t('storage.videosBucket')}</label>
                  <input id="s3-b2" bind:value={s3VideosBucket} list="cloud-buckets-list" class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none" />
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
          <div class="space-y-4 text-xs">
            <div class="grid grid-cols-2 gap-3">
              <div class="space-y-1.5">
                <label class="block text-muted-foreground" for="local-lim">{t('setup.localLimit')}</label>
                <input id="local-lim" bind:value={localLimit} placeholder="30GB" class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none" />
              </div>
              <div class="space-y-1.5">
                <label class="block text-muted-foreground" for="ret-days">{t('setup.retentionDaysLabel')}</label>
                <input id="ret-days" type="number" min="0" bind:value={retentionDays} class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-3 font-mono text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none" />
              </div>
            </div>

            {#if storageMode === 'hybrid'}
              <div class="grid grid-cols-3 gap-2.5">
                <div class="space-y-1.5">
                  <label class="block text-muted-foreground" for="r-img">{t('storage.routingImages')}</label>
                  <select id="r-img" bind:value={routingImages} class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-2.5 text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none">
                    <option value="auto">{t('storage.autoOci')}</option>
                    <option value="oci">OCI</option>
                    <option value="local">{t('common.local')}</option>
                  </select>
                </div>
                <div class="space-y-1.5">
                  <label class="block text-muted-foreground" for="r-vid">{t('storage.routingVideos')}</label>
                  <select id="r-vid" bind:value={routingVideos} class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-2.5 text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none">
                    <option value="auto">{t('storage.autoLocal')}</option>
                    <option value="local">{t('common.local')}</option>
                    <option value="oci">OCI</option>
                  </select>
                </div>
                <div class="space-y-1.5">
                  <label class="block text-muted-foreground" for="r-file">{t('storage.routingFiles')}</label>
                  <select id="r-file" bind:value={routingFiles} class="h-10 w-full rounded-xl border border-border/80 bg-card/80 px-2.5 text-xs text-foreground focus:border-foreground/50 focus:bg-card focus:outline-none">
                    <option value="auto">{t('storage.autoLocal')}</option>
                    <option value="local">{t('common.local')}</option>
                    <option value="oci">OCI</option>
                  </select>
                </div>
              </div>
            {/if}

            <div class="inset-surface rounded-xl p-4 space-y-1.5 text-xs text-muted-foreground">
              <div><strong class="font-medium text-foreground">{t('setup.summaryPublicUrl')}</strong> <span class="font-mono">{baseURL}</span></div>
              <div><strong class="font-medium text-foreground">{t('setup.summaryStorageMode')}</strong> <span class="font-mono uppercase">{storageMode}</span></div>
              <div><strong class="font-medium text-foreground">{t('setup.summaryLocalLimit')}</strong> <span class="font-mono">{localLimit}</span> &middot; <strong class="font-medium text-foreground">{t('setup.summaryRetention')}</strong> {retentionDays === 0 ? t('common.never') : t('time.daysShort', { count: retentionDays })}</div>
              {#if needsCloud}
                <div>
                  <strong class="font-medium text-foreground">{t('setup.summaryBuckets', { provider: isNativeOCI ? 'OCI' : cloudProvider.toUpperCase() })}</strong>
                  <span class="font-mono">{isNativeOCI ? `${ociScreenshotsBucket}, ${ociVideosBucket}` : `${s3ScreenshotsBucket}, ${s3VideosBucket}`}</span>
                </div>
              {/if}
            </div>
          </div>
        {:else if step === 5}
          <div class="space-y-5 text-xs">
            <div class="flex items-center gap-3">
              <div class="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-emerald-500/15 text-emerald-500">
                <Check class="h-4.5 w-4.5" />
              </div>
              <div>
                <div class="text-sm font-semibold text-foreground">{t('setup.completeTitle')}</div>
                <p class="mt-0.5 text-muted-foreground">{t('setup.completeDesc')}</p>
              </div>
            </div>

            {#if createdToken}
              <div class="inset-surface rounded-xl p-4 space-y-2">
                <p class="font-medium text-foreground">{t('tokens.copyNow')}</p>
                <div class="flex items-center gap-2">
                  <code class="flex-1 truncate rounded-lg bg-background px-2.5 py-1.5 font-mono text-[11px]">{createdToken}</code>
                  <button type="button" onclick={copyToken} class="inline-flex h-8 items-center gap-1.5 rounded-lg bg-card px-2.5 text-foreground hover:bg-accent transition-colors cursor-pointer">
                    {#if copiedTok}<Check class="h-3.5 w-3.5 text-emerald-500" /> {t('common.copied')}{:else}<Copy class="h-3.5 w-3.5" /> {t('common.copy')}{/if}
                  </button>
                </div>
              </div>
            {/if}

            <button
              type="button"
              onclick={onComplete}
              class="h-11 w-full rounded-xl bg-foreground text-sm font-medium text-background transition-opacity hover:opacity-90 cursor-pointer"
            >
              {t('setup.goToAdmin')}
            </button>
          </div>
        {/if}
      </div>
    {/key}

    {#if step < 5}
      <div class="flex items-center justify-between pt-2 text-[13px]">
        {#if step > 1}
          <button type="button" onclick={prevStep} class="inline-flex h-10 items-center gap-1.5 rounded-xl bg-muted/75 px-4 font-medium text-foreground hover:bg-muted transition-colors cursor-pointer">
            <ArrowLeft class="h-3.5 w-3.5" /> {t('common.back')}
          </button>
        {:else}
          <span></span>
        {/if}

        {#if step < 4}
          <button type="button" onclick={nextStep} class="inline-flex h-10 items-center gap-1.5 rounded-xl bg-foreground px-5 font-medium text-background hover:opacity-90 transition-opacity cursor-pointer">
            {t('common.next')} <ArrowRight class="h-3.5 w-3.5" />
          </button>
        {:else}
          <button
            type="button"
            onclick={finishSetup}
            disabled={submitting}
            class="inline-flex h-10 items-center gap-1.5 rounded-xl bg-foreground px-5 font-medium text-background hover:opacity-90 disabled:opacity-50 transition-opacity cursor-pointer"
          >
            {submitting ? t('setup.finishing') : t('setup.finish')}
          </button>
        {/if}
      </div>
    {/if}
  </div>
</div>
