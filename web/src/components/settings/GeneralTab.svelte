<script lang="ts">
  import { onMount } from 'svelte';
  import { Trash2, Users } from 'lucide-svelte';
  import { api, type MultiUserSettings, type TrashSettings } from '../../lib/api';

  let {
    section = 'all',
    onToast,
    onMultiUserChanged,
  }: {
    section?: 'all' | 'multiuser' | 'trash';
    onToast: (msg: string, kind?: 'ok' | 'err') => void;
    onMultiUserChanged?: (enabled: boolean, mode: 'closed' | 'invite' | 'open') => void;
  } = $props();

  const showMultiUser = $derived(section === 'all' || section === 'multiuser');
  const showTrash = $derived(section === 'all' || section === 'trash');

  let muCfg = $state<MultiUserSettings | null>(null);
  let activeNonAdminCount = $state(0);
  let savingMU = $state(false);
  let confirmDisableOpen = $state(false);

  let trashCfg = $state<TrashSettings | null>(null);
  let savingTrash = $state(false);

  async function load() {
    try {
      const tasks: Promise<unknown>[] = [];
      if (showMultiUser) {
        tasks.push(
          api.getMultiUserSettings().then((cfg) => { muCfg = cfg; }),
          api.listUsers().then((uRes) => {
            activeNonAdminCount = uRes.users.filter((u) => u.role !== 'admin' && !u.disabled).length;
          }).catch(() => { /* ignore */ })
        );
      }
      if (showTrash) {
        tasks.push(api.getTrashSettings().then((trRes) => { trashCfg = trRes; }).catch(() => { /* ignore */ }));
      }
      await Promise.all(tasks);
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to load settings', 'err');
    }
  }

  onMount(load);

  async function setMultiUserEnabled(nextEnabled: boolean) {
    if (!muCfg || savingMU) return;
    // Refresh active user count before showing confirmation when disabling.
    if (!nextEnabled && !confirmDisableOpen) {
      try {
        const uRes = await api.listUsers();
        activeNonAdminCount = uRes.users.filter((u) => u.role !== 'admin' && !u.disabled).length;
      } catch { /* use cached */ }
      confirmDisableOpen = true;
      return;
    }
    savingMU = true;
    try {
      // Preserve exact default_user_quota_bytes and registration_mode untouched (H-02, UX-02).
      const updated = await api.updateMultiUserSettings({
        enabled: nextEnabled,
        registration_mode: muCfg.registration_mode,
        default_user_quota_bytes: muCfg.default_user_quota_bytes,
      });
      muCfg = updated;
      confirmDisableOpen = false;
      onMultiUserChanged?.(updated.enabled, updated.registration_mode);
      onToast(updated.enabled ? 'Multi-user mode enabled' : 'Multi-user mode disabled');
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to update multi-user mode', 'err');
    } finally {
      savingMU = false;
    }
  }

  async function saveTrash(payload: { enabled?: boolean; retention_days?: number }) {
    savingTrash = true;
    try {
      trashCfg = await api.updateTrashSettings(payload);
      onToast('Trash settings updated');
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed to save trash settings', 'err');
    } finally {
      savingTrash = false;
    }
  }
</script>

<div class="space-y-4">
  <!-- Multi-user Mode Toggle (separated from registration/quota settings — UX-02) -->
  {#if showMultiUser && muCfg}
    <section class="rounded-lg border border-border bg-card p-4 space-y-3 text-xs">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="space-y-0.5">
          <div class="flex items-center gap-2 font-medium">
            <Users class="h-4 w-4 text-muted-foreground" />
            <span>Multi-user Mode</span>
            <span class="rounded bg-muted px-1.5 py-0.5 text-[10px] uppercase text-muted-foreground">
              {muCfg.enabled ? 'Enabled' : 'Single-user'}
            </span>
          </div>
          <p class="text-[11px] text-muted-foreground">
            {muCfg.enabled
              ? 'Multiple accounts, quotas, invites, and folder sharing are active. Manage registration, accounts, and invites below.'
              : 'Single-user mode is active. Enable Multi-user for separate accounts, quotas, invites, and folder sharing.'}
          </p>
        </div>

        <button
          type="button"
          disabled={savingMU}
          onclick={() => setMultiUserEnabled(!muCfg!.enabled)}
          class={`h-8 shrink-0 rounded-md px-3 text-xs font-medium transition-colors cursor-pointer disabled:opacity-50 ${
            muCfg.enabled
              ? 'border border-destructive/40 text-destructive hover:bg-destructive hover:text-white'
              : 'bg-foreground text-background hover:opacity-90'
          }`}
        >
          {savingMU ? 'Saving...' : muCfg.enabled ? 'Disable Multi-user' : 'Enable Multi-user'}
        </button>
      </div>
    </section>
  {/if}

  <!-- Trash & Soft Delete -->
  {#if showTrash && trashCfg}
    <section class="rounded-lg border border-border bg-card p-4 space-y-3 text-xs">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2 font-medium">
          <Trash2 class="h-4 w-4 text-muted-foreground" />
          <span>Trash &amp; Soft Delete</span>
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
          {trashCfg.enabled ? 'Enabled' : 'Disabled'}
        </button>
      </div>
      <p class="text-[11px] text-muted-foreground">
        When enabled, deleted files and folders move to Trash, public links return 404 immediately, and items can be restored before automatic purge.
      </p>
      {#if trashCfg.enabled}
        <div class="flex flex-wrap items-center gap-2">
          <span class="text-muted-foreground">Auto-purge after:</span>
          <div class="inline-flex rounded-md border border-border bg-background p-0.5">
            {#each [1, 7, 14, 30] as d}
              <button
                type="button"
                disabled={savingTrash}
                onclick={() => saveTrash({ retention_days: d })}
                class={`rounded px-2.5 py-1 font-mono text-[11px] cursor-pointer disabled:opacity-50 ${
                  trashCfg.retention_days === d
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
</div>

<!-- UX-02 Confirmation Dialog for Disabling Multi-user -->
{#if confirmDisableOpen}
  <div
    role="presentation"
    onclick={() => (confirmDisableOpen = false)}
    onkeydown={(e) => e.key === 'Escape' && (confirmDisableOpen = false)}
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-md"
  >
    <div
      role="dialog"
      aria-modal="true"
      aria-label="Disable Multi-user mode"
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={(e) => e.key === 'Escape' && (confirmDisableOpen = false)}
      class="w-full max-w-sm rounded-xl border border-border bg-card p-5 shadow-lg space-y-3"
    >
      <h2 class="text-sm font-semibold">Disable Multi-user mode?</h2>
      <p class="text-xs text-muted-foreground leading-relaxed">
        {#if activeNonAdminCount > 0}
          <strong class="text-foreground">{activeNonAdminCount}</strong> active non-admin {activeNonAdminCount === 1 ? 'account' : 'accounts'} will immediately lose access and be signed out.
        {:else}
          Non-admin accounts will not be able to sign in while Multi-user mode is disabled.
        {/if}
        All accounts, files, folders, and privacy settings will be preserved and restored if you re-enable Multi-user later.
      </p>
      <div class="flex justify-end gap-2 pt-2 text-xs">
        <button
          type="button"
          onclick={() => (confirmDisableOpen = false)}
          disabled={savingMU}
          class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer"
        >
          Cancel
        </button>
        <button
          type="button"
          onclick={() => setMultiUserEnabled(false)}
          disabled={savingMU}
          class="h-8 rounded-md bg-destructive px-3 font-medium text-white hover:opacity-90 disabled:opacity-50 cursor-pointer"
        >
          {savingMU ? 'Disabling...' : 'Disable Multi-user'}
        </button>
      </div>
    </div>
  </div>
{/if}
