<script lang="ts">
  import { onMount } from 'svelte';
  import { api, type AdminStats, type DetailedUserAnalytics, type UserProfile } from '../lib/api';
  import { t, translateError } from '../lib/i18n/index.svelte';
  import ServerAnalyticsTab from './analytics/ServerAnalyticsTab.svelte';
  import UsersAnalyticsTab from './analytics/UsersAnalyticsTab.svelte';
  import PersonalAnalyticsView from './analytics/PersonalAnalyticsView.svelte';

  type AnalyticsTabId = 'server' | 'users' | 'personal';

  let {
    stats = null,
    currentUser = null,
    initialTab = '',
    initialUserId = '',
    onManageUserFiles,
  }: {
    stats?: AdminStats | null;
    currentUser?: UserProfile | null;
    initialTab?: string;
    initialUserId?: string;
    onManageUserFiles?: (user: { id: string; username: string; role: 'admin' | 'user' }) => void;
  } = $props();

  const isAdmin = $derived(!currentUser || currentUser.role === 'admin');
  const tabs = $derived<Array<{ id: AnalyticsTabId; label: string }>>([
    { id: 'server', label: t('analytics.tab.server') },
    { id: 'users', label: t('analytics.tab.users') },
    { id: 'personal', label: t('analytics.tab.personal') },
  ]);

  function resolveInitialTab(): AnalyticsTabId {
    if (!isAdmin) return 'personal';
    const raw = (initialTab || new URLSearchParams(window.location.search).get('tab') || '').toLowerCase();
    if (raw === 'users' || raw === 'personal' || raw === 'server') return raw;
    if (initialUserId || new URLSearchParams(window.location.search).get('user')) return 'users';
    return 'server';
  }

  let activeTab = $state<AnalyticsTabId>('server');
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

  function selectTab(id: AnalyticsTabId, syncURL = true) {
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
  }

  onMount(() => {
    inspectUserId = initialUserId || new URLSearchParams(window.location.search).get('user') || '';
    selectTab(resolveInitialTab(), false);
  });
</script>

<div class="space-y-5">
  <div class="space-y-0.5">
    <h1 class="text-lg font-semibold tracking-tight">{isAdmin ? t('analytics.title') : t('analytics.personalTitle')}</h1>
    <p class="text-xs text-muted-foreground">
      {isAdmin ? t('analytics.adminSubtitle') : t('analytics.userSubtitle')}
    </p>
  </div>

  {#if isAdmin}
    <!-- Lightweight borderless horizontal tabs directly on page background -->
    <nav
      aria-label={t('analytics.navAria')}
      class="flex max-w-full items-center gap-5 overflow-x-auto no-scrollbar border-b border-border/70 text-xs"
    >
      {#each tabs as tab (tab.id)}
        {@const active = activeTab === tab.id}
        <button
          type="button"
          onclick={() => selectTab(tab.id)}
          class={`relative shrink-0 whitespace-nowrap pb-2.5 transition-colors cursor-pointer ${
            active
              ? 'text-foreground font-medium'
              : 'text-muted-foreground hover:text-foreground'
          }`}
        >
          {tab.label}
          {#if active}
            <span class="pointer-events-none absolute inset-x-0 bottom-0 h-[2px] rounded-full bg-foreground"></span>
          {/if}
        </button>
      {/each}
    </nav>
  {/if}

  {#if isAdmin && visited.has('server')}
    <div class:hidden={activeTab !== 'server'}>
      <ServerAnalyticsTab {stats} />
    </div>
  {/if}

  {#if isAdmin && visited.has('users')}
    <div class:hidden={activeTab !== 'users'}>
      <UsersAnalyticsTab initialUserId={inspectUserId} {onManageUserFiles} />
    </div>
  {/if}

  {#if visited.has('personal')}
    <div class:hidden={activeTab !== 'personal'}>
      {#if personalLoading && !personalData}
        <div class="flex justify-center py-12">
          <div class="h-6 w-6 animate-spin rounded-full border-2 border-border border-t-foreground"></div>
        </div>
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
