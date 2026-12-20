<script lang="ts">
  import { onMount } from 'svelte';
  import { Info, KeyRound, LogOut, ShieldAlert, Trash2 } from 'lucide-svelte';
  import { api, type AccountTrashPref, type UserProfile } from '../../lib/api';
  import { formatBytes } from '../../lib/utils';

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

  async function loadTrashPref() {
    try {
      trashPref = await api.getAccountTrash();
    } catch {
      // non-critical
    }
  }

  onMount(loadTrashPref);

  async function updatePersonalTrash(payload: { enabled?: boolean; retention_days?: number }) {
    savingTrash = true;
    try {
      trashPref = await api.updateAccountTrash(payload);
      onToast('Personal trash settings updated');
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed to update trash preference', 'err');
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
      onToast('New password must be at least 8 characters', 'err');
      return;
    }
    savingPw = true;
    try {
      await api.changePassword(curPw, newPw);
      curPw = '';
      newPw = '';
      showPwForm = false;
      onToast('Password updated');
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed to update password', 'err');
    } finally {
      savingPw = false;
    }
  }
</script>

<div class="space-y-4">
  {#if currentUser}
    <section class="rounded-lg border border-border bg-card p-4 space-y-3">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2 text-xs">
          <KeyRound class="h-4 w-4 text-muted-foreground" />
          <span class="font-medium">Your Account</span>
          <span class="font-mono text-muted-foreground">@{currentUser.username}</span>
          <span class="rounded bg-muted px-1.5 py-0.5 text-[10px] uppercase text-muted-foreground">{currentUser.role}</span>
        </div>
        <button
          type="button"
          onclick={() => (showPwForm = !showPwForm)}
          class="h-7 rounded-md border border-border bg-background px-2.5 text-[11px] hover:bg-accent cursor-pointer"
        >
          {showPwForm ? 'Cancel' : 'Change password'}
        </button>
      </div>

      <div class="space-y-1 text-xs">
        {#if currentUser.quota_bytes > 0}
          {@const pct = Math.min(100, Math.round((quotaUsedBytes / currentUser.quota_bytes) * 100))}
          {@const remaining = Math.max(0, currentUser.quota_bytes - quotaUsedBytes)}
          <div class="flex flex-wrap items-center justify-between gap-1 text-muted-foreground">
            <span>Personal Storage Quota</span>
            <span class="font-mono text-foreground">
              {formatBytes(quotaUsedBytes)} / {formatBytes(currentUser.quota_bytes)} ({formatBytes(remaining)} available)
            </span>
          </div>
          <div class="h-1.5 w-full overflow-hidden rounded-full bg-muted">
            <div class={`h-full rounded-full transition-all ${pct >= 90 ? 'bg-destructive' : 'bg-foreground'}`} style={`width: ${pct}%`}></div>
          </div>
        {:else}
          <div class="flex flex-wrap items-center justify-between gap-1 text-muted-foreground">
            <span>Personal Storage</span>
            <span class="font-mono text-foreground">{formatBytes(quotaUsedBytes)} &middot; Unlimited account quota</span>
          </div>
        {/if}
      </div>

      {#if showPwForm}
        <form onsubmit={changeOwnPassword} class="flex flex-wrap items-center gap-2 pt-2 border-t border-border">
          <input
            type="password"
            bind:value={curPw}
            placeholder="Current password"
            autocomplete="current-password"
            class="h-8 flex-1 min-w-[140px] rounded-md border border-border bg-background px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
          />
          <input
            type="password"
            bind:value={newPw}
            placeholder="New password (8+ chars)"
            autocomplete="new-password"
            class="h-8 flex-1 min-w-[140px] rounded-md border border-border bg-background px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
          />
          <button
            type="submit"
            disabled={savingPw || !curPw || newPw.length < 8}
            class="h-8 rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer"
          >
            {savingPw ? 'Saving...' : 'Update password'}
          </button>
        </form>
      {/if}

      {#if multiUserEnabled && currentUser.role !== 'admin'}
        <div class="flex items-start gap-2 rounded-md border border-border/70 bg-background/60 px-3 py-2 inset-surface text-[11px] text-muted-foreground">
          <Info class="h-3.5 w-3.5 mt-0.5 shrink-0" />
          <span>Instance administrators can view and manage files in your library. Administrative actions on your files are recorded in the server audit log.</span>
        </div>
      {/if}
    </section>
  {/if}

  <!-- Personal Trash Settings (bounded by global policy) -->
  {#if trashPref}
    <section class="rounded-lg border border-border bg-card p-4 space-y-3 text-xs">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2 font-medium">
          <Trash2 class="h-4 w-4 text-muted-foreground" />
          <span>Personal Trash</span>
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
            {trashPref.enabled ? 'Enabled' : 'Disabled'}
          </button>
        {:else}
          <span class="rounded bg-muted px-2 py-0.5 text-[10px] uppercase text-muted-foreground">Disabled by policy</span>
        {/if}
      </div>
      <p class="text-[11px] text-muted-foreground">
        {#if trashPref.global_enabled}
          When enabled, deleted items move to Trash before permanent purge. Disabling Trash does not remove items already in Trash.
        {:else}
          Trash is currently disabled by instance policy. Deleted files are removed immediately.
        {/if}
      </p>
      {#if trashPref.global_enabled && trashPref.enabled}
        <div class="flex flex-wrap items-center gap-2">
          <span class="text-muted-foreground">Auto-purge after (max {trashPref.max_retention_days}d):</span>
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
                {d}d
              </button>
            {/each}
          </div>
        </div>
      {/if}
    </section>
  {/if}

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
