<script lang="ts">
  import { t } from '../lib/i18n/index.svelte';

  let {
    variant = 'files-grid',
    count = 8,
    tab = 'files',
  }: {
    variant?: 'app' | 'files-grid' | 'files-list' | 'analytics' | 'settings' | 'viewer' | 'list';
    count?: number;
    tab?: 'files' | 'analytics' | 'settings';
  } = $props();

  const items = $derived(Array.from({ length: count }, (_, i) => i));
</script>

{#if variant === 'app'}
  <div class="min-h-[100dvh] flex flex-col bg-background text-foreground" aria-busy="true" aria-label={t('common.loading')}>
    <!-- Header skeleton -->
    <div class="mx-auto flex h-13 w-full max-w-7xl items-center justify-between gap-4 px-3 sm:px-6">
      <div class="flex items-center gap-5">
        <div class="skeleton h-5 w-20 rounded-md"></div>
        <div class="hidden sm:flex items-center gap-3">
          <div class="skeleton h-4 w-14 rounded-md"></div>
          <div class="skeleton h-4 w-16 rounded-md"></div>
          <div class="skeleton h-4 w-16 rounded-md"></div>
        </div>
      </div>
      <div class="flex items-center gap-2">
        <div class="skeleton h-7 w-20 rounded-md"></div>
        <div class="skeleton h-7 w-7 rounded-md"></div>
        <div class="skeleton h-7 w-7 rounded-md"></div>
      </div>
    </div>

    <!-- Main shell skeleton matching the active top-level route -->
    {#if tab === 'analytics'}
      <div class="mx-auto w-full max-w-7xl flex-1 space-y-6 px-3 py-5 sm:px-6">
        <div class="space-y-2">
          <div class="skeleton h-7 w-36 rounded-lg"></div>
          <div class="skeleton h-3.5 w-64 rounded"></div>
        </div>
        <div class="flex items-center gap-5 border-b border-border/70 pb-2.5">
          <div class="skeleton h-3.5 w-16 rounded"></div>
          <div class="skeleton h-3.5 w-20 rounded"></div>
          <div class="skeleton h-3.5 w-16 rounded"></div>
        </div>
        <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
          {#each [0, 1, 2, 3] as i}
            <div class="surface-panel p-4 space-y-3 claudy-skeleton-in" style={`animation-delay: ${i * 35}ms`}>
              <div class="skeleton h-3 w-20 rounded"></div>
              <div class="skeleton h-7 w-24 rounded-md"></div>
              <div class="skeleton h-2.5 w-28 rounded"></div>
            </div>
          {/each}
        </div>
        <div class="grid grid-cols-1 gap-4 lg:grid-cols-2">
          {#each [0, 1] as i}
            <div class="surface-panel p-5 space-y-4 claudy-skeleton-in" style={`animation-delay: ${(i + 4) * 35}ms`}>
              <div class="skeleton h-4 w-32 rounded"></div>
              <div class="skeleton h-40 w-full rounded-lg"></div>
            </div>
          {/each}
        </div>
      </div>
    {:else if tab === 'settings'}
      <div class="mx-auto w-full max-w-7xl flex-1 space-y-6 px-3 py-5 sm:px-6">
        <div class="space-y-2">
          <div class="skeleton h-7 w-32 rounded-lg"></div>
          <div class="skeleton h-3.5 w-72 rounded"></div>
        </div>
        <div class="flex items-center gap-5 border-b border-border/70 pb-2.5">
          {#each [0, 1, 2, 3, 4] as i}
            <div class="skeleton h-3.5 w-16 rounded"></div>
          {/each}
        </div>
        <div class="space-y-4">
          {#each [0, 1] as i}
            <div class="surface-panel p-5 space-y-4 claudy-skeleton-in" style={`animation-delay: ${i * 45}ms`}>
              <div class="flex items-center justify-between">
                <div class="skeleton h-4 w-36 rounded"></div>
                <div class="skeleton h-7 w-24 rounded-md"></div>
              </div>
              <div class="space-y-2.5">
                <div class="skeleton h-10 w-full rounded-lg"></div>
                <div class="skeleton h-10 w-full rounded-lg"></div>
                <div class="skeleton h-3.5 w-2/3 rounded"></div>
              </div>
            </div>
          {/each}
        </div>
      </div>
    {:else}
      <div class="mx-auto flex w-full max-w-7xl flex-1 gap-8 px-3 py-5 sm:px-6">
        <!-- Desktop sidebar skeleton -->
        <div class="hidden lg:flex w-52 shrink-0 flex-col gap-2 pt-1">
          {#each [0, 1, 2, 3, 4] as i}
            <div class="skeleton h-8 rounded-lg claudy-skeleton-in" style={`animation-delay: ${i * 35}ms`}></div>
          {/each}
          <div class="mt-4 space-y-2">
            <div class="skeleton h-3 w-16 rounded"></div>
            <div class="skeleton h-7 w-full rounded-lg"></div>
            <div class="skeleton h-7 w-4/5 rounded-lg"></div>
          </div>
        </div>

        <!-- Content area skeleton -->
        <div class="min-w-0 flex-1 space-y-5">
          <div class="flex items-center justify-between gap-3">
            <div class="skeleton h-7 w-36 rounded-lg"></div>
            <div class="flex items-center gap-2">
              <div class="skeleton h-8 w-24 rounded-lg"></div>
              <div class="skeleton h-8 w-24 rounded-lg"></div>
            </div>
          </div>
          <div class="skeleton h-16 w-full rounded-xl"></div>
          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4">
            {#each [0, 1, 2, 3, 4, 5, 6, 7] as i}
              <div
                class="overflow-hidden rounded-xl border border-border/60 bg-card claudy-skeleton-in"
                style={`animation-delay: ${i * 35}ms`}
              >
                <div class="skeleton aspect-[16/10] w-full rounded-none"></div>
                <div class="space-y-2 p-3">
                  <div class="skeleton h-3.5 w-3/4 rounded"></div>
                  <div class="flex items-center justify-between">
                    <div class="skeleton h-3 w-16 rounded"></div>
                    <div class="skeleton h-3 w-10 rounded"></div>
                  </div>
                </div>
              </div>
            {/each}
          </div>
        </div>
      </div>
    {/if}
  </div>
{:else if variant === 'files-grid'}
  <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4" aria-busy="true">
    {#each items as i}
      <div
        class="overflow-hidden rounded-xl border border-border/60 bg-card claudy-skeleton-in"
        style={`animation-delay: ${i * 35}ms`}
      >
        <div class="skeleton aspect-[16/10] w-full rounded-none"></div>
        <div class="space-y-2 p-3">
          <div class="skeleton h-3.5 w-3/4 rounded"></div>
          <div class="flex items-center justify-between">
            <div class="skeleton h-3 w-20 rounded"></div>
            <div class="skeleton h-3 w-12 rounded"></div>
          </div>
        </div>
      </div>
    {/each}
  </div>
{:else if variant === 'files-list'}
  <div class="divide-y divide-border/60 rounded-xl border border-border/60 bg-card overflow-hidden" aria-busy="true">
    {#each items as i}
      <div
        class="flex items-center gap-3 px-3.5 py-2.5 claudy-skeleton-in"
        style={`animation-delay: ${i * 30}ms`}
      >
        <div class="skeleton h-9 w-9 shrink-0 rounded-lg"></div>
        <div class="min-w-0 flex-1 space-y-1.5">
          <div class="skeleton h-3.5 w-48 max-w-[65%] rounded"></div>
          <div class="skeleton h-3 w-28 rounded"></div>
        </div>
        <div class="hidden sm:block skeleton h-3 w-14 rounded"></div>
        <div class="skeleton h-7 w-16 rounded-md"></div>
      </div>
    {/each}
  </div>
{:else if variant === 'analytics'}
  <div class="space-y-5" aria-busy="true">
    <div class="grid grid-cols-2 gap-3 lg:grid-cols-4">
      {#each [0, 1, 2, 3] as i}
        <div
          class="surface-panel p-4 space-y-3 claudy-skeleton-in"
          style={`animation-delay: ${i * 35}ms`}
        >
          <div class="skeleton h-3 w-20 rounded"></div>
          <div class="skeleton h-7 w-24 rounded-md"></div>
          <div class="skeleton h-2.5 w-28 rounded"></div>
        </div>
      {/each}
    </div>
    <div class="grid grid-cols-1 gap-4 lg:grid-cols-2">
      {#each [0, 1] as i}
        <div
          class="surface-panel p-5 space-y-4 claudy-skeleton-in"
          style={`animation-delay: ${(i + 4) * 35}ms`}
        >
          <div class="flex items-center justify-between">
            <div class="skeleton h-4 w-32 rounded"></div>
            <div class="skeleton h-3 w-16 rounded"></div>
          </div>
          <div class="skeleton h-40 w-full rounded-lg"></div>
        </div>
      {/each}
    </div>
  </div>
{:else if variant === 'settings'}
  <div class="space-y-4" aria-busy="true">
    {#each [0, 1] as i}
      <div
        class="surface-panel p-5 space-y-4 claudy-skeleton-in"
        style={`animation-delay: ${i * 45}ms`}
      >
        <div class="flex items-center justify-between">
          <div class="skeleton h-4 w-36 rounded"></div>
          <div class="skeleton h-7 w-24 rounded-md"></div>
        </div>
        <div class="space-y-2.5">
          <div class="skeleton h-10 w-full rounded-lg"></div>
          <div class="skeleton h-10 w-full rounded-lg"></div>
          <div class="skeleton h-3.5 w-2/3 rounded"></div>
        </div>
      </div>
    {/each}
  </div>
{:else if variant === 'viewer'}
  <div class="my-auto w-full max-w-4xl space-y-4 py-4" aria-busy="true">
    <div class="skeleton h-[50vh] min-h-[260px] max-h-[540px] w-full rounded-xl claudy-skeleton-in"></div>
    <div class="flex flex-wrap items-center justify-between gap-3 claudy-skeleton-in" style="animation-delay: 50ms">
      <div class="space-y-2">
        <div class="skeleton h-4 w-52 rounded"></div>
        <div class="skeleton h-3 w-36 rounded"></div>
      </div>
      <div class="flex items-center gap-2">
        <div class="skeleton h-8 w-24 rounded-lg"></div>
        <div class="skeleton h-8 w-24 rounded-lg"></div>
      </div>
    </div>
  </div>
{:else}
  <div class="space-y-2 py-2" aria-busy="true">
    {#each items as i}
      <div
        class="flex items-center justify-between gap-3 rounded-lg border border-border/50 bg-card/60 px-3 py-2.5 claudy-skeleton-in"
        style={`animation-delay: ${i * 35}ms`}
      >
        <div class="min-w-0 flex-1 space-y-1.5">
          <div class="skeleton h-3.5 w-44 max-w-[70%] rounded"></div>
          <div class="skeleton h-2.5 w-24 rounded"></div>
        </div>
        <div class="skeleton h-6 w-14 rounded-md"></div>
      </div>
    {/each}
  </div>
{/if}
