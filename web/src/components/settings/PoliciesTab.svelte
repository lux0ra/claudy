<script lang="ts">
  import { onMount } from 'svelte';
  import { slide } from 'svelte/transition';
  import { cubicOut } from 'svelte/easing';
  import { Clock, Shield, ShieldCheck, Trash2 } from 'lucide-svelte';
  import { api, type AdminStats, type TrashSettings, type UploadPolicy } from '../../lib/api';
  import { formatBytes, t, translateError } from '../../lib/i18n/index.svelte';

  let {
    stats = null,
    onToast,
  }: {
    stats?: AdminStats | null;
    onToast: (msg: string, kind?: 'ok' | 'err') => void;
  } = $props();

  let trashCfg = $state<TrashSettings | null>(null);
  let savingTrash = $state(false);
  let uploadPolicy = $state<UploadPolicy | null>(null);
  let blockedExtText = $state('');
  let savingPolicy = $state(false);

  async function load() {
    try {
      const [tc, up] = await Promise.all([
        api.getTrashSettings(),
        api.getUploadPolicy().catch(() => null),
      ]);
      trashCfg = tc;
      if (up) {
        uploadPolicy = up;
        blockedExtText = up.blocked_extensions.join(', ');
      }
    } catch (e) {
      onToast(translateError(e), 'err');
    }
  }

  async function saveUploadPolicy(
    patch?: Partial<{
      blocked_extensions: string[];
      strip_exif: boolean;
      optimize_images: boolean;
      webdav_enabled: boolean;
    }>
  ) {
    if (!uploadPolicy) return;
    savingPolicy = true;
    try {
      const payload = patch ?? {
        blocked_extensions: blockedExtText
          .split(/[\s,;]+/)
          .map((s) => s.trim().toLowerCase().replace(/^\.+/, ''))
          .filter(Boolean),
      };
      const res = await api.updateUploadPolicy(payload);
      uploadPolicy = res;
      if (payload.blocked_extensions !== undefined) {
        blockedExtText = res.blocked_extensions.join(', ');
      }
      onToast(t('policies.uploadPolicySaved'));
    } catch (err) {
      onToast(translateError(err), 'err');
    } finally {
      savingPolicy = false;
    }
  }

  onMount(load);

  async function saveTrash(payload: { enabled?: boolean; retention_days?: number; max_retention_days?: number }) {
    savingTrash = true;
    try {
      trashCfg = await api.updateTrashSettings(payload);
      onToast(t('policies.updated'));
    } catch (err) {
      onToast(translateError(err), 'err');
    } finally {
      savingTrash = false;
    }
  }
</script>

<div class="space-y-5">
  <!-- Global Trash Policy -->
  {#if trashCfg}
    <section class="surface-panel p-5 space-y-3.5 text-xs">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2 section-title">
          <Trash2 class="h-4 w-4 text-muted-foreground" />
          <span>{t('policies.trashTitle')}</span>
        </div>
        <button
          type="button"
          disabled={savingTrash}
          onclick={() => saveTrash({ enabled: !trashCfg!.enabled })}
          class={`rounded-md border px-2.5 py-1 text-[11px] font-medium transition-colors cursor-pointer disabled:opacity-50 ${
            trashCfg.enabled
              ? 'border-foreground bg-foreground text-background'
              : 'border-border bg-background text-muted-foreground hover:text-foreground'
          }`}
        >
          {trashCfg.enabled ? t('common.available') : t('common.disabled')}
        </button>
      </div>
      <p class="text-[11px] text-muted-foreground">
        {t('policies.trashDesc')}
      </p>
      {#if trashCfg.enabled}
        <div transition:slide={{ duration: 180, easing: cubicOut }} class="flex flex-wrap items-center gap-4 pt-1">
          <div class="flex items-center gap-2">
            <span class="text-muted-foreground">{t('policies.defaultRetention')}</span>
            <div class="inline-flex rounded-md border border-border bg-background p-0.5">
              {#each [1, 7, 14, 30].filter((d) => d <= trashCfg!.max_retention_days) as d}
                <button
                  type="button"
                  disabled={savingTrash}
                  onclick={() => saveTrash({ retention_days: d })}
                  class={`rounded px-2 py-1 font-mono text-[11px] cursor-pointer disabled:opacity-50 ${
                    trashCfg.retention_days === d
                      ? 'bg-foreground text-background font-medium'
                      : 'text-muted-foreground hover:text-foreground'
                  }`}
                >
                  {t('time.daysShort', { count: d })}
                </button>
              {/each}
            </div>
          </div>

          <div class="flex items-center gap-2">
            <span class="text-muted-foreground">{t('policies.maxAllowed')}</span>
            <div class="inline-flex rounded-md border border-border bg-background p-0.5">
              {#each [7, 14, 30, 60, 90] as d}
                <button
                  type="button"
                  disabled={savingTrash}
                  onclick={() => saveTrash({ max_retention_days: d })}
                  class={`rounded px-2 py-1 font-mono text-[11px] cursor-pointer disabled:opacity-50 ${
                    trashCfg.max_retention_days === d
                      ? 'bg-foreground text-background font-medium'
                      : 'text-muted-foreground hover:text-foreground'
                  }`}
                >
                  {t('time.daysShort', { count: d })}
                </button>
              {/each}
            </div>
          </div>
        </div>
      {/if}
    </section>
  {/if}

  <!-- Upload Security & Privacy -->
  {#if uploadPolicy}
    <section class="surface-panel p-5 space-y-4 text-xs">
      <div class="space-y-1">
        <div class="flex items-center gap-2 section-title">
          <ShieldCheck class="h-4 w-4 text-muted-foreground" />
          <span>{t('policies.uploadSecurityTitle')}</span>
        </div>
        <p class="text-[11px] text-muted-foreground">{t('policies.uploadSecurityDesc')}</p>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border/70 bg-background/50 p-3 inset-surface">
        <div class="space-y-0.5 min-w-0 flex-1">
          <div class="font-medium text-foreground">{t('policies.stripExifLabel')}</div>
          <p class="text-[11px] text-muted-foreground">{t('policies.stripExifDesc')}</p>
        </div>
        <button
          type="button"
          role="switch"
          aria-checked={uploadPolicy.strip_exif}
          disabled={savingPolicy}
          onclick={() => saveUploadPolicy({ strip_exif: !uploadPolicy!.strip_exif })}
          class={`rounded-md border px-2.5 py-1 text-[11px] font-medium transition-colors cursor-pointer disabled:opacity-50 ${
            uploadPolicy.strip_exif
              ? 'border-foreground bg-foreground text-background'
              : 'border-border bg-background text-muted-foreground hover:text-foreground'
          }`}
        >
          {uploadPolicy.strip_exif ? t('common.enabled') : t('common.disabled')}
        </button>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border/70 bg-background/50 p-3 inset-surface">
        <div class="space-y-0.5 min-w-0 flex-1">
          <div class="font-medium text-foreground">{t('policies.optimizeImagesLabel')}</div>
          <p class="text-[11px] text-muted-foreground">{t('policies.optimizeImagesDesc')}</p>
        </div>
        <button
          type="button"
          role="switch"
          aria-checked={uploadPolicy.optimize_images}
          disabled={savingPolicy}
          onclick={() => saveUploadPolicy({ optimize_images: !uploadPolicy!.optimize_images })}
          class={`rounded-md border px-2.5 py-1 text-[11px] font-medium transition-colors cursor-pointer disabled:opacity-50 ${
            uploadPolicy.optimize_images
              ? 'border-foreground bg-foreground text-background'
              : 'border-border bg-background text-muted-foreground hover:text-foreground'
          }`}
        >
          {uploadPolicy.optimize_images ? t('common.enabled') : t('common.disabled')}
        </button>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border/70 bg-background/50 p-3 inset-surface">
        <div class="space-y-0.5 min-w-0 flex-1">
          <div class="font-medium text-foreground">{t('policies.webdavLabel')}</div>
          <p class="text-[11px] text-muted-foreground">{t('policies.webdavDesc')}</p>
        </div>
        <button
          type="button"
          role="switch"
          aria-checked={uploadPolicy.webdav_enabled}
          disabled={savingPolicy}
          onclick={() => saveUploadPolicy({ webdav_enabled: !uploadPolicy!.webdav_enabled })}
          class={`rounded-md border px-2.5 py-1 text-[11px] font-medium transition-colors cursor-pointer disabled:opacity-50 ${
            uploadPolicy.webdav_enabled
              ? 'border-foreground bg-foreground text-background'
              : 'border-border bg-background text-muted-foreground hover:text-foreground'
          }`}
        >
          {uploadPolicy.webdav_enabled ? t('common.enabled') : t('common.disabled')}
        </button>
      </div>

      <div class="space-y-2">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <label for="blocked-ext-input" class="font-medium text-foreground">{t('policies.blockedExtLabel')}</label>
          <div class="flex items-center gap-1.5">
            <button
              type="button"
              disabled={savingPolicy}
              onclick={() => saveUploadPolicy({ blocked_extensions: uploadPolicy!.dangerous_preset })}
              class="h-7 rounded-md border border-border bg-background px-2 text-[11px] hover:bg-accent cursor-pointer disabled:opacity-50"
            >
              {t('policies.applyDangerousPreset')}
            </button>
            {#if blockedExtText.trim()}
              <button
                type="button"
                disabled={savingPolicy}
                onclick={() => saveUploadPolicy({ blocked_extensions: [] })}
                class="h-7 rounded-md border border-border bg-background px-2 text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer disabled:opacity-50"
              >
                {t('policies.clearBlocked')}
              </button>
            {/if}
          </div>
        </div>
        <form onsubmit={(e) => { e.preventDefault(); saveUploadPolicy(); }} class="flex flex-wrap items-center gap-2">
          <input
            id="blocked-ext-input"
            type="text"
            bind:value={blockedExtText}
            placeholder={t('policies.blockedExtPlaceholder')}
            class="h-8 flex-1 min-w-[200px] rounded-md border border-border bg-background px-2.5 font-mono text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
          />
          <button
            type="submit"
            disabled={savingPolicy}
            class="h-8 rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer"
          >
            {savingPolicy ? t('common.saving') : t('common.save')}
          </button>
        </form>
      </div>
    </section>
  {/if}

  <!-- Global File Auto-Expiry & Upload Limits (configured on server) -->
  {#if stats}
    <section class="surface-panel p-5 space-y-3.5 text-xs">
      <div class="flex items-center gap-2 section-title">
        <Clock class="h-4 w-4 text-muted-foreground" />
        <span>{t('policies.expiryTitle')}</span>
      </div>
      <p class="text-[11px] text-muted-foreground">
        {t('policies.expiryDesc', { days: stats.storage.retention_days })}
      </p>
    </section>

    <section class="rounded-lg border border-border bg-card p-4 space-y-3 text-xs">
      <div class="flex items-center gap-2 font-medium">
        <Shield class="h-4 w-4 text-muted-foreground" />
        <span>{t('policies.limitsTitle')}</span>
      </div>
      <div class="grid grid-cols-2 gap-2.5 sm:grid-cols-4 text-[11px]">
        <div class="rounded-md border border-border/60 bg-background/50 p-2.5 inset-surface">
          <div class="text-muted-foreground">{t('policies.maxImage')}</div>
          <div class="mt-0.5 font-mono font-medium text-foreground">{formatBytes(stats.storage.max_image_bytes)}</div>
        </div>
        <div class="rounded-md border border-border/60 bg-background/50 p-2.5 inset-surface">
          <div class="text-muted-foreground">{t('policies.maxVideo')}</div>
          <div class="mt-0.5 font-mono font-medium text-foreground">{formatBytes(stats.storage.max_video_bytes)}</div>
        </div>
        <div class="rounded-md border border-border/60 bg-background/50 p-2.5 inset-surface">
          <div class="text-muted-foreground">{t('policies.maxFile')}</div>
          <div class="mt-0.5 font-mono font-medium text-foreground">{formatBytes(stats.storage.max_file_bytes)}</div>
        </div>
        <div class="rounded-md border border-border/60 bg-background/50 p-2.5 inset-surface">
          <div class="text-muted-foreground">{t('policies.chunkSize')}</div>
          <div class="mt-0.5 font-mono font-medium text-foreground">{formatBytes(stats.storage.chunk_size_bytes)}</div>
        </div>
      </div>
    </section>
  {/if}
</div>
