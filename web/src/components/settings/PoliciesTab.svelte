<script lang="ts">
  import { onMount } from 'svelte';
  import { Clock, Shield, Trash2 } from 'lucide-svelte';
  import { api, type AdminStats, type TrashSettings } from '../../lib/api';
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

  async function load() {
    try {
      trashCfg = await api.getTrashSettings();
    } catch (e) {
      onToast(translateError(e), 'err');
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

<div class="space-y-4">
  <!-- Global Trash Policy -->
  {#if trashCfg}
    <section class="rounded-lg border border-border bg-card p-4 space-y-3 text-xs">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2 font-medium">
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
        <div class="flex flex-wrap items-center gap-4 pt-1">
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

  <!-- Global File Auto-Expiry & Upload Limits (configured on server) -->
  {#if stats}
    <section class="rounded-lg border border-border bg-card p-4 space-y-3 text-xs">
      <div class="flex items-center gap-2 font-medium">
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
