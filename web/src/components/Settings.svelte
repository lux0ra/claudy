<script lang="ts">
  import { createTabTransition, tabIndicator } from '../lib/content-motion';
  import { onMount } from 'svelte';
  import type { AdminStats, UserProfile } from '../lib/api';
  import { t } from '../lib/i18n/index.svelte';
  import AccountTab from './settings/AccountTab.svelte';
  import UsersTab from './settings/UsersTab.svelte';
  import TokensTab from './settings/TokensTab.svelte';
  import StorageTab from './settings/StorageTab.svelte';
  import PoliciesTab from './settings/PoliciesTab.svelte';
  import BackupsTab from './settings/BackupsTab.svelte';
  import UpdatesTab from './settings/UpdatesTab.svelte';

  type SettingsTabId = 'account' | 'users' | 'tokens' | 'storage' | 'policies' | 'backups' | 'updates';

  let {
    currentUser = null,
    quotaUsedBytes = 0,
    multiUserEnabled = false,
    stats = null,
    onToast,
    onLogoutAll,
    onMultiUserChanged,
    onManageUserFiles,
    onViewUserAnalytics,
  }: {
    currentUser?: UserProfile | null;
    quotaUsedBytes?: number;
    multiUserEnabled?: boolean;
    stats?: AdminStats | null;
    onToast: (msg: string, kind?: 'ok' | 'err') => void;
    onLogoutAll?: () => void;
    onMultiUserChanged?: (enabled: boolean, mode: 'closed' | 'invite' | 'open') => void;
    onManageUserFiles?: (user: { id: string; username: string; role: 'admin' | 'user' }) => void;
    onViewUserAnalytics?: (user: { id: string; username: string }) => void;
  } = $props();

  const isAdmin = $derived(!currentUser || currentUser.role === 'admin');

  const tabs = $derived.by((): Array<{ id: SettingsTabId; label: string }> => {
    if (!isAdmin) {
      return [
        { id: 'account', label: t('settings.tab.account') },
        { id: 'tokens', label: t('settings.tab.tokens') },
      ];
    }
    return [
      { id: 'account', label: t('settings.tab.account') },
      { id: 'users', label: t('settings.tab.users') },
      { id: 'tokens', label: t('settings.tab.tokens') },
      { id: 'storage', label: t('settings.tab.storage') },
      { id: 'policies', label: t('settings.tab.policies') },
      { id: 'backups', label: t('settings.tab.backups') },
      { id: 'updates', label: t('settings.tab.updates') },
    ];
  });

  function readTabFromURL(allowed: Array<{ id: SettingsTabId }>): SettingsTabId {
    const raw = (new URLSearchParams(window.location.search).get('tab') || '').toLowerCase();
    // Preserve backwards compatibility with older Settings URLs.
    const alias: Record<string, SettingsTabId> = {
      account: 'account',
      user: 'account',
      users: 'users',
      admin: 'users',
      general: 'policies',
      tokens: 'tokens',
      storage: 'storage',
      policies: 'policies',
      backups: 'backups',
      updates: 'updates',
    };
    const mapped = alias[raw];
    if (mapped && allowed.some((t) => t.id === mapped)) return mapped;
    return allowed[0].id;
  }

  let activeTab = $state<SettingsTabId>('account');
  let visibleTab = $state<SettingsTabId>('account');
  let tabPaneEl = $state<HTMLElement | null>(null);
  const tabTransition = createTabTransition({ exitMs: 75, enterMs: 175 });
  // Lazy-mount each tab on first visit and keep mounted so unsaved edits survive tab switches.
  let visited = $state<Set<SettingsTabId>>(new Set());
  let tabNavEl = $state<HTMLElement | null>(null);
  let canScrollLeft = $state(false);
  let canScrollRight = $state(false);
  const tabButtonEls = new Map<SettingsTabId, HTMLButtonElement>();

  function bindTabEl(node: HTMLButtonElement, id: SettingsTabId) {
    tabButtonEls.set(id, node);
    return {
      destroy() {
        tabButtonEls.delete(id);
      },
    };
  }

  function updateTabScrollHints() {
    const el = tabNavEl;
    if (!el) return;
    canScrollLeft = el.scrollLeft > 4;
    canScrollRight = el.scrollLeft + el.clientWidth < el.scrollWidth - 4;
  }

  function scrollActiveTabIntoView(id: SettingsTabId, behavior: ScrollBehavior = 'smooth') {
    requestAnimationFrame(() => {
      const btn = tabButtonEls.get(id);
      if (btn) {
        btn.scrollIntoView({ behavior, inline: 'nearest', block: 'nearest' });
      }
      updateTabScrollHints();
    });
  }

  function selectTab(id: SettingsTabId, syncURL = true, scrollBehavior: ScrollBehavior = 'smooth', animate = true) {
    const changed = id !== visibleTab;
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
    scrollActiveTabIntoView(id, scrollBehavior);
    if (animate && changed) {
      tabTransition.run(tabPaneEl, () => {
        visibleTab = id;
      });
    } else {
      tabTransition.cancel();
      visibleTab = id;
    }
  }

  onMount(() => {
    selectTab(readTabFromURL(tabs), false, 'instant', false);
    const onPop = () => {
      if (window.location.pathname === '/settings') {
        selectTab(readTabFromURL(tabs), false, 'smooth');
      }
    };
    const onResize = () => updateTabScrollHints();
    window.addEventListener('popstate', onPop);
    window.addEventListener('resize', onResize);
    return () => {
      tabTransition.cancel();
      window.removeEventListener('popstate', onPop);
      window.removeEventListener('resize', onResize);
    };
  });

  $effect(() => {
    if (!tabs.some((t) => t.id === activeTab)) {
      selectTab(tabs[0].id, true);
    }
  });
</script>

<div class="space-y-6">
  <div class="space-y-1">
    <h1 class="text-2xl page-title text-foreground">{t('settings.title')}</h1>
    <p class="text-xs text-muted-foreground">
      {isAdmin ? t('settings.adminSubtitle') : t('settings.userSubtitle')}
    </p>
  </div>

  <!-- Lightweight borderless tab bar directly on page background with crisp active underline -->
  <div class="relative max-w-full">
    <div
      bind:this={tabNavEl}
      use:tabIndicator={activeTab}
      onscroll={updateTabScrollHints}
      role="tablist"
      aria-label={t('settings.navAria')}
      class="relative flex max-w-full items-center gap-5 overflow-x-auto no-scrollbar border-b border-border/70 text-xs"
    >
      {#each tabs as tab (tab.id)}
        {@const active = activeTab === tab.id}
        <button
          use:bindTabEl={tab.id}
          type="button"
          role="tab"
          aria-selected={active}
          onclick={() => selectTab(tab.id)}
          class={`relative shrink-0 whitespace-nowrap pb-2.5 transition-colors cursor-pointer ${
            active
              ? 'text-foreground font-medium'
              : 'text-muted-foreground hover:text-foreground'
          }`}
        >
          {tab.label}
        </button>
      {/each}
      <span data-tab-indicator aria-hidden="true" class="tab-sliding-indicator"></span>
    </div>
    {#if canScrollLeft}
      <span aria-hidden="true" class="pointer-events-none absolute inset-y-0 left-0 w-5 bg-gradient-to-r from-background to-transparent"></span>
    {/if}
    {#if canScrollRight}
      <span aria-hidden="true" class="pointer-events-none absolute inset-y-0 right-0 w-5 bg-gradient-to-l from-background to-transparent"></span>
    {/if}
  </div>

  <div bind:this={tabPaneEl}>
    {#if visited.has('account')}
      <div class:hidden={visibleTab !== 'account'}>
        <AccountTab {currentUser} {quotaUsedBytes} {multiUserEnabled} {onToast} {onLogoutAll} />
      </div>
    {/if}

    {#if isAdmin && visited.has('users')}
      <div class:hidden={visibleTab !== 'users'}>
        <UsersTab {currentUser} {onToast} {onMultiUserChanged} {onManageUserFiles} {onViewUserAnalytics} />
      </div>
    {/if}

    {#if visited.has('tokens')}
      <div class:hidden={visibleTab !== 'tokens'}>
        <TokensTab {currentUser} {onToast} />
      </div>
    {/if}

    {#if isAdmin && visited.has('storage')}
      <div class:hidden={visibleTab !== 'storage'}>
        <StorageTab {onToast} />
      </div>
    {/if}

    {#if isAdmin && visited.has('policies')}
      <div class:hidden={visibleTab !== 'policies'}>
        <PoliciesTab {stats} {onToast} />
      </div>
    {/if}

    {#if isAdmin && visited.has('backups')}
      <div class:hidden={visibleTab !== 'backups'}>
        <BackupsTab {onToast} />
      </div>
    {/if}

    {#if isAdmin && visited.has('updates')}
      <div class:hidden={visibleTab !== 'updates'}>
        <UpdatesTab {onToast} />
      </div>
    {/if}
  </div>
</div>
