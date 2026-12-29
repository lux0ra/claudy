<script lang="ts">
  import { createTabTransition, tabIndicator } from '../lib/content-motion';
  import { onMount, untrack } from 'svelte';
  import { api, type AdminStats, type DetailedUserAnalytics, type UserProfile } from '../lib/api';
  import { t, translateError } from '../lib/i18n/index.svelte';
  import ServerAnalyticsTab from './analytics/ServerAnalyticsTab.svelte';
  import UsersAnalyticsTab from './analytics/UsersAnalyticsTab.svelte';
  import PersonalAnalyticsView from './analytics/PersonalAnalyticsView.svelte';
  import LoadingSkeleton from './LoadingSkeleton.svelte';

  type AnalyticsTabId = 'server' | 'users' | 'personal';

  let {
    stats = null,
    currentUser = null,
    userRequest,
    onManageUserFiles,
  }: {
    stats?: AdminStats | null;
    currentUser?: UserProfile | null;
    userRequest?: { id: string };
    onManageUserFiles?: (user: { id: string; username: string; role: 'admin' | 'user' }) => void;
  } = $props();

  const isAdmin = $derived(!currentUser || currentUser.role === 'admin');
  const tabs = $derived<Array<{ id: AnalyticsTabId; label: string }>>([
    { id: 'server', label: t('analytics.tab.server') },
    { id: 'users', label: t('analytics.tab.users') },
    { id: 'personal', label: t('analytics.tab.personal') },
  ]);

  function resolveTab(params: URLSearchParams): AnalyticsTabId {
    if (!isAdmin) return 'personal';
    const raw = (params.get('tab') || '').toLowerCase();
    if (raw === 'users' || raw === 'personal' || raw === 'server') return raw;
    if (params.get('user')) return 'users';
    return 'server';
  }

  let activeTab = $state<AnalyticsTabId>('server');
  let visibleTab = $state<AnalyticsTabId>('server');
  let tabPaneEl = $state<HTMLElement | null>(null);
  const tabTransition = createTabTransition({ exitMs: 75, enterMs: 175 });
  let visited = $state<Set<AnalyticsTabId>>(new Set());
  let inspectUserId = $state('');

  let personalData = $state<DetailedUserAnalytics | null>(null);
  let personalLoading = $state(false);
  let personalError = $state('');

  async function loadPersonal() {
    personalLoading = true;
    personalError = '';
    try {
      const res = await api.analytics('24h', 'personal');
      personalData = res.personal ?? null;
    } catch (e) {
      personalError = translateError(e);
    } finally {
      personalLoading = false;
    }
  }

  function selectTab(id: AnalyticsTabId, syncURL = true, animate = true) {
    const changed = id !== visibleTab;
    activeTab = id;
    if (!visited.has(id)) {
      const next = new Set(visited);
      next.add(id);
      visited = next;
    }
    if (id === 'personal' && !personalData && !personalLoading) {
      loadPersonal();
    }
    if (syncURL && isAdmin && window.location.pathname === '/analytics') {
      const url = new URL(window.location.href);
      url.searchParams.set('tab', id);
      if (id !== 'users') url.searchParams.delete('user');
      window.history.replaceState({}, '', url.pathname + url.search);
    }
    if (animate && changed) {
      tabTransition.run(tabPaneEl, () => {
        visibleTab = id;
      });
    } else {
      tabTransition.cancel();
      visibleTab = id;
    }
  }

  function syncURL() {
    const params = new URLSearchParams(window.location.search);
    if (!params.has('tab') && !params.has('user')) return;
    inspectUserId = params.get('user') || '';
    selectTab(resolveTab(params), false);
  }

  onMount(() => {
    const params = new URLSearchParams(window.location.search);
    inspectUserId = params.get('user') || '';
    selectTab(resolveTab(params), false, false);
    const onPop = () => {
      if (window.location.pathname === '/analytics') syncURL();
    };
    window.addEventListener('popstate', onPop);
    return () => {
      tabTransition.cancel();
      window.removeEventListener('popstate', onPop);
    };
  });

  $effect(() => {
    const id = userRequest?.id;
    if (id) {
      untrack(() => {
        inspectUserId = id;
        selectTab('users', false);
      });
    }
  });
</script>

<div class="space-y-6">
  <div class="space-y-1">
    <h1 class="text-2xl page-title text-foreground">{isAdmin ? t('analytics.title') : t('analytics.personalTitle')}</h1>
    <p class="text-xs text-muted-foreground">
      {isAdmin ? t('analytics.adminSubtitle') : t('analytics.userSubtitle')}
    </p>
  </div>

  {#if isAdmin}
    <!-- Lightweight borderless horizontal tabs directly on page background -->
    <div
      use:tabIndicator={activeTab}
      role="tablist"
      aria-label={t('analytics.navAria')}
      class="relative flex max-w-full items-center gap-5 overflow-x-auto no-scrollbar border-b border-border/70 text-xs"
    >
      {#each tabs as tab (tab.id)}
        {@const active = activeTab === tab.id}
        <button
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
  {/if}

  <div bind:this={tabPaneEl}>
    {#if isAdmin && visited.has('server')}
      <div class:hidden={visibleTab !== 'server'}>
        <ServerAnalyticsTab {stats} />
      </div>
    {/if}

    {#if isAdmin && visited.has('users')}
      <div class:hidden={visibleTab !== 'users'}>
        <UsersAnalyticsTab initialUserId={inspectUserId} {onManageUserFiles} />
      </div>
    {/if}

    {#if visited.has('personal')}
      <div class:hidden={visibleTab !== 'personal'}>
        {#if personalLoading && !personalData}
          <LoadingSkeleton variant="analytics" />
        {:else if personalError && !personalData}
          <div class="rounded-lg border border-destructive/40 bg-card p-5 text-center text-xs space-y-2">
            <p class="text-destructive">{personalError}</p>
            <button type="button" onclick={loadPersonal} class="h-8 rounded-md border border-border px-3 hover:bg-accent cursor-pointer">{t('common.retry')}</button>
          </div>
        {:else if personalData}
          <PersonalAnalyticsView data={personalData} />
        {/if}
      </div>
    {/if}
  </div>
</div>
