<script lang="ts">
  import { KeyRound, LogOut, ShieldAlert } from 'lucide-svelte';
  import { api, type UserProfile } from '../../lib/api';
  import { formatBytes } from '../../lib/utils';

  let {
    currentUser = null,
    quotaUsedBytes = 0,
    onToast,
    onLogoutAll,
  }: {
    currentUser?: UserProfile | null;
    quotaUsedBytes?: number;
    onToast: (msg: string, kind?: 'ok' | 'err') => void;
    onLogoutAll?: () => void;
  } = $props();

  let showPwForm = $state(false);
  let curPw = $state('');
  let newPw = $state('');
  let savingPw = $state(false);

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
