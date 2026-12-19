<script lang="ts">
  import { onMount } from 'svelte';
  import type { UserProfile } from '../lib/api';
  import AccountTab from './settings/AccountTab.svelte';
  import GeneralTab from './settings/GeneralTab.svelte';
  import UsersTab from './settings/UsersTab.svelte';
  import StorageTab from './settings/StorageTab.svelte';
  import TokensTab from './settings/TokensTab.svelte';
  import BackupsTab from './settings/BackupsTab.svelte';
  import UpdatesTab from './settings/UpdatesTab.svelte';

  type SettingsTabId = 'user' | 'storage' | 'admin';

  let {
    currentUser = null,
    quotaUsedBytes = 0,
    multiUserEnabled = false,
    onToast,
    onLogoutAll,
    onMultiUserChanged,
  }: {
    currentUser?: UserProfile | null;
    quotaUsedBytes?: number;
    multiUserEnabled?: boolean;
    onToast: (msg: string, kind?: 'ok' | 'err') => void;
    onLogoutAll?: () => void;
    onMultiUserChanged?: (enabled: boolean, mode: 'closed' | 'invite' | 'open') => void;
  } = $props();

  const isAdmin = $derived(!currentUser || currentUser.role === 'admin');

  const tabs = $derived.by((): Array<{ id: SettingsTabId; label: string }> => {
    if (!isAdmin) {
      return [{ id: 'user', label: 'User' }];
    }
    return [
      { id: 'user', label: 'User' },
      { id: 'storage', label: 'Storage' },
      { id: 'admin', label: 'Admin' },
    ];
  });

  function readTabFromURL(allowed: Array<{ id: SettingsTabId }>): SettingsTabId {
    const raw = (new URLSearchParams(window.location.search).get('tab') || '').toLowerCase();
    // Map legacy/granular tab names to the 3 top-level categories.
    const alias: Record<string, SettingsTabId> = {
      user: 'user',
      account: 'user',
      tokens: 'user',
      storage: 'storage',
      backups: 'storage',
      admin: 'admin',
      general: 'admin',
      users: 'admin',
      updates: 'admin',
    };
    const mapped = alias[raw];
    if (mapped && allowed.some((t) => t.id === mapped)) return mapped;
    return allowed[0].id;
  }

  let activeTab = $state<SettingsTabId>('user');
  // Track visited tabs so each category loads on demand AND stays mounted (preserving unsaved edits across switches).
  let visited = $state<Set<SettingsTabId>>(new Set());

  function selectTab(id: SettingsTabId, syncURL = true) {
    activeTab = id;
    if (!visited.has(id)) {
      const next = new Set(visited);
      next.add(id);
      visited = next;
    }
    if (syncURL && window.location.pathname === '/settings') {
      const url = new URL(window.location.href);
      url.searchParams.set('tab', id);
      window.history.replaceState({}, '', url.pathname + url.search);
    }
  }

  onMount(() => {
    selectTab(readTabFromURL(tabs), false);
    const onPop = () => {
      if (window.location.pathname === '/settings') {
        selectTab(readTabFromURL(tabs), false);
      }
    };
    window.addEventListener('popstate', onPop);
    return () => window.removeEventListener('popstate', onPop);
  });

  $effect(() => {
    if (!tabs.some((t) => t.id === activeTab)) {
      selectTab(tabs[0].id, true);
    }
  });
</script>

<div class="space-y-4">
  <div>
    <h1 class="text-sm font-semibold">Settings</h1>
    <p class="text-xs text-muted-foreground">
      {isAdmin ? 'Account, storage, and server administration' : 'Account settings and personal API tokens'}
    </p>
  </div>

  {#if tabs.length > 1}
    <nav
      aria-label="Settings sections"
      class="inline-flex max-w-full overflow-x-auto no-scrollbar rounded-md border border-border bg-card p-0.5 text-xs"
    >
      {#each tabs as tab (tab.id)}
        <button
          type="button"
          onclick={() => selectTab(tab.id)}
          class={`shrink-0 whitespace-nowrap rounded px-3.5 py-1.5 transition-colors cursor-pointer ${
            activeTab === tab.id
              ? 'bg-foreground text-background font-medium'
              : 'text-muted-foreground hover:text-foreground'
          }`}
        >
          {tab.label}
        </button>
      {/each}
    </nav>
  {/if}

  <!-- User: Personal Account + API Tokens -->
  {#if visited.has('user')}
    <div class:hidden={activeTab !== 'user'} class="space-y-4">
      <AccountTab {currentUser} {quotaUsedBytes} {onToast} {onLogoutAll} />
      <TokensTab {onToast} />
    </div>
  {/if}

  <!-- Storage: Storage Mode/Cloud + Trash & Soft Delete + Backups -->
  {#if isAdmin && visited.has('storage')}
    <div class:hidden={activeTab !== 'storage'} class="space-y-4">
      <StorageTab {onToast} />
      <GeneralTab section="trash" {onToast} />
      <BackupsTab {onToast} />
    </div>
  {/if}

  <!-- Admin: Multi-user & Accounts + Software Updates -->
  {#if isAdmin && visited.has('admin')}
    <div class:hidden={activeTab !== 'admin'} class="space-y-4">
      <GeneralTab section="multiuser" {onToast} {onMultiUserChanged} />
      {#if multiUserEnabled}
        <UsersTab {currentUser} {onToast} {onMultiUserChanged} />
      {/if}
      <UpdatesTab {onToast} />
    </div>
  {/if}
</div>
