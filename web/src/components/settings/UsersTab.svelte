<script lang="ts">
  import { onMount } from 'svelte';
  import { Check, Copy, Plus, Trash2, UserPlus, Users } from 'lucide-svelte';
  import {
    api,
    type InviteItem,
    type MultiUserSettings,
    type UserItem,
    type UserProfile,
  } from '../../lib/api';
  import { copyToClipboard, formatBytes, formatDate } from '../../lib/utils';

  let {
    currentUser = null,
    onToast,
    onMultiUserChanged,
  }: {
    currentUser?: UserProfile | null;
    onToast: (msg: string, kind?: 'ok' | 'err') => void;
    onMultiUserChanged?: (enabled: boolean, mode: 'closed' | 'invite' | 'open') => void;
  } = $props();

  type QuotaUnit = 'MB' | 'GB';

  function bytesToQuotaField(bytes: number): { unlimited: boolean; value: string; unit: QuotaUnit } {
    if (bytes <= 0) return { unlimited: true, value: '', unit: 'GB' };
    if (bytes >= 1024 ** 3 && bytes % (1024 ** 3) === 0) {
      return { unlimited: false, value: String(bytes / 1024 ** 3), unit: 'GB' };
    }
    const mb = bytes / (1024 ** 2);
    if (bytes >= 1024 ** 2 && Number.isInteger(mb)) {
      return { unlimited: false, value: String(mb), unit: 'MB' };
    }
    return { unlimited: false, value: String(Math.round(mb * 100) / 100), unit: 'MB' };
  }

  function quotaFieldToBytes(unlimited: boolean, value: string, unit: QuotaUnit): number {
    if (unlimited) return 0;
    const n = Number(value);
    if (!Number.isFinite(n) || n <= 0) return 0;
    return Math.round(n * (unit === 'GB' ? 1024 ** 3 : 1024 ** 2));
  }

  // Registration & Default Quota (H-02: exact byte preservation + dirty tracking)
  let muCfg = $state<MultiUserSettings>({
    enabled: false,
    registration_mode: 'closed',
    default_user_quota_bytes: 0,
  });
  let defaultUnlimited = $state(true);
  let defaultQuotaVal = $state('');
  let defaultQuotaUnit = $state<QuotaUnit>('GB');
  let defaultQuotaDirty = $state(false);
  let savingReg = $state(false);

  // Users & Invites
  let users = $state<UserItem[]>([]);
  let invites = $state<InviteItem[]>([]);
  let loading = $state(true);

  // Create user
  let showCreateUser = $state(false);
  let newUsername = $state('');
  let newUserPw = $state('');
  let newUserRole = $state<'user' | 'admin'>('user');
  let newUserUnlimited = $state(true);
  let newUserQuotaVal = $state('');
  let newUserQuotaUnit = $state<QuotaUnit>('GB');
  let creatingUser = $state(false);

  // Edit user (H-02: only send quota_bytes if user explicitly edits quota or toggles Unlimited)
  let editingUserId = $state<string | null>(null);
  let editRole = $state<'user' | 'admin'>('user');
  let editUnlimited = $state(true);
  let editQuotaVal = $state('');
  let editQuotaUnit = $state<QuotaUnit>('GB');
  let editQuotaDirty = $state(false);
  let editResetPw = $state('');
  let savingEdit = $state(false);

  // Create invite + L-01 manual copy fallback
  let invRole = $state<'user' | 'admin'>('user');
  let invUnlimited = $state(true);
  let invQuotaVal = $state('');
  let invQuotaUnit = $state<QuotaUnit>('GB');
  let invExpiresHours = $state('72');
  let creatingInvite = $state(false);
  let copiedInviteId = $state<string | null>(null);
  let lastCreatedInvite = $state<InviteItem | null>(null);

  function syncNewDefaults(bytes: number) {
    const q = bytesToQuotaField(bytes);
    newUserUnlimited = q.unlimited;
    newUserQuotaVal = q.value;
    newUserQuotaUnit = q.unit;
    invUnlimited = q.unlimited;
    invQuotaVal = q.value;
    invQuotaUnit = q.unit;
  }

  async function load() {
    loading = true;
    try {
      const [cfg, uRes, iRes] = await Promise.all([
        api.getMultiUserSettings(),
        api.listUsers(),
        api.listInvites(),
      ]);
      muCfg = cfg;
      const dq = bytesToQuotaField(cfg.default_user_quota_bytes);
      defaultUnlimited = dq.unlimited;
      defaultQuotaVal = dq.value;
      defaultQuotaUnit = dq.unit;
      defaultQuotaDirty = false;
      syncNewDefaults(cfg.default_user_quota_bytes);
      users = uRes.users;
      invites = iRes.invites;
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to load users', 'err');
    } finally {
      loading = false;
    }
  }

  onMount(load);

  async function saveRegistration() {
    if (!defaultUnlimited && defaultQuotaDirty && (!Number(defaultQuotaVal) || Number(defaultQuotaVal) <= 0)) {
      onToast('Enter a positive quota or select Unlimited', 'err');
      return;
    }
    savingReg = true;
    try {
      // H-02: Preserve exact default_user_quota_bytes when quota field was not touched!
      const nextQuotaBytes = defaultQuotaDirty
        ? quotaFieldToBytes(defaultUnlimited, defaultQuotaVal, defaultQuotaUnit)
        : muCfg.default_user_quota_bytes;
      const updated = await api.updateMultiUserSettings({
        enabled: muCfg.enabled,
        registration_mode: muCfg.registration_mode,
        default_user_quota_bytes: nextQuotaBytes,
      });
      muCfg = updated;
      defaultQuotaDirty = false;
      syncNewDefaults(updated.default_user_quota_bytes);
      onMultiUserChanged?.(updated.enabled, updated.registration_mode);
      onToast('Registration & default quota saved');
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to save settings', 'err');
    } finally {
      savingReg = false;
    }
  }

  async function createUser(e: SubmitEvent) {
    e.preventDefault();
    if (!newUsername.trim() || newUserPw.length < 8) {
      onToast('Username and password (8+ chars) required', 'err');
      return;
    }
    if (!newUserUnlimited && (!Number(newUserQuotaVal) || Number(newUserQuotaVal) <= 0)) {
      onToast('Enter a positive quota or select Unlimited', 'err');
      return;
    }
    creatingUser = true;
    try {
      const qBytes = quotaFieldToBytes(newUserUnlimited, newUserQuotaVal, newUserQuotaUnit);
      await api.createUser({
        username: newUsername.trim(),
        password: newUserPw,
        role: newUserRole,
        quota_bytes: qBytes,
      });
      newUsername = '';
      newUserPw = '';
      syncNewDefaults(muCfg.default_user_quota_bytes);
      showCreateUser = false;
      onToast('User created');
      await load();
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to create user', 'err');
    } finally {
      creatingUser = false;
    }
  }

  function startEdit(u: UserItem) {
    editingUserId = u.id;
    editRole = u.role;
    const q = bytesToQuotaField(u.quota_bytes);
    editUnlimited = q.unlimited;
    editQuotaVal = q.value;
    editQuotaUnit = q.unit;
    editQuotaDirty = false;
    editResetPw = '';
  }

  async function saveEdit(u: UserItem) {
    if (editQuotaDirty && !editUnlimited && (!Number(editQuotaVal) || Number(editQuotaVal) <= 0)) {
      onToast('Enter a positive quota or explicitly check Unlimited', 'err');
      return;
    }
    if (editResetPw.trim() && editResetPw.length < 8) {
      onToast('Password must be at least 8 characters', 'err');
      return;
    }
    savingEdit = true;
    try {
      const payload: { role?: 'admin' | 'user'; quota_bytes?: number; password?: string } = {};
      if (editRole !== u.role) payload.role = editRole;
      // H-02: Only send quota_bytes when explicitly changed — never overwrite exact byte quotas on password/role edits!
      if (editQuotaDirty) {
        payload.quota_bytes = quotaFieldToBytes(editUnlimited, editQuotaVal, editQuotaUnit);
      }
      if (editResetPw.trim()) {
        payload.password = editResetPw;
      }
      if (Object.keys(payload).length === 0) {
        editingUserId = null;
        return;
      }
      await api.updateUser(u.id, payload);
      editingUserId = null;
      editResetPw = '';
      onToast(`Updated ${u.username}`);
      await load();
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
      await load();
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Action failed', 'err');
    }
  }

  async function deleteUser(u: UserItem) {
    if (!confirm(`Permanently delete user "${u.username}" and all their files? This cannot be undone.`)) return;
    try {
      const res = await api.deleteUser(u.id);
      onToast(`Deleted ${u.username} (${res.files_purged} files removed)`);
      await load();
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to delete user', 'err');
    }
  }

  async function createInvite(e: SubmitEvent) {
    e.preventDefault();
    if (!invUnlimited && (!Number(invQuotaVal) || Number(invQuotaVal) <= 0)) {
      onToast('Enter a positive invite quota or select Unlimited', 'err');
      return;
    }
    creatingInvite = true;
    try {
      const qBytes = quotaFieldToBytes(invUnlimited, invQuotaVal, invQuotaUnit);
      const inv = await api.createInvite({
        role: invRole,
        quota_bytes: qBytes,
        expires_hours: Math.max(0, Number(invExpiresHours) || 0),
      });
      invites = [inv, ...invites];
      lastCreatedInvite = inv;
      const copied = await copyToClipboard(inv.code);
      if (copied) {
        onToast('Invite created & copied');
      } else {
        onToast('Invite created — clipboard unavailable, copy the code below');
      }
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
      if (lastCreatedInvite?.id === id) lastCreatedInvite = null;
      onToast('Invite deleted');
    } catch (e) {
      onToast(e instanceof Error ? e.message : 'Failed to delete invite', 'err');
    }
  }

  async function copyInvite(inv: InviteItem) {
    const copied = await copyToClipboard(inv.code);
    if (copied) {
      copiedInviteId = inv.id;
      setTimeout(() => {
        if (copiedInviteId === inv.id) copiedInviteId = null;
      }, 1500);
    } else {
      lastCreatedInvite = inv;
      onToast('Clipboard unavailable — copy the code manually below', 'err');
    }
  }
</script>

<div class="space-y-4">
  <!-- Registration & Default Quota -->
  <section class="rounded-lg border border-border bg-card p-4 space-y-3 text-xs">
    <div class="flex items-center gap-2 font-medium">
      <Users class="h-4 w-4 text-muted-foreground" />
      <span>Registration &amp; Default Quota</span>
    </div>

    <div class="grid grid-cols-1 sm:grid-cols-3 gap-3 items-end">
      <div>
        <label class="block text-[11px] text-muted-foreground mb-1" for="mu-reg">Registration Mode</label>
        <select id="mu-reg" bind:value={muCfg.registration_mode} class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs">
          <option value="closed">Closed (Admin only)</option>
          <option value="invite">Invite only</option>
          <option value="open">Open registration</option>
        </select>
      </div>

      <div class="space-y-1">
        <div class="flex items-center justify-between gap-2">
          <label class="text-[11px] text-muted-foreground" for="mu-quota">Default Quota</label>
          <label class="inline-flex items-center gap-1 text-[11px] text-muted-foreground cursor-pointer">
            <input
              type="checkbox"
              bind:checked={defaultUnlimited}
              onchange={() => (defaultQuotaDirty = true)}
              class="accent-foreground"
            />
            Unlimited
          </label>
        </div>
        {#if defaultUnlimited}
          <div class="flex h-8 items-center rounded-md border border-border bg-muted/40 px-2.5 text-[11px] text-muted-foreground">
            Unlimited account quota
          </div>
        {:else}
          <div class="flex gap-1.5">
            <input
              id="mu-quota"
              type="number"
              min="1"
              step="any"
              bind:value={defaultQuotaVal}
              oninput={() => (defaultQuotaDirty = true)}
              placeholder="e.g. 5"
              class="h-8 min-w-0 flex-1 rounded-md border border-border bg-background px-2.5 font-mono text-xs"
            />
            <select
              bind:value={defaultQuotaUnit}
              onchange={() => (defaultQuotaDirty = true)}
              class="h-8 rounded-md border border-border bg-background px-2 text-xs"
            >
              <option value="MB">MB</option>
              <option value="GB">GB</option>
            </select>
          </div>
        {/if}
      </div>

      <button
        type="button"
        onclick={saveRegistration}
        disabled={savingReg}
        class="h-8 w-full rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer"
      >
        {savingReg ? 'Saving...' : 'Save Registration'}
      </button>
    </div>
  </section>

  <!-- Users List -->
  <section class="rounded-lg border border-border bg-card p-4 space-y-3 text-xs">
    <div class="flex items-center justify-between gap-2">
      <span class="font-medium">Accounts ({users.length})</span>
      <button
        type="button"
        onclick={() => (showCreateUser = !showCreateUser)}
        class="inline-flex h-7 items-center gap-1 rounded-md border border-border bg-background px-2.5 text-[11px] hover:bg-accent cursor-pointer"
      >
        <UserPlus class="h-3.5 w-3.5" /> New User
      </button>
    </div>

    {#if showCreateUser}
      <form onsubmit={createUser} class="space-y-2.5 rounded-md border border-border bg-background/60 p-3">
        <div class="grid grid-cols-1 sm:grid-cols-3 gap-2">
          <input type="text" bind:value={newUsername} placeholder="Username" required class="h-8 rounded-md border border-border bg-card px-2.5 text-xs" />
          <input type="password" bind:value={newUserPw} placeholder="Password (8+ chars)" required class="h-8 rounded-md border border-border bg-card px-2.5 text-xs" />
          <select bind:value={newUserRole} class="h-8 rounded-md border border-border bg-card px-2 text-xs">
            <option value="user">Role: User</option>
            <option value="admin">Role: Admin</option>
          </select>
        </div>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-2">
            <label class="inline-flex items-center gap-1.5 text-[11px] text-muted-foreground cursor-pointer">
              <input type="checkbox" bind:checked={newUserUnlimited} class="accent-foreground" />
              Unlimited quota
            </label>
            {#if !newUserUnlimited}
              <input type="number" min="1" step="any" bind:value={newUserQuotaVal} placeholder="Quota" class="h-8 w-24 rounded-md border border-border bg-card px-2 font-mono text-xs" />
              <select bind:value={newUserQuotaUnit} class="h-8 rounded-md border border-border bg-card px-2 text-xs">
                <option value="MB">MB</option>
                <option value="GB">GB</option>
              </select>
            {/if}
          </div>
          <button type="submit" disabled={creatingUser} class="h-8 rounded-md bg-foreground px-3 font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer">
            {creatingUser ? 'Creating...' : 'Create User'}
          </button>
        </div>
      </form>
    {/if}

    {#if loading}
      <p class="py-3 text-center text-xs text-muted-foreground">Loading users...</p>
    {:else}
      <div class="divide-y divide-border rounded-md border border-border">
        {#each users as u (u.id)}
          <div class="px-3 py-2.5 space-y-2">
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
                  {u.file_count || 0} files &middot; {formatBytes(u.used_bytes || 0)}{u.quota_bytes > 0 ? ` / ${formatBytes(u.quota_bytes)}` : ' / Unlimited account quota'}
                </p>
              </div>
              <div class="flex flex-wrap items-center gap-1.5">
                <button type="button" onclick={() => (editingUserId === u.id ? (editingUserId = null) : startEdit(u))} class="h-7 rounded border border-border px-2 text-[11px] hover:bg-accent cursor-pointer">
                  {editingUserId === u.id ? 'Close' : 'Edit'}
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
              <div class="space-y-2 rounded bg-muted/30 p-2.5">
                <div class="grid grid-cols-1 sm:grid-cols-3 gap-2">
                  <select bind:value={editRole} class="h-8 rounded border border-border bg-card px-2 text-xs">
                    <option value="user">Role: User</option>
                    <option value="admin">Role: Admin</option>
                  </select>
                  <input type="password" bind:value={editResetPw} placeholder="New password (leave blank to keep)" class="h-8 sm:col-span-2 rounded border border-border bg-card px-2.5 text-xs" />
                </div>
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <div class="flex flex-wrap items-center gap-2">
                    <label class="inline-flex items-center gap-1.5 text-[11px] text-muted-foreground cursor-pointer">
                      <input type="checkbox" bind:checked={editUnlimited} onchange={() => (editQuotaDirty = true)} class="accent-foreground" />
                      Unlimited quota
                    </label>
                    {#if !editUnlimited}
                      <input
                        type="number"
                        min="1"
                        step="any"
                        bind:value={editQuotaVal}
                        oninput={() => (editQuotaDirty = true)}
                        class="h-8 w-24 rounded border border-border bg-card px-2 font-mono text-xs"
                      />
                      <select bind:value={editQuotaUnit} onchange={() => (editQuotaDirty = true)} class="h-8 rounded border border-border bg-card px-2 text-xs">
                        <option value="MB">MB</option>
                        <option value="GB">GB</option>
                      </select>
                    {/if}
                    {#if !editQuotaDirty && u.quota_bytes > 0}
                      <span class="text-[10px] font-mono text-muted-foreground">(current: {formatBytes(u.quota_bytes)})</span>
                    {/if}
                  </div>
                  <button type="button" onclick={() => saveEdit(u)} disabled={savingEdit} class="h-8 rounded bg-foreground px-3 font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer">
                    {savingEdit ? 'Saving...' : 'Save Changes'}
                  </button>
                </div>
              </div>
            {/if}
          </div>
        {/each}
      </div>
    {/if}
  </section>

  <!-- Invites -->
  <section class="rounded-lg border border-border bg-card p-4 space-y-3 text-xs">
    <div>
      <span class="font-medium">Registration Invites ({invites.length})</span>
      <p class="text-[11px] text-muted-foreground">Single-use codes for Invite-only registration. Quota defaults to your setting above.</p>
    </div>

    <form onsubmit={createInvite} class="space-y-2.5">
      <div class="grid grid-cols-2 sm:grid-cols-4 gap-2 items-end">
        <div>
          <label class="block text-[10px] text-muted-foreground mb-1" for="inv-role">Role</label>
          <select id="inv-role" bind:value={invRole} class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs">
            <option value="user">User</option>
            <option value="admin">Admin</option>
          </select>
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
        <div class="col-span-2 flex flex-wrap items-center gap-2">
          <label class="inline-flex items-center gap-1.5 text-[11px] text-muted-foreground cursor-pointer">
            <input type="checkbox" bind:checked={invUnlimited} class="accent-foreground" />
            Unlimited
          </label>
          {#if !invUnlimited}
            <input type="number" min="1" step="any" bind:value={invQuotaVal} placeholder="Quota" class="h-8 w-20 rounded-md border border-border bg-background px-2 font-mono text-xs" />
            <select bind:value={invQuotaUnit} class="h-8 rounded-md border border-border bg-background px-2 text-xs">
              <option value="MB">MB</option>
              <option value="GB">GB</option>
            </select>
          {/if}
          <button type="submit" disabled={creatingInvite} class="ml-auto inline-flex h-8 items-center justify-center gap-1 rounded-md bg-foreground px-3 font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer">
            <Plus class="h-3.5 w-3.5" /> Create Invite
          </button>
        </div>
      </div>
    </form>

    {#if lastCreatedInvite}
      <div class="rounded-md border border-foreground/30 bg-background p-3 space-y-1.5">
        <div class="flex items-center justify-between text-[11px] font-medium">
          <span>Invite code (manual copy)</span>
          <button type="button" onclick={() => (lastCreatedInvite = null)} class="text-muted-foreground hover:text-foreground cursor-pointer">Dismiss</button>
        </div>
        <div class="flex items-center gap-2">
          <code class="flex-1 select-all break-all rounded bg-muted px-2 py-1 font-mono text-[11px]">{lastCreatedInvite.code}</code>
          <button type="button" onclick={() => copyInvite(lastCreatedInvite!)} class="inline-flex h-7 shrink-0 items-center gap-1 rounded border border-border px-2 text-[11px] hover:bg-accent cursor-pointer">
            <Copy class="h-3 w-3" /> Copy
          </button>
        </div>
      </div>
    {/if}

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
  </section>
</div>
