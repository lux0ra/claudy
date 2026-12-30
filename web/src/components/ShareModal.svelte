<script lang="ts">
  import { onMount } from 'svelte';
  import {
    Ban,
    Check,
    ChevronDown,
    Clock,
    Copy,
    Download,
    Eye,
    Globe,
    KeyRound,
    Link2,
    Lock,
    Pencil,
    Plus,
    QrCode,
    Trash2,
    Users,
    X,
  } from 'lucide-svelte';
  import { api, type FolderShareItem, type ShareLinkItem } from '../lib/api';
  import { copyToClipboard } from '../lib/utils';
  import { formatDate, t, translateError } from '../lib/i18n/index.svelte';
  import LoadingSkeleton from './LoadingSkeleton.svelte';
  import QrCodeModal from './QrCodeModal.svelte';

  let {
    targetType,
    targetId,
    targetName,
    visibility = 'public',
    effectivePrivate = false,
    directUrl = '',
    multiUserEnabled = false,
    onVisibilityChanged,
    onClose,
    onToast,
  }: {
    targetType: 'file' | 'folder';
    targetId: string;
    targetName: string;
    visibility?: 'public' | 'private';
    effectivePrivate?: boolean;
    directUrl?: string;
    multiUserEnabled?: boolean;
    onVisibilityChanged: (next: 'public' | 'private') => void;
    onClose: () => void;
    onToast: (msg: string, kind?: 'ok' | 'err') => void;
  } = $props();

  let currentVis = $state<'public' | 'private'>('public');
  let savingVis = $state(false);
  let shares = $state<ShareLinkItem[]>([]);
  let loading = $state(true);
  let qrUrl = $state('');

  // User-to-user folder shares (multi-user mode only)
  let userShares = $state<FolderShareItem[]>([]);
  let shareUsername = $state('');
  let sharePerm = $state<'view' | 'edit'>('view');
  let savingUserShare = $state(false);

  // Create form (simple by default, advanced collapsible)
  let showAdvanced = $state(false);
  let creating = $state(false);
  let slug = $state('');
  let label = $state('');
  let password = $state('');
  let expiresPreset = $state('0'); // hours: 0, 1, 24, 168, 720
  let maxDownloadsPreset = $state('0'); // 0, 1, 5, 10, custom
  let customMaxDownloads = $state('');

  // Inline edit state for an existing link
  let editingId = $state<string | null>(null);
  let editSlug = $state('');
  let editLabel = $state('');
  let editPassword = $state('');
  let editClearPassword = $state(false);
  let editExpiresPreset = $state('keep');
  let editMaxDownloads = $state('0');
  let savingEdit = $state(false);

  let copiedId = $state<string | null>(null);

  $effect(() => {
    currentVis = visibility;
  });

  async function loadShares() {
    loading = true;
    try {
      const res = await api.listShares({ target_type: targetType, target_id: targetId });
      shares = res.shares;
      if (targetType === 'folder' && multiUserEnabled) {
        const uRes = await api.listFolderShares(targetId);
        userShares = uRes.shares;
      }
    } catch (e) {
      onToast(translateError(e, 'shareModal.loadFailed'), 'err');
    } finally {
      loading = false;
    }
  }

  async function addUserShare(e: SubmitEvent) {
    e.preventDefault();
    if (!shareUsername.trim() || savingUserShare) return;
    savingUserShare = true;
    try {
      const res = await api.upsertFolderShare(targetId, shareUsername.trim(), sharePerm);
      userShares = res.shares;
      shareUsername = '';
      onToast(t('shareModal.folderAccessGranted'));
    } catch (err) {
      onToast(translateError(err), 'err');
    } finally {
      savingUserShare = false;
    }
  }

  async function updateUserSharePerm(us: FolderShareItem, nextPerm: 'view' | 'edit') {
    if (!us.username || nextPerm === us.permission) return;
    try {
      const res = await api.upsertFolderShare(targetId, us.username, nextPerm);
      userShares = res.shares;
      onToast(t('shareModal.updatedPerm', { username: us.username || '', perm: nextPerm === 'edit' ? t('shareModal.permEdit') : t('shareModal.permView') }));
    } catch (err) {
      onToast(translateError(err), 'err');
    }
  }

  async function revokeUserShare(userId: string) {
    try {
      await api.deleteFolderShare(targetId, userId);
      userShares = userShares.filter((s) => s.user_id !== userId);
      onToast(t('shareModal.accessRevoked'));
    } catch (err) {
      onToast(translateError(err), 'err');
    }
  }

  onMount(loadShares);

  async function setVisibility(next: 'public' | 'private') {
    if (next === currentVis || savingVis) return;
    savingVis = true;
    try {
      if (targetType === 'file') {
        await api.updateFile(targetId, { visibility: next });
      } else {
        await api.updateFolder(targetId, { visibility: next });
      }
      currentVis = next;
      onVisibilityChanged(next);
      onToast(next === 'private' ? t('shareModal.accessSetPrivate') : t('shareModal.accessSetPublic'));
    } catch (e) {
      onToast(translateError(e), 'err');
    } finally {
      savingVis = false;
    }
  }

  async function createLink(e: SubmitEvent) {
    e.preventDefault();
    creating = true;
    try {
      const maxDl =
        maxDownloadsPreset === 'custom'
          ? Math.max(0, Number(customMaxDownloads) || 0)
          : Number(maxDownloadsPreset) || 0;
      const expHours = Number(expiresPreset) || 0;
      const created = await api.createShare({
        target_type: targetType,
        target_id: targetId,
        slug: slug.trim() || undefined,
        label: label.trim() || undefined,
        password: password || undefined,
        expires_in_hours: expHours > 0 ? expHours : undefined,
        max_downloads: maxDl,
      });
      shares = [created, ...shares];
      slug = '';
      label = '';
      password = '';
      expiresPreset = '0';
      maxDownloadsPreset = '0';
      customMaxDownloads = '';
      showAdvanced = false;
      const linkUrl = created.short_url || created.url;
      await copyToClipboard(linkUrl);
      onToast(t('shareModal.linkCreatedCopied'));
    } catch (err) {
      onToast(translateError(err), 'err');
    } finally {
      creating = false;
    }
  }

  function startEdit(s: ShareLinkItem) {
    editingId = s.id;
    editSlug = s.slug || '';
    editLabel = s.label || '';
    editPassword = '';
    editClearPassword = false;
    editExpiresPreset = 'keep';
    editMaxDownloads = String(s.max_downloads || 0);
  }

  async function saveEdit(e: SubmitEvent) {
    e.preventDefault();
    if (!editingId) return;
    savingEdit = true;
    try {
      const payload: Parameters<typeof api.updateShare>[1] = {
        slug: editSlug.trim(),
        label: editLabel.trim(),
        max_downloads: Math.max(0, Number(editMaxDownloads) || 0),
      };
      if (editClearPassword) payload.clear_password = true;
      else if (editPassword) payload.password = editPassword;
      if (editExpiresPreset === 'clear') payload.clear_expiry = true;
      else if (editExpiresPreset !== 'keep') payload.expires_in_hours = Number(editExpiresPreset);

      const updated = await api.updateShare(editingId, payload);
      shares = shares.map((x) => (x.id === updated.id ? updated : x));
      editingId = null;
      onToast(t('shareModal.linkUpdated'));
    } catch (err) {
      onToast(translateError(err), 'err');
    } finally {
      savingEdit = false;
    }
  }

  async function toggleRevoke(s: ShareLinkItem) {
    try {
      const updated = await api.updateShare(s.id, { revoke: !s.revoked_at });
      shares = shares.map((x) => (x.id === updated.id ? updated : x));
      onToast(updated.revoked_at ? t('shareModal.linkRevoked') : t('shareModal.linkRestored'));
    } catch (err) {
      onToast(translateError(err), 'err');
    }
  }

  async function removeLink(s: ShareLinkItem) {
    try {
      await api.deleteShare(s.id);
      shares = shares.filter((x) => x.id !== s.id);
      if (editingId === s.id) editingId = null;
      onToast(t('shareModal.linkDeleted'));
    } catch (err) {
      onToast(translateError(err), 'err');
    }
  }

  async function copyLink(id: string, url: string) {
    if (await copyToClipboard(url)) {
      copiedId = id;
      setTimeout(() => {
        if (copiedId === id) copiedId = null;
      }, 1600);
      onToast(t('shareModal.linkCopied'));
    }
  }
</script>

<div
  role="presentation"
  onclick={onClose}
  onkeydown={(e) => e.key === 'Escape' && onClose()}
  class="fixed inset-0 z-50 flex items-end sm:items-center justify-center bg-black/50 p-0 sm:p-4 backdrop-blur-md"
>
  <div
    role="dialog"
    aria-modal="true"
    aria-label={t('shareModal.settingsAria')}
    tabindex="-1"
    onclick={(e) => e.stopPropagation()}
    onkeydown={(e) => e.key === 'Escape' && onClose()}
    class="flex w-full sm:max-w-lg max-h-[90dvh] flex-col rounded-t-xl sm:rounded-xl border-t sm:border border-border bg-card shadow-xl overflow-hidden safe-bottom"
  >
    <!-- Header -->
    <div class="flex items-center justify-between gap-2 border-b border-border px-4 py-3">
      <div class="min-w-0">
        <h2 class="text-sm font-semibold truncate">{t('shareModal.title', { name: targetName })}</h2>
        <p class="text-[11px] text-muted-foreground">
          {targetType === 'folder' ? t('shareModal.folderSubtitle') : t('shareModal.fileSubtitle')}
        </p>
      </div>
      <button
        type="button"
        onclick={onClose}
        aria-label={t('common.close')}
        class="rounded p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"
      >
        <X class="h-4 w-4" />
      </button>
    </div>

    <div class="flex-1 overflow-y-auto p-4 space-y-4 text-xs">
      <!-- 1. Direct Access: Public / Private Toggle -->
      <div class="space-y-1.5">
        <div class="text-[11px] font-medium uppercase tracking-wider text-muted-foreground px-0.5">{t('shareModal.step1')}</div>
      <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-background p-3">
        <div class="space-y-0.5 min-w-0">
          <div class="flex items-center gap-1.5 font-medium text-foreground">
            {#if currentVis === 'private' || effectivePrivate}
              <Lock class="h-3.5 w-3.5 text-muted-foreground" />
              <span>{t('common.private')}</span>
            {:else}
              <Globe class="h-3.5 w-3.5 text-muted-foreground" />
              <span>{t('common.public')}</span>
            {/if}
          </div>
          <p class="text-[11px] text-muted-foreground">
            {#if currentVis === 'public' && effectivePrivate}
              {t('shareModal.inheritedPrivate')}
            {:else if currentVis === 'private'}
              {targetType === 'folder' && multiUserEnabled
                ? t('shareModal.privateFolderMultiDesc')
                : t('shareModal.privateDesc')}
            {:else}
              {t('shareModal.publicDesc')}
            {/if}
          </p>
        </div>

        <div class="inline-flex rounded-md border border-border bg-card p-0.5 shrink-0">
          <button
            type="button"
            disabled={savingVis}
            onclick={() => setVisibility('public')}
            class={`rounded px-2.5 py-1 text-[11px] transition-colors cursor-pointer disabled:opacity-50 ${
              currentVis === 'public' ? 'bg-foreground text-background font-medium' : 'text-muted-foreground hover:text-foreground'
            }`}
          >
            {t('common.public')}
          </button>
          <button
            type="button"
            disabled={savingVis}
            onclick={() => setVisibility('private')}
            class={`rounded px-2.5 py-1 text-[11px] transition-colors cursor-pointer disabled:opacity-50 ${
              currentVis === 'private' ? 'bg-foreground text-background font-medium' : 'text-muted-foreground hover:text-foreground'
            }`}
          >
            {t('common.private')}
          </button>
        </div>
      </div>
      </div>

      {#if targetType === 'file' && directUrl && currentVis === 'public' && !effectivePrivate}
        <div class="flex items-center gap-2 rounded-md border border-border bg-background px-3 py-2">
          <code class="flex-1 truncate font-mono text-[11px] text-muted-foreground">{directUrl}</code>
          <button
            type="button"
            onclick={() => copyLink('direct', directUrl)}
            class="inline-flex h-7 shrink-0 items-center gap-1 rounded border border-border bg-card px-2 text-[11px] hover:bg-accent cursor-pointer"
          >
            {#if copiedId === 'direct'}
              <Check class="h-3 w-3 text-emerald-500" /> {t('common.copied')}
            {:else}
              <Copy class="h-3 w-3 text-muted-foreground" /> {t('common.copy')}
            {/if}
          </button>
        </div>
      {/if}

      <!-- 2. Share Links -->
      <div class="space-y-1.5">
        <div class="text-[11px] font-medium uppercase tracking-wider text-muted-foreground px-0.5">{t('shareModal.newLink')}</div>
      <form onsubmit={createLink} class="rounded-lg border border-border bg-background p-3 space-y-3">
        <div class="flex items-center justify-between gap-2">
          <button
            type="button"
            onclick={() => (showAdvanced = !showAdvanced)}
            class="inline-flex items-center gap-1.5 text-xs font-medium text-foreground hover:opacity-80 cursor-pointer"
          >
            <Link2 class="h-3.5 w-3.5 text-muted-foreground" />
            <span>{t('shareModal.advanced')}</span>
            <ChevronDown class={`h-3.5 w-3.5 text-muted-foreground transition-transform ${showAdvanced ? 'rotate-180' : ''}`} />
          </button>
          <button
            type="submit"
            disabled={creating}
            class="inline-flex h-8 sm:h-7 items-center gap-1 rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer"
          >
            <Plus class="h-3.5 w-3.5" />
            <span>{creating ? t('shareModal.creating') : t('shareModal.createLink')}</span>
          </button>
        </div>

        {#if showAdvanced}
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5 pt-1 border-t border-border">
            <div>
              <label class="block text-[11px] text-muted-foreground mb-1" for="sh-pass">{t('shareModal.passwordPlaceholder')}</label>
              <input
                id="sh-pass"
                type="password"
                bind:value={password}
                placeholder={t('shareModal.passwordPlaceholder')}
                class="h-8 w-full rounded-md border border-border bg-card px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
              />
            </div>

            <div>
              <label class="block text-[11px] text-muted-foreground mb-1" for="sh-exp">{t('shareModal.expiry')}</label>
              <select
                id="sh-exp"
                bind:value={expiresPreset}
                class="h-8 w-full rounded-md border border-border bg-card px-2 text-xs"
              >
                <option value="0">{t('time.permanent')}</option>
                <option value="1">1h</option>
                <option value="24">{t('time.hours24')}</option>
                <option value="168">{t('time.days7')}</option>
                <option value="720">{t('time.days30')}</option>
              </select>
            </div>

            <div>
              <label class="block text-[11px] text-muted-foreground mb-1" for="sh-dl">{t('shareModal.maxDownloads')}</label>
              <div class="flex gap-1.5">
                <select
                  id="sh-dl"
                  bind:value={maxDownloadsPreset}
                  class="h-8 flex-1 rounded-md border border-border bg-card px-2 text-xs"
                >
                  <option value="0">{t('common.unlimited')}</option>
                  <option value="1">1</option>
                  <option value="5">5</option>
                  <option value="10">10</option>
                  <option value="custom">{t('common.custom')}</option>
                </select>
                {#if maxDownloadsPreset === 'custom'}
                  <input
                    type="number"
                    min="1"
                    bind:value={customMaxDownloads}
                    placeholder="N"
                    class="h-8 w-16 rounded-md border border-border bg-card px-2 text-xs"
                  />
                {/if}
              </div>
            </div>

            <div>
              <label class="block text-[11px] text-muted-foreground mb-1" for="sh-slug">{t('shareModal.slugPlaceholder')}</label>
              <input
                id="sh-slug"
                type="text"
                bind:value={slug}
                placeholder="q4-report"
                class="h-8 w-full rounded-md border border-border bg-card px-2.5 font-mono text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
              />
            </div>

            <div class="sm:col-span-2">
              <label class="block text-[11px] text-muted-foreground mb-1" for="sh-label">{t('shareModal.labelPlaceholder')}</label>
              <input
                id="sh-label"
                type="text"
                bind:value={label}
                placeholder={t('shareModal.labelPlaceholder')}
                class="h-8 w-full rounded-md border border-border bg-card px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
              />
            </div>
          </div>
        {/if}
      </form>
      </div>

      <!-- 3. Share with users (Folders, Multi-user mode) -->
      {#if targetType === 'folder' && multiUserEnabled}
        <div class="space-y-1.5">
          <div class="flex items-center gap-1.5 text-[11px] font-medium text-muted-foreground uppercase tracking-wider px-0.5">
            <Users class="h-3.5 w-3.5" /> 3. {t('shareModal.shareWithUsers')}
          </div>
          <div class="rounded-lg border border-border bg-background p-3 space-y-2.5">
            <form onsubmit={addUserShare} class="flex flex-wrap gap-1.5">
              <input
                type="text"
                bind:value={shareUsername}
                placeholder={t('shareModal.usernamePlaceholder')}
                class="h-8 flex-1 min-w-[120px] rounded-md border border-border bg-card px-2.5 text-xs focus:outline-none focus:ring-1 focus:ring-foreground"
              />
              <select bind:value={sharePerm} class="h-8 rounded-md border border-border bg-card px-2 text-xs">
                <option value="view">{t('shareModal.permView')}</option>
                <option value="edit">{t('shareModal.permEdit')}</option>
              </select>
              <button
                type="submit"
                disabled={savingUserShare || !shareUsername.trim()}
                class="h-8 rounded-md bg-foreground px-3 text-xs font-medium text-background hover:opacity-90 disabled:opacity-50 cursor-pointer"
              >
                {t('shareModal.grant')}
              </button>
            </form>
            {#if userShares.length > 0}
              <div class="divide-y divide-border rounded-md border border-border bg-card">
                {#each userShares as us (us.user_id)}
                  <div class="flex items-center justify-between gap-2 px-2.5 py-1.5 text-xs">
                    <span class="truncate font-medium min-w-0 flex-1">{us.username || us.user_id}</span>
                    <div class="flex items-center gap-2 shrink-0">
                      <select
                        value={us.permission}
                        onchange={(e) => updateUserSharePerm(us, (e.currentTarget as HTMLSelectElement).value as 'view' | 'edit')}
                        aria-label={us.username || us.user_id}
                        class="h-7 rounded border border-border bg-background px-1.5 text-[11px] cursor-pointer"
                      >
                        <option value="view">{t('shareModal.permView')}</option>
                        <option value="edit">{t('shareModal.permEdit')}</option>
                      </select>
                      <button
                        type="button"
                        onclick={() => revokeUserShare(us.user_id)}
                        class="text-[11px] text-destructive hover:underline cursor-pointer"
                      >
                        {t('common.revoke')}
                      </button>
                    </div>
                  </div>
                {/each}
              </div>
            {/if}
          </div>
        </div>
      {/if}

      <div class="space-y-2">
        <div class="flex items-center justify-between text-[11px] text-muted-foreground px-0.5">
          <span class="font-medium uppercase tracking-wider">{t('shareModal.newLink')} ({shares.length})</span>
        </div>

        {#if loading}
          <LoadingSkeleton variant="list" count={3} />
        {:else if shares.length === 0}
          <p class="rounded-lg border border-border bg-background p-3 text-center text-muted-foreground">
            {t('shareModal.noLinks')}
          </p>
        {:else}
          <div class="divide-y divide-border rounded-lg border border-border bg-background">
            {#each shares as s (s.id)}
              {@const primaryUrl = s.short_url || s.url}
              <div class="p-3 space-y-2">
                <div class="flex items-start justify-between gap-2">
                  <div class="min-w-0 space-y-1">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <code class="truncate max-w-[210px] sm:max-w-[260px] font-mono text-[11px] text-foreground">
                        {s.slug ? `/${s.slug}` : `/s/${s.token.slice(0, 10)}…`}
                      </code>
                      <span
                        class={`rounded px-1.5 py-0.5 text-[10px] font-medium ${
                          s.status === 'active'
                            ? 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300'
                            : 'bg-destructive/15 text-destructive'
                        }`}
                      >
                        {s.status}
                      </span>
                      {#if s.has_password}
                        <span class="inline-flex items-center gap-0.5 rounded border border-border px-1.5 py-0.5 text-[10px] text-muted-foreground">
                          <KeyRound class="h-2.5 w-2.5" /> PW
                        </span>
                      {/if}
                    </div>
                    {#if s.label}
                      <p class="text-[11px] text-foreground">{s.label}</p>
                    {/if}
                    <div class="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[10px] font-mono text-muted-foreground">
                      <span class="inline-flex items-center gap-1"><Eye class="h-3 w-3" /> {s.view_count}</span>
                      <span class="inline-flex items-center gap-1">
                        <Download class="h-3 w-3" />
                        {s.max_downloads > 0 ? `${s.download_count}/${s.max_downloads}` : s.download_count}
                      </span>
                      {#if s.expires_at}
                        <span class="inline-flex items-center gap-1"><Clock class="h-3 w-3" /> {formatDate(s.expires_at)}</span>
                      {/if}
                    </div>
                  </div>

                  <div class="flex items-center gap-0.5 shrink-0">
                    <button
                      type="button"
                      onclick={() => copyLink(s.id, primaryUrl)}
                      title={t('common.copyLink')}
                      aria-label={t('common.copyLink')}
                      class="rounded p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"
                    >
                      {#if copiedId === s.id}<Check class="h-3.5 w-3.5 text-emerald-500" />{:else}<Copy class="h-3.5 w-3.5" />{/if}
                    </button>
                    <button
                      type="button"
                      onclick={() => (qrUrl = primaryUrl)}
                      title={t('qr.show')}
                      aria-label={t('qr.show')}
                      class="rounded p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"
                    >
                      <QrCode class="h-3.5 w-3.5" />
                    </button>
                    <button
                      type="button"
                      onclick={() => (editingId === s.id ? (editingId = null) : startEdit(s))}
                      title={t('common.edit')}
                      aria-label={t('common.edit')}
                      class="rounded p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"
                    >
                      <Pencil class="h-3.5 w-3.5" />
                    </button>
                    <button
                      type="button"
                      onclick={() => toggleRevoke(s)}
                      title={s.revoked_at ? t('common.restore') : t('common.revoke')}
                      aria-label={s.revoked_at ? t('common.restore') : t('common.revoke')}
                      class="rounded p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground cursor-pointer"
                    >
                      <Ban class="h-3.5 w-3.5" />
                    </button>
                    <button
                      type="button"
                      onclick={() => removeLink(s)}
                      title={t('common.delete')}
                      aria-label={t('common.delete')}
                      class="rounded p-1.5 text-muted-foreground hover:bg-destructive/10 hover:text-destructive cursor-pointer"
                    >
                      <Trash2 class="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>

                {#if editingId === s.id}
                  <form onsubmit={saveEdit} class="mt-2 grid grid-cols-1 sm:grid-cols-2 gap-2 rounded-md border border-border bg-card p-2.5">
                    <input
                      type="text"
                      bind:value={editSlug}
                      placeholder={t('shareModal.slugPlaceholder')}
                      class="h-8 rounded border border-border bg-background px-2 font-mono text-xs"
                    />
                    <input
                      type="text"
                      bind:value={editLabel}
                      placeholder={t('shareModal.labelPlaceholder')}
                      class="h-8 rounded border border-border bg-background px-2 text-xs"
                    />
                    <input
                      type="password"
                      bind:value={editPassword}
                      disabled={editClearPassword}
                      placeholder={t('shareModal.passwordPlaceholder')}
                      class="h-8 rounded border border-border bg-background px-2 text-xs disabled:opacity-40"
                    />
                    <input
                      type="number"
                      min="0"
                      bind:value={editMaxDownloads}
                      placeholder={t('shareModal.maxDownloads')}
                      class="h-8 rounded border border-border bg-background px-2 text-xs"
                    />
                    <select bind:value={editExpiresPreset} class="h-8 rounded border border-border bg-background px-2 text-xs">
                      <option value="keep">—</option>
                      <option value="clear">{t('common.clear')}</option>
                      <option value="1">1h</option>
                      <option value="24">{t('time.hours24')}</option>
                      <option value="168">{t('time.days7')}</option>
                      <option value="720">{t('time.days30')}</option>
                    </select>
                    <div class="flex items-center justify-between gap-2">
                      {#if s.has_password}
                        <label class="inline-flex items-center gap-1.5 text-[11px] text-muted-foreground cursor-pointer">
                          <input type="checkbox" bind:checked={editClearPassword} class="accent-foreground" />
                          <span>{t('common.clear')}</span>
                        </label>
                      {:else}
                        <span></span>
                      {/if}
                      <div class="flex gap-1.5">
                        <button type="button" onclick={() => (editingId = null)} class="h-7 rounded border border-border px-2 text-[11px] hover:bg-accent cursor-pointer">{t('common.cancel')}</button>
                        <button type="submit" disabled={savingEdit} class="h-7 rounded bg-foreground px-2.5 text-[11px] font-medium text-background cursor-pointer">{t('common.save')}</button>
                      </div>
                    </div>
                  </form>
                {/if}
              </div>
            {/each}
          </div>
        {/if}
      </div>
    </div>
  </div>
</div>

{#if qrUrl}
  <QrCodeModal url={qrUrl} title={targetName} onClose={() => (qrUrl = '')} />
{/if}
