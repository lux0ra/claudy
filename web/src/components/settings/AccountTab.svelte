<script lang="ts">
  import { onMount } from 'svelte';
  import { slide } from 'svelte/transition';
  import { cubicOut } from 'svelte/easing';
  import { Fingerprint, Globe, Info, KeyRound, LogOut, Monitor, Moon, Palette, Plus, RotateCcw, ShieldAlert, Sun, Trash2 } from 'lucide-svelte';
  import { api, type AccountTrashPref, type PasskeyItem, type UserProfile } from '../../lib/api';
  import { isWebAuthnSupported, registerPasskey } from '../../lib/webauthn';
  import {
    APPEARANCE_EVENT,
    ensureSystemThemeSync,
    loadAppearance,
    resetAppearance,
    saveAppearance,
    type AppearanceState,
    type DarkPresetId,
    type ThemeMode,
  } from '../../lib/appearance';
  import {
    formatBytes,
    formatDate,
    i18n,
    setLocalePreference,
    t,
    translateError,
    type LocalePreference,
  } from '../../lib/i18n/index.svelte';

  let {
    currentUser = null,
    quotaUsedBytes = 0,
    multiUserEnabled = false,
    onToast,
    onLogoutAll,
  }: {
    currentUser?: UserProfile | null;
    quotaUsedBytes?: number;
    multiUserEnabled?: boolean;
    onToast: (msg: string, kind?: 'ok' | 'err') => void;
    onLogoutAll?: () => void;
  } = $props();

  let showPwForm = $state(false);
  let curPw = $state('');
  let newPw = $state('');
  let savingPw = $state(false);

  let trashPref = $state<AccountTrashPref | null>(null);
  let savingTrash = $state(false);

  let passkeys = $state<PasskeyItem[]>([]);
  let passkeyName = $state('');
  let addingPasskey = $state(false);
  let deletingPasskeyId = $state<string | null>(null);
  const webauthnSupported = isWebAuthnSupported();

  // Personal appearance preferences (saved locally in browser)
  let appearance = $state<AppearanceState>(loadAppearance());
  let isDarkActive = $state(typeof document !== 'undefined' && document.documentElement.classList.contains('dark'));
  const isCustomAppearance = $derived(appearance.mode !== 'system' || appearance.preset !== 'default');

  function setMode(mode: ThemeMode) {
    appearance = { ...appearance, mode };
    isDarkActive = saveAppearance(appearance);
  }

  function selectDarkPreset(preset: DarkPresetId) {
    if (!isDarkActive) return;
    appearance = { ...appearance, preset };
    isDarkActive = saveAppearance(appearance);
  }

  function handleResetAppearance() {
    appearance = resetAppearance();
    isDarkActive = document.documentElement.classList.contains('dark');
    onToast(t('appearance.resetDone'));
  }

  async function loadTrashPref() {
    try {
      trashPref = await api.getAccountTrash();
    } catch {
      // non-critical
    }
  }

  async function loadPasskeys() {
    try {
      const res = await api.listPasskeys();
      passkeys = res.passkeys;
    } catch {
      // non-critical
    }
  }

  async function handleAddPasskey(e: SubmitEvent) {
    e.preventDefault();
    if (!webauthnSupported || addingPasskey) return;
    addingPasskey = true;
    try {
      const res = await registerPasskey(passkeyName.trim());
      passkeys = [res.passkey, ...passkeys];
      passkeyName = '';
      onToast(t('passkey.added'));
    } catch (err) {
      onToast(translateError(err), 'err');
    } finally {
      addingPasskey = false;
    }
  }

  async function handleDeletePasskey(id: string) {
    if (deletingPasskeyId) return;
    deletingPasskeyId = id;
    try {
      await api.deletePasskey(id);
      passkeys = passkeys.filter((p) => p.id !== id);
      onToast(t('passkey.removed'));
    } catch (err) {
      onToast(translateError(err), 'err');
    } finally {
      deletingPasskeyId = null;
    }
  }

  onMount(() => {
    loadTrashPref();
    loadPasskeys();
    ensureSystemThemeSync();
    const onSync = () => {
      appearance = loadAppearance();
      isDarkActive = document.documentElement.classList.contains('dark');
    };
    window.addEventListener(APPEARANCE_EVENT, onSync);
    return () => window.removeEventListener(APPEARANCE_EVENT, onSync);
  });

  async function updatePersonalTrash(payload: { enabled?: boolean; retention_days?: number }) {
    savingTrash = true;
    try {
      trashPref = await api.updateAccountTrash(payload);
      onToast(t('account.trashUpdated'));
    } catch (err) {
      onToast(translateError(err), 'err');
    } finally {
      savingTrash = false;
    }
  }

  const retentionPresets = $derived.by(() => {
    const maxD = trashPref?.max_retention_days ?? 30;
    const base = [1, 7, 14, 30, 60, 90].filter((d) => d <= maxD);
    if (!base.includes(maxD) && maxD > 0) base.push(maxD);
    return base;
  });

  async function changeOwnPassword(e: SubmitEvent) {
    e.preventDefault();
    if (!curPw || newPw.length < 8) {
      onToast(t('account.passwordTooShort'), 'err');
      return;
    }
    savingPw = true;
    try {
      await api.changePassword(curPw, newPw);
      curPw = '';
      newPw = '';
      showPwForm = false;
      onToast(t('account.passwordUpdated'));
    } catch (err) {
      onToast(translateError(err), 'err');
    } finally {
      savingPw = false;
    }
  }
</script>

<div class="space-y-5">
  {#if currentUser}
    <section class="surface-panel p-5 space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2">
          <KeyRound class="h-4 w-4 text-muted-foreground" />
          <span class="section-title">{t('account.title')}</span>
          <span class="font-mono text-xs text-muted-foreground">@{currentUser.username}</span>
          <span class="rounded bg-muted px-1.5 py-0.5 text-[10px] uppercase text-muted-foreground">{currentUser.role}</span>
        </div>
        <button
          type="button"
          onclick={() => (showPwForm = !showPwForm)}
          class="h-7 rounded-md border border-border bg-background px-2.5 text-[11px] hover:bg-accent cursor-pointer"
        >
          {showPwForm ? t('common.cancel') : t('account.changePassword')}
        </button>
      </div>

      <div class="space-y-1 text-xs">
        {#if currentUser.quota_bytes > 0}
          {@const pct = Math.min(100, Math.round((quotaUsedBytes / currentUser.quota_bytes) * 100))}
          {@const remaining = Math.max(0, currentUser.quota_bytes - quotaUsedBytes)}
          <div class="flex flex-wrap items-center justify-between gap-1 text-muted-foreground">
            <span>{t('account.quotaLabel')}</span>
            <span class="font-mono text-foreground">
              {t('account.quotaValue', { used: formatBytes(quotaUsedBytes), total: formatBytes(currentUser.quota_bytes), remaining: formatBytes(remaining) })}
            </span>
          </div>
          <div class="h-1.5 w-full overflow-hidden rounded-full bg-muted">
            <div class={`h-full rounded-full transition-all ${pct >= 90 ? 'bg-destructive' : 'bg-foreground'}`} style={`width: ${pct}%`}></div>
          </div>
        {:else}
          <div class="flex flex-wrap items-center justify-between gap-1 text-muted-foreground">
            <span>{t('account.storageLabel')}</span>
            <span class="font-mono text-foreground">{t('account.unlimitedQuota', { used: formatBytes(quotaUsedBytes) })}</span>
          </div>
        {/if}
      </div>

      {#if showPwForm}
        <form transition:slide={{ duration: 170 }} onsubmit={changeOwnPassword} class="flex flex-wrap items-center gap-2 pt-2 border-t border-border">
          <input
            type="password"
            bind:value={curPw}
            placeholder={t('account.currentPassword')}
            autocomplete="current-password"
            class="h-8 flex-1 min-w-[140px] rounded-md border border-border bg-background px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
          />
          <input
            type="password"
            bind:value={newPw}
            placeholder={t('account.newPassword')}
            autocomplete="new-password"
            class="h-8 flex-1 min-w-[140px] rounded-md border border-border bg-background px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
          />
          <button
            type="submit"
            disabled={savingPw || !curPw || newPw.length < 8}
            class="h-8 rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer"
          >
            {savingPw ? t('common.saving') : t('account.updatePassword')}
          </button>
        </form>
      {/if}

      {#if multiUserEnabled && currentUser.role !== 'admin'}
        <div class="flex items-start gap-2 rounded-md border border-border/70 bg-background/60 px-3 py-2 inset-surface text-[11px] text-muted-foreground">
          <Info class="h-3.5 w-3.5 mt-0.5 shrink-0" />
          <span>{t('account.adminNotice')}</span>
        </div>
      {/if}
    </section>
  {/if}

  <!-- Personal Appearance Preferences (saved locally in browser) -->
  <section class="surface-panel p-5 space-y-4 text-xs">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-2 section-title">
        <Palette class="h-4 w-4 text-muted-foreground" />
        <span>{t('appearance.title')}</span>
      </div>
      {#if isCustomAppearance}
        <button
          type="button"
          onclick={handleResetAppearance}
          class="inline-flex h-7 items-center gap-1.5 rounded-md border border-border bg-background px-2.5 text-[11px] text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"
        >
          <RotateCcw class="h-3 w-3" />
          <span>{t('appearance.reset')}</span>
        </button>
      {/if}
    </div>

    <!-- Language: System / English / Русский -->
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="inline-flex items-center gap-1.5 text-foreground">
        <Globe class="h-3.5 w-3.5 text-muted-foreground" />
        <span>{t('lang.label')}</span>
      </div>
      <div role="radiogroup" aria-label={t('lang.label')} class="inline-flex rounded-md border border-border bg-background p-0.5">
        {#each [
          { id: 'system', labelKey: 'lang.system' },
          { id: 'en', labelKey: 'lang.en' },
          { id: 'ru', labelKey: 'lang.ru' },
        ] as opt (opt.id)}
          <button
            type="button"
            role="radio"
            aria-checked={i18n.preference === opt.id}
            onclick={() => setLocalePreference(opt.id as LocalePreference)}
            class={`rounded px-2.5 py-1 text-[11px] transition-colors cursor-pointer ${
              i18n.preference === opt.id
                ? 'bg-foreground text-background font-medium'
                : 'text-muted-foreground hover:text-foreground'
            }`}
          >
            {t(opt.labelKey)}
          </button>
        {/each}
      </div>
    </div>

    <!-- Theme Mode: System / Light / Dark -->
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="text-foreground">{t('theme.label')}</div>
      <div role="radiogroup" aria-label={t('theme.label')} class="inline-flex rounded-md border border-border bg-background p-0.5">
        {#each [
          { id: 'system', labelKey: 'theme.system', icon: Monitor },
          { id: 'light', labelKey: 'theme.light', icon: Sun },
          { id: 'dark', labelKey: 'theme.dark', icon: Moon },
        ] as opt (opt.id)}
          {@const Icon = opt.icon}
          <button
            type="button"
            role="radio"
            aria-checked={appearance.mode === opt.id}
            onclick={() => setMode(opt.id as ThemeMode)}
            class={`inline-flex items-center gap-1.5 rounded px-2.5 py-1 text-[11px] transition-colors cursor-pointer ${
              appearance.mode === opt.id
                ? 'bg-foreground text-background font-medium'
                : 'text-muted-foreground hover:text-foreground'
            }`}
          >
            <Icon class="h-3 w-3" />
            <span>{t(opt.labelKey)}</span>
          </button>
        {/each}
      </div>
    </div>

    <!-- Dark Theme Surface: Default / OLED (enabled only while dark theme is active) -->
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class={isDarkActive ? 'text-foreground' : 'text-muted-foreground'}>{t('theme.darkPalette')}</div>
      <div role="radiogroup" aria-label={t('theme.darkPalette')} aria-disabled={!isDarkActive} class="inline-flex rounded-md border border-border bg-background p-0.5">
        {#each [
          { id: 'default', labelKey: 'theme.preset.default' },
          { id: 'oled', labelKey: 'theme.preset.oled' },
        ] as opt (opt.id)}
          <button
            type="button"
            role="radio"
            aria-checked={appearance.preset === opt.id}
            disabled={!isDarkActive}
            onclick={() => selectDarkPreset(opt.id as DarkPresetId)}
            class={`rounded px-2.5 py-1 text-[11px] transition-colors cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed ${
              appearance.preset === opt.id
                ? 'bg-foreground text-background font-medium'
                : 'text-muted-foreground hover:text-foreground disabled:hover:text-muted-foreground'
            }`}
          >
            {t(opt.labelKey)}
          </button>
        {/each}
      </div>
    </div>
  </section>

  <!-- Personal Trash Settings (bounded by global policy) -->
  {#if trashPref}
    <section class="surface-panel p-5 space-y-3.5 text-xs">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2 section-title">
          <Trash2 class="h-4 w-4 text-muted-foreground" />
          <span>{t('account.trashTitle')}</span>
        </div>
        {#if trashPref.global_enabled}
          <button
            type="button"
            disabled={savingTrash}
            onclick={() => updatePersonalTrash({ enabled: !trashPref!.enabled })}
            class={`rounded-md border px-2.5 py-1 text-[11px] font-medium transition-colors cursor-pointer disabled:opacity-50 ${
              trashPref.enabled
                ? 'border-foreground bg-foreground text-background'
                : 'border-border bg-background text-muted-foreground hover:text-foreground'
            }`}
          >
            {trashPref.enabled ? t('common.enabled') : t('common.disabled')}
          </button>
        {:else}
          <span class="rounded bg-muted px-2 py-0.5 text-[10px] uppercase text-muted-foreground">{t('account.trashDisabledPolicy')}</span>
        {/if}
      </div>
      <p class="text-[11px] text-muted-foreground">
        {#if trashPref.global_enabled}
          {t('account.trashDesc')}
        {:else}
          {t('account.trashDisabledDesc')}
        {/if}
      </p>
      {#if trashPref.global_enabled && trashPref.enabled}
        <div transition:slide={{ duration: 180, easing: cubicOut }} class="flex flex-wrap items-center gap-2">
          <span class="text-muted-foreground">{t('account.trashPurgeAfter', { days: trashPref.max_retention_days })}</span>
          <div class="inline-flex rounded-md border border-border bg-background p-0.5">
            {#each retentionPresets as d}
              <button
                type="button"
                disabled={savingTrash}
                onclick={() => updatePersonalTrash({ retention_days: d })}
                class={`rounded px-2.5 py-1 font-mono text-[11px] cursor-pointer disabled:opacity-50 ${
                  trashPref.retention_days === d
                    ? 'bg-foreground text-background font-medium'
                    : 'text-muted-foreground hover:text-foreground'
                }`}
              >
                {t('time.daysShort', { count: d })}
              </button>
            {/each}
          </div>
        </div>
      {/if}
    </section>
  {/if}

  <!-- Passkeys (WebAuthn) -->
  <section class="surface-panel p-5 space-y-3.5 text-xs">
    <div class="space-y-1">
      <div class="flex items-center gap-2 section-title">
        <Fingerprint class="h-4 w-4 text-muted-foreground" />
        <span>{t('passkey.title')}</span>
      </div>
      <p class="text-[11px] text-muted-foreground">{t('passkey.desc')}</p>
    </div>

    {#if webauthnSupported}
      <form onsubmit={handleAddPasskey} class="flex flex-wrap items-center gap-2">
        <input
          type="text"
          bind:value={passkeyName}
          placeholder={t('passkey.namePlaceholder')}
          maxlength="64"
          class="h-8 flex-1 min-w-[180px] rounded-md border border-border bg-background px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
        />
        <button
          type="submit"
          disabled={addingPasskey}
          class="inline-flex h-8 items-center gap-1.5 rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer"
        >
          <Plus class="h-3.5 w-3.5" />
          <span>{addingPasskey ? t('passkey.adding') : t('passkey.add')}</span>
        </button>
      </form>
    {:else}
      <p class="rounded-md border border-border/70 bg-background/60 px-3 py-2 text-[11px] text-muted-foreground">
        {t('passkey.unsupported')}
      </p>
    {/if}

    <div class="divide-y divide-border rounded-md border border-border inset-surface">
      {#if passkeys.length === 0}
        <p class="p-3 text-xs text-muted-foreground">{t('passkey.empty')}</p>
      {:else}
        {#each passkeys as pk (pk.id)}
          <div class="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs">
            <div class="min-w-0 flex-1">
              <div class="font-medium truncate">{pk.name}</div>
              <p class="text-[11px] text-muted-foreground">
                {t('tokens.createdAt', { date: formatDate(pk.created_at) })}
                {#if pk.last_used_at}
                  &middot; {t('passkey.lastUsed', { date: formatDate(pk.last_used_at) })}
                {/if}
              </p>
            </div>
            <button
              type="button"
              disabled={deletingPasskeyId === pk.id}
              onclick={() => handleDeletePasskey(pk.id)}
              class="inline-flex h-7 items-center gap-1 rounded border border-border px-2 text-[11px] text-destructive hover:bg-destructive/10 disabled:opacity-50 cursor-pointer"
            >
              <Trash2 class="h-3 w-3" /> {t('common.delete')}
            </button>
          </div>
        {/each}
      {/if}
    </div>
  </section>

  {#if onLogoutAll}
    <section class="surface-panel !border-destructive/30 p-5 text-xs">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="space-y-0.5">
          <div class="flex items-center gap-1.5 section-title">
            <ShieldAlert class="h-4 w-4 text-destructive" />
            <span>{t('account.sessionsTitle')}</span>
          </div>
          <p class="text-[11px] text-muted-foreground">
            {t('account.sessionsDesc')}
          </p>
        </div>
        <button
          type="button"
          onclick={onLogoutAll}
          class="inline-flex h-8 items-center gap-1.5 rounded-md border border-destructive/40 px-3 text-xs font-medium text-destructive hover:bg-destructive hover:text-white transition-colors cursor-pointer"
        >
          <LogOut class="h-3.5 w-3.5" />
          <span>{t('auth.logoutAll')}</span>
        </button>
      </div>
    </section>
  {/if}
</div>
