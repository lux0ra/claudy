<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { slide } from 'svelte/transition';
  import { Download, ExternalLink, RefreshCw } from 'lucide-svelte';
  import { api, type UpdateMode, type UpdateStatus } from '../../lib/api';
  import { formatDate, t, translateError } from '../../lib/i18n/index.svelte';

  let { onToast }: { onToast: (msg: string, kind?: 'ok' | 'err') => void } = $props();

  const UPDATE_MODES = $derived<Array<{ value: UpdateMode; label: string; desc: string }>>([
    { value: 'manual', label: t('updates.mode.manual'), desc: t('updates.mode.manualDesc') },
    { value: 'notify', label: t('updates.mode.notify'), desc: t('updates.mode.notifyDesc') },
    { value: 'auto_patch', label: t('updates.mode.auto_patch'), desc: t('updates.mode.auto_patchDesc') },
    { value: 'auto_all', label: t('updates.mode.auto_all'), desc: t('updates.mode.auto_allDesc') },
  ]);
  const INSTALL_UPDATE_STATES = new Set(['downloading', 'verifying', 'backing_up', 'applying', 'restarting']);

  let updateStatus = $state<UpdateStatus | null>(null);
  let savingUpdateMode = $state(false);
  let checkingUpdate = $state(false);
  let installingUpdate = $state(false);
  let reconnecting = $state(false);
  let updatePollTimer: ReturnType<typeof setInterval> | null = null;
  let versionBeforeUpdate = $state('');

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
            onToast(t('updates.updatedReload', { version: st.current_version }));
            setTimeout(() => window.location.reload(), 1200);
          } else if (st.state === 'succeeded' || st.last_result?.startsWith('Updated')) {
            onToast(st.last_result || t('updates.installed'));
          } else if (st.state === 'failed' || st.state === 'rolled_back') {
            onToast(st.last_error || st.message || t('error.generic'), 'err');
          }
          versionBeforeUpdate = '';
        }
      } catch (error) {
        if (error instanceof Error && 'status' in error && (error.status === 401 || error.status === 403)) {
          stopUpdatePoll();
          window.location.reload();
          return;
        }
        reconnecting = true;
      }
    }, 1200);
  }

  async function load() {
    try {
      const uRes = await api.getUpdateStatus();
      updateStatus = uRes;
      if (INSTALL_UPDATE_STATES.has(uRes.state)) startUpdatePoll();
    } catch (e) {
      onToast(translateError(e), 'err');
    }
  }

  onMount(load);
  onDestroy(stopUpdatePoll);

  async function setUpdateMode(mode: UpdateMode) {
    savingUpdateMode = true;
    try {
      updateStatus = await api.setUpdateMode(mode);
      onToast(t('updates.modeSaved'));
    } catch (err) {
      onToast(translateError(err), 'err');
    } finally {
      savingUpdateMode = false;
    }
  }

  async function checkUpdates() {
    checkingUpdate = true;
    try {
      const st = await api.checkForUpdates();
      updateStatus = st;
      onToast(st.update_available ? t('updates.availableToast', { version: st.available_version || '' }) : t('updates.upToDateToast'));
    } catch (err) {
      onToast(translateError(err), 'err');
      try { updateStatus = await api.getUpdateStatus(); } catch { /* ignore */ }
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
      onToast(t('updates.started'));
    } catch (err) {
      installingUpdate = false;
      versionBeforeUpdate = '';
      onToast(translateError(err), 'err');
    }
  }
</script>

{#if !updateStatus}
  <div class="flex justify-center py-8"><div class="h-5 w-5 animate-spin rounded-full border-2 border-border border-t-foreground"></div></div>
{:else}
  {@const isChecking = checkingUpdate || !!updateStatus.checking}
  {@const isInstalling = installingUpdate || INSTALL_UPDATE_STATES.has(updateStatus.state)}
  {@const isBusy = isChecking || isInstalling}
  {@const canInstall = updateStatus.update_available && updateStatus.supported && updateStatus.helper_ready && updateStatus.signing_key_configured && !isBusy}
  <section class="surface-panel p-5 space-y-4 text-xs">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-2 section-title">
        <RefreshCw class={`h-4 w-4 text-muted-foreground ${isBusy ? 'animate-spin' : ''}`} />
        <span>{t('updates.title')}</span>
      </div>
      <div class="inline-flex flex-wrap rounded-md border border-border bg-background p-0.5">
        {#each UPDATE_MODES as opt}
          <button
            type="button"
            disabled={savingUpdateMode || isBusy}
            title={opt.desc}
            onclick={() => setUpdateMode(opt.value)}
            class={`rounded px-2.5 py-1 text-[11px] transition-colors cursor-pointer disabled:opacity-40 ${
              updateStatus.mode === opt.value ? 'bg-foreground text-background font-medium' : 'text-muted-foreground hover:text-foreground'
            }`}
          >
            {opt.label}
          </button>
        {/each}
      </div>
    </div>

    <div class="grid grid-cols-1 gap-2 sm:grid-cols-2 text-muted-foreground">
      <div class="rounded-md border border-border bg-background px-3 py-2 space-y-1 inset-surface">
        <div class="flex items-center justify-between text-foreground font-medium">
          <span>{t('updates.currentVersion')}</span>
          <span class="font-mono">v{updateStatus.current_version}</span>
        </div>
        <div class="font-mono text-[11px]">{updateStatus.os}/{updateStatus.arch} &middot; github.com/lux0ra/claudy</div>
      </div>

      <div class="rounded-md border border-border bg-background px-3 py-2 space-y-1 inset-surface">
        <div class="flex items-center justify-between text-foreground font-medium">
          <span>{t('updates.availableVersion')}</span>
          {#if updateStatus.update_available && updateStatus.available_version}
            <span class="rounded bg-emerald-500/15 px-1.5 py-0.5 font-mono text-[11px] text-emerald-700 dark:text-emerald-300">
              v{updateStatus.available_version}
            </span>
          {:else if !updateStatus.last_check}
            <span class="font-mono text-muted-foreground">{t('updates.notChecked')}</span>
          {:else if updateStatus.last_error}
            <span class="font-mono text-destructive">{t('updates.checkFailed')}</span>
          {:else}
            <span class="font-mono text-muted-foreground">{t('updates.upToDate')}</span>
          {/if}
        </div>
        <div class="font-mono text-[11px]">
          {t('updates.lastChecked', { date: updateStatus.last_check ? formatDate(updateStatus.last_check) : t('common.never') })}
        </div>
      </div>
    </div>

    <div class="flex flex-wrap items-center gap-2">
      <button
        type="button"
        disabled={isBusy}
        onclick={checkUpdates}
        class="inline-flex h-8 items-center gap-1.5 rounded-md border border-border bg-background px-3 hover:bg-accent disabled:opacity-40 cursor-pointer"
      >
        <RefreshCw class={`h-3.5 w-3.5 ${isChecking ? 'animate-spin' : ''}`} />
        <span>{isChecking ? t('updates.checking') : t('updates.check')}</span>
      </button>

      <button
        type="button"
        disabled={!canInstall}
        onclick={downloadAndInstall}
        class="inline-flex h-8 items-center gap-1.5 rounded-md bg-foreground px-3 font-medium text-background hover:opacity-90 disabled:opacity-40 cursor-pointer"
      >
        <Download class="h-3.5 w-3.5" />
        <span>{isInstalling || reconnecting ? t('updates.updating') : t('updates.install')}</span>
      </button>
    </div>

    {#if isInstalling || reconnecting}
      <div transition:slide={{ duration: 170 }} class="space-y-1.5 rounded-md border border-border bg-background p-2.5 inset-surface">
        <div class="flex items-center justify-between text-[11px]">
          <span class="text-foreground">{reconnecting ? t('updates.restarting') : (updateStatus.message || updateStatus.state)}</span>
          <span class="font-mono text-muted-foreground">{updateStatus.progress}%</span>
        </div>
        <div class="h-1.5 w-full overflow-hidden rounded-full bg-muted">
          <div class="h-full bg-foreground transition-all duration-300" style={`width: ${Math.max(5, updateStatus.progress)}%`}></div>
        </div>
      </div>
    {/if}

    {#if updateStatus.last_error && !isBusy}
      <div class="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-[11px] text-destructive">
        {updateStatus.last_error}
      </div>
    {:else if updateStatus.last_result && !isBusy}
      <div class="rounded-md border border-border bg-background px-3 py-2 text-[11px] inset-surface text-muted-foreground">
        {updateStatus.last_result}
      </div>
    {/if}

    {#if updateStatus.update_available && updateStatus.release_notes}
      <div transition:slide={{ duration: 180 }} class="rounded-md border border-border bg-background p-3 inset-surface space-y-1.5">
        <div class="flex items-center justify-between gap-2">
          <span class="font-medium text-foreground">{t('updates.releaseNotes')}</span>
          {#if updateStatus.release_url}
            <a href={updateStatus.release_url} target="_blank" rel="noopener noreferrer" class="inline-flex items-center gap-1 text-[11px] text-muted-foreground hover:text-foreground">
              <span>GitHub</span>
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
