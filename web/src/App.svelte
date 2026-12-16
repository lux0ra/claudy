<script lang="ts">
  import Viewer from './components/Viewer.svelte';
  import Admin from './components/Admin.svelte';

  const pathname = window.location.pathname.replace(/\/+$/, '') || '/';

  const isReserved =
    pathname === '/' ||
    pathname === '/login' ||
    pathname === '/setup' ||
    pathname === '/analytics' ||
    pathname === '/settings';

  const shortMatch = !isReserved
    ? pathname.match(/^\/(?:v\/)?([A-Za-z0-9]{12}|[a-f0-9]{32})$/)
    : null;

  const initialTab: 'files' | 'analytics' | 'settings' =
    pathname === '/analytics' ? 'analytics' : pathname === '/settings' ? 'settings' : 'files';
</script>

{#if shortMatch}
  <Viewer id={shortMatch[1]} />
{:else}
  <Admin {initialTab} />
{/if}
