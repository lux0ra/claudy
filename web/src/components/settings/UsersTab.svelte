<script lang="ts">
  import { onMount } from 'svelte';
  import {
    BarChart3,
    Check,
    ChevronDown,
    Copy,
    FolderOpen,
    History,
    KeyRound,
    MoreHorizontal,
    Pencil,
    Plus,
    Search,
    ShieldBan,
    ShieldCheck,
    SlidersHorizontal,
    Trash2,
    UserPlus,
    Users,
  } from 'lucide-svelte';
  import {
    api,
    type AdminAuditEntry,
    type InviteItem,
    type MultiUserSettings,
    type UserItem,
    type UserProfile,
  } from '../../lib/api';
  import { copyToClipboard } from '../../lib/utils';
  import { formatBytes, formatDate, t, translateError } from '../../lib/i18n/index.svelte';

  let {
    currentUser = null,
    onToast,
    onMultiUserChanged,
    onManageUserFiles,
    onViewUserAnalytics,
  }: {
    currentUser?: UserProfile | null;
    onToast: (msg: string, kind?: 'ok' | 'err') => void;
    onMultiUserChanged?: (enabled: boolean, mode: 'closed' | 'invite' | 'open') => void;
    onManageUserFiles?: (user: { id: string; username: string; role: 'admin' | 'user' }) => void;
    onViewUserAnalytics?: (user: { id: string; username: string }) => void;
  } = $props();

  type QuotaUnit = 'MB' | 'GB';

  function bytesToQuotaField(bytes: number): { unlimited: boolean; value: string; unit: QuotaUnit } {
    if (!bytes || bytes <= 0) return { unlimited: true, value: '', unit: 'GB' };
    const gb = 1024 * 1024 * 1024;
    const mb = 1024 * 1024;
    if (bytes >= gb && bytes % (mb * 10) === 0) {
      return { unlimited: false, value: String(Number((bytes / gb).toFixed(2))), unit: 'GB' };
    }
    return { unlimited: false, value: String(Math.max(1, Math.round(bytes / mb))), unit: 'MB' };
  }

  function quotaFieldToBytes(unlimited: boolean, value: string, unit: QuotaUnit): number | null {
    if (unlimited) return 0;
    const num = Number(value);
    if (!Number.isFinite(num) || num <= 0) return null;
    const mul = unit === 'GB' ? 1024 * 1024 * 1024 : 1024 * 1024;
    return Math.round(num * mul);
  }

  function formatQuota(bytes: number): string {
    return bytes > 0 ? formatBytes(bytes) : t('common.unlimited');
  }

  // Multi-user toggle & registration settings
  let muCfg = $state<MultiUserSettings | null>(null);
  let savingMU = $state(false);
  let confirmDisableOpen = $state(false);
  let activeNonAdminCount = $state(0);

  let regMode = $state<'closed' | 'invite' | 'open'>('closed');
  let defaultQuotaUnlimited = $state(true);
  let defaultQuotaVal = $state('');
  let defaultQuotaUnit = $state<QuotaUnit>('GB');
  let defaultQuotaDirty = $state(false);
  let savingReg = $state(false);

  // Users table (search + server pagination)
  const PAGE_SIZE = 20;
  let users = $state<UserItem[]>([]);
  let usersTotal = $state(0);
  let userSearch = $state('');
  let userOffset = $state(0);
  let searchTimer: ReturnType<typeof setTimeout> | null = null;
  let loading = $state(true);

  // Invites
  let invites = $state<InviteItem[]>([]);
  let invRole = $state<'user' | 'admin'>('user');
  let invUnlimited = $state(true);
  let invQuotaVal = $state('');
  let invQuotaUnit = $state<QuotaUnit>('GB');
  let invExpiresHours = $state('72');
  let creatingInvite = $state(false);
  let copiedInviteId = $state<string | null>(null);
  let lastCreatedInvite = $state<InviteItem | null>(null);

  // Create user modal/form
  let showCreateUser = $state(false);
  let newUsername = $state('');
  let newPassword = $state('');
  let newRole = $state<'user' | 'admin'>('user');
  let newUserUnlimited = $state(true);
  let newUserQuotaVal = $state('');
  let newUserQuotaUnit = $state<QuotaUnit>('GB');
  let creatingUser = $state(false);

  // Edit / Quota / Password modal
  let editModal = $state<{ user: UserItem; mode: 'full' | 'quota' | 'password' } | null>(null);
  let editRole = $state<'admin' | 'user'>('user');
  let editUnlimited = $state(true);
  let editQuotaVal = $state('');
  let editQuotaUnit = $state<QuotaUnit>('GB');
  let editQuotaDirty = $state(false);
  let editResetPw = $state('');
  let savingEdit = $state(false);

  // Delete confirmation modal
  let deleteConfirmUser = $state<UserItem | null>(null);
  let deletingUser = $state(false);

  // Row context menu
  let openMenu = $state<{ user: UserItem; x: number; y: number } | null>(null);

  // Admin Audit Log (lazy-loaded on expand)
  let showAuditLog = $state(false);
  let auditEntries = $state<AdminAuditEntry[]>([]);
  let auditTotal = $state(0);
  let auditLoading = $state(false);

  function syncNewDefaults(bytes: number) {
    const q = bytesToQuotaField(bytes);
    newUserUnlimited = q.unlimited;
    newUserQuotaVal = q.value;
    newUserQuotaUnit = q.unit;
    invUnlimited = q.unlimited;
    invQuotaVal = q.value;
    invQuotaUnit = q.unit;
  }

  async function loadUsersPage() {
    const res = await api.listUsers({
      q: userSearch.trim() || undefined,
      limit: PAGE_SIZE,
      offset: userOffset,
    });
    users = res.users;
    usersTotal = res.total ?? res.users.length;
  }

  async function load() {
    loading = true;
    try {
      const cfg = await api.getMultiUserSettings();
      muCfg = cfg;
      regMode = cfg.registration_mode;
      const dq = bytesToQuotaField(cfg.default_user_quota_bytes);
      defaultQuotaUnlimited = dq.unlimited;
      defaultQuotaVal = dq.value;
      defaultQuotaUnit = dq.unit;
      defaultQuotaDirty = false;
      syncNewDefaults(cfg.default_user_quota_bytes);

      const [, iRes] = await Promise.all([
        loadUsersPage(),
        cfg.enabled ? api.listInvites() : Promise.resolve({ invites: [] }),
      ]);
      invites = iRes.invites;
    } catch (e) {
      onToast(translateError(e), 'err');
    } finally {
      loading = false;
    }
  }

  onMount(load);

  async function setMultiUserEnabled(nextEnabled: boolean) {
    if (!muCfg || savingMU) return;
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
      const updated = await api.updateMultiUserSettings({
        enabled: nextEnabled,
        registration_mode: muCfg.registration_mode,
        default_user_quota_bytes: muCfg.default_user_quota_bytes,
      });
      muCfg = updated;
      confirmDisableOpen = false;
      onMultiUserChanged?.(updated.enabled, updated.registration_mode);
      onToast(updated.enabled ? t('common.enabled') : t('common.disabled'));
      if (updated.enabled) {
        const iRes = await api.listInvites();
        invites = iRes.invites;
      }
    } catch (e) {
      onToast(translateError(e), 'err');
    } finally {
      savingMU = false;
    }
  }

  async function saveRegistration() {
    if (!muCfg) return;
    let nextDefaultBytes = muCfg.default_user_quota_bytes;
    if (defaultQuotaDirty) {
      const parsed = quotaFieldToBytes(defaultQuotaUnlimited, defaultQuotaVal, defaultQuotaUnit);
      if (parsed === null) {
        onToast(t('users.errQuotaPositive'), 'err');
        return;
      }
      nextDefaultBytes = parsed;
    }
    savingReg = true;
    try {
      const updated = await api.updateMultiUserSettings({
        enabled: muCfg.enabled,
        registration_mode: regMode,
        default_user_quota_bytes: nextDefaultBytes,
      });
      muCfg = updated;
      defaultQuotaDirty = false;
      syncNewDefaults(updated.default_user_quota_bytes);
      onMultiUserChanged?.(updated.enabled, updated.registration_mode);
      onToast(t('users.regSaved'));
    } catch (e) {
      onToast(translateError(e), 'err');
    } finally {
      savingReg = false;
    }
  }

  function onSearchInput() {
    if (searchTimer) clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      userOffset = 0;
      loadUsersPage().catch(() => {});
    }, 220);
  }

  async function createUser(e: SubmitEvent) {
    e.preventDefault();
    if (!newUsername.trim() || newPassword.length < 8) {
      onToast(t('users.errUserPassReq'), 'err');
      return;
    }
    const qBytes = quotaFieldToBytes(newUserUnlimited, newUserQuotaVal, newUserQuotaUnit);
    if (qBytes === null) {
      onToast(t('users.errQuotaPositive'), 'err');
      return;
    }
    creatingUser = true;
    try {
      await api.createUser({
        username: newUsername.trim(),
        password: newPassword,
        role: newRole,
        quota_bytes: qBytes,
      });
      newUsername = '';
      newPassword = '';
      newRole = 'user';
      showCreateUser = false;
      onToast(t('users.accountCreated'));
      await loadUsersPage();
    } catch (e) {
      onToast(translateError(e), 'err');
    } finally {
      creatingUser = false;
    }
  }

  function openEditModal(u: UserItem, mode: 'full' | 'quota' | 'password') {
    editModal = { user: u, mode };
    editRole = u.role;
    const q = bytesToQuotaField(u.quota_bytes);
    editUnlimited = q.unlimited;
    editQuotaVal = q.value;
    editQuotaUnit = q.unit;
    editQuotaDirty = false;
    editResetPw = '';
    openMenu = null;
  }

  async function saveEdit(e: SubmitEvent) {
    e.preventDefault();
    if (!editModal) return;
    const { user: u, mode } = editModal;
    const payload: { role?: 'admin' | 'user'; quota_bytes?: number; password?: string } = {};
    if (mode === 'full' && editRole !== u.role) payload.role = editRole;
    if ((mode === 'full' || mode === 'quota') && (editQuotaDirty || mode === 'quota')) {
      const parsed = quotaFieldToBytes(editUnlimited, editQuotaVal, editQuotaUnit);
      if (parsed === null) {
        onToast(t('users.errQuotaPositive'), 'err');
        return;
      }
      if (parsed !== u.quota_bytes) payload.quota_bytes = parsed;
    }
    if ((mode === 'full' || mode === 'password') && editResetPw.trim()) {
      if (editResetPw.length < 8) {
        onToast(t('users.errPassShort'), 'err');
        return;
      }
      payload.password = editResetPw;
    }
    if (Object.keys(payload).length === 0) {
      editModal = null;
      return;
    }
    savingEdit = true;
    try {
      await api.updateUser(u.id, payload);
      editModal = null;
      onToast(t('users.accountUpdated', { username: u.username }));
      await loadUsersPage();
    } catch (e) {
      onToast(translateError(e), 'err');
    } finally {
      savingEdit = false;
    }
  }

  async function toggleDisable(u: UserItem) {
    openMenu = null;
    try {
      await api.updateUser(u.id, { disabled: !u.disabled });
      onToast(u.disabled ? t('users.accountEnabled', { username: u.username }) : t('users.accountDisabled', { username: u.username }));
      await loadUsersPage();
    } catch (e) {
      onToast(translateError(e), 'err');
    }
  }

  async function confirmDeleteUser() {
    if (!deleteConfirmUser) return;
    deletingUser = true;
    try {
      const target = deleteConfirmUser;
      const res = await api.deleteUser(target.id);
      deleteConfirmUser = null;
      onToast(t('users.accountDeleted', { username: target.username, count: res.files_purged }));
      await loadUsersPage();
    } catch (e) {
      onToast(translateError(e), 'err');
    } finally {
      deletingUser = false;
    }
  }

  async function createInvite(e: SubmitEvent) {
    e.preventDefault();
    const qBytes = quotaFieldToBytes(invUnlimited, invQuotaVal, invQuotaUnit);
    if (qBytes === null) {
      onToast(t('users.errQuotaPositive'), 'err');
      return;
    }
    creatingInvite = true;
    try {
      const inv = await api.createInvite({
        role: invRole,
        quota_bytes: qBytes,
        expires_hours: Number(invExpiresHours) || 0,
      });
      invites = [inv, ...invites];
      lastCreatedInvite = inv;
      const copied = await copyToClipboard(inv.code);
      if (copied) {
        copiedInviteId = inv.id;
        setTimeout(() => (copiedInviteId = null), 2000);
        onToast(t('users.inviteCreatedCopied'));
      } else {
        onToast(t('users.inviteCreatedManual'));
      }
    } catch (e) {
      onToast(translateError(e), 'err');
    } finally {
      creatingInvite = false;
    }
  }

  async function removeInvite(id: string) {
    try {
      await api.deleteInvite(id);
      invites = invites.filter((i) => i.id !== id);
      if (lastCreatedInvite?.id === id) lastCreatedInvite = null;
      onToast(t('users.inviteDeleted'));
    } catch (e) {
      onToast(translateError(e), 'err');
    }
  }

  async function copyInvite(inv: InviteItem) {
    const ok = await copyToClipboard(inv.code);
    if (ok) {
      copiedInviteId = inv.id;
      setTimeout(() => (copiedInviteId = null), 1500);
      onToast(t('users.inviteCopied'));
    } else {
      lastCreatedInvite = inv;
      onToast(t('users.inviteClipboardWarn'), 'err');
    }
  }

  async function toggleAuditLog() {
    showAuditLog = !showAuditLog;
    if (showAuditLog && auditEntries.length === 0) {
      auditLoading = true;
      try {
        const res = await api.listAuditLog({ limit: 30 });
        auditEntries = res.entries;
        auditTotal = res.total;
      } catch (e) {
        onToast(translateError(e), 'err');
      } finally {
        auditLoading = false;
      }
    }
  }

  function openRowMenu(e: MouseEvent, u: UserItem) {
    e.stopPropagation();
    const x = Math.min(e.clientX, window.innerWidth - 196);
    const y = Math.min(e.clientY, window.innerHeight - 260);
    openMenu = { user: u, x: Math.max(8, x), y: Math.max(8, y) };
  }
</script>

<svelte:window onclick={() => (openMenu = null)} onkeydown={(e) => e.key === 'Escape' && (openMenu = null)} />

<div class="space-y-5 text-xs">
  <!-- Multi-user Mode Toggle -->
  {#if muCfg}
    <section class="rounded-lg border border-border bg-card p-4">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="space-y-0.5">
          <div class="flex items-center gap-2 font-medium">
            <Users class="h-4 w-4 text-muted-foreground" />
            <span>{t('users.multiUserTitle')}</span>
            <span class="rounded bg-muted px-1.5 py-0.5 text-[10px] uppercase text-muted-foreground">
              {muCfg.enabled ? t('common.enabled') : t('common.disabled')}
            </span>
          </div>
          <p class="text-[11px] text-muted-foreground">
            {t('users.multiUserDesc')}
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
          {savingMU ? t('common.saving') : muCfg.enabled ? t('users.disable') : t('users.enable')}
        </button>
      </div>
    </section>
  {/if}

  {#if muCfg?.enabled}
    <!-- Registration & Default Quota -->
    <section class="rounded-lg border border-border bg-card p-4 space-y-3">
      <div class="font-medium">{t('users.registrationMode')} &amp; {t('users.defaultQuota')}</div>
      <div class="grid gap-3 sm:grid-cols-3 items-end">
        <label class="space-y-1">
          <span class="block text-[11px] text-muted-foreground">{t('users.registrationMode')}</span>
          <select
            bind:value={regMode}
            class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs text-foreground"
          >
            <option value="closed">{t('users.regClosed')}</option>
            <option value="invite">{t('users.regInvite')}</option>
            <option value="open">{t('users.regOpen')}</option>
          </select>
        </label>

        <div class="space-y-1">
          <div class="flex items-center justify-between text-[11px] text-muted-foreground">
            <span>{t('users.defaultQuota')}</span>
            <label class="inline-flex items-center gap-1 cursor-pointer select-none text-foreground">
              <input
                type="checkbox"
                checked={defaultQuotaUnlimited}
                onchange={(e) => {
                  defaultQuotaUnlimited = (e.currentTarget as HTMLInputElement).checked;
                  defaultQuotaDirty = true;
                  if (!defaultQuotaUnlimited && !defaultQuotaVal) defaultQuotaVal = '5';
                }}
                class="rounded border-border accent-foreground"
              />
              <span>{t('common.unlimited')}</span>
            </label>
          </div>
          {#if defaultQuotaUnlimited}
            <div class="flex h-8 items-center rounded-md border border-border bg-muted/40 px-2.5 text-[11px] text-muted-foreground">
              {t('analytics.unlimitedQuota')}
            </div>
          {:else}
            <div class="flex gap-1.5">
              <input
                type="number"
                min="1"
                step="any"
                bind:value={defaultQuotaVal}
                oninput={() => (defaultQuotaDirty = true)}
                placeholder="5"
                class="h-8 w-full rounded-md border border-border bg-background px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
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
          class="h-8 rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer"
        >
          {savingReg ? t('common.saving') : t('common.save')}
        </button>
      </div>
    </section>

    <!-- Accounts Table -->
    <section class="rounded-lg border border-border bg-card p-4 space-y-3">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2 font-medium">
          <span>{t('users.accountsTitle')} ({usersTotal})</span>
        </div>
        <div class="flex items-center gap-2">
          <div class="relative">
            <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
            <input
              type="text"
              bind:value={userSearch}
              oninput={onSearchInput}
              placeholder={t('analytics.searchUsername')}
              class="h-7 w-40 sm:w-48 rounded-md border border-border bg-background pl-8 pr-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
            />
          </div>
          <button
            type="button"
            onclick={() => (showCreateUser = !showCreateUser)}
            class="inline-flex h-7 items-center gap-1 rounded-md border border-border bg-background px-2.5 text-xs hover:bg-accent cursor-pointer"
          >
            <UserPlus class="h-3.5 w-3.5" /> {t('users.createUser')}
          </button>
        </div>
      </div>

      {#if showCreateUser}
        <form onsubmit={createUser} class="grid gap-2 rounded-md border border-border bg-background p-3 inset-surface sm:grid-cols-5">
          <input
            type="text"
            bind:value={newUsername}
            placeholder={t('auth.username')}
            required
            class="h-8 rounded-md border border-border bg-card px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
          />
          <input
            type="password"
            bind:value={newPassword}
            placeholder={t('users.passwordShortPlaceholder')}
            required
            class="h-8 rounded-md border border-border bg-card px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
          />
          <select bind:value={newRole} class="h-8 rounded-md border border-border bg-card px-2 text-xs">
            <option value="user">{t('users.roleUser')}</option>
            <option value="admin">{t('users.roleAdmin')}</option>
          </select>
          <div class="flex items-center gap-1.5">
            {#if newUserUnlimited}
              <label class="flex h-8 flex-1 items-center gap-1.5 rounded-md border border-border bg-card px-2 text-[11px] text-muted-foreground cursor-pointer">
                <input type="checkbox" bind:checked={newUserUnlimited} class="rounded border-border accent-foreground" />
                <span>{t('common.unlimited')}</span>
              </label>
            {:else}
              <input
                type="number"
                min="1"
                step="any"
                bind:value={newUserQuotaVal}
                placeholder={t('users.quotaPlaceholder')}
                class="h-8 w-full min-w-0 rounded-md border border-border bg-card px-2 text-xs"
              />
              <select bind:value={newUserQuotaUnit} class="h-8 rounded-md border border-border bg-card px-1.5 text-xs">
                <option value="MB">MB</option>
                <option value="GB">GB</option>
              </select>
              <button type="button" onclick={() => (newUserUnlimited = true)} class="text-[10px] text-muted-foreground hover:text-foreground cursor-pointer" title={t('users.setUnlimitedTitle')}>&infin;</button>
            {/if}
          </div>
          <button
            type="submit"
            disabled={creatingUser}
            class="h-8 rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer"
          >
            {creatingUser ? t('shareModal.creating') : t('common.create')}
          </button>
        </form>
      {/if}

      {#if loading}
        <p class="py-3 text-muted-foreground">{t('users.loadingAccounts')}</p>
      {:else if users.length === 0}
        <p class="py-3 text-muted-foreground">{t('users.noAccounts')}</p>
      {:else}
        <div class="overflow-x-auto rounded-md border border-border inset-surface">
          <table class="w-full text-left text-xs">
            <thead class="border-b border-border bg-muted/30 text-[11px] text-muted-foreground">
              <tr>
                <th class="px-3 py-2 font-medium">{t('analytics.colUsername')}</th>
                <th class="px-3 py-2 font-medium">{t('users.role')}</th>
                <th class="px-3 py-2 font-medium">{t('analytics.colStatus')}</th>
                <th class="px-3 py-2 font-medium text-right">{t('analytics.colFiles')}</th>
                <th class="px-3 py-2 font-medium text-right">{t('analytics.colStorageUsed')}</th>
                <th class="px-3 py-2 font-medium text-right">{t('analytics.colQuota')}</th>
                <th class="w-10 px-2 py-2"></th>
              </tr>
            </thead>
            <tbody class="divide-y divide-border">
              {#each users as u (u.id)}
                <tr class="hover:bg-muted/20 transition-colors">
                  <td class="px-3 py-2 font-medium text-foreground">
                    <span>@{u.username}</span>
                    {#if u.id === currentUser?.id}
                      <span class="ml-1 text-[10px] text-muted-foreground">{t('users.you')}</span>
                    {/if}
                  </td>
                  <td class="px-3 py-2">
                    <span class="rounded bg-muted px-1.5 py-0.5 text-[10px] uppercase text-muted-foreground">{u.role}</span>
                  </td>
                  <td class="px-3 py-2">
                    {#if u.disabled}
                      <span class="rounded bg-destructive/15 px-1.5 py-0.5 text-[10px] text-destructive">{t('analytics.disabled')}</span>
                    {:else}
                      <span class="text-muted-foreground">{t('analytics.active')}</span>
                    {/if}
                  </td>
                  <td class="px-3 py-2 text-right font-mono text-muted-foreground">{u.file_count ?? 0}</td>
                  <td class="px-3 py-2 text-right font-mono">{formatBytes(u.used_bytes ?? 0)}</td>
                  <td class="px-3 py-2 text-right font-mono text-muted-foreground">{formatQuota(u.quota_bytes)}</td>
                  <td class="px-2 py-2 text-right">
                    <button
                      type="button"
                      aria-label={t('users.actionsFor', { username: u.username })}
                      onclick={(e) => openRowMenu(e, u)}
                      class="inline-flex h-7 w-7 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"
                    >
                      <MoreHorizontal class="h-4 w-4" />
                    </button>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>

        {#if usersTotal > PAGE_SIZE}
          <div class="flex items-center justify-between pt-1 text-[11px] text-muted-foreground">
            <span>{t('files.pageInfo', { from: userOffset + 1, to: Math.min(usersTotal, userOffset + users.length), total: usersTotal })}</span>
            <div class="flex items-center gap-1.5">
              <button
                type="button"
                disabled={userOffset === 0}
                onclick={() => { userOffset = Math.max(0, userOffset - PAGE_SIZE); loadUsersPage(); }}
                class="h-7 rounded border border-border px-2.5 hover:bg-accent disabled:opacity-40 cursor-pointer"
              >
                {t('files.prevPage')}
              </button>
              <button
                type="button"
                disabled={userOffset + PAGE_SIZE >= usersTotal}
                onclick={() => { userOffset += PAGE_SIZE; loadUsersPage(); }}
                class="h-7 rounded border border-border px-2.5 hover:bg-accent disabled:opacity-40 cursor-pointer"
              >
                {t('files.nextPage')}
              </button>
            </div>
          </div>
        {/if}
      {/if}
    </section>

    <!-- Registration Invites (clearly separated from Accounts) -->
    <section class="rounded-lg border border-border bg-card p-4 space-y-3">
      <div>
        <div class="font-medium">{t('users.invitesTitle')} ({invites.length})</div>
        <p class="text-[11px] text-muted-foreground">{t('users.inviteDesc')}</p>
      </div>

      <form onsubmit={createInvite} class="grid gap-2 sm:grid-cols-4 items-end">
        <label class="space-y-1">
          <span class="block text-[10px] text-muted-foreground">{t('users.role')}</span>
          <select bind:value={invRole} class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs">
            <option value="user">{t('users.roleUser')}</option>
            <option value="admin">{t('users.roleAdmin')}</option>
          </select>
        </label>
        <label class="space-y-1">
          <span class="block text-[10px] text-muted-foreground">{t('users.inviteExpires')}</span>
          <select bind:value={invExpiresHours} class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs">
            <option value="24">{t('time.hours24')}</option>
            <option value="72">{t('time.daysShort', { count: 3 })}</option>
            <option value="168">{t('time.days7')}</option>
            <option value="0">{t('common.never')}</option>
          </select>
        </label>
        <div class="flex items-center gap-1.5 sm:col-span-2">
          {#if invUnlimited}
            <label class="inline-flex h-8 items-center gap-1.5 text-[11px] text-muted-foreground cursor-pointer">
              <input type="checkbox" bind:checked={invUnlimited} class="rounded border-border accent-foreground" />
              <span>{t('common.unlimited')}</span>
            </label>
          {:else}
            <input type="number" min="1" step="any" bind:value={invQuotaVal} placeholder={t('users.quotaPlaceholder')} class="h-8 w-20 rounded-md border border-border bg-background px-2 text-xs" />
            <select bind:value={invQuotaUnit} class="h-8 rounded-md border border-border bg-background px-1.5 text-xs">
              <option value="MB">MB</option>
              <option value="GB">GB</option>
            </select>
            <button type="button" onclick={() => (invUnlimited = true)} class="text-[10px] text-muted-foreground hover:text-foreground cursor-pointer" title={t('users.setUnlimitedTitle')}>&infin;</button>
          {/if}
          <button type="submit" disabled={creatingInvite} class="ml-auto inline-flex h-8 items-center justify-center gap-1 rounded-md bg-foreground px-3 font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer">
            <Plus class="h-3.5 w-3.5" /> {t('users.createInvite')}
          </button>
        </div>
      </form>

      {#if lastCreatedInvite}
        <div class="rounded-md border border-foreground/30 bg-background p-3 space-y-1.5">
          <div class="flex items-center justify-between text-[11px] font-medium">
            <span>{t('users.inviteManualCopy')}</span>
            <button type="button" onclick={() => (lastCreatedInvite = null)} class="text-muted-foreground hover:text-foreground cursor-pointer">{t('common.dismiss')}</button>
          </div>
          <div class="flex items-center gap-2">
            <code class="flex-1 select-all break-all rounded bg-muted px-2 py-1 font-mono text-[11px]">{lastCreatedInvite.code}</code>
            <button type="button" onclick={() => copyInvite(lastCreatedInvite!)} class="inline-flex h-7 shrink-0 items-center gap-1 rounded border border-border px-2 text-[11px] hover:bg-accent cursor-pointer">
              <Copy class="h-3 w-3" /> {t('common.copy')}
            </button>
          </div>
        </div>
      {/if}

      {#if invites.length === 0}
        <p class="text-[11px] text-muted-foreground">{t('users.noInvites')}</p>
      {:else}
        <div class="divide-y divide-border rounded-md border border-border inset-surface">
          {#each invites as inv (inv.id)}
            <div class="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs">
              <div class="min-w-0 flex-1">
                <div class="flex flex-wrap items-center gap-1.5">
                  <code class="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px]">{inv.code.slice(0, 12)}...</code>
                  <span class="rounded bg-muted px-1.5 py-0.5 text-[10px] uppercase text-muted-foreground">{inv.role}</span>
                  <span class="font-mono text-[11px] text-muted-foreground">{formatQuota(inv.quota_bytes)}</span>
                  {#if inv.used_by}
                    <span class="rounded bg-muted px-1.5 py-0.5 text-[10px] text-muted-foreground">{t('users.inviteUsed')}</span>
                  {/if}
                </div>
                <p class="text-[11px] text-muted-foreground">
                  {t('tokens.createdAt', { date: formatDate(inv.created_at) })}
                  {#if inv.expires_at} &middot; {t('tokens.expiresAt', { date: formatDate(inv.expires_at) })}{/if}
                </p>
              </div>
              <div class="flex items-center gap-1.5">
                {#if !inv.used_by}
                  <button type="button" onclick={() => copyInvite(inv)} class="inline-flex h-7 items-center gap-1 rounded border border-border px-2 text-[11px] hover:bg-accent cursor-pointer">
                    {#if copiedInviteId === inv.id}<Check class="h-3 w-3" /> {t('common.copied')}{:else}<Copy class="h-3 w-3" /> {t('common.copy')}{/if}
                  </button>
                {/if}
                <button type="button" onclick={() => removeInvite(inv.id)} class="h-7 rounded border border-border px-2 text-[11px] text-destructive hover:bg-destructive/10 cursor-pointer" title={t('users.inviteDeleteTitle')} aria-label={t('users.inviteDeleteTitle')}>
                  <Trash2 class="h-3.5 w-3.5" />
                </button>
              </div>
            </div>
          {/each}
        </div>
      {/if}
    </section>

    <!-- Compact Collapsible Admin Audit Log (30-day retention) -->
    <section class="rounded-lg border border-border bg-card p-4 space-y-3">
      <button
        type="button"
        onclick={toggleAuditLog}
        class="flex w-full items-center justify-between gap-2 text-left cursor-pointer"
      >
        <div class="flex items-center gap-2 font-medium">
          <History class="h-4 w-4 text-muted-foreground" />
          <span>{t('users.auditTitle')}</span>
          {#if auditTotal > 0}
            <span class="font-mono text-[11px] text-muted-foreground">({auditTotal})</span>
          {/if}
        </div>
        <ChevronDown class={`h-4 w-4 text-muted-foreground transition-transform ${showAuditLog ? 'rotate-180' : ''}`} />
      </button>

      {#if showAuditLog}
        <p class="text-[11px] text-muted-foreground">
          {t('users.auditDesc')}
        </p>
        {#if auditLoading}
          <p class="text-muted-foreground">{t('users.auditLoading')}</p>
        {:else if auditEntries.length === 0}
          <p class="text-muted-foreground">{t('users.noAudit')}</p>
        {:else}
          <div class="overflow-x-auto rounded-md border border-border inset-surface">
            <table class="w-full text-left text-[11px]">
              <thead class="border-b border-border bg-muted/30 text-muted-foreground">
                <tr>
                  <th class="px-2.5 py-1.5 font-medium">{t('users.auditTime')}</th>
                  <th class="px-2.5 py-1.5 font-medium">{t('users.auditAdmin')}</th>
                  <th class="px-2.5 py-1.5 font-medium">{t('users.auditOwner')}</th>
                  <th class="px-2.5 py-1.5 font-medium">{t('users.auditAction')}</th>
                  <th class="px-2.5 py-1.5 font-medium">{t('users.auditObject')}</th>
                  <th class="px-2.5 py-1.5 font-medium">{t('users.auditResult')}</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-border font-mono">
                {#each auditEntries as entry (entry.id)}
                  <tr>
                    <td class="px-2.5 py-1.5 text-muted-foreground whitespace-nowrap">{formatDate(entry.created_at)}</td>
                    <td class="px-2.5 py-1.5">@{entry.admin_username || entry.admin_id}</td>
                    <td class="px-2.5 py-1.5">@{entry.target_username || entry.target_user_id}</td>
                    <td class="px-2.5 py-1.5 text-foreground">{entry.action}</td>
                    <td class="px-2.5 py-1.5 text-muted-foreground">{entry.object_type}:{entry.object_id}</td>
                    <td class="px-2.5 py-1.5 text-muted-foreground">{entry.result}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      {/if}
    </section>
  {/if}
</div>

<!-- Row Context Menu -->
{#if openMenu}
  {@const m = openMenu}
  <div
    role="menu"
    tabindex="-1"
    onclick={(e) => e.stopPropagation()}
    onkeydown={(e) => e.key === 'Escape' && (openMenu = null)}
    style={`left: ${m.x}px; top: ${m.y}px`}
    class="fixed z-50 w-max min-w-48 max-w-[calc(100vw-16px)] rounded-lg border border-border bg-card/95 backdrop-blur-md p-1 text-xs shadow-lg [&>button]:whitespace-nowrap [&>button]:text-left [&>button>svg]:shrink-0"
  >
    {#if onManageUserFiles && m.user.id !== currentUser?.id}
      <button
        type="button"
        onclick={() => { onManageUserFiles?.(m.user); openMenu = null; }}
        class="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left hover:bg-accent cursor-pointer"
      >
        <FolderOpen class="h-3.5 w-3.5 text-muted-foreground" /> {t('users.manageFiles')}
      </button>
    {/if}
    {#if onViewUserAnalytics}
      <button
        type="button"
        onclick={() => { onViewUserAnalytics?.(m.user); openMenu = null; }}
        class="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left hover:bg-accent cursor-pointer"
      >
        <BarChart3 class="h-3.5 w-3.5 text-muted-foreground" /> {t('users.viewAnalytics')}
      </button>
    {/if}
    <div class="my-1 h-px bg-border"></div>
    <button
      type="button"
      onclick={() => openEditModal(m.user, 'full')}
      class="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left hover:bg-accent cursor-pointer"
    >
      <Pencil class="h-3.5 w-3.5 text-muted-foreground" /> {t('common.edit')}
    </button>
    <button
      type="button"
      onclick={() => openEditModal(m.user, 'quota')}
      class="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left hover:bg-accent cursor-pointer"
    >
      <SlidersHorizontal class="h-3.5 w-3.5 text-muted-foreground" /> {t('analytics.colQuota')}
    </button>
    <button
      type="button"
      onclick={() => openEditModal(m.user, 'password')}
      class="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left hover:bg-accent cursor-pointer"
    >
      <KeyRound class="h-3.5 w-3.5 text-muted-foreground" /> {t('users.resetPassword')}
    </button>
    {#if m.user.id !== currentUser?.id}
      <div class="my-1 h-px bg-border"></div>
      <button
        type="button"
        onclick={() => toggleDisable(m.user)}
        class="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left hover:bg-accent cursor-pointer"
      >
        {#if m.user.disabled}
          <ShieldCheck class="h-3.5 w-3.5 text-muted-foreground" /> {t('users.enable')}
        {:else}
          <ShieldBan class="h-3.5 w-3.5 text-muted-foreground" /> {t('users.disable')}
        {/if}
      </button>
      <button
        type="button"
        onclick={() => { deleteConfirmUser = m.user; openMenu = null; }}
        class="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-destructive hover:bg-destructive/10 cursor-pointer"
      >
        <Trash2 class="h-3.5 w-3.5" /> {t('common.delete')}
      </button>
    {/if}
  </div>
{/if}

<!-- Edit / Quota / Password Modal -->
{#if editModal}
  {@const m = editModal}
  <div
    role="presentation"
    onclick={() => (editModal = null)}
    onkeydown={(e) => e.key === 'Escape' && (editModal = null)}
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-md"
  >
    <div
      role="dialog"
      aria-modal="true"
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={(e) => e.key === 'Escape' && (editModal = null)}
      class="w-full max-w-sm rounded-xl border border-border bg-card p-5 shadow-lg text-xs"
    >
    <form
      onsubmit={saveEdit}
      class="space-y-3"
    >
      <h2 class="text-sm font-semibold">
        {m.mode === 'quota' ? t('users.editQuotaTitle', { username: m.user.username }) : m.mode === 'password' ? t('users.editPasswordTitle', { username: m.user.username }) : t('users.editAccountTitle', { username: m.user.username })}
      </h2>

      {#if m.mode === 'full'}
        <label class="block space-y-1">
          <span class="text-[11px] text-muted-foreground">{t('users.role')}</span>
          <select bind:value={editRole} class="h-8 w-full rounded-md border border-border bg-background px-2 text-xs">
            <option value="user">{t('users.roleUser')}</option>
            <option value="admin">{t('users.roleAdmin')}</option>
          </select>
        </label>
      {/if}

      {#if m.mode === 'full' || m.mode === 'quota'}
        <div class="space-y-1.5">
          <div class="flex items-center justify-between text-[11px] text-muted-foreground">
            <span>{t('analytics.colQuota')}</span>
            <label class="inline-flex items-center gap-1 cursor-pointer text-foreground">
              <input
                type="checkbox"
                checked={editUnlimited}
                onchange={(e) => {
                  editUnlimited = (e.currentTarget as HTMLInputElement).checked;
                  editQuotaDirty = true;
                  if (!editUnlimited && !editQuotaVal) editQuotaVal = '5';
                }}
                class="rounded border-border accent-foreground"
              />
              <span>{t('common.unlimited')}</span>
            </label>
          </div>
          {#if !editUnlimited}
            <div class="flex gap-1.5">
              <input
                type="number"
                min="1"
                step="any"
                bind:value={editQuotaVal}
                oninput={() => (editQuotaDirty = true)}
                placeholder={t('users.quotaPlaceholder')}
                class="h-8 flex-1 rounded-md border border-border bg-background px-2.5 text-xs"
              />
              <select
                bind:value={editQuotaUnit}
                onchange={() => (editQuotaDirty = true)}
                class="h-8 rounded-md border border-border bg-background px-2 text-xs"
              >
                <option value="MB">MB</option>
                <option value="GB">GB</option>
              </select>
            </div>
          {/if}
        </div>
      {/if}

      {#if m.mode === 'full' || m.mode === 'password'}
        <label class="block space-y-1">
          <span class="text-[11px] text-muted-foreground">{m.mode === 'password' ? t('account.newPassword') : t('users.resetPasswordOpt')}</span>
          <input
            type="password"
            bind:value={editResetPw}
            placeholder={t('account.newPassword')}
            required={m.mode === 'password'}
            class="h-8 w-full rounded-md border border-border bg-background px-2.5 text-xs"
          />
        </label>
      {/if}

      <div class="flex justify-end gap-2 pt-2">
        <button type="button" onclick={() => (editModal = null)} class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">{t('common.cancel')}</button>
        <button type="submit" disabled={savingEdit} class="h-8 rounded-md bg-foreground px-3 font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer">
          {savingEdit ? t('common.saving') : t('common.save')}
        </button>
      </div>
    </form>
    </div>
  </div>
{/if}

<!-- Delete Account Confirmation Modal -->
{#if deleteConfirmUser}
  <div
    role="presentation"
    onclick={() => (deleteConfirmUser = null)}
    onkeydown={(e) => e.key === 'Escape' && (deleteConfirmUser = null)}
    class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-md"
  >
    <div
      role="dialog"
      aria-modal="true"
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={(e) => e.key === 'Escape' && (deleteConfirmUser = null)}
      class="w-full max-w-sm rounded-xl border border-border bg-card p-5 shadow-lg space-y-3 text-xs"
    >
      <h2 class="text-sm font-semibold">{t('users.deleteAccountTitle', { username: deleteConfirmUser.username })}</h2>
      <p class="text-muted-foreground leading-relaxed">
        {t('users.deleteAccountDesc', { username: deleteConfirmUser.username })}
      </p>
      <div class="flex justify-end gap-2 pt-2">
        <button type="button" onclick={() => (deleteConfirmUser = null)} class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">{t('common.cancel')}</button>
        <button type="button" onclick={confirmDeleteUser} disabled={deletingUser} class="h-8 rounded-md bg-destructive px-3 font-medium text-white hover:opacity-90 disabled:opacity-50 cursor-pointer">
          {deletingUser ? t('common.deleting') : t('common.delete')}
        </button>
      </div>
    </div>
  </div>
{/if}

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
      aria-label={t('users.disableMultiUser')}
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={(e) => e.key === 'Escape' && (confirmDisableOpen = false)}
      class="w-full max-w-sm rounded-xl border border-border bg-card p-5 shadow-lg space-y-3"
    >
      <h2 class="text-sm font-semibold">{t('users.disableMultiUserTitle')}</h2>
      <p class="text-xs text-muted-foreground leading-relaxed">
        {#if activeNonAdminCount > 0}
          {t('users.disableMultiUserActive', { count: activeNonAdminCount })}
        {:else}
          {t('users.disableMultiUserNone')}
        {/if}
      </p>
      <div class="flex justify-end gap-2 pt-2 text-xs">
        <button type="button" onclick={() => (confirmDisableOpen = false)} disabled={savingMU} class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">
          {t('common.cancel')}
        </button>
        <button type="button" onclick={() => setMultiUserEnabled(false)} disabled={savingMU} class="h-8 rounded-md bg-destructive px-3 font-medium text-white hover:opacity-90 disabled:opacity-50 cursor-pointer">
          {savingMU ? t('users.disabling') : t('users.disableMultiUser')}
        </button>
      </div>
    </div>
  </div>
{/if}
