<script lang="ts">
  import { onMount } from 'svelte';
  import { Check, Copy, KeyRound, Plus, Shield, Trash2, UserPlus, Users } from 'lucide-svelte';
  import {
    api,
    type InviteItem,
    type MultiUserSettings,
    type UserItem,
    type UserProfile,
  } from '../lib/api';
  import { copyToClipboard, formatBytes, formatDate } from '../lib/utils';

  let {
    currentUser,
    quotaUsedBytes = 0,
    onToast,
    onMultiUserChanged,
  }: {
    currentUser: UserProfile | null;
    quotaUsedBytes?: number;
    onToast: (msg: string, kind?: 'ok' | 'err') => void;
    onMultiUserChanged?: (enabled: boolean, mode: 'closed' | 'invite' | 'open') => void;
  } = $props();

  const isAdmin = $derived(!currentUser || currentUser.role === 'admin');

  // Account password change (collapsed by default to keep Settings clean)
  let showPwForm = $state(false);
  let curPw = $state('');
  let newPw = $state('');
  let savingPw = $state(false);

  // Admin multi-user settings
  let muCfg = $state<MultiUserSettings>({
    enabled: false,
    registration_mode: 'closed',
    default_user_quota_bytes: 0,
  });
  let defaultQuotaGB = $state('0');
  let savingMU = $state(false);

  // Users & Invites
  let users = $state<UserItem[]>([]);
  let invites = $state<InviteItem[]>([]);
  let loading = $state(false);

  // Create user form
  let showCreateUser = $state(false);
  let newUsername = $state('');
  let newUserPw = $state('');
  let newUserRole = $state<'user' | 'admin'>('user');
  let newUserQuotaGB = $state('0');
  let creatingUser = $state(false);

  // Edit user modal-inline
  let editingUserId = $state<string | null>(null);
  let editQuotaGB = $state('0');
  let editRole = $state<'user' | 'admin'>('user');
  let editResetPw = $state('');
  let savingEdit = $state(false);

  // Create invite form
  let invRole = $state<'user' | 'admin'>('user');
  let invQuotaGB = $state('0');
  let invExpiresHours = $state('72');
  let creatingInvite = $state(false);
  let copiedInviteId = $state<string | null>(null);

  async function loadAdminData() {
    if (!isAdmin) return;
    loading = true;
    try {
      const [cfg, uRes, iRes] = await Promise.all([
        api.getMultiUserSettings(),
        api.listUsers(),
        api.listInvites(),
      ]);
      muCfg = cfg;
      defaultQuotaGB = cfg.default_user_quota_bytes > 0 ? String(Math.round((cfg.default_user_quota_bytes / 1024 ** 3) * 100) / 100) : '0';
      newUserQuotaGB = defaultQuotaGB;
      invQuotaGB = defaultQuotaGB;
      users = uRes.users;
      invites = iRes.invites;
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to load multi-user settings', 'err');
    } finally {
      loading = false;
    }
  }

  onMount(loadAdminData);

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

  async function saveMultiUser() {
    savingMU = true;
    try {
      const qBytes = Math.max(0, Math.round((Number(defaultQuotaGB) || 0) * 1024 ** 3));
      const updated = await api.updateMultiUserSettings({
        enabled: muCfg.enabled,
        registration_mode: muCfg.registration_mode,
        default_user_quota_bytes: qBytes,
      });
      muCfg = updated;
      defaultQuotaGB = updated.default_user_quota_bytes > 0 ? String(Math.round((updated.default_user_quota_bytes / 1024 ** 3) * 100) / 100) : '0';
      newUserQuotaGB = defaultQuotaGB;
      invQuotaGB = defaultQuotaGB;
      onMultiUserChanged?.(updated.enabled, updated.registration_mode);
      onToast(updated.enabled ? 'Multi-user mode enabled' : 'Multi-user settings saved');
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to save multi-user settings', 'err');
    } finally {
      savingMU = false;
    }
  }

  async function toggleMultiUser() {
    await saveMultiUser();
  }

  async function createUser(e: SubmitEvent) {
    e.preventDefault();
    if (!newUsername.trim() || newUserPw.length < 8) {
      onToast('Username and password (8+ chars) required', 'err');
      return;
    }
    creatingUser = true;
    try {
      const qBytes = Math.max(0, Math.round((Number(newUserQuotaGB) || 0) * 1024 ** 3));
      await api.createUser({
        username: newUsername.trim(),
        password: newUserPw,
        role: newUserRole,
        quota_bytes: qBytes,
      });
      newUsername = '';
      newUserPw = '';
      newUserQuotaGB = defaultQuotaGB;
      showCreateUser = false;
      onToast('User created');
      await loadAdminData();
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to create user', 'err');
    } finally {
      creatingUser = false;
    }
  }

  function startEdit(u: UserItem) {
    editingUserId = u.id;
    editRole = u.role;
    editQuotaGB = u.quota_bytes > 0 ? String(Math.round((u.quota_bytes / 1024 ** 3) * 100) / 100) : '0';
    editResetPw = '';
  }

  async function saveEdit(u: UserItem) {
    savingEdit = true;
    try {
      const payload: { role?: 'admin' | 'user'; quota_bytes?: number; password?: string } = {
        role: editRole,
        quota_bytes: Math.max(0, Math.round((Number(editQuotaGB) || 0) * 1024 ** 3)),
      };
      if (editResetPw.trim()) {
        if (editResetPw.length < 8) {
          onToast('Password must be at least 8 characters', 'err');
          savingEdit = false;
          return;
        }
        payload.password = editResetPw;
      }
      await api.updateUser(u.id, payload);
      editingUserId = null;
      editResetPw = '';
      onToast(`Updated ${u.username}`);
      await loadAdminData();
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to update user', 'err');
    } finally {
      savingEdit = false;
    }
  }

  async function toggleDisabled(u: UserItem) {
    try {
      await api.updateUser(u.id, { disabled: !u.disabled });
      onToast(u.disabled ? `Enabled ${u.username}` : `Disabled ${u.username} & revoked sessions`);
      await loadAdminData();
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Action failed', 'err');
    }
  }

  async function deleteUser(u: UserItem) {
    if (!confirm(`Permanently delete user "${u.username}" and all their files? This cannot be undone.`)) return;
    try {
      const res = await api.deleteUser(u.id);
      onToast(`Deleted ${u.username} (${res.files_purged} files removed)`);
      await loadAdminData();
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to delete user', 'err');
    }
  }

  async function createInvite(e: SubmitEvent) {
    e.preventDefault();
    creatingInvite = true;
    try {
      const qBytes = Math.max(0, Math.round((Number(invQuotaGB) || 0) * 1024 ** 3));
      const inv = await api.createInvite({
        role: invRole,
        quota_bytes: qBytes,
        expires_hours: Math.max(0, Number(invExpiresHours) || 0),
      });
      invites = [inv, ...invites];
      await copyToClipboard(inv.code);
      onToast('Invite created & copied');
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to create invite', 'err');
    } finally {
      creatingInvite = false;
    }
  }

  async function removeInvite(id: string) {
    try {
      await api.deleteInvite(id);
      invites = invites.filter((i) => i.id !== id);
      onToast('Invite deleted');
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to delete invite', 'err');
    }
  }

  async function copyInvite(inv: InviteItem) {
    await copyToClipboard(inv.code);
    copiedInviteId = inv.id;
    setTimeout(() => {
      if (copiedInviteId === inv.id) copiedInviteId = null;
    }, 1500);
  }
</script>

<!-- Personal Account Section -->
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

    {#if currentUser.quota_bytes > 0}
      {@const pct = Math.min(100, Math.round((quotaUsedBytes / currentUser.quota_bytes) * 100))}
      <div class="space-y-1 text-xs">
        <div class="flex items-center justify-between text-muted-foreground">
          <span>Personal Storage Quota</span>
          <span class="font-mono text-foreground">{formatBytes(quotaUsedBytes)} / {formatBytes(currentUser.quota_bytes)} ({pct}%)</span>
        </div>
        <div class="h-1.5 w-full overflow-hidden rounded-full bg-muted">
          <div class="h-full rounded-full bg-foreground transition-all" style={`width: ${pct}%`}></div>
        </div>
      </div>
    {/if}

    {#if showPwForm}
      <form onsubmit={changeOwnPassword} class="flex flex-wrap items-center gap-2 pt-1 border-t border-border">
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

<!-- Admin Multi-user & Users Management -->
{#if isAdmin}
  <section class="rounded-lg border border-border bg-card p-4 space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-2 text-xs font-medium">
        <Users class="h-4 w-4 text-muted-foreground" />
        <span>Multi-user &amp; Accounts</span>
      </div>
      <label class="inline-flex items-center gap-2 text-xs cursor-pointer">
        <input type="checkbox" bind:checked={muCfg.enabled} onchange={toggleMultiUser} disabled={savingMU} class="accent-foreground" />
        <span>Enable Multi-user</span>
      </label>
    </div>

    {#if !muCfg.enabled}
      <p class="text-[11px] text-muted-foreground">
        Single-user mode is active. Enable Multi-user for separate accounts, quotas, invites, and folder sharing.
      </p>
    {:else}
    <div class="grid grid-cols-1 sm:grid-cols-3 gap-2.5 text-xs">
      <div>
        <label class="block text-[11px] text-muted-foreground mb-1" for="mu-reg">Registration</label>
        <select id="mu-reg" bind:value={muCfg.registration_mode} class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs">
          <option value="closed">Closed (Admin only)</option>
          <option value="invite">Invite only</option>
          <option value="open">Open registration</option>
        </select>
      </div>
      <div>
        <label class="block text-[11px] text-muted-foreground mb-1" for="mu-quota">Default quota for new accounts (GB, 0 = unlimited)</label>
        <input id="mu-quota" type="number" min="0" step="0.5" bind:value={defaultQuotaGB} class="h-8 w-full rounded-md border border-border bg-background px-2.5 font-mono text-xs" />
      </div>
      <div class="flex items-end">
        <button
          type="button"
          onclick={saveMultiUser}
          disabled={savingMU}
          class="h-8 w-full rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer"
        >
          {savingMU ? 'Saving...' : 'Save Multi-user Settings'}
        </button>
      </div>
    </div>
    {/if}

    {#if muCfg.enabled}
      <!-- Users List -->
      <div class="space-y-2 pt-2 border-t border-border">
        <div class="flex items-center justify-between">
          <span class="text-[11px] font-medium uppercase tracking-wider text-muted-foreground">Users ({users.length})</span>
          <button
            type="button"
            onclick={() => (showCreateUser = !showCreateUser)}
            class="inline-flex h-7 items-center gap-1 rounded-md border border-border px-2.5 text-[11px] hover:bg-accent cursor-pointer"
          >
            <UserPlus class="h-3.5 w-3.5" /> New User
          </button>
        </div>

        {#if showCreateUser}
          <form onsubmit={createUser} class="grid grid-cols-1 sm:grid-cols-5 gap-2 rounded-md border border-border bg-background/60 p-2.5 text-xs">
            <input type="text" bind:value={newUsername} placeholder="Username" required class="h-8 rounded-md border border-border bg-card px-2.5 text-xs" />
            <input type="password" bind:value={newUserPw} placeholder="Password (8+ chars)" required class="h-8 rounded-md border border-border bg-card px-2.5 text-xs" />
            <select bind:value={newUserRole} class="h-8 rounded-md border border-border bg-card px-2 text-xs">
              <option value="user">Role: User</option>
              <option value="admin">Role: Admin</option>
            </select>
            <input type="number" min="0" step="0.5" bind:value={newUserQuotaGB} placeholder="Quota GB (0 = ∞)" title="Storage quota in GB (0 = unlimited)" class="h-8 rounded-md border border-border bg-card px-2 font-mono text-xs" />
            <button type="submit" disabled={creatingUser} class="h-8 rounded-md bg-foreground px-3 font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer">
              {creatingUser ? '...' : 'Create'}
            </button>
          </form>
        {/if}

        {#if loading}
          <p class="py-3 text-center text-xs text-muted-foreground">Loading users...</p>
        {:else}
          <div class="divide-y divide-border rounded-md border border-border">
            {#each users as u (u.id)}
              <div class="px-3 py-2 text-xs space-y-2">
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <div class="min-w-0 flex-1">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <span class="font-medium break-all">{u.username}</span>
                      <span class="shrink-0 rounded bg-muted px-1.5 py-0.5 text-[10px] uppercase text-muted-foreground">{u.role}</span>
                      {#if u.disabled}
                        <span class="shrink-0 rounded bg-destructive/10 px-1.5 py-0.5 text-[10px] text-destructive">Disabled</span>
                      {/if}
                    </div>
                    <p class="text-[11px] text-muted-foreground font-mono">
                      {u.file_count || 0} files &middot; {formatBytes(u.used_bytes || 0)}{u.quota_bytes > 0 ? ` / ${formatBytes(u.quota_bytes)}` : ' / unlimited'}
                    </p>
                  </div>
                  <div class="flex flex-wrap items-center gap-1.5">
                    <button type="button" onclick={() => (editingUserId === u.id ? (editingUserId = null) : startEdit(u))} class="h-7 rounded border border-border px-2 text-[11px] hover:bg-accent cursor-pointer">
                      Edit
                    </button>
                    {#if currentUser && u.id !== currentUser.id}
                      <button type="button" onclick={() => toggleDisabled(u)} class="h-7 rounded border border-border px-2 text-[11px] hover:bg-accent cursor-pointer">
                        {u.disabled ? 'Enable' : 'Disable'}
                      </button>
                      <button type="button" onclick={() => deleteUser(u)} class="h-7 rounded border border-border px-2 text-[11px] text-destructive hover:bg-destructive/10 cursor-pointer" title="Delete user">
                        <Trash2 class="h-3.5 w-3.5" />
                      </button>
                    {/if}
                  </div>
                </div>

                {#if editingUserId === u.id}
                  <div class="grid grid-cols-1 sm:grid-cols-4 gap-2 rounded bg-muted/30 p-2">
                    <select bind:value={editRole} class="h-7 rounded border border-border bg-card px-2 text-xs">
                      <option value="user">User</option>
                      <option value="admin">Admin</option>
                    </select>
                    <input type="number" min="0" step="0.5" bind:value={editQuotaGB} placeholder="Quota GB (0)" class="h-7 rounded border border-border bg-card px-2 font-mono text-xs" />
                    <input type="password" bind:value={editResetPw} placeholder="Reset password (opt)" class="h-7 rounded border border-border bg-card px-2 text-xs" />
                    <button type="button" onclick={() => saveEdit(u)} disabled={savingEdit} class="h-7 rounded bg-foreground px-2.5 font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer">
                      {savingEdit ? '...' : 'Save'}
                    </button>
                  </div>
                {/if}
              </div>
            {/each}
          </div>
        {/if}
      </div>

      <!-- Invites -->
      <div class="space-y-2 pt-2 border-t border-border">
        <div>
          <span class="text-[11px] font-medium uppercase tracking-wider text-muted-foreground">Invites ({invites.length})</span>
          <p class="text-[11px] text-muted-foreground">Single-use registration codes. Quota defaults to your setting above and can be customized per invite.</p>
        </div>
        <form onsubmit={createInvite} class="grid grid-cols-2 sm:grid-cols-4 gap-2 text-xs items-end">
          <div>
            <label class="block text-[10px] text-muted-foreground mb-1" for="inv-role">Role</label>
            <select id="inv-role" bind:value={invRole} class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs">
              <option value="user">User</option>
              <option value="admin">Admin</option>
            </select>
          </div>
          <div>
            <label class="block text-[10px] text-muted-foreground mb-1" for="inv-quota">Quota (GB, 0 = ∞)</label>
            <input id="inv-quota" type="number" min="0" step="0.5" bind:value={invQuotaGB} class="h-8 w-full rounded-md border border-border bg-background px-2 font-mono text-xs" />
          </div>
          <div>
            <label class="block text-[10px] text-muted-foreground mb-1" for="inv-exp">Expires</label>
            <select id="inv-exp" bind:value={invExpiresHours} class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs">
              <option value="24">24 hours</option>
              <option value="72">3 days</option>
              <option value="168">7 days</option>
              <option value="0">Never</option>
            </select>
          </div>
          <button type="submit" disabled={creatingInvite} class="inline-flex h-8 w-full items-center justify-center gap-1 rounded-md border border-border bg-background px-3 font-medium hover:bg-accent disabled:opacity-50 cursor-pointer">
            <Plus class="h-3.5 w-3.5" /> Create Invite
          </button>
        </form>

        {#if invites.length > 0}
          <div class="divide-y divide-border rounded-md border border-border">
            {#each invites as inv (inv.id)}
              <div class="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs">
                <div class="min-w-0 flex-1">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <code class="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px]">{inv.code.slice(0, 12)}...</code>
                    <span class="rounded bg-muted px-1.5 py-0.5 text-[10px] uppercase text-muted-foreground">{inv.role}</span>
                    <span class="rounded bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
                      {inv.quota_bytes > 0 ? formatBytes(inv.quota_bytes) : '∞'}
                    </span>
                    {#if inv.used_by}
                      <span class="rounded bg-muted px-1.5 py-0.5 text-[10px] text-muted-foreground">Used</span>
                    {/if}
                  </div>
                  <p class="text-[11px] text-muted-foreground">
                    Created {formatDate(inv.created_at)}
                    {#if inv.expires_at} &middot; Expires {formatDate(inv.expires_at)}{/if}
                  </p>
                </div>
                <div class="flex items-center gap-1.5">
                  {#if !inv.used_by}
                    <button type="button" onclick={() => copyInvite(inv)} class="inline-flex h-7 items-center gap-1 rounded border border-border px-2 text-[11px] hover:bg-accent cursor-pointer">
                      {#if copiedInviteId === inv.id}<Check class="h-3 w-3" /> Copied{:else}<Copy class="h-3 w-3" /> Copy{/if}
                    </button>
                  {/if}
                  <button type="button" onclick={() => removeInvite(inv.id)} class="h-7 rounded border border-border px-2 text-[11px] text-destructive hover:bg-destructive/10 cursor-pointer" title="Delete invite">
                    <Trash2 class="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            {/each}
          </div>
        {/if}
      </div>
    {/if}
  </section>
{/if}
