<script lang="ts">
  import { onMount, type Component } from 'svelte';
  import Viewer from './components/Viewer.svelte';
  import Admin from './components/Admin.svelte';

  const pathname = window.location.pathname.replace(/\/+$/, '') || '/';

  const isReserved =
    pathname === '/' ||
    pathname === '/login' ||
    pathname === '/setup' ||
    pathname === '/analytics' ||
    pathname === '/settings';

  const shareExplicit = !isReserved ? pathname.match(/^\/s\/([A-Za-z0-9_-]{3,64})$/) : null;
  const shortMatch = !isReserved && !shareExplicit
    ? pathname.match(/^\/(?:v\/)?([A-Za-z0-9]{12}|[a-f0-9]{32})$/)
    : null;
  const slugMatch = !isReserved && !shareExplicit && !shortMatch
    ? pathname.match(/^\/([a-z0-9][a-z0-9_-]{1,62}[a-z0-9])$/i)
    : null;

  const shareKey = shareExplicit ? shareExplicit[1] : slugMatch ? slugMatch[1] : null;
  let ShareViewerComp = $state<Component<{ key: string }> | null>(null);

  onMount(async () => {
    if (shareKey) {
      const mod = await import('./components/ShareViewer.svelte');
      ShareViewerComp = mod.default;
    }
  });

  const initialTab: 'files' | 'analytics' | 'settings' =
    pathname === '/analytics' ? 'analytics' : pathname === '/settings' ? 'settings' : 'files';
</script>

{#if shareKey}
  {#if ShareViewerComp}
    <ShareViewerComp key={shareKey} />
  {:else}
    <div class="min-h-screen flex items-center justify-center bg-background">
      <div class="h-6 w-6 animate-spin rounded-full border-2 border-border border-t-foreground"></div>
    </div>
  {/if}
{:else if shortMatch}
  <Viewer id={shortMatch[1]} />
{:else}
  <Admin {initialTab} />
{/if}
